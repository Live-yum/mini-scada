"""Verify unsigned candidates in disposable directories; never publish or install services."""
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import struct
import subprocess
import sys
import tempfile

import backup_restore_drill as drill
import verify_backup_process

REPO = Path(__file__).resolve().parents[1]
DOCS = {
    "README.md": "README.md",
    "LICENSE": "LICENSE",
    "OFL.txt": "internal/mgp/render/fonts/OFL.txt",
    "THIRD-PARTY-LICENSES.md": "docs/third-party-licenses.md",
}
VERSION = "integration-test"
stage = "preflight"


def need(condition, code):
    if not condition:
        raise ValueError(code)


def sha(path):
    with path.open("rb") as handle:
        return hashlib.file_digest(handle, "sha256").hexdigest()


def names(system):
    ext = ".exe" if system == "windows" else ""
    return {"server": "mini-scada-server" + ext, "scadactl": "mini-scada-scadactl" + ext}


def machine(path, system, arch):
    with path.open("rb") as handle:
        header = handle.read(64)
        if len(header) != 64:
            return False
        if system == "windows":
            if header[:2] != b"MZ":
                return False
            pe = struct.unpack_from("<I", header, 60)[0]
            if not 64 <= pe <= 4096:
                return False
            handle.seek(pe)
            return arch == "amd64" and handle.read(6) == b"PE\0\0\x64\x86"
        return header[:6] == b"\x7fELF\x02\x01" and struct.unpack_from("<H", header, 18)[0] == {
            "amd64": 0x3E, "arm64": 0xB7,
        }[arch]


def check_manifest(package, system, arch, expected_commit):
    manifest = json.loads((package / "release-manifest.json").read_text(encoding="utf-8-sig"))
    need((manifest["goos"], manifest["goarch"], manifest["version"], manifest["commit"]) ==
         (system, arch, VERSION, expected_commit), "manifest provenance")
    payload = set(DOCS) | set(names(system).values())
    entries = {item["path"]: item for item in manifest["files"]}
    files = list(package.iterdir())
    need(len(manifest["files"]) == len(payload) and set(entries) == payload and
         {p.name for p in files} == payload | {"release-manifest.json"} and
         all(p.is_file() and not p.is_symlink() for p in files), "manifest payload coverage")
    for key in sorted(payload):
        here = package / key
        need(type(entries[key]["size"]) is int and entries[key]["size"] == here.stat().st_size and
             entries[key]["sha256"] == sha(here), "manifest payload hash or size")
    for key, source in DOCS.items():
        need(sha(package / key) == sha(REPO / source), "support file differs from source")
    need(manifest["embedded"]["webIndexSha256"] == sha(REPO / "web/dist/index.html") and
         manifest["embedded"]["fontSha256"] == sha(REPO / "internal/mgp/render/fonts/NotoSansSC-VF.ttf") and
         manifest["embedded"]["migrations"] is True, "server embedded metadata")
    for command, file in names(system).items():
        binary = package / file
        need(machine(binary, system, arch), "wrong CPU architecture or binary format")
        binary_info = subprocess.run(["go", "version", "-m", str(binary)], capture_output=True, check=True,
                                     encoding="utf-8", timeout=15).stdout
        need(f"\n\tpath\tmini-scada/cmd/{command}\n" in binary_info, "wrong Go command in candidate")
    return entries


