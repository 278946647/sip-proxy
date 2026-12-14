from __future__ import annotations

import json
import unittest

from node_agent.singbox import render_singbox_config


def _client_ingress_fixture(*, udp_over_tcp: bool | None = None) -> dict:
    outbound: dict = {
        "mode": "socks",
        "host": "1.2.3.4",
        "port": 1080,
        "username": "u",
        "password": "p",
    }
    if udp_over_tcp is not None:
        outbound["udpOverTcp"] = udp_over_tcp
    users = [
        {
            "lineId": 1,
            "tid": "TID-001",
            "uuid": "11111111-1111-1111-1111-111111111111",
            "flow": "xtls-rprx-vision",
            "outbound": outbound,
        },
        {
            "lineId": 2,
            "tid": "TID-002",
            "uuid": "22222222-2222-2222-2222-222222222222",
            "flow": "xtls-rprx-vision",
            "outbound": {"mode": "direct"},
        },
    ]
    fixture: dict = {
        "enabled": True,
        "reality": {
            "listenPort": 8443,
            "privateKey": "test-private-key",
            "publicKey": "test-public-key",
            "shortIds": ["a1b2c3d4"],
            "serverNames": ["www.cloudflare.com"],
            "dest": "www.cloudflare.com:443",
        },
        "users": users,
    }
    return fixture


