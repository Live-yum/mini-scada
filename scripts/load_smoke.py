#!/usr/bin/env python3
"""Bounded load smoke: real server, 3000 simulator points, 30 seconds of polling.

This is NOT the 24h/168h acceptance soak. It checks that a large point table can
be loaded, sampled and queried on one machine and records API latency and process
memory so regressions are visible early. Synthetic data only.
"""
import json
import os
import socket
import sqlite3
import statistics
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request
import http.cookiejar

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
POINTS = 3000
DURATION = 30
root = tempfile.mkdtemp(prefix="miniscada-load-smoke-")
data_dir = os.path.join(root, "data")
os.makedirs(data_dir, exist_ok=True)
results = {"root": root, "points": POINTS, "durationSeconds": DURATION, "synthetic": True, "checks": {}}


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class Client:
    def __init__(self, base):
        self.base = base
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(self.jar))
        self.csrf = ""

    def session_cookie(self):
        for cookie in self.jar:
            if cookie.name == "session":
                return cookie.value
        return ""

    def session_cookie(self):
        for cookie in self.jar:
            if cookie.name == "session":
                return cookie.value
        return ""

    def call(self, path, body=None, method=None, timeout=10):
        headers = {"Origin": self.base}
        payload = None
        if body is not None:
            payload = json.dumps(body).encode("utf-8")
            headers["Content-Type"] = "application/json"
            if self.csrf:
                headers["X-CSRF-Token"] = self.csrf
        request = urllib.request.Request(self.base + "/api/v1" + path, data=payload, headers=headers, method=method)
        start = time.perf_counter()
        try:
            with self.opener.open(request, timeout=timeout) as response:
                data = json.load(response)
                return response.status, data, time.perf_counter() - start
        except urllib.error.HTTPError as error:
            try:
                data = json.load(error)
            except Exception:
                data = {}
            return error.code, data, time.perf_counter() - start


def wait_ready(client, timeout=30):
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            status, data, _ = client.call("/health/live", timeout=2)
            if status == 200 and data.get("data", {}).get("status") == "live":
                return True
        except (OSError, urllib.error.URLError):
            pass
        time.sleep(0.1)
    return False


def start(binary, port, log_path):
    env = {key: value for key, value in os.environ.items() if not key.startswith("MINISCADA_")}
    env.update({"MINISCADA_DATA": data_dir, "MINISCADA_LISTEN": "127.0.0.1:%d" % port})
    log = open(log_path, "ab")
    flags = subprocess.CREATE_NEW_PROCESS_GROUP if os.name == "nt" else 0
    process = subprocess.Popen([binary], cwd=data_dir, env=env, stdout=log, stderr=subprocess.STDOUT, creationflags=flags)
    client = Client("http://127.0.0.1:%d" % port)
    started = time.perf_counter()
    if not wait_ready(client):
        process.kill()
        raise RuntimeError("server did not become ready")
    return process, client, log, time.perf_counter() - started


def stop(process, log):
    if process.poll() is None:
        if os.name == "nt":
            import signal
            process.send_signal(signal.CTRL_BREAK_EVENT)
        else:
            process.terminate()
        try:
            process.wait(timeout=15)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()
    log.close()
    return process.returncode


def process_memory(pid):
    if os.name != "nt":
        try:
            with open("/proc/%d/status" % pid, "r", encoding="utf-8") as handle:
                for line in handle:
                    if line.startswith("VmRSS:"):
                        return int(line.split()[1]) * 1024
        except OSError:
            return None
        return None
    import ctypes
    from ctypes import wintypes

    class ProcessMemoryCounters(ctypes.Structure):
        _fields_ = [("cb", wintypes.DWORD), ("PageFaultCount", wintypes.DWORD),
                    ("PeakWorkingSetSize", ctypes.c_size_t), ("WorkingSetSize", ctypes.c_size_t),
                    ("QuotaPeakPagedPoolUsage", ctypes.c_size_t), ("QuotaPagedPoolUsage", ctypes.c_size_t),
                    ("QuotaPeakNonPagedPoolUsage", ctypes.c_size_t), ("QuotaNonPagedPoolUsage", ctypes.c_size_t),
                    ("PagefileUsage", ctypes.c_size_t), ("PeakPagefileUsage", ctypes.c_size_t)]

    counters = ProcessMemoryCounters()
    counters.cb = ctypes.sizeof(counters)
    handle = ctypes.windll.kernel32.OpenProcess(0x0400 | 0x0010, False, pid)
    if not handle:
        return None
    try:
        if not ctypes.windll.psapi.GetProcessMemoryInfo(handle, ctypes.byref(counters), counters.cb):
            return None
        return int(counters.WorkingSetSize)
    finally:
        ctypes.windll.kernel32.CloseHandle(handle)



