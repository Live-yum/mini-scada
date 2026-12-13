#!/usr/bin/env python3
"""Read default registers from the local Adroit Modbus slave simulator.

This drill checks TCP reads against a local simulator.
The simulator should be running on 127.0.0.1:502 (launch with -Slave).
"""
import json
import os
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
import http.cookiejar

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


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

    def call(self, path, body=None, method=None, timeout=120):
        headers = {"Origin": self.base}
        payload = None
        if body is not None:
            payload = json.dumps(body, ensure_ascii=False).encode("utf-8")
            headers["Content-Type"] = "application/json"
            headers["X-CSRF-Token"] = self.csrf
        request = urllib.request.Request(self.base + "/api/v1" + path, data=payload, headers=headers, method=method)
        try:
            with self.opener.open(request, timeout=timeout) as response:
                return response.status, json.load(response)
        except urllib.error.HTTPError as error:
            try:
                return error.code, json.load(error)
            except Exception:
                return error.code, {}


def main():
    root = tempfile.mkdtemp(prefix="miniscada-modbus-sim-")
    data = os.path.join(root, "data")
    os.makedirs(data)
    binary = os.path.join(root, "server.exe" if os.name == "nt" else "server")
    build = subprocess.run(["go", "build", "-o", binary, "./cmd/server"], cwd=REPO, capture_output=True, text=True, encoding="utf-8", errors="replace")
    if build.returncode != 0:
        raise RuntimeError("build failed: " + build.stderr[-2000:])
    port = free_port()
    env = {k: v for k, v in os.environ.items() if not k.startswith("MINISCADA_")}
    env.update({"MINISCADA_DATA": data, "MINISCADA_LISTEN": "127.0.0.1:%d" % port})
    log = open(os.path.join(root, "server.log"), "ab")
    process = subprocess.Popen([binary], cwd=data, env=env, stdout=log, stderr=subprocess.STDOUT,
                               creationflags=subprocess.CREATE_NEW_PROCESS_GROUP if os.name == "nt" else 0)
    client = Client("http://127.0.0.1:%d" % port)
    results = {"status": "failed", "root": root, "points": {}}
    try:
        for _ in range(150):
            try:
                status, payload = client.call("/health/live", timeout=2)
                if status == 200 and payload.get("data", {}).get("status") == "live":
                    break
            except (OSError, urllib.error.URLError):
                pass
            time.sleep(0.1)
        credentials = {"username": "admin", "password": "synthetic-modbus-sim-2026"}
        status, payload = client.call("/auth/setup", credentials)
        if status != 200:
            raise RuntimeError("setup failed: %s %s" % (status, payload))
        status, payload = client.call("/auth/login", credentials)
        client.csrf = payload["data"]["csrfToken"]
        status, payload = client.call("/connections", {"name": "modbus-sim", "protocol": "modbus_tcp",
            "options": {"host": "127.0.0.1", "port": 502, "timeoutMs": 1000}})
        if status != 200:
            raise RuntimeError("connection failed: %s %s" % (status, payload))
        connection = payload["data"]["id"]
        specs = [
            ("HOLD_U16", "holding", 0, "uint16", "int32", "AB"),
            ("HOLD_I16", "holding", 1, "int16", "int32", "AB"),
            ("INPUT_U16", "input", 0, "uint16", "int32", "AB"),
            ("HOLD_F32", "holding", 4, "float32", "float32", "ABCD"),
        ]
        point_ids = []
        for code, area, address, stype, ptype, order in specs:
            source = {"unit": 1, "area": area, "address": address, "type": stype}
            if order:
                source["order"] = order
            status, payload = client.call("/points", {"connectionId": connection, "code": code, "name": code,
                "type": ptype, "source": source, "scanMs": 500, "historyMode": "off", "historyMs": 10000})
            if status != 200:
                raise RuntimeError("point %s: %s %s" % (code, status, payload))
            point_ids.append(payload["data"]["id"])
        status, payload = client.call("/connections/%s/start" % connection, {}, method="POST")
        if status != 200:
            raise RuntimeError("start failed: %s %s" % (status, payload))
        deadline = time.time() + 20
        latest = {}
        while time.time() < deadline:
            status, payload = client.call("/values/latest", {"pointIds": point_ids}, method="POST")
            if status == 200:
                latest = {item["pointId"]: item for item in payload["data"].get("items", []) if isinstance(item, dict)}
                if len(latest) == len(point_ids) and all(item.get("quality") == "good" for item in latest.values()):
                    results["status"] = "passed"
                    break
            time.sleep(0.5)
        names = {point_id: specs[index][0] for index, point_id in enumerate(point_ids)}
        results["points"] = {names[point_id]: {"quality": item.get("quality"), "value": item.get("value")}
                             for point_id, item in latest.items()}
        results["connectionExit"] = (
            client.call("/connections/%s/stop" % connection, {}, method="POST")[0])
    finally:
        if process.poll() is None:
            process.send_signal(signal.CTRL_BREAK_EVENT)
            try:
                process.wait(timeout=20)
            except subprocess.TimeoutExpired:
                process.kill()
        log.close()
    print(json.dumps(results, ensure_ascii=False))
    return 0 if results["status"] == "passed" else 1


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as error:
        print(json.dumps({"status": "failed", "error": str(error)}, ensure_ascii=False))
        sys.exit(1)
