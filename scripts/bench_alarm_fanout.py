#!/usr/bin/env python3
"""Paired SQLite alarm observations. Requires cached Go modules; no device or server."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import statistics
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent.parent
# Only the production files that changed. Keep the benchmark, tests, Go graph
# and synthetic input identical in both binaries.
REFERENCE = {
    "store.go": "bf0ef68eb906de1a7d3720c709a40b5493727c6907bb142ff9a937b2d34731a0",
    "point_observation.go": "1ca41aae3edfd7de318e61956b5e4f77af5cec201f27b777f2da442bfff7770f",
}
ENV = dict(os.environ, GOMAXPROCS="2", GOTOOLCHAIN="local", GOPROXY="off", GOWORK="off")
RULES = (0, 1, 8, 64)
COUNT = 1024


def run(*args):
    result = subprocess.run(args, cwd=ROOT, env=ENV, text=True, stdout=subprocess.PIPE, timeout=180)
    if result.returncode:
        raise RuntimeError(f"{args[0]} failed: {result.stdout[-1500:]}")
    return result.stdout


def measure(binary):
    text = run(binary, "-test.run=^$", "-test.bench=^BenchmarkObservePointFanout$",
               "-test.benchmem", f"-test.benchtime={COUNT}x")
    rows = {}
    for line in text.splitlines():
        fields = line.split()
        if not fields:
            continue
        found = re.fullmatch(r"BenchmarkObservePointFanout/rules_(\d+)(?:-\d+)?", fields[0])
        if not found:
            continue
        n = int(found[1])
        if n in rows or int(fields[1]) != COUNT:
            raise ValueError(f"unexpected repetition: {line}")
        item = {k: float(v) for v, k in zip(fields[2::2], fields[3::2], strict=True)}
        if not (0 < item["p50-ns"] <= item["p95-ns"] <= item["max-ns"]):
            raise ValueError(f"invalid quantiles: {line}")
        if item["B/op"] <= 0 or item["allocs/op"] <= 0:
            raise ValueError(f"missing allocation statistics: {line}")
        rows[n] = item
    if sorted(rows) != list(RULES) or "PASS" not in text.splitlines():
        raise ValueError("incomplete measurement")
    return rows


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline", type=Path, help="trusted check-out containing the reference files")
    args = parser.parse_args()
    records = []
    with tempfile.TemporaryDirectory(prefix="alarm-fanout-") as tmp:
        work = Path(tmp)
        replacement = {}
        for name, digest in REFERENCE.items():
            data = (args.baseline / "internal/alarm" / name).read_bytes()
            if hashlib.sha256(data).hexdigest() != digest:
                raise ValueError(f"wrong baseline: {name}")
            (work / name).write_bytes(data)
            replacement[str(ROOT / "internal/alarm" / name)] = str(work / name)
        overlay = work / "overlay.json"
        overlay.write_text(json.dumps({"Replace": replacement}), encoding="utf-8")
        print(run("go", "version").strip(), flush=True)
        for arm in ("before", "after"):
            extra = [f"-overlay={overlay}"] if arm == "before" else []
            run("go", "test", *extra, "-buildvcs=false", "-c", "-o", work / arm, "./internal/alarm")
            if "PASS" not in run(work / arm, "-test.count=1").splitlines():
                raise ValueError(f"{arm} did not pass the alarm suite")
        for pair in range(10):
            order = ("before", "after") if pair % 2 == 0 else ("after", "before")
            for arm in order:
                rows = measure(work / arm)
                records.append((arm, rows))
                print(json.dumps(dict(pair=pair + 1, arm=arm, count=COUNT, rows=rows)), flush=True)
    for n in RULES:
        for arm in ("before", "after"):
            group = [rows[n] for tag, rows in records if tag == arm]
            summary = {k: statistics.median(x[k] for x in group) for k in group[0]}
            summary["max-ns"] = max(x["max-ns"] for x in group)
            print("summary", n, arm, json.dumps(summary, sort_keys=True))


if __name__ == "__main__":
    main()
