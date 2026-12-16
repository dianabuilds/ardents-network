"""Deterministic serial readiness checks, including already exited guests."""
from pathlib import Path
import runpy
import subprocess
import tempfile
import time
import unittest
from unittest.mock import MagicMock, patch

run_guest = runpy.run_path("scripts/test-ubuntu-vm.py")["run_guest"]


class Startup(unittest.TestCase):
    def observe(self, arrival, exit_at):
        now = 0
        sent = False
        guest = MagicMock()
        guest.__enter__.return_value = guest
        guest.wait.return_value = 0
        guest.poll.side_effect = lambda: 0 if now >= exit_at else None
        with tempfile.NamedTemporaryFile() as log:
            def advance(delay):
                nonlocal now, sent
                now += delay + (0.4 if now > 179 else 0.01)
                if arrival <= now and not sent:
                    Path(log.name).write_bytes(b"READY\r\n")
                    sent = True

            advance(0)
            with patch.object(subprocess, "Popen", return_value=guest), \
                    patch.object(time, "monotonic", side_effect=lambda: now), \
                    patch.object(time, "sleep", side_effect=advance):
                return run_guest([], log, 2100, "READY")

    def test_observed(self):
        for arrival, end in [(2, 45), (0, 0), (3, 3)]:
            with self.subTest(arrival=arrival):
                self.assertEqual(self.observe(arrival, end), 0)

    def test_missing_or_late(self):
        for arrival, end in [(180.2, 400), (180.2, 180.3), (999, 400), (999, 0)]:
            with self.subTest(arrival=arrival, end=end):
                with self.assertRaises(RuntimeError):
                    self.observe(arrival, end)


if __name__ == "__main__":
    unittest.main()
