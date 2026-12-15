"""Synthetic module-cache tests; never contact a package registry."""
import hashlib
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import go_license_files
import license_report
import sbom_report
import verify_source_inventory


class DependencyReportTests(unittest.TestCase):
    def test_verified_inventory_rejects_missing_directories(self):
        raw = "mini-scada\t\t/project\nexample.invalid/one\tv1.0.0\t\n"
        with patch.object(subprocess, "run", return_value=subprocess.CompletedProcess([], 0, raw, "")):
            self.assertEqual(verify_source_inventory.graph({}), {("example.invalid/one", "v1.0.0")})
            with self.assertRaisesRegex(RuntimeError, "incomplete module"):
                verify_source_inventory.graph({}, require_directory=True)

    def test_verified_inventory_compares_versions_and_multiplicities(self):
        versions = {"go": {"items": [{"name": "a", "version": "v1"}]},
                    "npm": {"items": [{"name": "dep", "version": "1.0.0"}] * 2}}
        modules = {("a", "v1")}
        packages = [{"name": "a", "versionInfo": "v1", "SPDXID": "SPDXRef-Package-golang-1"},
                    {"name": "dep", "versionInfo": "1.0.0", "SPDXID": "SPDXRef-Package-npm-1"},
                    {"name": "dep", "versionInfo": "1.0.0", "SPDXID": "SPDXRef-Package-npm-2"}]
        report = {"spdxVersion": "SPDX-2.3", "packages": packages}
        verify_source_inventory.verify_reports(versions, report, modules)
        with self.assertRaisesRegex(RuntimeError, "original module"):
            verify_source_inventory.verify_reports(versions, report, {("a", "v2")})
        with self.assertRaisesRegex(RuntimeError, "versions differ"):
            verify_source_inventory.verify_reports(versions, {**report, "packages": packages[:-1]}, modules)
        packages[2]["versionInfo"] = "2.0.0"
        with self.assertRaisesRegex(RuntimeError, "versions differ"):
            verify_source_inventory.verify_reports(versions, report, modules)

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

    def test_unlicense_is_not_decided_by_filename_or_prefix(self):
        sample = b"Synthetic document with no license identification."
        hints = {hashlib.sha256(sample).hexdigest(): "Unlicense"}
        with tempfile.TemporaryDirectory() as directory, patch.object(go_license_files, "REVIEWED_TEXT", hints):
            path = Path(directory, "UNLICENSE")
            path.write_bytes(sample)
            self.assertEqual(license_report.detect_go_license(directory), "Unlicense")
            self.assertEqual(sbom_report.normalize_license(sbom_report.detect_go_license(directory)), "Unlicense")
            path.write_bytes(sample + b" MIT License")
            self.assertEqual(sbom_report.detect_go_license(directory), "NOASSERTION")
            self.assertTrue(go_license_files.scan_go_licenses(directory)[1])
            path.write_bytes(sample)
            Path(directory, "COPYING").write_text("MIT License", encoding="utf-8")
            self.assertEqual(sbom_report.detect_go_license(directory), "NOASSERTION")

    def test_truncated_or_extended_documents_do_not_match(self):
        sample = b"Synthetic two clause test."
        hints = {hashlib.sha256(sample).hexdigest(): "BSD-2-Clause"}
        with tempfile.TemporaryDirectory() as directory, patch.object(go_license_files, "REVIEWED_TEXT", hints):
            path = Path(directory, "LICENSE")
            path.write_bytes(sample)
            self.assertEqual(sbom_report.detect_go_license(directory), "BSD-2-Clause")
            path.write_bytes(sample + b" additional restriction")
            self.assertEqual(sbom_report.detect_go_license(directory), "NOASSERTION")
            path.write_bytes(b"MIT License" + b" " * 200000 + b" Apache License")
            self.assertEqual(sbom_report.detect_go_license(directory), "NOASSERTION")

    def test_review_required_cannot_be_relabelled_from_a_header(self):
        compound = b"Apache License\n\nSeparately licensed build macros and bundled template.\n"
        digest = hashlib.sha256(compound).hexdigest()
        with tempfile.TemporaryDirectory() as directory:
            Path(directory, "LICENSE").write_bytes(compound)
            self.assertEqual(go_license_files.scan_go_licenses(directory), ("Apache-2.0", True))
            with patch.object(go_license_files, "REVIEW_REQUIRED", {digest}):
                self.assertEqual(go_license_files.scan_go_licenses(directory), (None, True))

    def test_conflicting_files_require_review(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "LICENSE-A").write_text("MIT License", encoding="utf-8")
            (root / "COPYING").write_text("Apache License", encoding="utf-8")
            self.assertEqual(sbom_report.detect_go_license(directory), "NOASSERTION")
            self.assertEqual(len(license_report.summarise([{"license": license_report.detect_go_license(directory)}])["missing"]), 1)


if __name__ == "__main__":
    unittest.main()
