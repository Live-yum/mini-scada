#!/usr/bin/env python3
"""Offline backup/restore drill for Mini SCADA on a disposable data directory.

It starts the real server on a loopback port, creates synthetic configuration and
a published screen, stops the server, makes an archive with scadactl backup, simulates
data loss by moving the original directory aside, restores the archive into a new
directory, and verifies the restored copy with SQLite integrity_check and a fresh
server: the same administrator password works, the point exists and the published
versionscene is readable. No real data, IoTDB or external network is used.
"""
import contextlib
import hashlib
import http.cookiejar
import json
import os
import signal
import shutil
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
import zipfile

repo = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
root = tempfile.mkdtemp(prefix="miniscada-backup-drill-")
bin_dir = os.path.join(root, "bin")
data_dir = os.path.join(root, "data")
lost_dir = os.path.join(root, "data.lost")
restore_dir = os.path.join(root, "restored")
archive = os.path.join(root, "backup.zip")
results = {"root": root, "steps": [], "checks": {}, "synthetic": True}


def step(name, **values):
    results["steps"].append({"step": name, **values})


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


class Client:
    def __init__(self, base):
        self.base = base
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(self.jar))
        self.csrf = ""

    def upload(self, path, filename, payload, timeout=20):
        boundary = "----miniscada-drill-boundary"
        body = ("--%s\r\nContent-Disposition: form-data; name=\"file\"; filename=\"%s\"\r\n"
                "Content-Type: image/png\r\n\r\n" % (boundary, filename)).encode("utf-8") + payload + ("\r\n--%s--\r\n" % boundary).encode("utf-8")
        headers = {"Origin": self.base, "Content-Type": "multipart/form-data; boundary=" + boundary}
        if self.csrf:
            headers["X-CSRF-Token"] = self.csrf
        request = urllib.request.Request(self.base + "/api/v1" + path, data=body, headers=headers, method="POST")
        try:
            with self.opener.open(request, timeout=timeout) as response:
                return response.status, json.load(response)
        except urllib.error.HTTPError as error:
            try:
                return error.code, json.load(error)
            except Exception:
                return error.code, {}

    def call(self, path, body=None, method=None, timeout=10):
        headers = {"Origin": self.base}
        data = None
        if body is not None:
            data = json.dumps(body).encode("utf-8")
            headers["Content-Type"] = "application/json"
        if self.csrf and (body is not None or method not in (None, "GET", "HEAD")):
            headers["X-CSRF-Token"] = self.csrf
        request = urllib.request.Request(self.base + "/api/v1" + path, data=data, headers=headers, method=method)
        try:
            with self.opener.open(request, timeout=timeout) as response:
                return response.status, json.load(response)
        except urllib.error.HTTPError as error:
            try:
                payload = json.load(error)
            except Exception:
                payload = {}
            return error.code, payload


def tiny_png():
    import struct
    import zlib

    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xFFFFFFFF)

    header = struct.pack(">IIBBBBB", 1, 1, 8, 2, 0, 0, 0)
    pixels = zlib.compress(b"\x00\xff\x00\x00")
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header) + chunk(b"IDAT", pixels) + chunk(b"IEND", b"")


def build(binary, package):
    target = os.path.join(bin_dir, binary)
    process = subprocess.run(["go", "build", "-o", target, package], cwd=repo, capture_output=True, text=True, encoding="utf-8", errors="replace")
    if process.returncode != 0:
        raise RuntimeError("go build %s failed: %s" % (package, process.stderr[-2000:]))
    return target


