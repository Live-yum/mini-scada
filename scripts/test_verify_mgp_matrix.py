"""Synthetic checks only. No plant drawings are required."""
from copy import deepcopy
import hashlib
from pathlib import Path
import unittest

from verify_mgp_matrix import MODES, STAGES, compare, verify


class MatrixTests(unittest.TestCase):
    def setUp(self):
        self.binary = Path(__file__)
        self.inventory = [{"sha256": f"{i:064x}"} for i in range(6)]
        self.runs = {mode: [] for mode in MODES}
        samples = []
        for source in self.inventory:
            records = []
            for mode in MODES:
                key = source["sha256"] + mode
                result = dict(mode=mode, passed=True, objectCount=1, runtimeObjects=1,
                              diagnosticsBySeverity={"warning": 1}, diagnosticCodes=["TEST"],
                              diagnosticCount=1, stageElapsedMs=10, stageWaitMs=5)
                for field in ("batchId", "screenId", "slug", "sceneVersion"):
                    result[field] = field + key
                for stage in ("stage", "report", "commit", "publish", "runtimeScene", "runtimeValues"):
                    result[stage + "Status"] = 200
                for field in ("candidateCount", "candidateIssueCount", "runtimeImages", "reportCandidates",
                              "reportPending", "reportConfirmed", "reportMappings", "background",
                              "valueCount", "publishWarnings"):
                    result[field] = 0
                records.append(result)
                self.runs[mode].append(dict(**source, importMode=mode, importCount=1,
                    versionVerified=True, restoreVerified=True,
                    stages={s: dict(state="pass", durationMs=1) for s in STAGES}))
            samples.append(dict(**source, modes=records))
        self.report = dict(status="passed", samples=samples,
            server={"sha256": hashlib.sha256(self.binary.read_bytes()).hexdigest()},
            summary=dict(negativeRan=True, negativePassed=True, passedModes=18, failedModes=0))
        self.parallel = deepcopy(self.report)
        self.parallel["workers"] = 4
        self.parallel["stageSlots"] = 1
        self.parallel["samples"].reverse()

    def compare(self):
        return compare(self.report, self.parallel, self.binary, self.inventory)

    def test_permutation(self):
        self.assertEqual(self.compare()["comparisons"], 18)
        self.assertEqual(verify(self.report, self.runs, self.binary)["modesPassed"], 18)

    def test_cross_drawing_reuse(self):
        samples = self.parallel["samples"]
        samples[0]["modes"][0]["screenId"] = samples[1]["modes"][0]["screenId"]
        with self.assertRaisesRegex(ValueError, "reused screenId"):
            self.compare()

    def test_parallel_drift(self):
        self.parallel["samples"][0]["modes"][0]["reportPending"] = 1
        with self.assertRaisesRegex(ValueError, "inconsistent reportPending"):
            self.compare()

    def test_missing_queue(self):
        self.parallel["stageSlots"] = 4
        with self.assertRaisesRegex(ValueError, "single upload slot"):
            self.compare()

    def test_runtime_loss(self):
        self.parallel["samples"][0]["modes"][0]["runtimeObjects"] = 0
        with self.assertRaisesRegex(ValueError, "runtime object count"):
            self.compare()

    def test_coverage(self):
        self.inventory.pop()
        with self.assertRaisesRegex(ValueError, "coverage"):
            self.compare()

    def test_missing_restore(self):
        self.runs["editable"][0]["restoreVerified"] = False
        with self.assertRaisesRegex(ValueError, "restore"):
            verify(self.report, self.runs, self.binary)

    def test_wrong_binary(self):
        self.parallel["server"]["sha256"] = "f" * 64
        with self.assertRaisesRegex(ValueError, "hash mismatch"):
            self.compare()


if __name__ == "__main__":
    unittest.main()
