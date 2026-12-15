#!/usr/bin/env python3
"""Offline two-build upgrade and rollback check. Supply only trusted local binaries.

No path to an existing data directory can be provided. Uses synthetic loopback
data, the same schema on both sides and no external store or master key.
"""
import argparse
import contextlib
import hashlib
import json
import os
from pathlib import Path
import secrets
import sqlite3
import subprocess
import time

from backup_restore_drill import (
    Client, free_port, root, sha256_file, start_server, stop_server, tiny_png,
)

ROOT = Path(root)
RUNTIME = "/runtime/isolated-upgrade"
ARCHIVE = ROOT / "before.zip"
ADMIN = {"username": "admin", "password": secrets.token_hex(24)}
ORIGINAL = "ac" * 16
SOURCE = b"synthetic upgrade source"


def require(ok, check):
    if not ok:
        raise RuntimeError(check)


def request(client, path, data=None, method=None):
    code, payload = client.call(path, data, method)
    require(code == 200, f"{path}: HTTP {code}")
    return payload.get("data")


def login(client):
    client.csrf = request(client, "/auth/login", ADMIN)["csrfToken"]


@contextlib.contextmanager
def server(binary, data, label):
    process, client, log = start_server(str(binary), str(data), free_port(), ROOT / (label + ".log"))
    try:
        yield client
    finally:
        require(stop_server(process, log) == 0, label + " did not exit cleanly")


def seed(client):
    request(client, "/auth/setup", ADMIN)
    login(client)
    conn = request(client, "/connections", {"name": "upgrade-sim", "protocol": "simulator", "options": {}})
    point = request(client, "/points", {
        "connectionId": conn["id"], "code": "UPGRADE_FIXTURE", "name": "Synthetic upgrade",
        "source": {"kind": "constant", "value": 12}, "type": "float64",
        "scanMs": 100, "historyMode": "all", "historyMs": 10000,
    })
    rule = request(client, "/alarms/rules", {"pointId": point["id"], "comparator": "high", "threshold": 10})
    events = "/alarms/rules/" + rule["id"]
    intake = "/connections/" + conn["id"]
    request(client, intake + "/start", method="POST")
    deadline = time.monotonic() + 10
    while not request(client, events + "/events")["items"]:
        require(time.monotonic() < deadline, "activation timeout")
        time.sleep(0.05)
    request(client, events + "/activations/1/ack", method="POST")
    request(client, intake + "/stop", method="POST")

    screen = request(client, "/screens", {"name": "Offline check", "slug": "isolated-upgrade", "mode": "editable"})
    base = "/screens/" + screen["id"]
    code, result = client.upload(base + "/assets", "fixture.png", tiny_png())
    require(code == 200, "asset upload")
    image = result["data"]
    digest = hashlib.sha256(tiny_png()).hexdigest()
    require(image["hash"] == digest, "asset digest")
    scene = {
        "schemaVersion": 1, "mode": "editable", "canvas": {"width": 320, "height": 180},
        "layers": [{"id": "main"}], "assets": [{"hash": digest, "kind": "image", "mime": "image/png"}],
        "objects": [{"id": "picture", "type": "image", "layerId": "main", "z": 0,
                     "transform": [1, 0, 0, 1, 10, 10], "style": {}, "bindings": [], "actions": [],
                     "geometry": {"assetHash": digest, "width": 1, "height": 1}}],
    }
    first = request(client, base + "/draft", {"expectedVersion": screen["version"], "scene": scene}, "PUT")
    request(client, base + "/publish", {"expectedVersion": screen["version"] + 1, "confirmWarnings": True})
    token = request(client, base + "/tokens", {"expiresInHours": 1})["token"]
    scene["canvas"]["width"] = 400
    current = request(client, base)
    revision = request(client, base + "/draft", {"expectedVersion": current["version"], "scene": scene}, "PUT")
    require(first["versionId"] != revision["versionId"], "separate unpublished draft")
    return {"published": first["versionId"], "draft": revision["versionId"], "token": token,
            "events": events, "hash": digest, "point": point["id"]}


def check_access(client, fixture):
    login(client)
    points = request(client, "/points?page=1&pageSize=20")
    require(points["total"] == 1 and points["items"][0]["id"] == fixture["point"], "point identity")
    entries = request(client, fixture["events"] + "/events")["items"]
    require(sorted(item["kind"] for item in entries) == ["acknowledged", "activated"], "alarm ledger")
    viewer = Client(client.base)
    require(viewer.call(RUNTIME + "/scene")[0] in (401, 403), "anonymous runtime access")
    exchange = request(viewer, RUNTIME + "/exchange", {"token": fixture["token"]})
    public = request(viewer, RUNTIME + "/scene")
    require(exchange["version"] == fixture["published"] and public["canvas"]["width"] == 320, "viewer received unpublished draft")
    require(viewer.call("/points")[0] in (401, 403), "share obtained administrative access")


