"""Self-contained loopback drill. Only temporary synthetic directories."""
from contextlib import contextmanager
import http.cookiejar
import io
import json
import os
from pathlib import Path
import secrets
import signal
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
import zipfile


@contextmanager
def instance(binary, data, mode, checkpoint=None):
    data.mkdir(exist_ok=True)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        addr = "127.0.0.1:%d" % sock.getsockname()[1]
    base = "http://" + addr
    env = {k: v for k, v in os.environ.items() if not k.startswith("MINISCADA_")}
    env.update(MINISCADA_STORAGE=mode, MINISCADA_DATA=str(data), MINISCADA_LISTEN=addr)
    if checkpoint is not None:
        env["MINISCADA_TURSO_MVCC_CHECKPOINT_KIB"] = checkpoint
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}),
        urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
    token = ""

    def call(path, body=None, method=None, status=200, raw=False):
        nonlocal token
        headers = {"Origin": base, "Content-Type": "application/json"}
        if token:
            headers["X-CSRF-Token"] = token
        payload = None if body is None else json.dumps(body).encode()
        request = urllib.request.Request(base + "/api/v1" + path, payload, headers, method=method)
        try:
            with client.open(request, timeout=12) as response:
                if response.status != status:
                    raise RuntimeError(f"{mode} {path}: HTTP {response.status}")
                if raw:
                    return response.read()
                result = json.load(response)["data"]
        except urllib.error.HTTPError as error:
            if error.code == status:
                return None
            raise RuntimeError(f"{mode} {path}: HTTP {error.code}") from None
        if path == "/auth/login":
            token = result["csrfToken"]
        return result

    with tempfile.TemporaryFile() as output:
        proc = subprocess.Popen([binary], cwd=data, env=env, stdout=output, stderr=output)
        try:
            for _ in range(150):
                if proc.poll() is not None:
                    raise RuntimeError(f"{mode} exited during startup: {proc.returncode}")
                try:
                    if call("/health/live").get("status") == "live":
                        break
                except (urllib.error.URLError, ConnectionError):
                    pass
                time.sleep(0.1)
            else:
                raise RuntimeError(f"{mode} failed readiness")
            yield call, proc
        finally:
            if proc.poll() is None:
                proc.send_signal(signal.SIGINT)
                try:
                    if proc.wait(timeout=20) != 0:
                        raise RuntimeError(f"{mode} failed graceful shutdown")
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()
                    raise


def verify(call, credentials):
    call("/auth/login", credentials)
    if call("/points?page=1&pageSize=20")["total"] != 1:
        raise RuntimeError("point count changed")
    published = [s for s in call("/screens")["items"] if s.get("publishedVersionId")]
    if len(published) != 1 or published[0]["slug"] != "local-store":
        raise RuntimeError("publication changed")
    call("/runtime/local-store/scene")
    return published[0]["publishedVersionId"]


