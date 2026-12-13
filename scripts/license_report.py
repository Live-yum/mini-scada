#!/usr/bin/env python3
"""Generate a dependency licence inventory for the Mini SCADA source tree.

The report covers Go modules resolved by `go list -m all` (licence files read from
the module cache) and npm packages from package-lock.json (licence field, falling
back to node_modules/package.json). It is a source-level inventory only: the
IoTDB and converter container images, OS packages and vendored runtimes are out of
scope and must be covered by the delivery SBOM separately.
"""
import json
import os
import re
import subprocess
import sys
from collections import Counter
from datetime import datetime, timezone

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WEB = os.path.join(REPO, "web")
LICENCE_FILES = ("LICENSE", "LICENSE.md", "LICENSE.txt", "LICENCE", "COPYING", "NOTICE")
LICENCE_PATTERNS = [
    (re.compile(r"Eclipse Public License", re.I), "EPL-2.0"),
    (re.compile(r"Apache License", re.I), "Apache-2.0"),
    (re.compile(r"MIT License|Permission is hereby granted, free of charge", re.I), "MIT"),
    (re.compile(r"BSD 3-Clause|Redistributions of source code must retain", re.I), "BSD-3-Clause"),
    (re.compile(r"BSD 2-Clause", re.I), "BSD-2-Clause"),
    (re.compile(r"Mozilla Public License", re.I), "MPL-2.0"),
    (re.compile(r"ISC License|Permission to use, copy, modify, and/or distribute", re.I), "ISC"),
]


def git_commit():
    try:
        return subprocess.run(["git", "-C", REPO, "rev-parse", "HEAD"], capture_output=True, text=True, encoding="utf-8", errors="replace").stdout.strip()
    except Exception:
        return ""


def go_modules():
    env = dict(os.environ)
    out = subprocess.run(["go", "list", "-m", "-f", "{{.Path}}\t{{.Version}}\t{{.Dir}}", "all"], cwd=REPO, capture_output=True, text=True, encoding="utf-8", errors="replace", env=env)
    if out.returncode != 0:
        raise RuntimeError("go list failed: " + out.stderr[-800:])
    modules = []
    for line in out.stdout.splitlines():
        parts = line.split("\t")
        if len(parts) < 3 or not parts[2]:
            continue
        path, version, directory = parts[0], parts[1], parts[2]
        if path == "mini-scada":
            continue
        modules.append({"name": path, "version": version, "license": detect_go_license(directory)})
    modules.sort(key=lambda item: item["name"].lower())
    return modules


def detect_go_license(directory):
    for name in os.listdir(directory) if os.path.isdir(directory) else []:
        base = name.upper().split(".")[0]
        if base.startswith(("LICENSE", "LICENCE", "COPYING", "NOTICE")):
            text = read_text(os.path.join(directory, name))
            for pattern, label in LICENCE_PATTERNS:
                if pattern.search(text):
                    return label
            return "见许可证文件（需人工确认）"
    return "未找到许可证文件"


def read_text(path):
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as handle:
            return handle.read(200000)
    except OSError:
        return ""


def npm_packages():
    lock_path = os.path.join(WEB, "package-lock.json")
    with open(lock_path, "r", encoding="utf-8") as handle:
        lock = json.load(handle)
    packages = []
    for path, entry in (lock.get("packages") or {}).items():
        if not path.startswith("node_modules/"):
            continue
        name = path[len("node_modules/"):]
        if name.startswith("node_modules/"):
            continue
        licence = entry.get("license") or ""
        if not licence:
            manifest = os.path.join(WEB, path, "package.json")
            try:
                with open(manifest, "r", encoding="utf-8") as handle:
                    licence = json.load(handle).get("license") or ""
            except (OSError, ValueError):
                licence = ""
        if isinstance(licence, dict):
            licence = licence.get("type") or ""
        packages.append({"name": name, "version": entry.get("version") or "", "license": licence or "未声明"})
    packages.sort(key=lambda item: item["name"].lower())
    return packages


