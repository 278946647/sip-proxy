"""Tests for egress drift alert threshold and egress heartbeat ingestion."""
from __future__ import annotations

import datetime as dt
import unittest

from app.active_alerts import EGRESS_DRIFT_ALERT_SECONDS, egress_drift_alert_minutes
from app.clients import _egress_reports_drift, _egress_flow_delta
from app.schemas import ClientEgressStatus, ClientHeartbeatRequest

NOW = dt.datetime(2026, 12, 11, 12, 0, 0, tzinfo=dt.timezone.utc)


class EgressReportTest(unittest.TestCase):
    def test_drift_flag(self) -> None:
        self.assertTrue(_egress_reports_drift({"egress": {"drift": True}}))
        self.assertFalse(_egress_reports_drift({"egress": {"drift": False}}))
        self.assertFalse(_egress_reports_drift({}))
        self.assertFalse(_egress_reports_drift(None))


class EgressHeartbeatSchemaTest(unittest.TestCase):
    def test_camel_case_payload(self) -> None:
        body = ClientHeartbeatRequest.model_validate(
            {
                "egresses": [
                    {
                        "platformRef": "pline-37",
                        "lineId": 37,
                        "iface": "awg1",
                        "status": "up",
                        "lastHandshake": 1734076800,
                        "orphan": False,
                        "mark": "0x2024",
                        "table": "2023",
                        "pref": 150,
                        "rxBytes": 123456,
                        "txBytes": 654321,
                    }
                ]
            }
        )
        assert body.egresses is not None
        egress = body.egresses[0]
        self.assertEqual(egress.platform_ref, "pline-37")
        self.assertEqual(egress.line_id, 37)
        self.assertEqual(egress.last_handshake, 1734076800)
        self.assertEqual(egress.rx_bytes, 123456)
        self.assertEqual(egress.status, "up")

    def test_old_firmware_without_field(self) -> None:
        self.assertIsNone(ClientHeartbeatRequest.model_validate({}).egresses)


class EgressFlowDeltaTest(unittest.TestCase):
    def _report(self, rx: int | None, tx: int | None) -> ClientEgressStatus:
        return ClientEgressStatus.model_validate(
            {"status": "up", "rxBytes": rx, "txBytes": tx}
        )

    def test_first_report_is_baseline(self) -> None:
        self.assertIsNone(
            _egress_flow_delta(None, self._report(100, 50), NOW, None)
        )

    def test_normal_delta(self) -> None:
        prev = {"rx_bytes": 1000, "tx_bytes": 500}
        got = _egress_flow_delta(
            prev,
            self._report(1600, 900),
            NOW,
            NOW - dt.timedelta(seconds=60),
        )
        self.assertEqual(got, (600, 400, 60))

    def test_counter_reset_is_discarded(self) -> None:
        prev = {"rx_bytes": 1000, "tx_bytes": 500}
        self.assertIsNone(
            _egress_flow_delta(prev, self._report(10, 5), NOW, NOW - dt.timedelta(seconds=60))
        )

    def test_unchanged_counters_skipped(self) -> None:
        prev = {"rx_bytes": 1000, "tx_bytes": 500}
        self.assertIsNone(
            _egress_flow_delta(prev, self._report(1000, 500), NOW, NOW - dt.timedelta(seconds=60))
        )

    def test_missing_counters_skipped(self) -> None:
        prev = {"rx_bytes": 1000, "tx_bytes": 500}
        self.assertIsNone(
            _egress_flow_delta(prev, self._report(None, None), NOW, NOW - dt.timedelta(seconds=60))
        )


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