def start_server(binary, data, port, log_path):
    env = {k: v for k, v in os.environ.items() if not k.startswith("MINISCADA_")}
    env.update({"MINISCADA_DATA": data, "MINISCADA_LISTEN": "127.0.0.1:%d" % port})
    log = open(log_path, "ab")
    flags = subprocess.CREATE_NEW_PROCESS_GROUP if os.name == "nt" else 0
    process = None
    try:
        process = subprocess.Popen([binary], cwd=data, env=env, stdout=log, stderr=subprocess.STDOUT, creationflags=flags)
        client = Client("http://127.0.0.1:%d" % port)
        for _ in range(100):
            if process.poll() is not None:
                raise RuntimeError("server exited before ready: %s" % process.returncode)
            try:
                status, payload = client.call("/health/live")
                if status == 200 and payload.get("data", {}).get("status") == "live":
                    return process, client, log
            except (OSError, urllib.error.URLError):
                pass
            time.sleep(0.1)
        raise RuntimeError("server did not become ready")
    except BaseException:
        cleanup_server(process, log)
        raise


def cleanup_server(process, log):
    """For failure paths only: forced termination is never a successful drill."""
    try:
        if process is not None and process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=10)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()
    finally:
        log.close()


def stop_server(process, log):
    try:
        if process.poll() is not None:
            raise RuntimeError("server exited before the requested shutdown: %s" % process.returncode)
        notice = signal.CTRL_BREAK_EVENT if os.name == "nt" else signal.SIGINT
        process.send_signal(notice)
        code = process.wait(timeout=20)
        if code != 0:
            raise RuntimeError("server shutdown failed: %s" % code)
        return code
    finally:
        cleanup_server(process, log)


@contextlib.contextmanager
def checked_server(binary, data, port, log_path, stage):
    process, client, log = start_server(binary, data, port, log_path)
    try:
        yield client
    finally:
        results["checks"]["server_exit_" + stage] = stop_server(process, log)


def sha256_file(path):
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def rewrite_archive(source, target, mutate):
    with zipfile.ZipFile(source) as src, zipfile.ZipFile(target, "w", zipfile.ZIP_DEFLATED) as dst:
        for info in src.infolist():
            data = src.read(info.filename)
            changed = mutate(info.filename, data)
            if changed is None:
                continue
            dst.writestr(info, changed)


def restore_rejected(name, archive_path, root_dir, binary):
    target = os.path.join(root_dir, "rejected-" + name)
    result = subprocess.run([binary, "backup", "restore", "--archive", archive_path, "--out", target,
                             "--confirm-stopped"], capture_output=True, text=True, encoding="utf-8", errors="replace")
    refused = result.returncode != 0
    partial_db = os.path.exists(os.path.join(target, "config.db")) if os.path.isdir(target) else False
    checks = {"refused": refused, "partialConfigDb": partial_db,
              "output": (result.stdout + result.stderr)[-400:]}
    if not refused or partial_db:
        raise RuntimeError("tampered archive %s was not safely rejected: %s" % (name, checks))
    return checks