def summarise(items):
    counts = Counter(item["license"] for item in items)
    return {
        "total": len(items),
        "byLicense": dict(sorted(counts.items(), key=lambda kv: (-kv[1], kv[0]))),
        "missing": [item for item in items if item["license"] in ("未声明", "未找到许可证文件", "见许可证文件（需人工确认）")],
    }


def render(report):
    lines = [
        "# 第三方依赖许可清单",
        "",
        "生成方式：`python scripts/license_report.py`。这是**源码级**清单：Go 模块（`go list -m all`）与 npm 包（`package-lock.json` / `node_modules`）。IoTDB、转换器等容器镜像、操作系统包与其他运行时不在本清单内，交付 SBOM 需另行覆盖。",
        "",
        "生成时间（UTC）：" + report["generatedAt"],
        "",
        "## 汇总",
        "",
        "| 来源 | 数量 | 未识别 |",
        "|---|---|---|",
        "| Go 模块 | %d | %d |" % (report["go"]["summary"]["total"], len(report["go"]["summary"]["missing"])),
        "| npm 包 | %d | %d |" % (report["npm"]["summary"]["total"], len(report["npm"]["summary"]["missing"])),
        "",
        "许可证分布（合并）：",
        "",
    ]
    merged = Counter(report["go"]["summary"]["byLicense"])
    merged.update(report["npm"]["summary"]["byLicense"])
    for label, count in sorted(merged.items(), key=lambda kv: (-kv[1], kv[0])):
        lines.append("- %s：%d" % (label, count))
    lines += ["", "## Go 模块", "", "| 模块 | 版本 | 许可证 |", "|---|---|---|"]
    for item in report["go"]["items"]:
        lines.append("| %s | %s | %s |" % (item["name"], item["version"] or "—", item["license"]))
    lines += ["", "## npm 包", "", "| 包 | 版本 | 许可证 |", "|---|---|---|"]
    for item in report["npm"]["items"]:
        lines.append("| %s | %s | %s |" % (item["name"], item["version"] or "—", item["license"]))
    if report["go"]["summary"]["missing"] or report["npm"]["summary"]["missing"]:
        lines += ["", "## 需人工核实", ""]
        for source, block in (("Go", report["go"]), ("npm", report["npm"])):
            for item in block["summary"]["missing"]:
                lines.append("- %s：%s %s（%s）" % (source, item["name"], item["version"], item["license"]))
    lines += [
        "",
        "## 边界",
        "",
        "- 许可证仅按许可证文件/包元数据识别，**不是法律意见**；交付前仍需按分发方式复核义务（NOTICE、源码提供、动态链接等）。",
        "- Go 模块许可证来自本机模块缓存；缓存缺失或模块不在缓存中会显示未找到，需在可联网或完整缓存环境重跑。",
        "- 容器镜像（IoTDB、转换器）、系统包、字体与运行时不在此清单。",
    ]
    return "\n".join(lines) + "\n"


def main():
    report = {
        "synthetic": False,
        "generatedAt": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "commit": git_commit(),
        "go": {"items": go_modules()},
        "npm": {"items": npm_packages()},
    }
    report["go"]["summary"] = summarise(report["go"]["items"])
    report["npm"]["summary"] = summarise(report["npm"]["items"])
    with open(os.path.join(REPO, "docs", "third-party-licenses.md"), "w", encoding="utf-8") as handle:
        handle.write(render(report))
    os.makedirs(os.path.join(REPO, "artifacts"), exist_ok=True)
    verification = os.path.join(REPO, "artifacts", "third-party-licenses.json")
    with open(verification, "w", encoding="utf-8") as handle:
        json.dump(report, handle, ensure_ascii=False, indent=1)
    print(json.dumps({"go": report["go"]["summary"]["total"], "npm": report["npm"]["summary"]["total"], "missing": len(report["go"]["summary"]["missing"]) + len(report["npm"]["summary"]["missing"]), "report": "docs/third-party-licenses.md"}, ensure_ascii=False))


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        print("license report failed:", error, file=sys.stderr)
        sys.exit(1)
