#!/usr/bin/env python3
"""Synthetic comparison-tool tests only; not MGP render fidelity evidence."""
import hashlib
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from PIL import Image

SCRIPT = Path(__file__).with_name("check-mgp-fidelity.py")


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


class GateTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        drawing = self.root / "synthetic.mgp"
        drawing.write_bytes(b"unit test, not a drawing or an original capture\n")
        self.key = sha(drawing)
        self.inventory = [{"name": drawing.name, "path": drawing.name,
                           "bytes": drawing.stat().st_size, "sha256": self.key}]
        self.ref, self.candidate = (self.root / name for name in ("owner.png", "runtime.png"))
        self.write_image(self.ref)
        self.write_image(self.candidate)
        profile = {
            "viewportWidth": 1024, "viewportHeight": 1024, "dpr": 1,
            "zoom": 1, "originX": 0, "originY": 0, "fit": "manual",
            "visualState": "synthetic:static",
        }
        common = {"drawingSha256": self.key, "drawingVersion": "synthetic-rev",
                  "colorSpace": "sRGB", "provenance": "synthetic tool test only, not authentic"}
        self.reference = {**common, "path": self.ref.name, "sha256": sha(self.ref),
                          "kind": "owner-original", "renderer": "synthetic-fixture",
                          "settings": profile.copy(), "ownerAttestsOriginal": True}
        self.runtime = {**common, "path": self.candidate.name, "sha256": sha(self.candidate),
                        "kind": "mini-scada-published", "settings": profile.copy(),
                        "renderer": "synthetic-fixture", "publishedVersion": "only-test"}
        self.pairs = [{"sha256": self.key, "reference": self.reference, "candidate": self.runtime}]

    def write_image(self, path, delta=None, size=(1024, 1024)):
        with Image.new("RGBA", size, (0, 0, 0, 255)) as image:
            if delta:
                box, color = delta
                image.paste(color, box)
            image.save(path, format="PNG")

    def gate(self, code):
        inventory, manifest = self.root / "inventory.json", self.root / "captures.json"
        inventory.write_text(json.dumps(self.inventory), encoding="utf-8")
        manifest.write_text(json.dumps({"schemaVersion": 1, "policy": "mgp-rgba-v1",
                                        "pairs": self.pairs}), encoding="utf-8")
        run = subprocess.run([sys.executable, str(SCRIPT), "--inventory", str(inventory),
                              "--captures", str(manifest)], capture_output=True, text=True)
        self.assertEqual(run.returncode, code, run.stdout + run.stderr)
        return json.loads(run.stdout)

    def test_identical_images_can_be_separate_capture_files(self):
        result = self.gate(0)
        self.assertTrue(result["passed"])
        self.assertEqual(result["results"][0]["metrics"]["changedPixels"], 0)

    def test_frozen_noise_floor_includes_delta_eight(self):
        self.write_image(self.candidate, ((0, 0, 1024, 1024), (8, 0, 0, 255)))
        self.runtime["sha256"] = sha(self.candidate)
        self.assertEqual(self.gate(0)["results"][0]["metrics"]["maxChannelDelta"], 8)

    def test_local_diff_fails_even_below_global_limit(self):
        self.write_image(self.candidate, ((0, 0, 20, 10), (9, 0, 0, 255)))
        self.runtime["sha256"] = sha(self.candidate)
        item = self.gate(1)["results"][0]
        self.assertEqual(item["status"], "visual-diff")
        self.assertLess(item["metrics"]["changedPercent"], 0.1)
        self.assertEqual(item["metrics"]["changedBoundingBox"], [0, 0, 20, 10])

    def test_global_diff_fails_without_any_local_limit_violation(self):
        with Image.new("RGBA", (1024, 1024), (0, 0, 0, 255)) as image:
            for x in range(0, 1024, 64):
                for y in range(0, 1024, 64):
                    image.paste((0, 0, 9, 255), (x, y, x+3, y+3))
            image.save(self.candidate, format="PNG")
        self.runtime["sha256"] = sha(self.candidate)
        item = self.gate(1)["results"][0]
        self.assertEqual(item["status"], "visual-diff")
        self.assertGreater(item["metrics"]["changedPercent"], 0.1)
        self.assertEqual(item["metrics"]["tilesAboveLimit"], 0)

    def test_missing_capture_not_green(self):
        self.pairs.clear()
        item = self.gate(1)["results"][0]
        self.assertEqual(item["status"], "invalid-evidence")
        self.assertIn("missing owner-original", item["reason"])

    def test_missing_png_not_green(self):
        self.ref.unlink()
        self.assertEqual(self.gate(1)["counts"], {"invalid-evidence": 1})

    def test_mismatched_dpr_version_or_size_fail(self):
        self.runtime["settings"]["dpr"] = 2
        self.assertIn("settings", self.gate(1)["results"][0]["reason"])
        self.runtime["settings"]["dpr"] = 1
        self.runtime["drawingVersion"] = "not-same"
        self.assertIn("drawingVersion", self.gate(1)["results"][0]["reason"])
        self.runtime["drawingVersion"] = "synthetic-rev"
        self.write_image(self.candidate, size=(128, 256))
        self.runtime["sha256"] = sha(self.candidate)
        self.assertIn("1024x1024", self.gate(1)["results"][0]["reason"])

    def test_reused_source_and_unattested_reference_fail(self):
        self.runtime["path"] = self.reference["path"]
        self.assertIn("distinct", self.gate(1)["results"][0]["reason"])
        self.runtime["path"] = self.candidate.name
        self.reference["ownerAttestsOriginal"] = False
        self.assertIn("attest", self.gate(1)["results"][0]["reason"])

    def test_wrong_mgp_and_png_hashes_fail(self):
        self.runtime["sha256"] = "0" * 64
        self.assertIn("PNG suffix or SHA-256", self.gate(1)["results"][0]["reason"])
        self.runtime["sha256"] = sha(self.candidate)
        (self.root / self.inventory[0]["path"]).write_bytes(b"wrong")
        self.assertIn("inventory MGP", self.gate(1)["results"][0]["reason"])

    def test_duplicate_manifest_capture_fails(self):
        self.pairs.append(self.pairs[0])
        self.assertIn("repeats drawing", self.gate(2)["error"])

    def test_non_inventory_capture_fails_even_with_passing_expected_drawing(self):
        self.pairs.append({"sha256": "f" * 64})
        self.assertEqual(self.gate(1)["counts"], {"invalid-evidence": 1, "pass": 1})


if __name__ == "__main__":
    unittest.main()
