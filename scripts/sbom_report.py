#!/usr/bin/env python3
"""Generate a source-level SPDX 2.3 JSON SBOM for the Mini SCADA tree.

Packages cover the Go modules reported by `go list -m all` and the npm packages in
package-lock.json. Container images (IoTDB, converter), OS packages and fonts are
explicitly out of scope and must be added by the delivery pipeline. Licence IDs
are best-effort from licence files/package metadata, not legal advice.
"""
import json
import os
import re
import subprocess
import sys
from datetime import datetime, timezone

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WEB = os.path.join(REPO, "web")

SPDX_LICENSES = {
    "MIT": "MIT", "Apache-2.0": "Apache-2.0", "BSD-3-Clause": "BSD-3-Clause", "BSD-2-Clause": "BSD-2-Clause",
    "ISC": "ISC", "MPL-2.0": "MPL-2.0", "EPL-2.0": "EPL-2.0", "0BSD": "0BSD",
}
LICENCE_FILES = re.compile(r"^(LICEN[CS]E|COPYING|NOTICE)", re.I)
PATTERNS = [
    (re.compile(r"Eclipse Public License", re.I), "EPL-2.0"),
    (re.compile(r"Apache License", re.I), "Apache-2.0"),
    (re.compile(r"MIT License|Permission is hereby granted, free of charge", re.I), "MIT"),
    (re.compile(r"BSD 3-Clause|Redistributions of source code must retain", re.I), "BSD-3-Clause"),
    (re.compile(r"BSD 2-Clause", re.I), "BSD-2-Clause"),
    (re.compile(r"Mozilla Public License", re.I), "MPL-2.0"),
    (re.compile(r"ISC License|Permission to use, copy, modify, and/or distribute", re.I), "ISC"),
]


def spdx_id(index, prefix):
    return f"SPDXRef-Package-{prefix}-{index}"


def normalize_license(raw):
    if not raw:
        return "NOASSERTION"
    text = raw.strip()
    if text in SPDX_LICENSES:
        return SPDX_LICENSES[text]
    upper = text.upper()
    for key, value in SPDX_LICENSES.items():
        if upper == key.upper():
            return value
    return "NOASSERTION"


def detect_go_license(directory):
    if not directory or not os.path.isdir(directory):
        return "NOASSERTION"
    for name in sorted(os.listdir(directory)):
        if not LICENCE_FILES.match(name):
            continue
        try:
            with open(os.path.join(directory, name), "r", encoding="utf-8", errors="replace") as handle:
                content = handle.read(200000)
        except OSError:
            continue
        for pattern, label in PATTERNS:
            if pattern.search(content):
                return label
    return "NOASSERTION"


def go_packages():
    out = subprocess.run(["go", "list", "-m", "-json", "all"], cwd=REPO, capture_output=True, text=True, encoding="utf-8", errors="replace")
    if out.returncode != 0:
        raise RuntimeError("go list failed: " + out.stderr[-800:])
    decoder = json.JSONDecoder()
    text = out.stdout
    packages = []
    offset = 0
    while offset < len(text):
        while offset < len(text) and text[offset].isspace():
            offset += 1
        if offset >= len(text):
            break
        payload, offset = decoder.raw_decode(text, offset)
        path = payload.get("Path") or ""
        if not path or path == "mini-scada":
            continue
        version = payload.get("Version") or ""
        packages.append({"name": path, "version": version, "license": normalize_license(detect_go_license(payload.get("Dir") or ""))})
    packages.sort(key=lambda item: item["name"].lower())
    return packages


def npm_packages():
    with open(os.path.join(WEB, "package-lock.json"), "r", encoding="utf-8") as handle:
        lock = json.load(handle)
    packages = []
    for path, entry in (lock.get("packages") or {}).items():
        if not path.startswith("node_modules/"):
            continue
        name = path[len("node_modules/"):]
        if name.startswith("node_modules/"):
            continue
        licence = entry.get("license") or ""
        if isinstance(licence, dict):
            licence = licence.get("type") or ""
        if not licence:
            manifest = os.path.join(WEB, path, "package.json")
            try:
                with open(manifest, "r", encoding="utf-8") as handle:
                    licence = json.load(handle).get("license") or ""
            except (OSError, ValueError):
                licence = ""
        packages.append({"name": name, "version": entry.get("version") or "", "license": normalize_license(licence)})
    packages.sort(key=lambda item: item["name"].lower())
    return packages


