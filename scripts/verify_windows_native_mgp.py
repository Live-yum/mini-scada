"""Native Windows MGP product-entry smoke, using only the existing drill's private workspace."""
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import secrets
import struct
import subprocess
import tempfile
import time
import urllib.request
import zipfile

import backup_restore_drill as drill

WORKER_TESTS = (
    "TestRunWorkerUsesJobListAtomicPath",
    "TestRunWorkerCancelKillsChild",
    "TestGuardedProcessKillsWholeTreeOnCancel",
)
MAX_ARTIFACT = 2 * 1024 * 1024


def require(ok, stage):
    if not ok:
        # Stage strings are defined by this test, never service response text.
        print(json.dumps({"windowsMGPCheckFailed": stage}))
        raise RuntimeError(stage)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def native_amd64(path):
    if not path.is_file():
        return False
    with path.open("rb") as binary:
        header = binary.read(64)
        if len(header) != 64 or header[:2] != b"MZ":
            return False
        offset = struct.unpack_from("<I", header, 60)[0]
        if not 64 <= offset <= 4096:
            return False
        binary.seek(offset)
        signature = binary.read(6)
    return signature == b"PE\0\0\x64\x86"


def run_worker_checks():
    env = {k: v for k, v in os.environ.items() if not k.startswith("MINISCADA_")}
    env.update(MINISCADA_MGP_WORKER_ALLOW_NO_LIMITS="0")
    check = subprocess.run(
        ["go", "test", "-json", "-count=1", "-timeout=4m", "./internal/mgp/worker",
         "-run", "^(" + "|".join(WORKER_TESTS) + ")$"],
        cwd=drill.repo, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        encoding="utf-8", timeout=300,
    )
    passed = set()
    for line in check.stdout.splitlines():
        if line.startswith("{"):
            event = json.loads(line)
            if event.get("Action") == "pass" and event.get("Test") in WORKER_TESTS:
                passed.add(event["Test"])
    # Command output can contain runner paths and process numbers. On failure,
    # keep diagnosis to an enumerated list and do not echo the raw test output.
    if check.returncode or passed != set(WORKER_TESTS):
        print(json.dumps({"windowsWorkerChecksPassed": sorted(passed)}))
        raise RuntimeError("Windows worker checks incomplete")
    return sorted(passed)


def export_zip(ctl, fixture, working):
    archive = working / "single page.zip"
    root = "验收目录"
    stem = "矩形页"
    cmd = [str(ctl), "mgp-ht-export", "-input", str(fixture), "-output", str(archive),
           "-root", root, "-name", stem, "-mode", "editable"]
    first = subprocess.run(cmd, cwd=working, capture_output=True, timeout=40)
    require(first.returncode == 0 and archive.is_file() and archive.stat().st_size <= MAX_ARTIFACT, "CLI export")
    diagnostics = json.loads(first.stdout)
    require(isinstance(diagnostics.get("items"), list), "CLI diagnostics")
    data = archive.read_bytes()
    base = f"storage/displays/{root}/{stem}"
    with zipfile.ZipFile(archive) as package:
        require(len(package.infolist()) == 2 and set(package.namelist()) == {base + ".json", base + ".png"} and
                all(0 < x.file_size <= MAX_ARTIFACT for x in package.infolist()) and package.testzip() is None,
                "CLI paired ZIP")
        ht = json.loads(package.read(base + ".json"))
        preview = package.read(base + ".png")
    require(ht.get("v") == "8.1.3" and len(ht.get("d", [])) == 2 and
            preview[:8] == b"\x89PNG\r\n\x1a\n" and len(preview) > 24, "CLI PNG/HT")
    dimensions = struct.unpack_from(">II", preview, 16)
    require(all(0 < n <= 256 for n in dimensions), "CLI thumbnail dimensions")
    repeat = subprocess.run(cmd, cwd=working, capture_output=True, timeout=40)
    require(repeat.returncode == 1 and archive.read_bytes() == data, "CLI refused existing ZIP")
    existing = working / "existing page.zip"
    sentinel = b"Do not replace this independently created synthetic file."
    existing.write_bytes(sentinel)
    command = [str(existing) if arg == str(archive) else arg for arg in cmd]
    refuse = subprocess.run(command, cwd=working, capture_output=True, timeout=40)
    require(refuse.returncode == 1 and existing.read_bytes() == sentinel and
            not list(working.glob(".mgp-ht-*.tmp")), "CLI refused sentinel and removed temporaries")
    return data, preview, dimensions