def main(build_program=build):
    os.makedirs(bin_dir, exist_ok=True)
    os.makedirs(data_dir, exist_ok=True)
    server_bin = build_program("server.exe" if os.name == "nt" else "server", "./cmd/server")
    backup_bin = build_program("scadactl.exe" if os.name == "nt" else "scadactl", "./cmd/scadactl")
    step("build", server=os.path.basename(server_bin), backup=os.path.basename(backup_bin))

    port = free_port()
    log_path = os.path.join(root, "server-1.log")
    with checked_server(server_bin, data_dir, port, log_path, "before_backup") as client:
        credentials = {"username": "admin", "password": "synthetic-backup-password-2026"}
        status, payload = client.call("/auth/setup", credentials)
        if status != 200:
            raise RuntimeError("setup failed: %s %s" % (status, payload))
        status, payload = client.call("/auth/login", credentials)
        if status != 200:
            raise RuntimeError("login failed: %s %s" % (status, payload))
        client.csrf = payload["data"]["csrfToken"]
        status, payload = client.call("/connections", {"name": "drill-sim", "protocol": "simulator", "options": {}})
        if status != 200:
            raise RuntimeError("connection failed: %s %s" % (status, payload))
        connection = payload["data"]["id"]
        status, payload = client.call("/points", {"connectionId": connection, "code": "DRILL_POINT", "name": "演练点",
                                                 "source": {"kind": "constant", "value": 7}, "type": "float64",
                                                 "scanMs": 1000, "historyMode": "off", "historyMs": 10000})
        if status != 200:
            raise RuntimeError("point failed: %s %s" % (status, payload))
        status, payload = client.call("/screens", {"name": "演练画面", "slug": "drill-screen", "mode": "editable"})
        if status != 200:
            raise RuntimeError("screen failed: %s %s" % (status, payload))
        screen_id, version = payload["data"]["id"], payload["data"]["version"]
        png = tiny_png()
        status, payload = client.upload("/screens/%s/assets" % screen_id, "drill.png", png)
        if status != 200:
            raise RuntimeError("asset upload failed: %s %s" % (status, payload))
        image = payload["data"]
        if image.get("mime") != "image/png" or image.get("size") != len(png) or len(image.get("hash", "")) != 64:
            raise RuntimeError("unexpected asset metadata: %s" % image)
        asset_path = os.path.join(data_dir, "assets", image["hash"][:2], image["hash"])
        if not os.path.isfile(asset_path) or sha256_file(asset_path) != image["hash"]:
            raise RuntimeError("uploaded asset file is missing or has a different digest")
        scene = {"schemaVersion": 1, "canvas": {"width": 320, "height": 180}, "mode": "editable",
                 "layers": [{"id": "main"}],
                 "assets": [{"hash": image["hash"], "mime": image["mime"], "kind": "image"}],
                 "objects": [{"id": "drill-image", "type": "image", "layerId": "main", "z": 0,
                              "transform": [1, 0, 0, 1, 10, 10],
                              "geometry": {"assetHash": image["hash"], "width": image["width"], "height": image["height"]},
                              "style": {}, "bindings": [], "actions": []}]}
        status, payload = client.call("/screens/%s/draft" % screen_id, {"expectedVersion": version, "scene": scene}, method="PUT")
        if status != 200:
            raise RuntimeError("draft failed: %s %s" % (status, payload))
        status, payload = client.call("/screens/%s/publish" % screen_id, {"expectedVersion": version + 1, "confirmWarnings": True})
        if status != 200:
            raise RuntimeError("publish failed: %s %s" % (status, payload))
        status, payload = client.call("/points?page=1&pageSize=20")
        if status != 200 or len(payload["data"]["items"]) != 1:
            raise RuntimeError("missing reference point")
        reference_point = payload["data"]["items"][0]
        status, payload = client.call("/screens")
        if status != 200 or len(payload["data"]["items"]) != 1:
            raise RuntimeError("missing reference screen")
        reference_version = payload["data"]["items"][0]["publishedVersionId"]
        status, payload = client.call("/runtime/drill-screen/scene")
        if status != 200 or not payload["data"]["objects"]:
            raise RuntimeError("missing reference scene")
        reference_scene = payload["data"]
        results["checks"]["before_backup"] = {"connection": bool(connection), "point": True, "published": True,
                                              "asset": image["hash"], "assetSize": image["size"]}
        step("prepared", port=port, screen=screen_id)
    step("stopped", exit_code=results["checks"]["server_exit_before_backup"])

    # Retained import originals are part of the same offline consistency set.
    originals_dir = os.path.join(data_dir, "import-originals")
    os.makedirs(originals_dir, exist_ok=True)
    original_batch = "ab" * 16
    original_path = os.path.join(originals_dir, original_batch)
    with open(original_path, "wb") as handle:
        handle.write(b"drill-original-upload")
    original_sha = sha256_file(original_path)
    results["checks"]["original"] = {"batch": original_batch, "sha256": original_sha, "size": os.path.getsize(original_path)}
    # Append complete option/value pairs. Inserting at a fixed index used
    # to place --originals between --db and the database path.
    create_args = [backup_bin, "backup", "create", "--db", os.path.join(data_dir, "config.db"),
                   "--originals", originals_dir]
    assets_dir = os.path.join(data_dir, "assets")
    if os.path.isdir(assets_dir):
        create_args.extend(["--assets", assets_dir])
    create_args.extend(["--out", archive, "--confirm-stopped"])
    create = subprocess.run(create_args, capture_output=True, text=True, encoding="utf-8", errors="replace")
    if create.returncode != 0:
        raise RuntimeError("backup create failed: %s %s" % (create.stdout, create.stderr))
    results["checks"]["archive"] = {"sha256": sha256_file(archive), "size": os.path.getsize(archive)}
    with zipfile.ZipFile(archive) as bundle:
        names = bundle.namelist()
        results["checks"]["archive"]["entries"] = len(names)
        results["checks"]["archive"]["has_manifest"] = "manifest.json" in names
        results["checks"]["archive"]["has_db"] = "config.db" in names
        results["checks"]["archive"]["assetEntries"] = sum(1 for name in names if image["hash"] in name)
        results["checks"]["archive"]["originalEntries"] = sum(1 for name in names if name.startswith("import-originals/"))
        manifest = json.loads(bundle.read("manifest.json"))
    results["checks"]["archive"]["manifest_entries"] = len(manifest.get("entries", []))
    verify = subprocess.run([backup_bin, "backup", "verify", "--archive", archive], capture_output=True, text=True, encoding="utf-8", errors="replace")
    results["checks"]["verify"] = {"exit": verify.returncode, "output": (verify.stdout or verify.stderr).strip()[:300]}
    if verify.returncode != 0:
        raise RuntimeError("backup verify failed: %s %s" % (verify.stdout, verify.stderr))
    step("archived", entries=results["checks"]["archive"]["entries"])

    restore = subprocess.run([backup_bin, "backup", "restore", "--archive", archive, "--out", restore_dir,
                              "--confirm-stopped"], capture_output=True, text=True, encoding="utf-8", errors="replace")
    if restore.returncode != 0:
        raise RuntimeError("backup restore failed: %s %s" % (restore.stdout, restore.stderr))
    # A restore into an existing directory must be refused.
    repeat = subprocess.run([backup_bin, "backup", "restore", "--archive", archive, "--out", restore_dir,
                             "--confirm-stopped"], capture_output=True, text=True, encoding="utf-8", errors="replace")
    results["checks"]["restore_into_existing_rejected"] = repeat.returncode != 0
    if not results["checks"]["restore_into_existing_rejected"]:
        raise RuntimeError("restore unexpectedly overwrote an existing directory")
    tampered_db = os.path.join(root, "tampered-db.zip")
    rewrite_archive(archive, tampered_db,
                    lambda name, data: data[:-61] + bytes([data[-61] ^ 0xFF]) + data[-60:] if name == "config.db" else data)
    missing_entry = os.path.join(root, "missing-entry.zip")
    rewrite_archive(archive, missing_entry, lambda name, data: None if name == "config.db" else data)
    truncated = os.path.join(root, "truncated.zip")
    with open(archive, "rb") as source, open(truncated, "wb") as target:
        target.write(source.read()[:max(128, os.path.getsize(archive) * 3 // 5)])
    results["checks"]["tampered"] = {
        "dbByteFlip": restore_rejected("db-byte-flip", tampered_db, root, backup_bin),
        "missingConfigDb": restore_rejected("missing-db", missing_entry, root, backup_bin),
        "truncatedArchive": restore_rejected("truncated", truncated, root, backup_bin),
    }
    results["checks"]["tampered"]["verifyRejected"] = subprocess.run(
        [backup_bin, "backup", "verify", "--archive", tampered_db], capture_output=True, text=True,
        encoding="utf-8", errors="replace").returncode != 0
    if not results["checks"]["tampered"]["verifyRejected"]:
        raise RuntimeError("archive verification accepted a modified database")
    step("tampered", rejected=len(results["checks"]["tampered"]))
    restored_db = os.path.join(restore_dir, "config.db")
    with contextlib.closing(sqlite3.connect(restored_db)) as db:
        integrity = db.execute("PRAGMA integrity_check").fetchone()[0]
        points = db.execute("SELECT count(*) FROM points").fetchone()[0]
        screens = db.execute("SELECT count(*) FROM screens WHERE published_version_id IS NOT NULL").fetchone()[0]
    restored_asset = os.path.join(restore_dir, "assets", image["hash"][:2], image["hash"])
    asset_sha = sha256_file(restored_asset) if os.path.isfile(restored_asset) else ""
    restored_original = os.path.join(restore_dir, "import-originals", original_batch)
    original_restored_sha = sha256_file(restored_original) if os.path.isfile(restored_original) else ""
    results["checks"]["restored"] = {"integrity": integrity, "points": points, "publishedScreens": screens,
                                     "assetSha256": asset_sha, "assetBytes": os.path.getsize(restored_asset) if asset_sha else 0,
                                     "originalSha256": original_restored_sha,
                                     "originalBytes": os.path.getsize(restored_original) if original_restored_sha else 0}
    if integrity != "ok" or points != 1 or screens != 1:
        raise RuntimeError("restored database mismatch: %s" % results["checks"]["restored"])
    if asset_sha != image["hash"] or results["checks"]["restored"]["assetBytes"] != image["size"]:
        raise RuntimeError("restored asset mismatch: %s" % results["checks"]["restored"])
    if original_restored_sha != original_sha or results["checks"]["restored"]["originalBytes"] != results["checks"]["original"]["size"]:
        raise RuntimeError("restored import original mismatch: %s" % results["checks"]["restored"])
    step("restored", integrity=integrity, asset=asset_sha[:12], original=original_restored_sha[:12])

    # Simulate data loss: keep the original aside, serve from the restored files.
    os.rename(data_dir, lost_dir)
    os.makedirs(data_dir)
    restored_assets = os.path.join(restore_dir, "assets")
    if os.path.isdir(restored_assets):
        shutil.copytree(restored_assets, os.path.join(data_dir, "assets"))
    shutil.copy2(restored_db, os.path.join(data_dir, "config.db"))
    restored_originals = os.path.join(restore_dir, "import-originals")
    if os.path.isdir(restored_originals):
        shutil.copytree(restored_originals, os.path.join(data_dir, "import-originals"))
    port2 = free_port()
    log2 = os.path.join(root, "server-2.log")
    with checked_server(server_bin, data_dir, port2, log2, "after_restore") as client:
        status, payload = client.call("/auth/login", credentials)
        if status != 200:
            raise RuntimeError("login after restore failed: %s %s" % (status, payload))
        client.csrf = payload["data"]["csrfToken"]
        status, payload = client.call("/points?page=1&pageSize=20")
        if status != 200 or payload["data"]["total"] != 1:
            raise RuntimeError("points after restore: %s %s" % (status, payload))
        if payload["data"]["items"] != [reference_point]:
            raise RuntimeError("restored point differs")
        status, payload = client.call("/screens")
        published = [s for s in payload["data"]["items"] if s.get("publishedVersionId")]
        if status != 200 or len(published) != 1:
            raise RuntimeError("screens after restore: %s %s" % (status, payload))
        if (published[0]["id"], published[0]["slug"], published[0]["publishedVersionId"]) != (
                screen_id, "drill-screen", reference_version):
            raise RuntimeError("restored screen identity or version differs")
        status, payload = client.call("/runtime/%s/scene" % published[0]["slug"])
        if status != 200:
            raise RuntimeError("runtime scene after restore: %s %s" % (status, payload))
        if payload["data"] != reference_scene:
            raise RuntimeError("restored runtime scene differs")
        results["checks"]["after_restore"] = {"login": True, "points": 1, "published": 1, "runtimeScene": status,
                                              "contentMatched": True}
    results["status"] = "passed"
    step("verified", port=port2)
    return results


if __name__ == "__main__":
    outcome = {"status": "failed"}
    try:
        outcome = main()
    except Exception as error:
        outcome["error"] = str(error)
    finally:
        result_path = os.path.join(root, "result.json")
        with open(result_path, "w", encoding="utf-8") as handle:
            json.dump(outcome, handle, ensure_ascii=False, indent=1)
        print(json.dumps({"status": outcome.get("status"), "result": result_path, "root": root, "error": outcome.get("error")}, ensure_ascii=False))
    sys.exit(0 if outcome.get("status") == "passed" else 1)