def drill(binary, importer, mode, checkpoint=None):
    credentials = {"username": "admin", "password": secrets.token_urlsafe(24) + "aB7"}
    with tempfile.TemporaryDirectory(prefix="mini-scada-storage-") as temp:
        data = Path(temp) / "active"
        with instance(binary, data, mode, checkpoint) as (call, proc):
            call("/auth/setup", credentials)
            call("/auth/login", credentials)
            cid = call("/connections", {"name": "fixture", "protocol": "simulator", "options": {}})["id"]
            call("/points", {"connectionId": cid, "code": "PV", "name": "value", "type": "float64",
                             "source": {"kind": "constant", "value": 7}, "scanMs": 1000,
                             "historyMode": "off", "historyMs": 10000})
            row = call("/screens", {"name": "fixture", "slug": "local-store", "mode": "editable"})
            prefix = "/screens/" + row["id"]
            scene = {"schemaVersion": 1, "mode": "editable", "canvas": {"width": 320, "height": 180},
                     "layers": [{"id": "main"}], "assets": [], "objects": []}
            draft = {"expectedVersion": row["version"], "scene": scene}
            call(prefix + "/draft", draft, "PUT")
            call(prefix + "/draft", draft, "PUT", status=409)
            call(prefix + "/publish", {"expectedVersion": row["version"] + 1, "confirmWarnings": True})
            published = call("/screens")["items"][0]["publishedVersionId"]
            if not published:
                raise RuntimeError("publication missing")
            # Only this new child, after the write response; not a host power failure.
            proc.kill()
            proc.wait(timeout=10)
            if proc.returncode != -signal.SIGKILL:
                raise RuntimeError("child was not interrupted as expected")
        with instance(binary, data, mode, checkpoint) as (call, _):
            if verify(call, credentials) != published:
                raise RuntimeError("committed publication lost on abrupt exit")
            job = call("/backups", {"kind": "full"}, status=202)
            uri = "/backups/" + job["id"]
            for _ in range(200):
                status = call(uri)["status"]
                if status in ("completed", "failed"):
                    break
                time.sleep(0.1)
            if status != "completed":
                raise RuntimeError(f"{mode} backup: {status}")
            archive = call(uri + "/download", raw=True)
        with instance(binary, data, mode, checkpoint) as (call, _):
            if verify(call, credentials) != published:
                raise RuntimeError("publication changed on clean restart")
        restored = Path(temp) / "restored"
        restored.mkdir()
        db = restored / "config.db"
        with zipfile.ZipFile(io.BytesIO(archive)) as zipped:
            if zipped.namelist().count("config.db") != 1:
                raise RuntimeError("unexpected backup format")
            db.write_bytes(zipped.read("config.db"))
        check = sqlite3.connect(db.as_uri() + "?mode=ro", uri=True)
        try:
            if check.execute("PRAGMA integrity_check").fetchall() != [("ok",)]:
                raise RuntimeError("snapshot integrity")
            if check.execute("PRAGMA foreign_key_check").fetchall():
                raise RuntimeError("snapshot foreign keys")
        finally:
            check.close()
        with instance(binary, restored, "sqlite") as (call, _):
            if verify(call, credentials) != published:
                raise RuntimeError("publication changed on SQLite restore")
        if mode == "sqlite":
            source = Path(temp) / "fixture.zip"
            source.write_bytes(archive)
            target = "turso"
            args = [importer, "-archive", str(source), "-parent", temp]
            if subprocess.run(args, capture_output=True).returncode == 0:
                raise RuntimeError("imported without stop confirmation")
            output = subprocess.check_output([*args, "-confirm-stopped"], text=True).strip()
            new_dir = Path(output).resolve(strict=True)
            if new_dir.parent.parent != Path(temp) or (new_dir / "config.db").exists():
                raise RuntimeError("database not isolated")
            with instance(binary, new_dir, target) as (call, _):
                if verify(call, credentials) != published:
                    raise RuntimeError("publication changed on import")
            if source.read_bytes() != archive:
                raise RuntimeError("source archive changed")
            print(f"SQLite archive -> {target}: login, point, publication PASS", flush=True)
        print(f"{mode}: crash, login, 1 point, publication, backup, clean restart, SQLite restore PASS", flush=True)


if __name__ == "__main__":
    if os.name != "posix" or len(sys.argv) != 3:
        raise SystemExit("usage on POSIX: python3 smoke.py /path/to/optional-server /path/to/importer")
    for backend in ("sqlite", "turso", "turso-mvcc"):
        drill(str(Path(sys.argv[1]).resolve(strict=True)), str(Path(sys.argv[2]).resolve(strict=True)), backend)
    drill(str(Path(sys.argv[1]).resolve(strict=True)), str(Path(sys.argv[2]).resolve(strict=True)), "turso-mvcc", "64")
    print("MVCC 64 KiB: process drill PASS", flush=True)