def _recv_exact(sock, size):
    chunks = bytearray()
    while len(chunks) < size:
        part = sock.recv(size - len(chunks))
        if not part:
            raise RuntimeError("websocket closed")
        chunks.extend(part)
    return bytes(chunks)


def _read_ws_frame(sock):
    first, second = _recv_exact(sock, 2)
    opcode = first & 0x0F
    length = second & 0x7F
    if length == 126:
        length = int.from_bytes(_recv_exact(sock, 2), "big")
    elif length == 127:
        length = int.from_bytes(_recv_exact(sock, 8), "big")
    masked = bool(second & 0x80)
    mask = _recv_exact(sock, 4) if masked else b""
    payload = _recv_exact(sock, length)
    if masked:
        payload = bytes(byte ^ mask[index % 4] for index, byte in enumerate(payload))
    return opcode, payload


def _send_ws_text(sock, text):
    payload = text.encode("utf-8")
    mask = os.urandom(4)
    header = bytearray([0x81])
    if len(payload) < 126:
        header.append(0x80 | len(payload))
    elif len(payload) < 65536:
        header.append(0x80 | 126)
        header.extend(len(payload).to_bytes(2, "big"))
    else:
        header.append(0x80 | 127)
        header.extend(len(payload).to_bytes(8, "big"))
    header.extend(mask)
    header.extend(bytes(byte ^ mask[index % 4] for index, byte in enumerate(payload)))
    sock.sendall(bytes(header))


def ws_snapshot(base, session_cookie, point_ids, timeout=10):
    import base64
    import socket as socket_module
    from urllib.parse import urlparse
    parsed = urlparse(base)
    host, port = parsed.hostname, parsed.port or 80
    sock = socket_module.create_connection((host, port), timeout=timeout)
    try:
        key = base64.b64encode(os.urandom(16)).decode()
        request = ("GET /api/v1/value-stream HTTP/1.1\r\nHost: %s:%d\r\nUpgrade: websocket\r\n"
                   "Connection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n"
                   "Origin: %s\r\nCookie: session=%s\r\n\r\n") % (host, port, key, base, session_cookie)
        sock.sendall(request.encode("utf-8"))
        response = b""
        while b"\r\n\r\n" not in response:
            chunk = sock.recv(4096)
            if not chunk:
                raise RuntimeError("websocket handshake closed")
            response += chunk
            if len(response) > 65536:
                raise RuntimeError("websocket handshake too large")
        if b" 101 " not in response.split(b"\r\n", 1)[0]:
            raise RuntimeError("websocket handshake rejected: %s" % response.split(b"\r\n", 1)[0])
        _send_ws_text(sock, json.dumps({"op": "subscribe", "pointIds": point_ids}))
        started = time.perf_counter()
        while time.perf_counter() - started < timeout:
            opcode, payload = _read_ws_frame(sock)
            if opcode == 0x8:
                raise RuntimeError("websocket closed during snapshot")
            if opcode == 0x9:
                continue
            if opcode != 0x1:
                continue
            message = json.loads(payload)
            if message.get("op") == "snapshot":
                return len(message.get("samples", [])), (time.perf_counter() - started) * 1000
            if message.get("op") == "error":
                raise RuntimeError("stream error: %s" % message)
        raise RuntimeError("websocket snapshot timeout")
    finally:
        sock.close()

def percentile(values, fraction):
    ordered = sorted(values)
    index = max(0, min(len(ordered) - 1, int(round((len(ordered) - 1) * fraction))))
    return ordered[index]



