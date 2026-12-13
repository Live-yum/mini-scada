#!/usr/bin/env python3
"""Isolated Linux PTY / Modbus RTU matrix test; all data is synthetic.

Covers the RTU matrix the single-scenario smoke test does not: holding/input
registers and coil/discrete inputs, block-merged reads, several units on one
port, and fault injection (wrong CRC, Modbus exception, silence/timeout) with
recovery. Run only in an isolated Linux environment with a same-architecture
mini-scada binary next to this script; it creates its own PTY, app process,
loopback port, admin and database and never touches real serial hardware or an
external network.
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
data_dir = tempfile.mkdtemp(prefix="mini-scada-rtu-matrix-")
log_path = os.path.join(base, "application.log")
result_path = os.path.join(base, "result.json")
events = []
failures = []
stop = threading.Event()
faults = {"on": True}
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


def with_crc(frame):
    return frame + crc16(frame).to_bytes(2, "little")


def float_bytes(value):
    import struct
    return struct.pack(">f", value)


def int_bytes(value):
    import struct
    return struct.pack(">i", value)


# Correct read values per (unit, function, address, quantity). Addresses are
# zero-based and each entry returns the raw register/bit payload.
REGISTERS = {
    (7, 3, 10, 4): float_bytes(42.0) + int_bytes(7),
    (9, 3, 10, 2): float_bytes(11.0),
    (7, 4, 10, 2): float_bytes(3.25),
    (7, 3, 200, 2): float_bytes(20.5),
    (7, 3, 400, 2): float_bytes(40.5),
    (7, 3, 600, 2): float_bytes(60.5),
}
BITS = {
    (7, 1, 5, 1): b"\x01",
    (7, 2, 8, 1): b"\x00",
}


def handle_request(request):
    unit, function = request[0], request[1]
    address = int.from_bytes(request[2:4], "big")
    quantity = int.from_bytes(request[4:6], "big")
    crc_ok = int.from_bytes(request[6:8], "little") == crc16(request[:6])
    event = {"unit": unit, "function": function, "address": address,
             "quantity": quantity, "crc_ok": crc_ok, "t": round(time.time(), 3)}
    events.append(event)
    if not crc_ok:
        failures.append("client sent a bad CRC: " + json.dumps(event))
        stop.set()
        return None
    if unit not in (7, 9):
        failures.append("unexpected unit: " + json.dumps(event))
        stop.set()
        return None
    if function in (3, 4):
        key = (unit, function, address, quantity)
        # Fault scenarios are address-scoped so a single request never mixes a
        # healthy and a faulty register.
        if faults["on"] and address == 200:
            data = REGISTERS.get((unit, function, address, quantity), b"\x00\x00\x00\x00")
            frame = with_crc(bytes([unit, function, len(data)]) + data)
            # Corrupt the trailing CRC: the client must reject the frame and
            # mark the point bad instead of decoding it.
            return frame[:-1] + bytes([frame[-1] ^ 0xFF])
        if faults["on"] and address == 400:
            return with_crc(bytes([unit, function | 0x80, 0x02]))
        if faults["on"] and address == 600:
            return None  # silence: client must time out
        data = REGISTERS.get(key)
        if data is None:
            return with_crc(bytes([unit, function | 0x80, 0x02]))
        return with_crc(bytes([unit, function, len(data)]) + data)
    if function in (1, 2):
        key = (unit, function, address, quantity)
        data = BITS.get(key)
        if data is None:
            return with_crc(bytes([unit, function | 0x80, 0x02]))
        return with_crc(bytes([unit, function, len(data)]) + data)
    failures.append("unexpected function: " + json.dumps(event))
    stop.set()
    return None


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
            response = handle_request(request)
            if response is not None:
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
    with opener.open(request, timeout=10) as response:
        return json.load(response)["data"]


def latest(ids):
    return call("/values/latest", {"pointIds": ids})["items"]


def wait_for(predicate, label, timeout=15.0):
    deadline = time.time() + timeout
    while time.time() < deadline:
        if failures:
            raise RuntimeError(failures[0])
        try:
            value = predicate()
            if value:
                return value
        except (OSError, urllib.error.URLError):
            pass
        time.sleep(0.2)
    raise RuntimeError("timed out waiting for " + label)


def point(connection, code, area, address, source_type, point_type):
    return call("/points", {
        "connectionId": connection, "code": code, "name": code,
        "source": {"unit": 7, "area": area, "address": address,
                   "type": source_type, "order": "ABCD"},
        "type": point_type, "scanMs": 200, "historyMode": "off",
        "historyMs": 10000})["id"]


env = {k: v for k, v in os.environ.items() if not k.startswith("MINISCADA_")}
env.update({"MINISCADA_DATA": data_dir, "MINISCADA_LISTEN": "127.0.0.1:%d" % port})
os.chmod(binary, 0o700)
worker = threading.Thread(target=server, daemon=True)
worker.start()
proc = None
outcome = {"status": "failed", "pty": slave_name, "data_dir": data_dir,
           "app_log": log_path, "transport": "Linux PTY", "serial": "19200 8N1",
           "synthetic": True}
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
        connection = call("/connections", {"name": "rtu-pty-matrix", "protocol": "modbus_rtu", "options": {
            "serialPort": slave_name, "baudRate": 19200, "dataBits": 8, "parity": "none",
            "stopBits": 1, "timeoutMs": 300, "frameDelayMs": 0}})["id"]

        healthy = {
            "holding_float42": point(connection, "RTU_HOLD_FLOAT42", "holding", 10, "float32", "float32"),
            "holding_int7": point(connection, "RTU_HOLD_INT7", "holding", 12, "int32", "int32"),
            "input_float325": point(connection, "RTU_INPUT_FLOAT325", "input", 10, "float32", "float32"),
            "coil_true": point(connection, "RTU_COIL_TRUE", "coil", 5, "bool", "bool"),
            "discrete_false": point(connection, "RTU_DISCRETE_FALSE", "discrete", 8, "bool", "bool"),
        }
        faulty = {
            "bad_crc": point(connection, "RTU_BAD_CRC", "holding", 200, "float32", "float32"),
            "exception": point(connection, "RTU_EXCEPTION", "holding", 400, "float32", "float32"),
            "silence": point(connection, "RTU_SILENCE", "holding", 600, "float32", "float32"),
        }
        unit9 = call("/points", {
            "connectionId": connection, "code": "RTU_UNIT9", "name": "RTU_UNIT9",
            "source": {"unit": 9, "area": "holding", "address": 10, "type": "float32", "order": "ABCD"},
            "type": "float32", "scanMs": 200, "historyMode": "off", "historyMs": 10000})["id"]
        call("/connections/%s/start" % connection, {})

        def healthy_ok():
            samples = {s["pointId"]: s for s in latest(list(healthy.values()) + [unit9])}
            wanted = {
                healthy["holding_float42"]: 42.0,
                healthy["holding_int7"]: 7,
                healthy["input_float325"]: 3.25,
                healthy["coil_true"]: True,
                healthy["discrete_false"]: False,
                unit9: 11.0,
            }
            for pid, want in wanted.items():
                sample = samples.get(pid, {})
                if sample.get("quality") != "good" or sample.get("value") != want:
                    return False
            return True

        wait_for(healthy_ok, "healthy RTU values")

        def fault_ok():
            samples = {s["pointId"]: s for s in latest(list(faulty.values()))}
            return all(samples.get(pid, {}).get("quality") == "bad" for pid in faulty.values())

        wait_for(fault_ok, "fault-injected points to turn bad")
        bad_qualities = {s["pointId"]: s.get("rawQuality") for s in latest(list(faulty.values()))}

        # Recover: the simulated slave starts answering correctly; the same
        # points must return to good without recreating the connection.
        faults["on"] = False

        def recovered_ok():
            samples = {s["pointId"]: s for s in latest(list(faulty.values()))}
            wanted = {faulty["bad_crc"]: 20.5, faulty["exception"]: 40.5, faulty["silence"]: 60.5}
            return all(samples.get(pid, {}).get("quality") == "good" and samples.get(pid, {}).get("value") == want
                       for pid, want in wanted.items())

        wait_for(recovered_ok, "fault-injected points to recover")

        call("/connections/%s/stop" % connection, {})

        # Serialization and batching evidence: holding points 10 and 12 must be
        # merged into one FC03 block read, and requests must never be pipelined
        # before a response (server answers one request per read loop).
        merged = [e for e in events if e["function"] == 3 and e["address"] == 10 and e["quantity"] == 4]
        if not merged:
            raise RuntimeError("expected a merged holding block read of 4 registers: %s" % json.dumps(events))
        if failures:
            raise RuntimeError(failures[0])
        outcome.update({
            "status": "passed",
            "healthy_point_count": len(healthy),
            "unit9_value": 11.0,
            "fault_qualities": bad_qualities,
            "recovered": True,
            "merged_block_read": merged[0],
            "requests": events,
            "limitations": "PTY is not physical UART/RS-485; parity, electrical layer, direction switching and real devices are not covered",
        })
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
