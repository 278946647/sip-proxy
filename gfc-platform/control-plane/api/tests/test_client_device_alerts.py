"""Tests for client device (gfc box) resource alert thresholds."""
from __future__ import annotations

import datetime as dt
import unittest

from app.client_health import client_metric_values, device_resource_alert_items
from app.node_health_settings import DEFAULT_THRESHOLDS, _normalize

NOW = dt.datetime(2026, 12, 14, 10, 0, 0, tzinfo=dt.timezone.utc)


class _Line:
    node_id = 7


class _Device:
    id = 42
    name = "box-a"
    line_id = 11
    line = _Line()


class ClientMetricValuesTest(unittest.TestCase):
    def test_camel_case_payload(self) -> None:
        values = client_metric_values(
            {"cpuPercent": 91.5, "memoryPercent": 50, "connectionCount": 123}
        )
        self.assertEqual(values["cpu"], 91.5)
        self.assertEqual(values["mem"], 50.0)
        self.assertEqual(values["conn"], 123.0)

    def test_nested_system_memory(self) -> None:
        values = client_metric_values(
            {
                "system": {
                    "cpu_percent": 12,
                    "memory": {"used_bytes": 512, "total_bytes": 2048},
                },
                "tunnel_traffic": {"active_conns": 88},
            }
        )
        self.assertEqual(values["cpu"], 12.0)
        self.assertEqual(values["mem"], 25.0)
        self.assertEqual(values["conn"], 88.0)

    def test_empty_metrics(self) -> None:
        self.assertEqual(
            client_metric_values(None), {"cpu": None, "mem": None, "conn": None}
        )


class DeviceResourceAlertTest(unittest.TestCase):
    def test_below_threshold_no_alert(self) -> None:
        items = device_resource_alert_items(
            _Device(), {"cpuPercent": 40, "memoryPercent": 30}, DEFAULT_THRESHOLDS, NOW
        )
        self.assertEqual(items, [])

    def test_cpu_critical_and_mem_warn(self) -> None:
        items = device_resource_alert_items(
            _Device(), {"cpuPercent": 97, "memoryPercent": 88}, DEFAULT_THRESHOLDS, NOW
        )
        self.assertEqual(
            {i["type"] for i in items}, {"client_cpu_critical", "client_mem_warn"}
        )
        for item in items:
            self.assertEqual(item["device_id"], 42)
            self.assertEqual(item["line_id"], 11)
            self.assertEqual(item["node_id"], 7)
            self.assertIn("box-a", item["message"])

    def test_connection_alert_disabled_by_default(self) -> None:
        items = device_resource_alert_items(
            _Device(), {"connectionCount": 99999}, DEFAULT_THRESHOLDS, NOW
        )
        self.assertEqual(items, [])

    def test_connection_alert_when_enabled(self) -> None:
        thresholds = dict(DEFAULT_THRESHOLDS, client_conn_enabled=True)
        items = device_resource_alert_items(
            _Device(), {"connectionCount": 3200}, thresholds, NOW
        )
        self.assertEqual([i["type"] for i in items], ["client_conn_critical"])

    def test_global_switch_disables_cpu_mem(self) -> None:
        thresholds = dict(DEFAULT_THRESHOLDS, enabled=False)
        items = device_resource_alert_items(
            _Device(), {"cpuPercent": 99, "memoryPercent": 99}, thresholds, NOW
        )
        self.assertEqual(items, [])


class ThresholdsNormalizeTest(unittest.TestCase):
    def test_client_conn_defaults(self) -> None:
        resolved = _normalize({})
        self.assertFalse(resolved["client_conn_enabled"])
        self.assertEqual(resolved["client_conn_warn_count"], 1500)
        self.assertEqual(resolved["client_conn_critical_count"], 3000)

    def test_client_conn_warn_kept_below_critical(self) -> None:
        resolved = _normalize(
            {"client_conn_warn_count": 5000, "client_conn_critical_count": 4000}
        )
        self.assertLess(
            resolved["client_conn_warn_count"], resolved["client_conn_critical_count"]
        )
