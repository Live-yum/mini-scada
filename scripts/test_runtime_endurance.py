import unittest
import uuid

from verify_runtime_endurance import DURATIONS, RECOVERY, verify


def example(mode):
    run = str(uuid.uuid4())
    seconds = DURATIONS[mode]
    step = 30 if mode == "check" else 60
    windows = []
    for i in range(1, seconds // step + 1):
        windows.append(dict(runId=run, number=i, elapsedMs=i * step * 1000,
                            heapBytes=1000 + i, domNodes=640, listeners=860, canvases=10,
                            live=10, coverage=3000, unexpected=0, invalidClock=0, overflow=0,
                            pageErrors=0, painted=i * step * 3000,
                            latency=dict(samples=step * 3000, p95UpperMs=140, p99UpperMs=159, maxUpperMs=200)))
    trend = {key: {"before": windows[3][key], "after": windows[-4][key]}
             for key in ("heapBytes", "domNodes", "listeners", "canvases")} if mode != "check" else None
    report = dict(runId=run, scope="isolated-chromium-" + mode, configuredSeconds=seconds,
                  windowSeconds=step, checkpoints=len(windows), measuredMs=seconds * 1000 + 30,
                  clients=10, perClient=300, totalPoints=3000, pointCoverage=3000, cadenceMs=1000,
                  perClientMetrics=[dict(pointsPainted=300, painted=seconds * 300 + 1) for _ in range(10)],
                  painted=seconds * 3000 + 10, unexpected=0, invalidClock=0, overflow=0,
                  collectorToPixelP95UpperMs=140, collectorToPixelP99UpperMs=159,
                  collectorToPixelMaxUpperMs=200, stableWindowTrend=trend,
                  **{field: 30 for field in RECOVERY})
    return report, windows


class VerifyRuntimeEndurance(unittest.TestCase):
    def test_all_supported_modes_and_tail(self):
        for mode in DURATIONS:
            result, rows = example(mode)
            self.assertEqual(verify(mode, result, rows)["windows"], len(rows))

    def test_cannot_stitch_two_runs_or_drop_a_window(self):
        result, rows = example("1h")
        _, other = example("1h")
        for bad in [rows[:30] + other[30:], rows[:-1], rows[:21] + rows[20:-1]]:
            with self.assertRaises(ValueError):
                verify("1h", result, bad)

    def test_bad_window_or_mismatched_summary_is_not_a_pass(self):
        for mutate in (
            lambda r, w: w[2].update(coverage=2999),
            lambda r, w: w[3]["latency"].update(p95UpperMs=999),
            lambda r, w: w[4].update(painted=1),
            lambda r, w: w[5].update(overflow=1),
            lambda r, w: w[6].update(elapsedMs=100),
            lambda r, w: r["stableWindowTrend"]["heapBytes"].update(after=1),
            lambda r, w: r["perClientMetrics"][0].update(pointsPainted=299),
            lambda r, w: r.update(measuredMs=90000),
            lambda r, w: r.pop(RECOVERY[0]),
        ):
            result, rows = example("1h")
            mutate(result, rows)
            with self.assertRaises(ValueError):
                verify("1h", result, rows)