def fingerprint(directory, fixture):
    asset_hash = fixture["hash"]
    require(sha256_file(directory / "assets" / asset_hash[:2] / asset_hash) == asset_hash, "image changed")
    require((directory / "import-originals" / ORIGINAL).read_bytes() == SOURCE, "original changed")
    with contextlib.closing(sqlite3.connect((directory / "config.db").as_uri() + "?mode=ro", uri=True)) as db:
        def rows(query):
            return db.execute(query).fetchall()

        require(rows("PRAGMA integrity_check") == [("ok",)], "database integrity")
        require(not rows("PRAGMA foreign_key_check"), "foreign key violation")
        pointers = rows("SELECT draft_version_id,published_version_id FROM screens")
        require(pointers == [(fixture["draft"], fixture["published"])], "screen pointers")
        events = rows("SELECT sequence,kind,activation_sequence FROM alarm_events ORDER BY sequence")
        require(events == [(1, "activated", None), (2, "acknowledged", 1)], "alarm sequence")
        count, size = rows("SELECT COUNT(*),COALESCE(SUM(bytes),0) FROM history_outbox")[0]
        counters = dict(rows("SELECT key,value FROM history_stats WHERE key IN ('queue_rows','queue_bytes')"))
        require(count > 0 and size > 0 and counters == {"queue_rows": count, "queue_bytes": size},
                "pending history counters missing or inconsistent")
        # Retry timing is mutable. Compare durable queue identity, order and content.
        payload = rows("SELECT id,point_id,time_ms,received_ms,sample_json,bytes,created_ms FROM history_outbox ORDER BY id")
        require(all(row[1] == fixture["point"] for row in payload), "wrong outbox source")
        snapshot = {"queue": payload}
        for table in ("schema_migrations", "screens", "screen_versions", "screen_publications",
                      "alarm_events", "view_tokens", "points", "assets"):
            snapshot[table] = rows(f"SELECT * FROM {table} ORDER BY 1,2")
        require(len(snapshot["view_tokens"]) == 1, "missing restricted share")
        return {"schema": snapshot["schema_migrations"][-1][0], "migrations": len(snapshot["schema_migrations"]),
                "queueRows": count, "queueBytes": size, "events": len(events),
                "digest": hashlib.sha256(json.dumps(snapshot, sort_keys=True).encode()).hexdigest()}


def backup(binary, action, *options):
    env = {k: v for k, v in os.environ.items() if not k.startswith("MINISCADA_")}
    result = subprocess.run([binary, "backup", action, *options], env=env, cwd=ROOT, timeout=60,
                            capture_output=True)
    require(result.returncode == 0, f"backup {action} failed: {result.returncode}")


def run(args):
    binaries = {key: value.resolve(strict=True) for key, value in vars(args).items()}
    hashes = {key: sha256_file(path) for key, path in binaries.items()}
    require(hashes["previous_server"] != hashes["candidate_server"], "two distinct server builds required")
    previous = ROOT / "previous"
    previous.mkdir()
    with server(binaries["previous_server"], previous, "previous") as client:
        fixture = seed(client)
        check_access(client, fixture)
    stopped = time.monotonic()
    originals = previous / "import-originals"
    originals.mkdir(exist_ok=True)
    (originals / ORIGINAL).write_bytes(SOURCE)
    baseline = fingerprint(previous, fixture)
    oldctl = binaries["previous_cli"]
    backup(oldctl, "create", "--db", previous / "config.db", "--assets", previous / "assets",
           "--originals", originals, "--out", ARCHIVE, "--confirm-stopped")
    backup(oldctl, "verify", "--archive", ARCHIVE)
    archive_digest = sha256_file(ARCHIVE)
    report = {"synthetic": True, "sameSchema": True, "externalHistory": False,
              "binaries": hashes, "archive": archive_digest, "before": baseline, "starts": []}

    for phase, runs in (("candidate", 3), ("rollback", 1)):
        # Always restore the original archive into a NEW directory. Never give
        # the older binary the directory opened by the candidate.
        target = ROOT / phase
        cli = binaries["candidate_cli"] if phase == "candidate" else oldctl
        binary = binaries["candidate_server"] if phase == "candidate" else binaries["previous_server"]
        require(not target.exists() and sha256_file(ARCHIVE) == archive_digest, "restore precondition")
        backup(cli, "verify", "--archive", ARCHIVE)
        backup(cli, "restore", "--archive", ARCHIVE, "--out", target, "--confirm-stopped")
        require(fingerprint(target, fixture) == baseline, phase + " restore mismatch")
        for number in range(1, runs + 1):
            label = f"{phase}-{number}"
            with server(binary, target, label) as client:
                check_access(client, fixture)
                ready = time.monotonic()
            elapsed = round((ready - stopped) * 1000)
            stopped = time.monotonic()
            require(fingerprint(target, fixture) == baseline, label + " changed persisted records")
            report["starts"].append({"stage": label, "verifiedMs": elapsed})
    require(fingerprint(ROOT / "candidate", fixture) == baseline, "rollback modified candidate")
    require(fingerprint(previous, fixture) == baseline, "original was modified")
    report["passed"] = True
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for stage in ("previous", "candidate"):
        for tool in ("server", "cli"):
            parser.add_argument(f"--{stage}-{tool}", required=True, type=Path)
    print(json.dumps(run(parser.parse_args()), sort_keys=True))
