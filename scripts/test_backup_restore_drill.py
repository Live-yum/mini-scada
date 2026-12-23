"""Shutdown contract for the synthetic backup drill, without creating child processes."""
import io
import os
import signal
import subprocess
import unittest
from unittest.mock import Mock, patch

import backup_restore_drill as drill
from verify_backup_process import receipt


class ServerStop(unittest.TestCase):
    def setUp(self):
        self.p = Mock()
        self.p.poll.return_value = None
        self.p.wait.return_value = 0
        self.log = io.BytesIO()

    def test_clean_exit_from_live_process(self):
        self.p.poll.side_effect = [None, 0]
        self.assertEqual(drill.stop_server(self.p, self.log), 0)
        self.p.send_signal.assert_called_once_with(signal.CTRL_BREAK_EVENT if os.name == "nt" else signal.SIGINT)
        self.p.terminate.assert_not_called()
        self.assertTrue(self.log.closed)

    def test_unexpected_early_zero_exit_does_not_pass(self):
        self.p.poll.return_value = self.p.returncode = 0
        with self.assertRaisesRegex(RuntimeError, "before the requested"):
            drill.stop_server(self.p, self.log)
        self.p.send_signal.assert_not_called()
        self.p.terminate.assert_not_called()
        self.assertTrue(self.log.closed)

    def test_nonzero_exit_does_not_pass(self):
        self.p.poll.side_effect = [None, 9]
        self.p.wait.return_value = 9
        with self.assertRaisesRegex(RuntimeError, "shutdown failed"):
            drill.stop_server(self.p, self.log)
        self.assertTrue(self.log.closed)

    def test_timeout_followed_by_zero_cleanup_still_fails(self):
        self.p.wait.side_effect = [subprocess.TimeoutExpired('fixture', 20), 0]
        with self.assertRaises(subprocess.TimeoutExpired):
            drill.stop_server(self.p, self.log)
        self.p.terminate.assert_called_once()
        self.p.kill.assert_not_called()
        self.assertTrue(self.log.closed)

    def test_unresponsive_cleanup_reaps_only_the_test_child(self):
        self.p.send_signal.side_effect = OSError('signal failed')
        self.p.wait.side_effect = [subprocess.TimeoutExpired('fixture', 10), -9]
        with self.assertRaisesRegex(OSError, 'signal failed'):
            drill.stop_server(self.p, self.log)
        self.p.terminate.assert_called_once()
        self.p.kill.assert_called_once()
        self.assertTrue(self.log.closed)

    def test_startup_failure_releases_log(self):
        with patch("builtins.open", return_value=self.log), patch.object(
                drill.subprocess, "Popen", side_effect=OSError('spawn failed')):
            with self.assertRaisesRegex(OSError, 'spawn failed'):
                drill.start_server('fixture', 'test', 1, 'test-log')
        self.assertTrue(self.log.closed)

    def test_failed_readiness_reaps_child(self):
        with patch("builtins.open", return_value=self.log), patch.object(
                drill.subprocess, "Popen", return_value=self.p), patch.object(
                    drill.Client, "call", return_value=(503, {})), patch.object(drill.time, "sleep"):
            with self.assertRaisesRegex(RuntimeError, 'did not become ready'):
                drill.start_server('fixture', 'test', 1, 'test-log')
        self.p.terminate.assert_called_once()
        self.assertTrue(self.log.closed)

    def test_a_failed_assertion_still_stops_the_server(self):
        self.p.poll.side_effect = [None, 0]
        evidence = {"checks": {}}
        with patch.object(drill, "results", evidence), patch.object(
                drill, "start_server", return_value=(self.p, object(), self.log)):
            with self.assertRaisesRegex(RuntimeError, 'assertion failed'):
                with drill.checked_server('test', 'test', 1, 'log', 'example'):
                    raise RuntimeError("assertion failed")
        self.assertEqual(evidence["checks"], {"server_exit_example": 0})
        self.assertTrue(self.log.closed)


class RecoveryReceipt(unittest.TestCase):
    def setUp(self):
        self.sample = {
            "synthetic": True, "status": "passed",
            "steps": [{"step": name} for name in [
                "build", "prepared", "stopped", "archived", "tampered", "restored", "verified"]],
            "checks": {
                "server_exit_before_backup": 0, "server_exit_after_restore": 0,
                "verify": {"exit": 0, "output": "private-output"},
                "restore_into_existing_rejected": True,
                "tampered": {"verifyRejected": True, **{k: {"refused": True, "partialConfigDb": False}
                    for k in ("dbByteFlip", "missingConfigDb", "truncatedArchive")}},
                "restored": {"integrity": "ok", "points": 1, "publishedScreens": 1},
                "after_restore": {"login": True, "points": 1, "published": 1, "runtimeScene": 200, "contentMatched": True},
            },
        }

    def test_only_allowlisted_counters_and_hashes(self):
        with patch.object(drill, "sha256_file", return_value="1" * 64):
            self.sample["root"] = "private-path"
            result = receipt(self.sample)
        self.assertNotIn("private-", str(result))
        self.assertEqual(result["beforeAndAfterExit"], [0, 0])
        self.assertEqual(sorted(result["binarySha256"]), ["scadactl", "server"])

    def test_status_alone_is_not_a_receipt(self):
        self.sample["steps"].pop(1)
        with self.assertRaisesRegex(RuntimeError, "stage"):
            receipt(self.sample)

    def test_http_success_requires_matching_content(self):
        self.sample["checks"]["after_restore"]["contentMatched"] = False
        with self.assertRaisesRegex(RuntimeError, "runtime"):
            receipt(self.sample)

    def test_both_exits_required(self):
        for key in ("server_exit_before_backup", "server_exit_after_restore"):
            self.sample["checks"][key] = 1
            with self.assertRaisesRegex(RuntimeError, "shutdown"):
                receipt(self.sample)
            self.sample["checks"][key] = 0

    def test_refused_with_partial_database_is_not_recovery(self):
        self.sample["checks"]["tampered"]["missingConfigDb"]["partialConfigDb"] = True
        with self.assertRaisesRegex(RuntimeError, "missingConfigDb"):
            receipt(self.sample)


if __name__ == '__main__':
    unittest.main()