def git_commit():
    try:
        return subprocess.run(["git", "-C", REPO, "rev-parse", "HEAD"], capture_output=True, text=True, encoding="utf-8", errors="replace").stdout.strip()
    except Exception:
        return ""


def main():
    created = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    commit = git_commit()
    go_items = go_packages()
    npm_items = npm_packages()
    packages = []
    relationships = []
    index = 0
    for item in go_items:
        index += 1
        sid = spdx_id(index, "golang")
        packages.append({
            "SPDXID": sid,
            "name": item["name"],
            "versionInfo": item["version"] or "NOASSERTION",
            "downloadLocation": "NOASSERTION",
            "filesAnalyzed": False,
            "licenseConcluded": item["license"],
            "licenseDeclared": item["license"],
            "copyrightText": "NOASSERTION",
            "supplier": "NOASSERTION",
            "externalRefs": [{"referenceCategory": "PACKAGE-MANAGER", "referenceType": "purl", "referenceLocator": "pkg:golang/" + item["name"] + ("@" + item["version"] if item["version"] else "")}],
        })
        relationships.append({"spdxElementId": "SPDXRef-DOCUMENT", "relationshipType": "DESCRIBES", "relatedSpdxElement": sid})
    for item in npm_items:
        index += 1
        sid = spdx_id(index, "npm")
        packages.append({
            "SPDXID": sid,
            "name": item["name"],
            "versionInfo": item["version"] or "NOASSERTION",
            "downloadLocation": "NOASSERTION",
            "filesAnalyzed": False,
            "licenseConcluded": item["license"],
            "licenseDeclared": item["license"],
            "copyrightText": "NOASSERTION",
            "supplier": "NOASSERTION",
            "externalRefs": [{"referenceCategory": "PACKAGE-MANAGER", "referenceType": "purl", "referenceLocator": "pkg:npm/" + item["name"] + ("@" + item["version"] if item["version"] else "")}],
        })
        relationships.append({"spdxElementId": "SPDXRef-DOCUMENT", "relationshipType": "DESCRIBES", "relatedSpdxElement": sid})
    document = {
        "spdxVersion": "SPDX-2.3",
        "dataLicense": "CC0-1.0",
        "SPDXID": "SPDXRef-DOCUMENT",
        "name": "mini-scada-source-sbom",
        "documentNamespace": f"https://example.invalid/mini-scada/sbom/{commit or 'unknown'}-{created}",
        "creationInfo": {"created": created, "creators": ["Tool: scripts/sbom_report.py"], "comment": "Source-level SBOM only: container images (IoTDB, converter), OS packages, fonts and other runtimes are out of scope. Licence IDs are best-effort."},
        "packages": packages,
        "relationships": relationships,
    }
    os.makedirs(os.path.join(REPO, "artifacts"), exist_ok=True)
    out_path = os.path.join(REPO, "artifacts", "sbom-source.spdx.json")
    with open(out_path, "w", encoding="utf-8") as handle:
        json.dump(document, handle, ensure_ascii=False, indent=1)
    with open(out_path, "r", encoding="utf-8") as handle:
        checked = json.load(handle)
    if checked.get("spdxVersion") != "SPDX-2.3" or len(checked.get("packages", [])) != len(packages):
        raise RuntimeError("generated SBOM failed self-check")
    print(json.dumps({"spdxVersion": "SPDX-2.3", "packages": len(packages), "go": len(go_items), "npm": len(npm_items), "path": "artifacts/sbom-source.spdx.json"}, ensure_ascii=False))


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        print("sbom report failed:", error, file=sys.stderr)
        sys.exit(1)
