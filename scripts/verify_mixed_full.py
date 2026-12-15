#!/usr/bin/env python3
"""Reject incomplete or mislabeled full collector runs. Logs are synthetic."""
import argparse
import json
import re
from pathlib import Path


def require(condition, message):
    if not condition:
        raise ValueError(message)


def millis(text):
    match = re.fullmatch(r"(\d+(?:\.\d+)?)(ns|µs|ms|s)", text)
    require(match, f"invalid healthy-link duration {text}")
    return float(match[1]) * {"ns": 1e-6, "µs": 1e-3, "ms": 1, "s": 1000}[match[2]]


def verify(log, variant, links, points):
    require((links, points) in {(5, 500), (20, 5000), (50, 20000), (100, 50000)}, "unsupported size")
    require(variant in {"poll", "subscribe", "subscribe-pty"}, "unknown variant")
    require(variant != "subscribe-pty" or links >= 6, "PTY needs six links")
    count = points // links
    label = f"variant={variant} mode=full links={links} configured={points} scan=250ms"
    require(log.count(label) == 1, "wrong shape")
    elapsed = re.findall(r"^--- PASS: TestMixedProtocolIsolation \(([\d.]+)s\)$", log, re.M)
    require(len(elapsed) == 1 and float(elapsed[0]) >= 780, "not a complete 13-minute run")
    for epoch in (1, 4):
        require(log.count(f"fresh correct values {points}/{points} epoch={epoch}") == 1, "missing fresh values")
    protocols = ["modbus_tcp", "modbus_tcp", "opcua", "http"] + ["simulator"] * (links - 4)
    subscriptions = set()
    if variant != "poll":
        protocols[4] = "mqtt"
        subscriptions = {2, 4}
    if variant == "subscribe-pty":
        protocols[5] = "modbus_rtu"

    for phase in ("baseline", "fault", "recovery"):
        found = re.findall(rf" {phase} mix(\d{{2}})/(\w+) good=(\d+) bad=(\d+) coverage=(\d+) "
                           r"first-point gaps=(\d+) [^\n]*? requests=(\d+) withheld=(\d+) ", log)
        require(len(found) == links and {int(r[0]) for r in found} == set(range(links)),
                f"{phase}: wrong or repeated connection IDs")
        for link, protocol, good, bad, coverage, gaps, requests, withheld in found:
            i = int(link)
            require(protocol == protocols[i], f"unexpected protocol on mix{link}")
            if phase == "fault" and i < 2:
                require(int(withheld) > 0 and (i == 1 or int(bad) > 0), "missing injection evidence")
                continue
            require(int(coverage) == count and int(bad) == 0, f"{phase}: unhealthy mix{link}")
            if i in subscriptions:
                # OPC UA may emit only once upon the epoch change. The Go test
                # verifies the actual current epoch for every subscribed point.
                require(int(good) >= count, "missing subscription samples")
            else:
                require(int(good) >= 2 * count and int(gaps) > 0, "insufficient polling progress")
            if protocol == "modbus_rtu":
                require(int(requests) > 0, "no emulated serial exchanges")

    ratios = re.findall(r"mix(\d{2}) fault/control p95=([\d.]+) worst gap=(\S+)", log)
    expected = set(range(2, links)) - subscriptions
    require(len(ratios) == len(expected) and {int(r[0]) for r in ratios} == expected, "missing or duplicate P95")
    worst = max(ratios, key=lambda r: float(r[1]))
    largest = max(ratios, key=lambda r: millis(r[2]))
    close = re.findall(r"all workers closed in (\S+)", log)
    require(len(close) == 1 and millis(close[0]) <= 4000, "missing or late shutdown")
    # Go enforces the original precision before a run can pass.
    require(0 < float(worst[1]) <= 1.2 and millis(largest[2]) < 750, "poll isolation threshold")
    return dict(variant=variant, links=links, points=points, healthyPolling=len(ratios),
                subscriptions=len(subscriptions), maxRatio=float(worst[1]), ratioLink="mix" + worst[0],
                maxGapMs=millis(largest[2]), gapLink="mix" + largest[0], closeMs=millis(close[0]))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("log", type=Path)
    parser.add_argument("variant")
    parser.add_argument("links", type=int)
    parser.add_argument("points", type=int)
    a = parser.parse_args()
    print(json.dumps(verify(a.log.read_text(encoding="utf-8"), a.variant, a.links, a.points), sort_keys=True))