class ClientIngressSingboxTest(unittest.TestCase):
    def test_reality_inbound_and_per_user_outbound(self) -> None:
        dataplane = {
            "tproxyPort": 12345,
            "defaultAction": "drop",
            "rules": [],
            "dnsFallbackEnabled": True,
            "dnsIntlServer": "1.1.1.1",
        }

        cfg = render_singbox_config(
            dataplane,
            client_ingress=_client_ingress_fixture(),
            dns_state={"client-1": True},
        )

        inbounds = {ib["tag"]: ib for ib in cfg["inbounds"]}
        self.assertIn("vless-reality-in", inbounds)
        vless = inbounds["vless-reality-in"]
        self.assertEqual(vless["listen_port"], 8443)
        self.assertEqual(vless["listen"], "0.0.0.0")
        self.assertEqual(vless["tls"]["server_name"], "www.cloudflare.com")
        self.assertEqual(len(vless["users"]), 2)
        self.assertTrue(vless["tls"]["reality"]["enabled"])

        tags = {ob["tag"] for ob in cfg["outbounds"]}
        self.assertIn("client-1", tags)
        self.assertIn("direct", tags)
        client1_ob = next(ob for ob in cfg["outbounds"] if ob["tag"] == "client-1")
        self.assertEqual(client1_ob.get("udp_over_tcp"), {"enabled": True})

        user_routes = [
            r
            for r in cfg["route"]["rules"]
            if r.get("inbound") == "vless-reality-in" and r.get("action") == "route"
        ]
        self.assertEqual(len(user_routes), 2)
        by_user = {r["auth_user"][0]: r["outbound"] for r in user_routes}
        self.assertEqual(by_user["client-1"], "client-1")
        self.assertEqual(by_user["client-2"], "direct")
        self.assertEqual(cfg["route"]["final"], "direct")
        self.assertFalse(cfg["route"]["auto_detect_interface"])
        for r in user_routes:
            self.assertIn("auth_user", r)
            self.assertNotIn("user", r)
        self.assertNotIn("tproxy-in", inbounds)

        json.dumps(cfg)

    def test_socks_udp_over_tcp_disabled_for_native_udp(self) -> None:
        dataplane = {
            "tproxyPort": 12345,
            "defaultAction": "drop",
            "rules": [],
            "dnsFallbackEnabled": True,
            "dnsIntlServer": "1.1.1.1",
        }
        cfg = render_singbox_config(
            dataplane,
            client_ingress=_client_ingress_fixture(udp_over_tcp=False),
            dns_state={"client-1": True},
        )
        client1_ob = next(ob for ob in cfg["outbounds"] if ob["tag"] == "client-1")
        self.assertNotIn("udp_over_tcp", client1_ob)

    def test_forward_rule_respects_udp_over_tcp_flag(self) -> None:
        dataplane = {
            "tproxyPort": 12345,
            "defaultAction": "drop",
            "rules": [
                {
                    "lineId": 9,
                    "sourceCidrs": ["10.0.0.0/24"],
                    "socks": {
                        "host": "5.6.7.8",
                        "port": 1080,
                        "udpOverTcp": False,
                    },
                }
            ],
            "dnsFallbackEnabled": True,
            "dnsIntlServer": "1.1.1.1",
        }
        cfg = render_singbox_config(dataplane)
        socks_ob = next(ob for ob in cfg["outbounds"] if ob["tag"] == "socks-9")
        self.assertNotIn("udp_over_tcp", socks_ob)

    def test_client_ingress_dns_hijack_and_per_line_doh(self) -> None:
        dataplane = {
            "tproxyPort": 12345,
            "defaultAction": "drop",
            "rules": [],
            "dnsFallbackEnabled": True,
            "dnsIntlServer": "1.1.1.1",
        }
        cfg = render_singbox_config(
            dataplane,
            client_ingress=_client_ingress_fixture(),
            dns_state={"client-1": True},
        )

        route_actions = [r.get("action") for r in cfg["route"]["rules"]]
        self.assertIn("sniff", route_actions)
        self.assertIn("hijack-dns", route_actions)
        self.assertLess(
            route_actions.index("sniff"), route_actions.index("hijack-dns")
        )

        servers = {s["tag"]: s for s in cfg["dns"]["servers"]}
        self.assertIn("local-dns", servers)
        self.assertIn("dns-direct", servers)
        self.assertIn("dns-client-1", servers)
        self.assertEqual(servers["dns-client-1"]["detour"], "client-1")
        self.assertEqual(servers["dns-client-1"]["server_port"], 443)
        self.assertEqual(servers["dns-client-1"]["path"], "/dns-query")
        self.assertEqual(cfg["dns"]["final"], "dns-direct")

        by_user = {
            r["auth_user"][0]: r["server"]
            for r in cfg["dns"]["rules"]
            if r.get("auth_user")
        }
        self.assertEqual(by_user["client-1"], "dns-client-1")
        self.assertEqual(by_user["client-2"], "dns-direct")

    def test_client_ingress_dns_fallback_when_socks_unhealthy(self) -> None:
        dataplane = {
            "tproxyPort": 12345,
            "defaultAction": "drop",
            "rules": [],
            "dnsFallbackEnabled": True,
            "dnsIntlServer": "1.1.1.1",
        }
        cfg = render_singbox_config(
            dataplane,
            client_ingress=_client_ingress_fixture(),
            dns_state={"client-1": False},
        )
        servers = {s["tag"]: s for s in cfg["dns"]["servers"]}
        self.assertNotIn("dns-client-1", servers)
        by_user = {
            r["auth_user"][0]: r["server"]
            for r in cfg["dns"]["rules"]
            if r.get("auth_user")
        }
        self.assertEqual(by_user["client-1"], "dns-direct")

    def test_per_line_dns_primary_secondary_and_level_switch(self) -> None:
        fixture = _client_ingress_fixture()
        fixture["users"][0]["dns"] = {
            "primary": "1.1.1.1",
            "secondary": "9.9.9.9",
            "mode": "doh",
            "fallback": True,
        }
        dataplane = {
            "tproxyPort": 12345,
            "defaultAction": "drop",
            "rules": [],
            "dnsFallbackEnabled": True,
            "dnsIntlServer": "1.1.1.1",
        }
        cfg = render_singbox_config(
            dataplane,
            client_ingress=fixture,
            dns_state={"client-1": {"level": "wan-secondary"}},
        )
        servers = {s["tag"]: s for s in cfg["dns"]["servers"]}
        self.assertEqual(servers["dns-client-1"]["detour"], "client-1")
        self.assertNotIn("detour", servers["dns-client-1-wan"])
        self.assertEqual(servers["dns-client-1-wan2"]["server"], "9.9.9.9")
        self.assertNotIn("detour", servers["dns-client-1-wan2"])

        by_user = {
            r["auth_user"][0]: r["server"]
            for r in cfg["dns"]["rules"]
            if r.get("auth_user")
        }
        self.assertEqual(by_user["client-1"], "dns-client-1-wan2")

    def test_per_line_plain_mode_uses_udp_53(self) -> None:
        fixture = _client_ingress_fixture()
        fixture["users"][0]["dns"] = {
            "primary": "203.0.113.53",
            "mode": "plain",
            "fallback": True,
        }
        dataplane = {
            "tproxyPort": 12345,
            "defaultAction": "drop",
            "rules": [],
            "dnsFallbackEnabled": True,
            "dnsIntlServer": "1.1.1.1",
        }
        cfg = render_singbox_config(dataplane, client_ingress=fixture, dns_state={})
        servers = {s["tag"]: s for s in cfg["dns"]["servers"]}
        self.assertNotIn("dns-client-1", servers)
        wan = servers["dns-client-1-wan"]
        self.assertEqual(wan["type"], "udp")
        self.assertEqual(wan["server_port"], 53)
        self.assertEqual(wan["server"], "203.0.113.53")
        by_user = {
            r["auth_user"][0]: r["server"]
            for r in cfg["dns"]["rules"]
            if r.get("auth_user")
        }
        self.assertEqual(by_user["client-1"], "dns-client-1-wan")

    def test_per_line_no_fallback_uses_local_when_socks_down(self) -> None:
        fixture = _client_ingress_fixture()
        fixture["users"][0]["dns"] = {
            "primary": "1.1.1.1",
            "mode": "doh",
            "fallback": False,
        }
        dataplane = {
            "tproxyPort": 12345,
            "defaultAction": "drop",
            "rules": [],
            "dnsFallbackEnabled": True,
            "dnsIntlServer": "1.1.1.1",
        }
        cfg = render_singbox_config(
            dataplane,
            client_ingress=fixture,
            dns_state={
                "client-1": {
                    "level": "wan-primary",
                    "checks": {"socks": False, "local": True},
                }
            },
        )
        servers = {s["tag"] for s in cfg["dns"]["servers"]}
        self.assertIn("dns-client-1", servers)
        self.assertNotIn("dns-client-1-wan", servers)
        by_user = {
            r["auth_user"][0]: r["server"]
            for r in cfg["dns"]["rules"]
            if r.get("auth_user")
        }
        self.assertEqual(by_user["client-1"], "local-dns")

    def test_awg_user_gets_tproxy_and_source_dns_rule(self) -> None:
        fixture = _client_ingress_fixture()
        fixture["users"][0]["transport"] = "awg"
        fixture["users"][0]["awgInnerIp"] = "10.66.0.17/32"
        dataplane = {
            "tproxyPort": 12345,
            "defaultAction": "drop",
            "rules": [],
            "dnsFallbackEnabled": True,
            "dnsIntlServer": "1.1.1.1",
        }
        cfg = render_singbox_config(
            dataplane,
            client_ingress=fixture,
            dns_state={"client-1": True},
        )
        self.assertIn("tproxy-in", {ib["tag"] for ib in cfg["inbounds"]})
        src_dns = [
            r
            for r in cfg["dns"]["rules"]
            if r.get("source_ip_cidr") == ["10.66.0.17/32"]
        ]
        self.assertEqual(len(src_dns), 1)
        self.assertEqual(src_dns[0]["server"], "dns-client-1")
        src_routes = [
            r
            for r in cfg["route"]["rules"]
            if r.get("source_ip_cidr") == ["10.66.0.17/32"]
        ]
        self.assertEqual(src_routes[0]["outbound"], "client-1")


if __name__ == "__main__":
    unittest.main()