def build_candidate(root, system, arch, pwsh, env, commit):
    global stage
    stage = "candidate-" + system + "-" + arch
    # Output belongs to this fixture only. Keep a separately named previous
    # candidate intact; this isn't a test of reinstalling an OS service.
    previous = root / f"mini-scada-previous-{system}-{arch}"
    previous.mkdir()
    canary = previous / "keep.txt"
    canary.write_bytes(b"isolated previous candidate placeholder")
    result = subprocess.run([pwsh, "-NoLogo", "-NoProfile", "-File", str(REPO / "scripts/package_release.ps1"),
                             "-OutDir", str(root), "-Version", VERSION, "-GOOS", system, "-GOARCH", arch, "-SkipWeb"],
                            cwd=root, env=env, capture_output=True, encoding="utf-8", errors="replace", timeout=300)
    need(result.returncode == 0, "package script failed")
    package = root / f"mini-scada-{VERSION}-{system}-{arch}"
    stage = "manifest-" + system + "-" + arch
    entries = check_manifest(package, system, arch, commit)
    need("sha256=" + entries[names(system)["server"]]["sha256"] in result.stdout.splitlines(),
         "incompatible server checksum output")
    need(canary.read_bytes() == b"isolated previous candidate placeholder", "previous fixture modified")
    license_file = package / "LICENSE"
    original = license_file.read_bytes()
    try:
        license_file.write_bytes(original + b"\nsynthetic tamper check\n")
        try:
            check_manifest(package, system, arch, commit)
        except ValueError as exc:
            need(str(exc) == "manifest payload hash or size", "wrong reason for license rejection")
        else:
            need(False, "mutated license accepted")
    finally:
        license_file.write_bytes(original)
    need(sha(license_file) == entries["LICENSE"]["sha256"], "could not restore fixture license")
    return package, entries


def host():
    system = {"Windows": "windows", "Linux": "linux"}.get(platform.system())
    arch = {"AMD64": "amd64", "X86_64": "amd64", "ARM64": "arm64", "AARCH64": "arm64"}.get(platform.machine().upper())
    need((system, arch) in {("linux", "amd64"), ("linux", "arm64"), ("windows", "amd64")}, "unsupported host")
    return (system, arch)


def run():
    global stage
    system, arch = host()
    targets = [(system, arch)]
    if system == "linux":
        targets.append(("linux", "arm64" if arch == "amd64" else "amd64"))
    pwsh = shutil.which("pwsh")
    need(pwsh and (REPO / "web/dist/index.html").is_file(), "missing tool or frontend")
    commit = subprocess.run(["git", "rev-parse", "HEAD"], cwd=REPO, capture_output=True, check=True,
                            encoding="ascii", timeout=10).stdout.strip()
    env = {k: v for k, v in os.environ.items() if k not in ("GOOS", "GOARCH", "GOFLAGS")}
    env.update(GOPROXY="off", GOSUMDB="off", GOTOOLCHAIN="local", GOWORK="off", CGO_ENABLED="0",
               GOFLAGS="-mod=readonly")
    with tempfile.TemporaryDirectory(prefix="mini-scada-candidate-") as temp:
        evidence = {}
        native = None
        for target in targets:
            package, entries = build_candidate(Path(temp), *target, pwsh, env, commit)
            evidence["-".join(target)] = entries
            if target == (system, arch):
                native = (package, entries)
        stage = "native-packaged-recovery"
        package, entries = native
        candidate_names = names(system)

        def use_packaged(filename, destination):
            command = {"./cmd/server": "server", "./cmd/scadactl": "scadactl"}[destination]
            source = package / candidate_names[command]
            copy = Path(drill.bin_dir) / filename
            shutil.copy2(source, copy)
            need(sha(copy) == entries[source.name]["sha256"], "packaged binary copy changed")
            return str(copy)

        recovery = verify_backup_process.run(build_program=use_packaged)
        need(recovery["binarySha256"] == {cmd: entries[n]["sha256"] for cmd, n in candidate_names.items()},
             "recovery was not run on the candidate bytes")
    return {"scope": "local-only-candidate-and-temporary-loopback", "targets": evidence,
            "changedLicenseRejected": True, "previousCandidatePreserved": True, "native": recovery}


if __name__ == "__main__":
    try:
        print(json.dumps(run(), sort_keys=True))
    except Exception as exc:
        reason = str(exc) if type(exc) is ValueError and str(exc) in {
            "manifest provenance", "manifest payload coverage", "manifest payload hash or size",
            "support file differs from source", "server embedded metadata",
            "wrong CPU architecture or binary format", "wrong Go command in candidate",
            "package script failed", "incompatible server checksum output", "previous fixture modified",
            "wrong reason for license rejection", "mutated license accepted",
            "could not restore fixture license", "unsupported host", "missing tool or frontend",
            "packaged binary copy changed", "recovery was not run on the candidate bytes",
        } else type(exc).__name__
        print(json.dumps({"stage": stage, "reason": reason,
                          "completed": [step["step"] for step in drill.results["steps"]]}), file=sys.stderr)
        sys.exit(1)
