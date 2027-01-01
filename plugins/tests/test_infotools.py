# Copyright (C) 2026 MysteryGodzilla
# Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
# SPDX-License-Identifier: GPL-3.0-only
"""The news, weather and system tools."""
import contextlib
import io
import os
import sys
import unittest
from types import SimpleNamespace
from unittest.mock import patch

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))

import news
import system
import weather


class InfoToolsTest(unittest.TestCase):
    def test_requests_check_certificates_and_give_up(self):
        calls = []

        def get(url, **kw):
            calls.append(kw)
            return SimpleNamespace(status_code=200, json=lambda: {"properties": {
                "forecast": "https://api.weather.gov/f", "periods": [{"name": "Today", "detailedForecast": "Sunny."}]}})
        with patch("requests.get", get):
            news.getsummary("alice", "anything")
            self.assertEqual(weather.get_current_weather("1", "2"), "Today: Sunny.")
        self.assertEqual(len(calls), 3)
        for kw in calls:
            self.assertTrue(kw.get("verify", True))
            self.assertGreater(kw.get("timeout", 0), 0)

    def test_a_silent_weather_service_is_an_error_line(self):
        out = io.StringIO()
        with patch("requests.get", side_effect=weather.requests.Timeout), contextlib.redirect_stdout(out), \
                patch.object(sys, "argv", ["weather.py", "--execute", '{"latitude": "1", "longitude": "2"}']):
            weather.main()
        self.assertTrue(out.getvalue().startswith("Error: "), out.getvalue())

    def test_command_lines_are_never_read(self):
        ran = []
        with patch.object(system.subprocess, "run", lambda cmd, **kw: ran.append(cmd) or SimpleNamespace(stdout="x")), \
                contextlib.redirect_stdout(io.StringIO()):
            system.execute('{"resource": "all"}')
        ps = next(c for c in ran if c[0] == "ps")
        self.assertIn("comm", ps[-1].split(","))
        self.assertFalse({"args", "cmd", "command"} & set(ps[-1].split(",")))
        docker = next(c for c in ran if c[0] == "docker")
        self.assertNotIn("Command", " ".join(docker))
        self.assertIn("--format", docker)


if __name__ == "__main__":
    unittest.main()
