#!/usr/bin/env python3
"""Isolated Linux PTY / Modbus RTU smoke test; all data is synthetic.

Run only in an isolated Linux environment. It creates its own PTY, app process,
loopback port, admin, database and simulator; it never accesses a real serial
port or external network. It does not remove its data or logs.
"""
import http.cookiejar
import json
import os
import pty
import select
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import tty
import urllib.error
import urllib.request

base = os.path.dirname(os.path.abspath(__file__))
binary = os.path.join(base, "mini-scada-linux-amd64")
data_dir = tempfile.mkdtemp(prefix="mini-scada-rtu-smoke-")
log_path = os.path.join(base, "application.log")
result_path = os.path.join(base, "result.json")
events = []
failures = []
stop = threading.Event()
master, slave = pty.openpty()
slave_name = os.ttyname(slave)
tty.setraw(slave)

def crc16(data):
    value = 0xffff
    for byte in data:
        value ^= byte
        for _ in range(8):
            value = (value >> 1) ^ (0xa001 if value & 1 else 0)
    return value

def server():
    pending = b""
    while not stop.is_set():
        ready, _, _ = select.select([master], [], [], 0.1)
        if not ready:
            continue
        try:
            chunk = os.read(master, 4096)
        except OSError as exc:
            failures.append("PTY read failed: %s" % exc)
            return
        if not chunk:
            continue
        pending += chunk
        while len(pending) >= 8:
            request, pending = pending[:8], pending[8:]
            unit, function = request[0], request[1]
            address, count = int.from_bytes(request[2:4], "big"), int.from_bytes(request[4:6], "big")
            crc_ok = int.from_bytes(request[6:8], "little") == crc16(request[:6])
            events.append({"unit": unit, "function": function, "address": address, "count": count, "crc_ok": crc_ok})
            if (unit, function, address, count, crc_ok) != (7, 3, 10, 2, True):
                failures.append("unexpected frame: " + json.dumps(events[-1]))
                stop.set()
                return
            response = bytes([7, 3, 4, 0x42, 0x28, 0x00, 0x00])  # IEEE 754 float32 42.0
            response += crc16(response).to_bytes(2, "little")
            os.write(master, response)

with socket.socket() as sock:
    sock.bind(("127.0.0.1", 0))
    port = sock.getsockname()[1]
origin = "http://127.0.0.1:%d" % port
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
csrf = ""

def call(path, body=None):
    headers = {"Origin": origin}
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
        if csrf:
            headers["X-CSRF-Token"] = csrf
    request = urllib.request.Request(origin + "/api/v1" + path, data=data, headers=headers)
    with opener.open(request, timeout=5) as response:
        return json.load(response)["data"]

env = {k: v for k, v in os.environ.items() if not k.startswith("MINISCADA_")}
env.update({"MINISCADA_DATA": data_dir, "MINISCADA_LISTEN": "127.0.0.1:%d" % port})
os.chmod(binary, 0o700)
worker = threading.Thread(target=server, daemon=True)
worker.start()
proc = None
outcome = {"status": "failed", "pty": slave_name, "data_dir": data_dir,
           "app_log": log_path, "transport": "Linux PTY", "serial": "19200 8N1"}
try:
    with open(log_path, "x", encoding="utf-8") as log:
        proc = subprocess.Popen([binary], cwd=data_dir, env=env, stdout=log, stderr=subprocess.STDOUT)
        ready = False
        for _ in range(100):
            if proc.poll() is not None:
                raise RuntimeError("app exited before ready: %s" % proc.returncode)
            try:
                ready = call("/health/live").get("status") == "live"
                if ready:
                    break
            except (OSError, urllib.error.URLError):
                pass
            time.sleep(0.1)
        if not ready:
            raise RuntimeError("app did not become ready")
        credentials = {"username": "admin", "password": "synthetic-test-password-2026"}
        call("/auth/setup", credentials)
        csrf = call("/auth/login", credentials)["csrfToken"]
        connection = call("/connections", {"name": "rtu-pty-test", "protocol": "modbus_rtu", "options": {
            "serialPort": slave_name, "baudRate": 19200, "dataBits": 8, "parity": "none",
            "stopBits": 1, "timeoutMs": 1000, "frameDelayMs": 0}})["id"]
        point = call("/points", {"connectionId": connection, "code": "PTY_FLOAT42", "name": "PTY 42",
            "source": {"unit": 7, "area": "holding", "address": 10, "type": "float32", "order": "ABCD"},
            "scanMs": 500, "historyMode": "off", "historyMs": 10000})["id"]
        call("/connections/%s/start" % connection, {})
        sample = None
        for _ in range(50):
            sample = call("/values/latest", {"pointIds": [point]})["items"][0]
            if sample.get("quality") == "good" and sample.get("value") == 42:
                break
            if failures:
                raise RuntimeError(failures[0])
            time.sleep(0.2)
        if not sample or sample.get("quality") != "good" or sample.get("value") != 42:
            raise RuntimeError("expected good float32 42, got %s" % json.dumps(sample))
        call("/connections/%s/stop" % connection, {})
        if not events or failures:
            raise RuntimeError("missing frame or simulator error: %s" % failures)
        outcome.update({"status": "passed", "quality": sample["quality"], "value": sample["value"],
                        "requests": events, "synthetic": True,
                        "limitations": "PTY is not physical UART/RS-485 or hardware parity validation"})
except Exception as exc:
    outcome["error"] = str(exc)
finally:
    if proc is not None and proc.poll() is None:
        proc.send_signal(signal.SIGINT)
        try:
            proc.wait(timeout=15)
        except subprocess.TimeoutExpired:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
    stop.set()
    worker.join(timeout=3)
    os.close(master)
    os.close(slave)
    outcome["app_exit_code"] = None if proc is None else proc.returncode
    outcome["simulator_failures"] = failures
    if outcome["status"] == "passed" and (outcome["app_exit_code"] != 0 or failures):
        outcome["status"] = "failed"
        outcome["error"] = "application did not stop cleanly or simulator reported an error"
    with open(result_path, "x", encoding="utf-8") as f:
        json.dump(outcome, f, ensure_ascii=False, indent=2)
    print(json.dumps(outcome, ensure_ascii=False))
sys.exit(0 if outcome["status"] == "passed" else 1)
