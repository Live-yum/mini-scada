"""Synthetic module-cache tests; never contact a package registry."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import license_report
import sbom_report


class DependencyReportTests(unittest.TestCase):
    def test_unavailable_modules_remain_in_the_inventory(self):
        raw = "mini-scada\t\t/project\nexample.invalid/one\tv1.0.0\t\nexample.invalid/two\tv2.2.0\t/missing\n"
        with patch.object(subprocess, "run", return_value=subprocess.CompletedProcess([], 0, raw, "")):
            entries = license_report.go_modules()
        self.assertEqual([(item["name"], item["version"]) for item in entries], [
            ("example.invalid/one", "v1.0.0"), ("example.invalid/two", "v2.2.0"),
        ])
        self.assertEqual(license_report.summarise(entries)["missing"], entries)

    def test_notice_is_not_a_license(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "NOTICE").write_text("This NOTICE mentions Apache License in a dependency.", encoding="utf-8")
            self.assertEqual(sbom_report.detect_go_license(directory), "NOASSERTION")
            self.assertEqual(len(license_report.summarise([{"license": license_report.detect_go_license(directory)}])["missing"]), 1)
            (root / "license.txt").write_text("MIT License", encoding="utf-8")
            for order in (["NOTICE", "license.txt"], ["license.txt", "NOTICE"]):
                with patch.object(os, "listdir", return_value=order):
                    self.assertEqual(license_report.detect_go_license(directory), "MIT")
                    self.assertEqual(sbom_report.detect_go_license(directory), "MIT")

    def test_conflicting_files_require_review(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "LICENSE-A").write_text("MIT License", encoding="utf-8")
            (root / "COPYING").write_text("Apache License", encoding="utf-8")
            self.assertEqual(sbom_report.detect_go_license(directory), "NOASSERTION")
            self.assertEqual(len(license_report.summarise([{"license": license_report.detect_go_license(directory)}])["missing"]), 1)


if __name__ == "__main__":
    unittest.main()
