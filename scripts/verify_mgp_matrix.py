"""Cross-check mgpaccept results against three Playwright runs without copying drawing data."""
import argparse
import hashlib
import json
import re
from collections import Counter
from math import ceil
from pathlib import Path

MODES = ("editable", "appearance", "hybrid")
STAGES = ("verify-input", "create", "import", "edit", "save", "publish", "runtime", "reload", "restore")


def check(condition, message):
    if not condition:
        raise ValueError(message)


def validate_imports(report, binary):
    with binary.open("rb") as stream:
        digest = hashlib.file_digest(stream, "sha256").hexdigest()
    check(report["server"]["sha256"].lower() == digest, "server hash mismatch")
    check(report["status"] == "passed", "acceptance report failed")
    summary = report["summary"]
    check(summary["negativeRan"] and summary["negativePassed"], "negative test missing or failed")
    samples = report["samples"]
    expected = {}
    check(len(samples) >= 6, "expected at least six independent drawings")
    identifiers = {name: set() for name in ("batchId", "screenId", "slug", "sceneVersion")}
    for sample in samples:
        key = sample["sha256"].lower()
        check(re.fullmatch("[0-9a-f]{64}", key), "invalid drawing hash")
        check(key not in expected, "duplicate drawing in acceptance report")
        expected[key] = {r["mode"]: r for r in sample["modes"]}
        check(len(sample["modes"]) == 3 and set(expected[key]) == set(MODES), "missing or duplicate mode")
        for item in sample["modes"]:
            check(item["passed"], "failed conversion")
            check(item["runtimeObjects"] == item["objectCount"], "runtime object count mismatch")
            for field, used in identifiers.items():
                value = item[field]
                check(value and value not in used, f"missing or reused {field}")
                used.add(value)
            for step in ("stage", "report", "commit", "publish", "runtimeScene", "runtimeValues"):
                check(item[step + "Status"] == 200, f"unexpected {step} response")
    check(len(samples) * 3 == summary["passedModes"] and not summary["failedModes"], "inconsistent total")
    return digest, expected


def compare(serial, parallel, binary, inventory):
    """Compare results by content, never by completion order or filename."""
    digest, baseline = validate_imports(serial, binary)
    other, concurrent = validate_imports(parallel, binary)
    check(serial.get("workers", 1) == 1 and parallel.get("workers") == 4, "wrong concurrency")
    check(parallel.get("stageSlots") == 1, "expected a single upload slot")
    check(len(inventory) == len(baseline) and set(baseline) == set(concurrent)
          == {row["sha256"] for row in inventory}, "input coverage mismatch")
    check(digest == other, "different binaries")
    timings = {"serial": [], "parallel": []}
    rows = []
    for key in sorted(baseline):
        for mode in MODES:
            a, b = baseline[key][mode], concurrent[key][mode]
            for field in ("objectCount", "diagnosticCount", "diagnosticsBySeverity", "diagnosticCodes",
                          "candidateCount", "candidateIssueCount", "runtimeObjects", "runtimeImages",
                          "reportCandidates", "reportPending", "reportConfirmed", "reportMappings",
                          "background", "valueCount", "publishWarnings"):
                check(a[field] == b[field], f"{key[:12]} {mode}: inconsistent {field}")
            for label, result in (("serial", a), ("parallel", b)):
                timings[label].append(result["stageElapsedMs"])
            rows.append(dict(source=key, mode=mode, objects=a["objectCount"],
                             diagnostics=a.get("diagnosticsBySeverity", {}), candidates=a["candidateCount"],
                             candidateIssues=a["candidateIssueCount"], codes=a.get("diagnosticCodes", [])))
    severity = Counter()
    for row in rows:
        severity.update(row["diagnostics"])
    waits = sorted(item["stageWaitMs"] for sample in concurrent.values() for item in sample.values())
    check(waits[0] >= 0 and waits[-1] > 0, "no queue contention observed")
    return dict(serverSha256=digest, drawings=len(baseline), comparisons=len(rows),
                queueP95Ms=waits[ceil(len(waits)*.95)-1],
                stageP95Ms={label: sorted(values)[ceil(len(values) * .95) - 1]
                            for label, values in timings.items()},
                severity=dict(severity), results=rows)


def verify(report, runs, binary):
    digest, expected = validate_imports(report, binary)
    rows = []
    for mode in MODES:
        seen = set()
        for entry in runs[mode]:
            key = entry["sha256"].lower()
            check(key in expected and key not in seen, f"{mode}: unknown or duplicate drawing")
            seen.add(key)
            raw = expected[key][mode]
            check(raw["passed"] and entry["importMode"] == mode, f"{mode}: mode failure")
            check(entry["versionVerified"] and entry["restoreVerified"], f"{mode}: snapshot or restore missing")
            check(entry["importCount"] == raw["objectCount"], f"{mode}: object count mismatch")
            times = {}
            for name in STAGES:
                stage = entry["stages"][name]
                check(stage["state"] == "pass" and stage["durationMs"] >= 0, f"{mode}: failed stage {name}")
                times[name] = stage["durationMs"]
            rows.append(dict(source=key, mode=mode, objects=entry["importCount"],
                             diagnostics=raw["diagnosticsBySeverity"], candidates=raw["candidateCount"],
                             candidateIssues=raw["candidateIssueCount"], stageMs=times))
        check(seen == set(expected), f"{mode}: incomplete browser coverage")
    return dict(serverSha256=digest, drawings=len(expected), modesPassed=len(rows), results=rows)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--report", type=Path, required=True)
    parser.add_argument("--binary", type=Path, required=True)
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument("--runs", type=Path, help="Directory with matrix-<mode>.jsonl files")
    group.add_argument("--parallel", type=Path, help="Compare four workers against --report")
    parser.add_argument("--inventory", type=Path, help="JSON manifest required with --parallel")
    args = parser.parse_args()
    report = json.loads(args.report.read_text(encoding="utf-8"))
    if args.parallel:
        if not args.inventory:
            parser.error("--parallel requires --inventory")
        parallel = json.loads(args.parallel.read_text(encoding="utf-8"))
        inventory = json.loads(args.inventory.read_text(encoding="utf-8-sig"))
        print(json.dumps(compare(report, parallel, args.binary, inventory), indent=2))
        return
    runs = {mode: [json.loads(line) for line in
                   (args.runs / f"matrix-{mode}.jsonl").read_text(encoding="utf-8").splitlines()]
            for mode in MODES}
    print(json.dumps(verify(report, runs, args.binary), indent=2))


if __name__ == "__main__":
    main()