class NoRedirect(urllib.request.HTTPRedirectHandler):
    handler_order = 100

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise RuntimeError("loopback acceptance refused redirect")


def call(client, path, body=None, method=None, expected=200):
    status, envelope = client.call(path, body, method)
    require(status == expected and isinstance(envelope.get("data"), dict), f"HTTP expected {expected}, observed {status}")
    return envelope["data"]


def opaque_id(value):
    require(isinstance(value, str) and re.fullmatch("[0-9a-f]{32}", value) is not None, "synthetic identifier")
    return value


def request_bytes(client, path, expected=200, body=None, headers=None):
    require(path.startswith("/api/v1/") and not path.startswith("//"), "synthetic path")
    req = urllib.request.Request(client.base + path, data=body,
                                 headers={"Origin": client.base, **(headers or {})},
                                 method="GET" if body is None else "POST")
    with client.opener.open(req, timeout=15) as response:
        require(response.status == expected, "loopback byte response")
        payload = response.read(MAX_ARTIFACT + 1)
    require(len(payload) <= MAX_ARTIFACT, "loopback bytes exceeded cap")
    return payload


def imported(client, path, version, source, filename, mode):
    boundary = "mgp-smoke-" + secrets.token_hex(10)
    fields = b"".join(
        f'--{boundary}\r\nContent-Disposition: form-data; name="{key}"\r\n\r\n{value}\r\n'.encode()
        for key, value in (("expectedVersion", version), ("mode", mode))
    )
    body = (fields + f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="{filename}"\r\n'
            "Content-Type: application/octet-stream\r\n\r\n".encode() + source + f"\r\n--{boundary}--\r\n".encode())
    payload = request_bytes(client, "/api/v1" + path + "/import", 202, body,
                            {"X-CSRF-Token": client.csrf, "Content-Type": f"multipart/form-data; boundary={boundary}"})
    task_id = opaque_id(json.loads(payload)["data"]["id"])
    for _ in range(160):
        task = call(client, "/import-tasks/" + task_id)
        if task.get("status") == "completed":
            break
        require(task.get("status") not in ("failed", "cancelled"), "synthetic import terminal failure")
        time.sleep(0.15)
    else:
        raise RuntimeError("synthetic import timeout")
    batch_id = opaque_id(task["batchId"])
    original = request_bytes(client, "/api/v1/imports/" + batch_id + "/original")
    require(original == source and sha(original) == sha(source), "retained original SHA")
    draft = call(client, path + "/draft")
    require(draft["versionId"] == task["draftVersionId"] and draft["scene"]["schemaVersion"] == 1, "saved import version")
    return draft


