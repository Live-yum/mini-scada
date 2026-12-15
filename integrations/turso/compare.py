"""Six balanced orders, each arm in a fresh process. Scores are not gates."""
import itertools
import json
import os
from pathlib import Path
import statistics
import subprocess
import sys
import tempfile


def run(binary, engine, pair, order, profile=''):
    env = dict(os.environ, SCADA_COMPARE_ENGINE=engine, SCADA_PROFILE_PROBE=profile, SCADA_LONG_PROBE="0", GOMAXPROCS="3")
    cmd = [binary, "-test.run=^TestCompareLocalEngines$", "-test.v", "-test.timeout=3m"]
    with tempfile.TemporaryFile(mode="w+") as output:
        with subprocess.Popen(cmd, env=env, stdout=output, stderr=subprocess.STDOUT) as p:
            _, status, usage = os.wait4(p.pid, 0)
            p.returncode = os.waitstatus_to_exitcode(status)
        output.seek(0)
        log = output.read()
    if p.returncode or not log.rstrip().endswith("PASS"):
        raise RuntimeError(f"{engine} failed: {log[-1000:]}")
    (record,) = [json.loads(line[15:]) for line in log.splitlines() if line.startswith("[engine-trial] ")]
    if (record["Engine"], record["Read"]["N"], record["Accept"]["N"],
            record["Flush"]["N"], record["Rows"]) != (engine, 1000, 100, 100, 6400):
        raise RuntimeError("incomplete measurement")
    if record["Profile"] != profile or record["RoundTrip"]["N"] != 100:
        raise RuntimeError("unverified profile/round trip")
    record.update(OutputBlocks=usage.ru_oublock, Pair=pair, Order=order, MaxRSSKiB=usage.ru_maxrss,
                  ProcessCPUSeconds=round(usage.ru_stime + usage.ru_utime, 6))
    print("[engine-trial]", json.dumps(record, separators=(",", ":")), flush=True)
    return record


def main():
    if not sys.platform.startswith("linux") or len(sys.argv) != 2:
        raise SystemExit("Linux: python3 compare.py /path/to/test-binary")
    binary = str(Path(sys.argv[1]).resolve(strict=True))
    engines = ("sqlite", "turso", "turso-mvcc")
    results = {e: [] for e in engines}
    for pair, arm in enumerate(itertools.permutations(engines), 1):
        for order, engine in enumerate(arm, 1):
            results[engine].append(run(binary, engine, pair, order))
            writer = subprocess.run([binary, "-test.run=^TestConcurrentProbe$", "-test.v", "-test.timeout=1m"],
                                    env=dict(os.environ, SCADA_WRITER_PROBE=engine, GOMAXPROCS="3"),
                                    text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=75)
            if writer.returncode or not writer.stdout.rstrip().endswith("PASS"):
                raise RuntimeError(f"{engine} two-writer probe failed: {writer.stdout[-1000:]}")
            (score,) = [line for line in writer.stdout.splitlines() if line.startswith("[engine-writers] ")]
            print(score, f"pair={pair} order={order}", flush=True)
    for engine, trials in results.items():
        if len(trials) != 6:
            raise RuntimeError("missing arm")
        medians = {k: statistics.median(r[k] for r in trials) for k in
                   ("OpenNS", "RowsPerSecond", "GoBytesPerRow", "GoAllocsPerRow", "MaxRSSKiB", "ProcessCPUSeconds")}
        for phase in ("Read", "Accept", "Flush", "RoundTrip"):
            for key in ("P50NS", "P95NS"):
                medians[phase + key] = statistics.median(r[phase][key] for r in trials)
        print("[engine-median]", engine, json.dumps(medians, sort_keys=True))


if __name__ == "__main__":
    main()