def create_runtime_page(client, point_ids):
    status, payload, _ = client.call("/screens", {"name": "性能运行页", "slug": "perf-pages", "mode": "editable"})
    if status != 200:
        raise RuntimeError("runtime screen create: %s %s" % (status, payload))
    screen = payload["data"]
    objects = []
    for index, point_id in enumerate(point_ids):
        objects.append({
            "id": "perf-%04d" % index,
            "type": "text",
            "layerId": "main",
            "z": index,
            "transform": [1, 0, 0, 1, float(index % 50), float(index // 50)],
            "geometry": {"width": 8, "height": 8, "text": ""},
            "style": {"fill": "#172b3a", "fontSize": 12},
            "bindings": [{"property": "text", "op": "identity", "pointIds": [point_id]}],
            "actions": [],
        })
    scene = {"schemaVersion": 1, "canvas": {"width": 800, "height": 600}, "mode": "editable",
             "layers": [{"id": "main"}], "assets": [], "objects": objects}
    status, payload, _ = client.call("/screens/%s/draft" % screen["id"], {"expectedVersion": screen["version"], "scene": scene}, method="PUT")
    if status != 200:
        raise RuntimeError("runtime draft: %s %s" % (status, payload))
    status, payload, _ = client.call("/screens/%s/publish" % screen["id"], {"expectedVersion": screen["version"] + 1, "confirmWarnings": True}, method="POST")
    if status != 200:
        raise RuntimeError("runtime publish: %s %s" % (status, payload))
    status, listing, _ = client.call("/screens")
    target = next((item for item in listing["data"]["items"] if item.get("slug") == "perf-pages"), None)
    if target is None or not target.get("publishedVersionId"):
        raise RuntimeError("runtime screen not published")
    return target["publishedVersionId"]


def runtime_page_load(base, cookie, version, expected_items, duration):
    import urllib.request
    threads = 10
    barrier = threading.Barrier(threads)
    scene_ms, values_ms = [], []
    failures = []
    counts = {"pages": threads, "polyRounds": 0}
    lock = threading.Lock()

    def request(opener, path):
        req = urllib.request.Request(base + "/api/v1" + path, headers={"Origin": base, "Cookie": "session=" + cookie})
        started = time.perf_counter()
        try:
            with opener.open(req, timeout=20) as response:
                data = json.load(response)
            return response.status, data, time.perf_counter() - started
        except urllib.error.HTTPError as error:
            return error.code, {}, time.perf_counter() - started

    def worker():
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        local_scene, local_values = [], []
        local_rounds = 0
        try:
            barrier.wait(timeout=20)
            status, data, elapsed = request(opener, "/runtime/perf-pages/scene")
            if status != 200 or not isinstance(data.get("data", {}).get("objects"), list):
                failures.append("scene %d" % status)
            else:
                local_scene.append(elapsed * 1000)
            deadline = time.time() + duration
            while time.time() < deadline:
                status, data, elapsed = request(opener, "/runtime/perf-pages/values?version=" + version)
                local_values.append(elapsed * 1000)
                items = data.get("data", {}).get("items") if status == 200 else None
                if status != 200 or not isinstance(items, list) or len(items) != expected_items:
                    failures.append("values %d/%s" % (status, "len" if status == 200 else "err"))
                else:
                    local_rounds += 1
                time.sleep(3)
        except Exception as error:
            failures.append(str(error))
        with lock:
            scene_ms.extend(local_scene)
            values_ms.extend(local_values)
            counts["polyRounds"] += local_rounds

    workers = [threading.Thread(target=worker) for _ in range(threads)]
    for item in workers:
        item.start()
    for item in workers:
        item.join()
    return {
        "pages": threads,
        "expectedItems": expected_items,
        "sceneMs": {"p50": round(percentile(scene_ms, 0.5), 2), "p95": round(percentile(scene_ms, 0.95), 2), "samples": len(scene_ms)} if scene_ms else None,
        "valuesMs": {"p50": round(percentile(values_ms, 0.5), 2), "p95": round(percentile(values_ms, 0.95), 2), "max": round(max(values_ms), 2), "samples": len(values_ms)} if values_ms else None,
        "polyRounds": counts["polyRounds"],
        "failures": failures[:10],
    }


def main():
    binary = os.path.join(root, "server.exe" if os.name == "nt" else "server")
    build = subprocess.run(["go", "build", "-o", binary, "./cmd/server"], cwd=REPO, capture_output=True, text=True, encoding="utf-8", errors="replace")
    if build.returncode != 0:
        raise RuntimeError("build failed: " + build.stderr[-2000:])
    port = free_port()
    process, client, log, ready = start(binary, port, os.path.join(root, "server-1.log"))
    credentials = {"username": "admin", "password": "synthetic-load-smoke-password-2026"}
    status, payload, _ = client.call("/auth/setup", credentials)
    if status != 200:
        raise RuntimeError("setup failed: %s %s" % (status, payload))
    status, payload, _ = client.call("/auth/login", credentials)
    client.csrf = payload["data"]["csrfToken"]
    status, payload, _ = client.call("/connections", {"name": "load-sim", "protocol": "simulator", "options": {}})
    if status != 200:
        raise RuntimeError("connection failed: %s %s" % (status, payload))
    connection = payload["data"]["id"]
    result = stop(process, log)
    if result not in (0, None):
        raise RuntimeError("first server exit code %s" % result)
    with sqlite3.connect(os.path.join(data_dir, "config.db")) as db:
        now = int(time.time() * 1000)
        rows = []
        for index in range(POINTS):
            point_id = "%032x" % (index + 1)
            key = "LOAD_%05d" % index
            rows.append((point_id, connection, key, "负载点 %d" % index, key,
                         json.dumps({"kind": "constant", "value": index % 100}, separators=(",", ":")),
                         "float64", now, now))
        db.executemany("INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?,?)", rows)
        db.commit()
        stored = db.execute("SELECT count(*) FROM points").fetchone()[0]
    results["checks"]["pointsStored"] = stored
    if stored != POINTS:
        raise RuntimeError("point insert mismatch")
    port = free_port()
    process, client, log, ready2 = start(binary, port, os.path.join(root, "server-2.log"))
    results["checks"]["startupSeconds"] = round(ready2, 3)
    status, payload, _ = client.call("/auth/login", credentials)
    if status != 200:
        raise RuntimeError("login failed: %s %s" % (status, payload))
    client.csrf = payload["data"]["csrfToken"]
    status, payload, _ = client.call("/connections")
    results["checks"]["connectionStatus"] = payload["data"]["items"][0].get("status")
    # Let the collector produce samples, then read a 1000-point stream snapshot.
    point_ids = ["%032x" % (index + 1) for index in range(1000)]
    deadline = time.time() + 20
    snapshot_samples, snapshot_ms, last_stream_error = 0, 0.0, ""
    while time.time() < deadline:
        try:
            snapshot_samples, snapshot_ms = ws_snapshot(client.base, client.session_cookie(), point_ids, timeout=10)
            if snapshot_samples >= 1000:
                break
        except Exception as error:
            last_stream_error = str(error)
        time.sleep(0.5)
    results["checks"]["streamSnapshot"] = {"samples": snapshot_samples, "firstMs": round(snapshot_ms, 2), "lastError": last_stream_error}
    results["checks"]["valuesFresh"] = snapshot_samples
    # 10 concurrent runtime pages, each bound to 300 unrelated points.
    published_version = create_runtime_page(client, point_ids[:300])
    pages = runtime_page_load(client.base, client.session_cookie(), published_version, 300, DURATION)
    results["checks"]["runtimePages"] = pages
    if pages["failures"] or pages["polyRounds"] == 0:
        raise RuntimeError("runtime page load failed: %s" % pages["failures"][:3])
    latencies = {"overviewMs": [], "pointsMs": []}
    started = time.perf_counter()
    samples = 0
    memory = []
    while time.perf_counter() - started < DURATION:
        status, payload, latency = client.call("/overview")
        if status != 200:
            raise RuntimeError("overview failed: %s %s" % (status, payload))
        latencies["overviewMs"].append(latency * 1000)
        status, payload, latency = client.call("/points?page=1&pageSize=100")
        if status != 200 or payload["data"]["total"] != POINTS:
            raise RuntimeError("points query failed: %s" % payload)
        latencies["pointsMs"].append(latency * 1000)
        if samples % 5 == 0:
            usage = process_memory(process.pid)
            if usage is not None:
                memory.append(usage)
        samples += 1
        time.sleep(0.2)
    summary = {}
    for key, values_list in latencies.items():
        summary[key] = {"p50": round(percentile(values_list, 0.5), 2), "p95": round(percentile(values_list, 0.95), 2),
                        "max": round(max(values_list), 2), "samples": len(values_list)}
    results["checks"]["latency"] = summary
    results["checks"]["workingSetMiB"] = {"min": round(min(memory) / 1048576, 1), "max": round(max(memory) / 1048576, 1)} if memory else None
    results["checks"]["pollRounds"] = samples
    status, payload, _ = client.call("/health/ready")
    results["checks"]["readyAfterLoad"] = status
    result = stop(process, log)
    results["checks"]["serverExit"] = result
    if stored != POINTS or snapshot_samples < 1000 or status != 200 or result != 0:
        raise RuntimeError("load smoke checks failed: stored=%s snapshot=%s ready=%s exit=%s latency=%s" % (stored, snapshot_samples, status, result, results["checks"].get("latency")))
    results["status"] = "passed"
    return results


if __name__ == "__main__":
    outcome = {"status": "failed"}
    try:
        outcome = main()
    except Exception as error:
        outcome["error"] = str(error)
    finally:
        path = os.path.join(root, "result.json")
        with open(path, "w", encoding="utf-8") as handle:
            json.dump(outcome, handle, ensure_ascii=False, indent=1)
        print(json.dumps({"status": outcome.get("status"), "result": path, "error": outcome.get("error")}, ensure_ascii=False))
    sys.exit(0 if outcome.get("status") == "passed" else 1)