def exercise_http(server, working, mgp, archive, preview):
    data = working / "empty service data"
    data.mkdir()
    file_sha = sha(mgp)
    zip_sha = sha(archive)
    thumb_sha = sha(preview)
    creds = {"username": "admin", "password": secrets.token_hex(18)}
    exits = []
    drafts = {}
    with drill.checked_server(str(server), str(data), drill.free_port(), str(working / "first.log"), "native_mgp_save") as client:
        client.opener.add_handler(NoRedirect())
        call(client, "/auth/setup", creds)
        client.csrf = call(client, "/auth/login", creds)["csrfToken"]
        for stem, source, filename, mode, count in (
            ("windows-ht-zip", archive, "one.zip", "hybrid", 3),
            ("windows-go-mgp", mgp, "one.mgp", "editable", 2),
        ):
            screen = call(client, "/screens", {"name": stem, "slug": stem, "mode": mode})
            drill.step(stem + "-screen-created")
            path = "/screens/" + opaque_id(screen["id"])
            draft = imported(client, path, screen["version"], source, filename, mode)
            drill.step(stem + "-imported-original-verified")
            scene = draft["scene"]
            require(len(scene["objects"]) == count, "imported object count")
            if stem == "windows-ht-zip":
                require({a["hash"] for a in scene["assets"]} == {thumb_sha} and
                        any(o.get("type") == "image" and o["geometry"].get("assetHash") == thumb_sha for o in scene["objects"]) and
                        request_bytes(client, "/api/v1" + path + "/assets/" + thumb_sha + "?version=" +
                                      opaque_id(draft["versionId"])) == preview, "paired PNG round trip")
            else:
                origin = scene["compat"]["mgpImport"]
                require(origin.get("sourceSha256") == file_sha and origin.get("requiresReview") is True and
                        origin.get("sourceInteractionsExecuted") is False, "native MGP review contract")
            drill.step(stem + "-scene-verified")
            marker = stem + "-saved"
            scene["objects"].append({"id": marker, "type": "text", "layerId": scene["layers"][0]["id"],
                                     "transform": [1, 0, 0, 1, 20, 20],
                                     "geometry": {"text": "Windows round trip", "width": 120, "height": 30},
                                     "style": {"fill": "#124080"}, "bindings": [], "actions": []})
            head = call(client, path)
            call(client, path + "/draft", {"expectedVersion": head["version"], "scene": scene}, "PUT")
            saved = call(client, path + "/draft")
            require(saved["versionId"] != draft["versionId"] and
                    any(o["id"] == marker for o in saved["scene"]["objects"]) and
                    not call(client, path).get("publishedVersionId"), "draft-only save")
            drafts[path] = saved
            drill.step(stem + "-draft-saved")
        # Successful runs create this parent, reuse it, and remove the worker's private children.
        private_worker_root = data / "mgp-worker"
        for _ in range(40):
            if private_worker_root.is_dir() and not any(private_worker_root.iterdir()):
                break
            time.sleep(0.1)
        else:
            raise RuntimeError("worker temporary directory did not empty")
    exits.append(drill.results["checks"]["server_exit_native_mgp_save"])
    with drill.checked_server(str(server), str(data), drill.free_port(), str(working / "second.log"), "native_mgp_reopen") as client:
        client.opener.add_handler(NoRedirect())
        client.csrf = call(client, "/auth/login", creds)["csrfToken"]
        for path, expected in drafts.items():
            actual = call(client, path + "/draft")
            require(actual["versionId"] == expected["versionId"] and actual["scene"] == expected["scene"], "reopened draft")
    exits.append(drill.results["checks"]["server_exit_native_mgp_reopen"])
    require(exits == [0, 0], "clean native restart")
    return {"retainedMGPSha256": file_sha, "retainedHTZIPSha256": zip_sha,
            "pairedPNGAssetSha256": thumb_sha, "draftsSavedAndReopenedAfterRestart": len(drafts),
            "successfulWorkerFilesCleaned": True, "cleanServerExits": exits}


def verify_native_windows_mgp():
    require(platform.system() == "Windows" and platform.machine().lower() in {"amd64", "x86_64"}, "Windows amd64 host")
    binaries = Path(drill.bin_dir)
    server, ctl = binaries / "server.exe", binaries / "scadactl.exe"
    require(native_amd64(server) and native_amd64(ctl), "native amd64 PE headers")
    proof = run_worker_checks()
    drill.step("windows-native-worker-verified")
    fixture = Path(drill.repo) / "internal" / "mgp" / "testdata" / "fixtures" / "fixture_rect.mgp"
    source = fixture.read_bytes()
    require(0 < len(source) < MAX_ARTIFACT, "repository synthetic fixture")
    with tempfile.TemporaryDirectory(prefix="win-mgp-", dir=drill.root) as directory:
        working = Path(directory)
        archive, preview, dimensions = export_zip(ctl, fixture, working)
        drill.step("windows-cli-pair-no-overwrite")
        receipt = exercise_http(server, working, source, archive, preview)
        drill.step("windows-mgp-drafts-reopened")
    return {**receipt, "host": "Windows amd64", "goWorkerChecks": proof,
            "exportPairs": 1, "previewDimensions": list(dimensions), "exportNoReplaceCases": 2}
