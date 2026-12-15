#!/usr/bin/env python3
"""Regenerate both source inventories from a complete, verified module cache."""
from collections import Counter
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]


def graph(env, require_directory=False):
    result = subprocess.run(
        ["go", "list", "-mod=readonly", "-m", "-f", "{{.Path}}\t{{.Version}}\t{{.Dir}}", "all"],
        cwd=ROOT, env=env, check=True, text=True, capture_output=True,
    )
    keys = set()
    for row in result.stdout.splitlines():
        name, version, directory = row.split("\t", 2)
        if name == "mini-scada":
            continue
        if not name or not version or (require_directory and (not directory or not Path(directory).is_dir())):
            raise RuntimeError("incomplete module metadata: " + name)
        keys.add((name, version))
    if not keys:
        raise RuntimeError("empty module graph")
    return keys


def verify_reports(licenses, spdx, modules):
    if spdx["spdxVersion"] != "SPDX-2.3":
        raise RuntimeError("unexpected SPDX version")
    for source, prefix in (("go", "golang"), ("npm", "npm")):
        inventory = Counter((p["name"], p["version"]) for p in licenses[source]["items"])
        packages = Counter((p["name"], p["versionInfo"]) for p in spdx["packages"]
                           if p["SPDXID"].startswith("SPDXRef-Package-" + prefix + "-"))
        if not inventory or inventory != packages:
            raise RuntimeError("source and SPDX package versions differ: " + source)
        if source == "go" and inventory != Counter(modules):
            raise RuntimeError("reports do not cover the original module graph")
    if len(spdx["packages"]) != sum(len(licenses[source]["items"]) for source in ("go", "npm")):
        raise RuntimeError("unexpected SPDX package")


def main():
    inputs = [ROOT / "go.mod", ROOT / "go.sum", ROOT / "web" / "package-lock.json"]
    before = [path.read_bytes() for path in inputs]
    env = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off", GONOPROXY="none", GOFLAGS="")
    original = graph(env)
    with tempfile.TemporaryDirectory(prefix="scada-inventory-") as work:
        mod = Path(work) / "review.mod"
        if '"' in str(mod):
            raise RuntimeError("unsupported temporary path")
        shutil.copyfile(inputs[0], mod)
        shutil.copyfile(inputs[1], mod.with_suffix(".sum"))
        # Give Go an isolated checksum file. Never amend project go.sum
        # solely to expose the local directories of transitive modules.
        env["GOFLAGS"] = '"-modfile=' + str(mod) + '"'
        for args in (["download", "all"], ["verify"]):
            subprocess.run(["go", "mod", *args], cwd=ROOT, env=env, check=True)
        if graph(env, require_directory=True) != original:
            raise RuntimeError("temporary checksum completion changed the graph")
        for script in ("license_report.py", "sbom_report.py"):
            subprocess.run([sys.executable, str(ROOT / "scripts" / script)], cwd=ROOT, env=env, check=True)
        artifacts = ROOT / "artifacts"
        verify_reports(json.loads((artifacts / "third-party-licenses.json").read_text(encoding="utf-8")),
                       json.loads((artifacts / "sbom-source.spdx.json").read_text(encoding="utf-8")), original)
    if before != [path.read_bytes() for path in inputs]:
        raise RuntimeError("dependency input changed during inventory")
    print("Confirmed original Go graph, both package/version multisets and unchanged input files.")


if __name__ == "__main__":
    main()
