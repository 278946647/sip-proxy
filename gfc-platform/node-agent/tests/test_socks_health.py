from __future__ import annotations

import tempfile
import unittest
from pathlib import Path

from node_agent import socks_health


def _payload(dns: dict | None = None) -> dict:
    user: dict = {
        "lineId": 7,
        "outbound": {"mode": "socks", "host": "1.2.3.4", "port": 1080},
    }
    if dns is not None:
        user["dns"] = dns
    return {
        "dataplane": {"dnsIntlServer": "1.1.1.1", "rules": []},
        "clientIngress": {"users": [user]},
    }


class DohAnswerParseTest(unittest.TestCase):
    def test_accepts_status_zero_with_answer(self) -> None:
        self.assertTrue(
            socks_health._parse_doh_answer(
                '{"Status":0,"Answer":[{"name":"example.com.","data":"93.184.216.34"}]}'
            )
        )

    def test_rejects_error_status_or_non_json(self) -> None:
        self.assertFalse(socks_health._parse_doh_answer('{"Status":2}'))
        self.assertFalse(socks_health._parse_doh_answer("<html>blocked</html>"))


class ProbeNamesTest(unittest.TestCase):
    def test_default_probe_names_cover_multiple_domains(self) -> None:
        saved = socks_health.os.environ.pop("GFC_DNS_PROBE_NAMES", None)
        try:
            names = socks_health.probe_names()
        finally:
            if saved is not None:
                socks_health.os.environ["GFC_DNS_PROBE_NAMES"] = saved
        self.assertIn("example.com", names)
        self.assertIn("www.google.com", names)
        self.assertGreaterEqual(len(names), 2)

    def test_env_override(self) -> None:
        socks_health.os.environ["GFC_DNS_PROBE_NAMES"] = "a.test, b.test"
        try:
            self.assertEqual(socks_health.probe_names(), ["a.test", "b.test"])
        finally:
            socks_health.os.environ.pop("GFC_DNS_PROBE_NAMES", None)


class CandidateLevelsTest(unittest.TestCase):
    def _target(self, **kwargs) -> dict:
        base = {
            "tag": "client-1",
            "socks": {"mode": "socks", "host": "1.2.3.4", "port": 1080},
            "primary": "1.1.1.1",
            "secondary": "",
            "mode": "doh",
            "fallback": True,
        }
        base.update(kwargs)
        return base

    def test_order_is_socks_wan_primary_wan_secondary_local(self) -> None:
        levels = socks_health._candidate_levels(
            self._target(secondary="9.9.9.9")
        )
        self.assertEqual(
            levels,
            [
                socks_health.LEVEL_SOCKS,
                socks_health.LEVEL_WAN_PRIMARY,
                socks_health.LEVEL_WAN_SECONDARY,
                socks_health.LEVEL_LOCAL,
            ],
        )

    def test_plain_mode_skips_socks_level(self) -> None:
        levels = socks_health._candidate_levels(self._target(mode="plain"))
        self.assertEqual(levels[0], socks_health.LEVEL_WAN_PRIMARY)

    def test_no_fallback_goes_local(self) -> None:
        levels = socks_health._candidate_levels(self._target(fallback=False))
        self.assertEqual(levels, [socks_health.LEVEL_SOCKS, socks_health.LEVEL_LOCAL])


class EvaluateHealthTest(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory()
        self.state_dir = Path(self._tmp.name)
        socks_health._last_probe_mono = 0.0
        socks_health._last_result = {}
        self._orig_probe = socks_health._probe_server

    def tearDown(self) -> None:
        socks_health._probe_server = self._orig_probe
        socks_health._last_result = {}
        socks_health._last_probe_mono = 0.0
        self._tmp.cleanup()

    def _reset_cache(self) -> None:
        socks_health._last_result = {}
        socks_health._last_probe_mono = 0.0

    def _fake_probe(self, working: set[str]):
        def probe(server: str, mode: str, proxy=None) -> bool:
            return server in working

        return probe

    def test_falls_through_to_secondary_when_primary_down(self) -> None:
        socks_health._probe_server = self._fake_probe({"9.9.9.9"})
        state = socks_health.evaluate_dns_health(
            _payload(
                {"primary": "1.1.1.1", "secondary": "9.9.9.9", "mode": "doh", "fallback": True}
            ),
            self.state_dir,
        )
        entry = state["client-7"]
        self.assertEqual(entry["level"], socks_health.LEVEL_WAN_SECONDARY)
        self.assertEqual(entry["optimal"], socks_health.LEVEL_SOCKS)
        self.assertFalse(entry["checks"][socks_health.LEVEL_SOCKS])
        self.assertTrue(entry["checks"][socks_health.LEVEL_WAN_SECONDARY])

        report = socks_health.load_dns_health_report(self.state_dir)
        self.assertEqual(report["fallback_active"], ["client-7"])
        self.assertEqual(report["fallback_total"], 1)
        self.assertEqual(report["levels"]["client-7"], socks_health.LEVEL_WAN_SECONDARY)

    def test_goes_local_when_all_upstreams_down(self) -> None:
        socks_health._probe_server = self._fake_probe(set())
        state = socks_health.evaluate_dns_health(
            _payload({"primary": "1.1.1.1", "secondary": "9.9.9.9"}),
            self.state_dir,
        )
        self.assertEqual(state["client-7"]["level"], socks_health.LEVEL_LOCAL)

    def test_plain_mode_uses_wan_primary(self) -> None:
        socks_health._probe_server = self._fake_probe({"203.0.113.53"})
        state = socks_health.evaluate_dns_health(
            _payload({"primary": "203.0.113.53", "mode": "plain", "fallback": True}),
            self.state_dir,
        )
        self.assertEqual(state["client-7"]["level"], socks_health.LEVEL_WAN_PRIMARY)

    def test_degradation_needs_two_failures(self) -> None:
        socks_health._probe_server = lambda server, mode, proxy=None: True
        socks_health.evaluate_dns_health(_payload({"primary": "1.1.1.1"}), self.state_dir)
        self.assertEqual(
            socks_health.load_dns_health(self.state_dir)["client-7"]["level"],
            socks_health.LEVEL_SOCKS,
        )

        # SOCKS 出口失败，但节点 WAN 仍可解析。
        socks_health._probe_server = lambda server, mode, proxy=None: proxy is None
        self._reset_cache()
        socks_health.evaluate_dns_health(_payload({"primary": "1.1.1.1"}), self.state_dir)
        self.assertEqual(
            socks_health.load_dns_health(self.state_dir)["client-7"]["level"],
            socks_health.LEVEL_SOCKS,
            "单次抖动不应立刻降级",
        )

        self._reset_cache()
        socks_health.evaluate_dns_health(_payload({"primary": "1.1.1.1"}), self.state_dir)
        self.assertEqual(
            socks_health.load_dns_health(self.state_dir)["client-7"]["level"],
            socks_health.LEVEL_WAN_PRIMARY,
        )

    def test_report_empty_when_no_state(self) -> None:
        self.assertEqual(socks_health.load_dns_health_report(self.state_dir), {})

    def test_legacy_bool_state_still_loads(self) -> None:
        (self.state_dir / socks_health.HEALTH_FILE).write_text(
            '{"ok": {"client-7": false}, "fallback_total": 3}',
            encoding="utf-8",
        )
        lines = socks_health.load_dns_health(self.state_dir)
        self.assertEqual(lines["client-7"]["level"], socks_health.LEVEL_WAN_PRIMARY)
        report = socks_health.load_dns_health_report(self.state_dir)
        self.assertEqual(report["fallback_total"], 3)


if __name__ == "__main__":
    unittest.main()
