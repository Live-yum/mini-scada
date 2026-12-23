"""Validate one completed MS-015 run without assuming the runner stayed alive."""
import argparse
import json
import statistics
import uuid
from pathlib import Path

DURATIONS = {"check": 90, "1h": 3600, "8h": 28800, "24h": 86400}
RECOVERY = (
    "stopToPlaceholdersMs", "restartToPixelsMs",
    "browserOfflineToPlaceholdersMs", "browserOnlineToPixelsMs",
)


def require(ok, description):
    if not ok:
        raise ValueError(description)


def count(record, key):
    value = record.get(key)
    require(type(value) is int and value >= 0, f"invalid {key}")
    return value


def verify(mode, report, windows):
    duration = DURATIONS[mode]
    step = 30 if mode == "check" else 60
    run = report["runId"]
    require(str(uuid.UUID(run)) == run, "non-canonical run ID")
    require(report["scope"] == "isolated-chromium-" + mode, "wrong duration mode")
    require(report["configuredSeconds"] == duration and report["windowSeconds"] == step,
            "wrong window configuration")
    require(len(windows) == report["checkpoints"] == duration // step, "incomplete window count")
    require(count(report, "measuredMs") >= duration * 1000, "run too short")
    require((report["clients"], report["perClient"], report["totalPoints"], report["pointCoverage"],
             report["cadenceMs"]) == (10, 300, 3000, 3000, 1000), "incorrect workload or coverage")
    clients = report["perClientMetrics"]
    require(len(clients) == 10 and all(c["pointsPainted"] == 300 for c in clients),
            "incomplete client coverage")
    require(sum(count(c, "painted") for c in clients) == count(report, "painted"),
            "client paint sum")
    for key in RECOVERY:
        count(report, key)
    for key in ("unexpected", "invalidClock", "overflow"):
        require(count(report, key) == 0, key)
    require(count(report, "collectorToPixelP95UpperMs") <= count(report, "collectorToPixelP99UpperMs")
            <= count(report, "collectorToPixelMaxUpperMs") <= 10000, "overall latency")
    painted = elapsed = 0
    for number, item in enumerate(windows, 1):
        elapsed, painted = validate_window(item, run, number, elapsed, painted)
    return verify_tail(mode, report, windows, elapsed, painted)


def validate_window(item, run, number, elapsed, painted):
    require(item["runId"] == run and item["number"] == number,
            f"window {number}: foreign, duplicated, or missing interval")
    require(count(item, "elapsedMs") > elapsed, f"window {number}: clock did not advance")
    elapsed = item["elapsedMs"]
    require(item["coverage"] == 3000 and item["live"] == 10 and item["canvases"] >= 10,
            f"window {number}: missing page, canvas, or data")
    for key in ("unexpected", "invalidClock", "overflow", "pageErrors"):
        require(count(item, key) == 0, f"window {number}: {key}")
    latency = item["latency"]
    require(0 <= count(latency, "p95UpperMs") <= count(latency, "p99UpperMs")
            <= count(latency, "maxUpperMs") <= 10000, f"window {number}: latency")
    require(count(latency, "samples") >= 3000, f"window {number}: too few pixels")
    painted += latency["samples"]
    require(item["painted"] == painted, f"window {number}: cumulative count mismatch")
    if "clockShiftMs" in item:
        count(item, "clockShiftMs")
    if "heapBytesByPage" in item:
        heaps = item["heapBytesByPage"]
        require(isinstance(heaps, list) and len(heaps) == 10 and
                all(type(v) is int and v > 0 for v in heaps) and
                sum(heaps) == item["heapBytes"], f"window {number}: per-page heap mismatch")
    return elapsed, painted


def clock_review(rows):
    return [row["number"] for row in rows if row.get("clockShiftMs", 0) > 50]


def heap_summary(rows, step):
    if not rows or any(type(w.get("heapBytes")) is not int for w in rows):
        return {}
    size = 3600 // step
    return {"hourlyHeapMedianMiB": [
        round(statistics.median(w["heapBytes"] for w in rows[i:i+size]) / 2**20, 2)
        for i in range(0, len(rows)-size+1, size)],
        "lastHeapMiB": round(rows[-1]["heapBytes"] / 2**20, 2)}


def partial(mode, progress):
    """Report only a contiguous prefix. This path never certifies a run."""
    step = 30 if mode == "check" else 60
    target = DURATIONS[mode] // step
    valid = []
    elapsed = painted = 0
    run = reason = None
    if progress.exists():
        with progress.open("rb") as lines:
            for number, line in enumerate(lines, 1):
                item = None
                try:
                    item = json.loads(line)
                    require(number <= target, "extra window")
                    if number == 1:
                        run = str(uuid.UUID(item["runId"]))
                    elapsed, painted = validate_window(item, run, number, elapsed, painted)
                    valid.append(item)
                except (ValueError, TypeError, KeyError, AttributeError, IndexError, OverflowError):
                    reason = {"window": number, "cause": "malformed or incomplete window"}
                    if isinstance(item, dict) and item.get("number") == number:
                        for field in ("live", "coverage", "pageErrors", "clockShiftMs", "invalidClock", "overflow"):
                            if type(item.get(field)) is int:
                                reason[field] = item[field]
                    break
    return {"status": "INCOMPLETE", "mode": mode, "runId": run, "targetWindows": target,
            "validWindows": len(valid), "elapsedMs": elapsed, "painted": painted,
            "firstInvalid": reason,
            **heap_summary(valid, step),
            "clockReviewWindows": clock_review(valid),
            "worstWindowP95UpperMs": max((x["latency"]["p95UpperMs"] for x in valid), default=None)}


def verify_tail(mode, report, windows, elapsed, painted):
    # Capturing the final state happens after the final checkpoint.
    require(elapsed <= report["measuredMs"] and painted <= report["painted"], "invalid tail")
    if mode != "check":
        for metric in ("heapBytes", "domNodes", "listeners", "canvases"):
            recorded = report["stableWindowTrend"][metric]
            for key, group in (("before", windows[1:6]), ("after", windows[-6:-1])):
                median = statistics.median(count(w, metric) for w in group)
                require(median > 0 and median == recorded[key], f"{metric} {key} median mismatch")
    return {"mode": mode, "windows": len(windows), "painted": report["painted"],
            **heap_summary(windows, report["windowSeconds"]),
            "clockReviewWindows": clock_review(windows),
            "worstWindowP95UpperMs": max(w["latency"]["p95UpperMs"] for w in windows)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=DURATIONS)
    parser.add_argument("summary", type=Path)
    parser.add_argument("--partial", action="store_true", help="Inspect interrupted progress without certifying it")
    args = parser.parse_args()
    progress = Path(str(args.summary) + ".progress.jsonl")
    if args.partial:
        print(json.dumps(partial(args.mode, progress), sort_keys=True))
        return
    report = json.loads(args.summary.read_text(encoding="utf-8"))
    rows = [json.loads(line) for line in progress.read_text(encoding="utf-8").splitlines()]
    print(json.dumps(verify(args.mode, report, rows), sort_keys=True))


if __name__ == "__main__":
    main()
