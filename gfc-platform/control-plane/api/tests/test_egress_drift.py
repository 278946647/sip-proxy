"""Tests for egress drift alert threshold."""
from __future__ import annotations

import datetime as dt
import unittest

from app.active_alerts import EGRESS_DRIFT_ALERT_SECONDS, egress_drift_alert_minutes
from app.clients import _egress_reports_drift

NOW = dt.datetime(2026, 12, 11, 12, 0, 0, tzinfo=dt.timezone.utc)


class EgressReportTest(unittest.TestCase):
    def test_drift_flag(self) -> None:
        self.assertTrue(_egress_reports_drift({"egress": {"drift": True}}))
        self.assertFalse(_egress_reports_drift({"egress": {"drift": False}}))
        self.assertFalse(_egress_reports_drift({}))
        self.assertFalse(_egress_reports_drift(None))


class EgressDriftAlertTest(unittest.TestCase):
    def test_no_drift_since(self) -> None:
        self.assertIsNone(egress_drift_alert_minutes(None, now=NOW))

    def test_below_threshold(self) -> None:
        since = NOW - dt.timedelta(seconds=EGRESS_DRIFT_ALERT_SECONDS - 1)
        self.assertIsNone(egress_drift_alert_minutes(since, now=NOW))

    def test_at_threshold(self) -> None:
        since = NOW - dt.timedelta(seconds=EGRESS_DRIFT_ALERT_SECONDS)
        self.assertEqual(egress_drift_alert_minutes(since, now=NOW), 2)

    def test_long_running(self) -> None:
        since = NOW - dt.timedelta(minutes=7)
        self.assertEqual(egress_drift_alert_minutes(since, now=NOW), 7)


if __name__ == "__main__":
    unittest.main()
