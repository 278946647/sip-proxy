from __future__ import annotations

import ipaddress
import json
import os
import subprocess
from pathlib import Path
from typing import Any

from .routes import resolve_snat_iface
from .socks_health import LEVEL_LOCAL, LEVEL_SOCKS, LEVEL_WAN_PRIMARY, LEVEL_WAN_SECONDARY

SINGBOX_CONFIG = Path(os.environ.get("GFC_ETC", "/etc/gfc-node")) / "sing-box.json"
DNS_DIRECT_TAG = "dns-direct"
DNS_INTL_DEFAULT = "1.1.1.1"
DNS_DOH_PATH = "/dns-query"
REALITY_DEFAULT_SNI = "www.cloudflare.com"
REALITY_DEFAULT_PORT = 8443
REALITY_DEFAULT_DEST = "www.cloudflare.com:443"


def _intl_dns_server(dataplane: dict[str, Any]) -> str:
    """International DNS (DoH) address — same for SOCKS path and node-direct path."""
    return (
        dataplane.get("dnsIntlServer")
        or dataplane.get("dnsFallbackServer")
        or os.environ.get("GFC_DNS_INTL_SERVER")
        or os.environ.get("GFC_DNS_FALLBACK_SERVER")
        or DNS_INTL_DEFAULT
    ).strip()


def _dns_fallback_enabled(dataplane: dict[str, Any]) -> bool:
    if "dnsFallbackEnabled" in dataplane:
        return bool(dataplane.get("dnsFallbackEnabled"))
    return os.environ.get("GFC_DNS_FALLBACK", "1").strip().lower() not in (
        "0",
        "false",
        "no",
        "off",
    )


def _intl_doh_server(tag: str, server: str, *, detour: str | None = None) -> dict[str, Any]:
    """DoH on 443. No detour => forward node uses its own WAN (direct outbound)."""
    ob: dict[str, Any] = {
        "type": "https",
        "tag": tag,
        "server": server,
        "server_port": 443,
        "path": DNS_DOH_PATH,
    }
    if detour:
        ob["detour"] = detour
    return ob


def _intl_plain_server(tag: str, server: str, *, detour: str | None = None) -> dict[str, Any]:
    """明文 UDP 53 上游（本地/区域 DNS 常不支持 DoH）。"""
    ob: dict[str, Any] = {
        "type": "udp",
        "tag": tag,
        "server": server,
        "server_port": 53,
    }
    if detour:
        ob["detour"] = detour
    return ob


def _dns_state_entry(dns_state: dict[str, Any] | None, tag: str) -> dict[str, Any] | None:
    entry = (dns_state or {}).get(tag)
    if isinstance(entry, dict):
        return entry
    if isinstance(entry, bool):
        return {"level": LEVEL_SOCKS if entry else LEVEL_WAN_PRIMARY, "legacy": True}
    return None


def _dns_entry_level(
    dns_state: dict[str, Any] | None,
    tag: str,
    default_level: str,
) -> str:
    entry = _dns_state_entry(dns_state, tag)
    if entry is None:
        return default_level
    level = str(entry.get("level") or "")
    if level:
        return level
    return LEVEL_SOCKS if entry.get("ok", True) else LEVEL_WAN_PRIMARY


def _socks_dns_ok(dns_state: dict[str, Any] | None, tag: str) -> bool:
    """旧布局：该出口经 SOCKS 的 DoH 是否可用。"""
    return _dns_entry_level(dns_state, tag, LEVEL_SOCKS) == LEVEL_SOCKS


def _line_dns_servers(
    name: str,
    *,
    outbound_socks: bool,
    dns_cfg: dict[str, Any],
    default_server: str,
    fallback_global: bool,
) -> tuple[dict[str, dict[str, Any]], list[str]]:
    """按线路渲染 DNS 上游：SOCKS 主 → WAN 主 → WAN 备，返回 (level→server, 候选顺序)。"""
    primary = str(dns_cfg.get("primary") or "").strip() or default_server or DNS_INTL_DEFAULT
    secondary = str(dns_cfg.get("secondary") or "").strip()
    mode = str(dns_cfg.get("mode") or "doh").strip().lower()
    if mode not in ("doh", "plain"):
        mode = "doh"
    # 直出线路本身就走节点 WAN，主/备 DNS 必然渲染，不受「允许回退」开关影响。
    allow_fallback = bool(dns_cfg.get("fallback", fallback_global)) or not outbound_socks
    build = _intl_doh_server if mode == "doh" else _intl_plain_server

    servers: dict[str, dict[str, Any]] = {}
    levels: list[str] = []
    if outbound_socks and mode == "doh":
        servers[LEVEL_SOCKS] = build(f"dns-{name}", primary, detour=name)
        levels.append(LEVEL_SOCKS)
    if allow_fallback:
        servers[LEVEL_WAN_PRIMARY] = build(f"dns-{name}-wan", primary)
        levels.append(LEVEL_WAN_PRIMARY)
        if secondary:
            servers[LEVEL_WAN_SECONDARY] = build(f"dns-{name}-wan2", secondary)
            levels.append(LEVEL_WAN_SECONDARY)
    levels.append(LEVEL_LOCAL)
    return servers, levels


def _dns_server_for_level(
    servers: dict[str, dict[str, Any]],
    levels: list[str],
    level: str,
    entry: dict[str, Any] | None = None,
) -> str:
    checks = (entry or {}).get("checks")
    if level in levels and (not checks or checks.get(level, True)):
        srv = servers.get(level)
        if srv:
            return str(srv["tag"])
    # 状态与当前线路配置不一致（例如刚关闭回退）：按顺序取第一个探测通过的级别。
    for candidate in levels:
        if not checks or checks.get(candidate, True):
            srv = servers.get(candidate)
            return str(srv["tag"]) if srv else "local-dns"
    return "local-dns"


def singbox_config_ok(path: Path | None = None) -> tuple[bool, str]:
    cfg = path or SINGBOX_CONFIG
    if not cfg.is_file():
        return False, "missing config"
    env = os.environ.copy()
    r = subprocess.run(
        ["sing-box", "check", "-c", str(cfg)],
        capture_output=True,
        text=True,
        env=env,
    )
    if r.returncode == 0:
        return True, ""
    return False, (r.stderr or r.stdout or "check failed").strip()


def _host_to_cidr(host: str) -> str | None:
    host = (host or "").strip()
    if not host:
        return None
    try:
        ipaddress.ip_address(host)
        return f"{host}/32"
    except ValueError:
        return None


def _collect_bypass_cidrs(
    dataplane: dict[str, Any],
    client_ingress: dict[str, Any] | None,
) -> list[str]:
    seen: set[str] = set()
    out: list[str] = []
    for raw in dataplane.get("bypassCidrs") or []:
        cidr = str(raw).strip()
        if cidr and cidr not in seen:
            seen.add(cidr)
            out.append(cidr)
    for rule in dataplane.get("rules") or []:
        socks = rule.get("socks") or {}
        cidr = _host_to_cidr(str(socks.get("host") or ""))
        if cidr and cidr not in seen:
            seen.add(cidr)
            out.append(cidr)
    for user in (client_ingress or {}).get("users") or []:
        outbound = user.get("outbound") or {}
        if (outbound.get("mode") or "").strip().lower() == "socks":
            cidr = _host_to_cidr(str(outbound.get("host") or ""))
            if cidr and cidr not in seen:
                seen.add(cidr)
                out.append(cidr)
    return out


def _prepend_bypass_rules(
    route_rules: list[dict[str, Any]],
    bypass_cidrs: list[str],
    *,
    tproxy_port: int | None = None,
) -> None:
    if not bypass_cidrs:
        return
    route_rules.insert(
        0,
        {"ip_cidr": bypass_cidrs, "outbound": "direct"},
    )
    if tproxy_port:
        # Loop guard: traffic destined to the node's own public IP on the local
        # tproxy port must be rejected, otherwise "direct" hairpins back into
        # tproxy-in and self-loops (see nft_render.py output chain guard).
        route_rules.insert(
            0,
            {"ip_cidr": bypass_cidrs, "port": [int(tproxy_port)], "action": "reject"},
        )


def _vless_auth_user_route(
    name: str,
    *,
    outbound: str | None = None,
    server: str | None = None,
) -> dict[str, Any]:
    """Route/DNS rule keyed on VLESS inbound auth user (not Linux process user).

    See docs/SINGBOX_ARCHITECTURE.md §9 client-ingress-only — must use auth_user.
    """
    rule: dict[str, Any] = {
        "inbound": "vless-reality-in",
        "auth_user": [name],
        "action": "route",
    }
    if outbound is not None:
        rule["outbound"] = outbound
    if server is not None:
        rule["server"] = server
    return rule


def _awg_source_route(inner_ip: str, *, outbound: str) -> dict[str, Any]:
    """Route awg0-decapsulated traffic by its unique inner /32 (no auth_user)."""
    cidr = inner_ip.strip()
    if cidr and "/" not in cidr:
        # Control plane stores the peer address without a prefix; sing-box
        # source_ip_cidr requires CIDR syntax.
        cidr = f"{cidr}/32"
    return {
        "source_ip_cidr": [cidr],
        "action": "route",
        "outbound": outbound,
    }


def _client_ingress_route_block(
    route_rules: list[dict[str, Any]],
    *,
    final: str = "direct",
) -> dict[str, Any]:
    """Client-ingress forward node: explicit WAN iface, local direct fallback."""
    block: dict[str, Any] = {
        "rules": route_rules,
        "final": final,
        "auto_detect_interface": False,
        # sing-box 1.12+：direct 等出站缺少 domain_resolver 时必须有默认解析器。
        "default_domain_resolver": "local-dns",
    }
    wan = resolve_snat_iface()
    if wan:
        block["default_interface"] = wan
    return block


def _apply_socks_udp_over_tcp(ob: dict[str, Any], socks: dict[str, Any]) -> None:
    # Default True for backward compat when bundle omits the flag.
    if socks.get("udpOverTcp", True):
        ob["udp_over_tcp"] = {"enabled": True}


def render_singbox_config(
    dataplane: dict[str, Any],
    *,
    client_ingress: dict[str, Any] | None = None,
    dns_state: dict[str, Any] | None = None,
) -> dict[str, Any]:
    rules_cfg = dataplane.get("rules") or []
    client_ingress = client_ingress or {}
    has_client = bool(client_ingress.get("enabled") and client_ingress.get("users"))
    if has_client and not rules_cfg:
        return _render_client_ingress_only(dataplane, client_ingress, dns_state)

    tproxy_port = int(dataplane.get("tproxyPort") or 12345)
    fallback_enabled = _dns_fallback_enabled(dataplane)
    intl_dns = _intl_dns_server(dataplane)
    dns_state = dns_state or {}

    outbounds: list[dict[str, Any]] = [{"type": "direct", "tag": "direct"}]
    # sing-box 1.13+: sniff must be a route rule action, not an inbound field.
    route_rules: list[dict[str, Any]] = [
        {"inbound": "tproxy-in", "action": "sniff"},
    ]
    dns_servers: list[dict[str, Any]] = []
    dns_rules: list[dict[str, Any]] = []

    for idx, rule in enumerate(rules_cfg):
        tag = f"socks-{rule.get('lineId', idx)}"
        socks = rule["socks"]
        ob: dict[str, Any] = {
            "type": "socks",
            "tag": tag,
            "server": socks["host"],
            "server_port": int(socks["port"]),
            "version": "5",
        }
        user = (socks.get("username") or "").strip()
        pw = (socks.get("password") or "").strip()
        if user:
            ob["username"] = user
            ob["password"] = pw
        ob["domain_resolver"] = "local-dns"
        _apply_socks_udp_over_tcp(ob, socks)
        outbounds.append(ob)

        dns_tag = f"dns-{tag}"
        proxy_dns_ok = _socks_dns_ok(dns_state, tag)
        if proxy_dns_ok:
            # International DoH via SOCKS (443; avoids blocked :53 on many SOCKS providers).
            dns_servers.append(_intl_doh_server(dns_tag, intl_dns, detour=tag))
        for cidr in rule.get("sourceCidrs") or []:
            route_rules.append(
                {
                    "source_ip_cidr": [cidr],
                    "action": "route",
                    "outbound": tag,
                }
            )
            if proxy_dns_ok:
                primary_dns = dns_tag
            elif fallback_enabled:
                # SOCKS down: intl DoH via forward-node WAN (direct outbound, no detour).
                primary_dns = DNS_DIRECT_TAG
            else:
                primary_dns = "local-dns"
            dns_rules.append(
                {
                    "source_ip_cidr": [cidr],
                    "action": "route",
                    "server": primary_dns,
                }
            )

    socks_rules = [r for r in route_rules if r.get("action") == "route"]
    final = "direct"
    if dataplane.get("defaultAction") == "drop" and socks_rules:
        final = socks_rules[-1]["outbound"]
    elif dataplane.get("defaultAction") == "drop" and rules_cfg:
        route_rules.append({"action": "reject"})

    # sing-box 1.12+ requires default_domain_resolver when auto_detect_interface is set.
    all_dns_servers: list[dict[str, Any]] = [{"type": "local", "tag": "local-dns"}]
    if fallback_enabled and rules_cfg:
        all_dns_servers.append(_intl_doh_server(DNS_DIRECT_TAG, intl_dns))
    all_dns_servers.extend(dns_servers)
    if rules_cfg:
        # Hijack DNS from TPROXY instead of SOCKS UDP ASSOCIATE (often unsupported).
        route_rules.insert(1, {"protocol": "dns", "action": "hijack-dns"})

    _prepend_bypass_rules(
        route_rules,
        _collect_bypass_cidrs(dataplane, client_ingress),
        tproxy_port=tproxy_port,
    )

    route_block: dict[str, Any] = {
        "rules": route_rules,
        "final": final,
        "auto_detect_interface": True,
        "default_domain_resolver": "local-dns",
    }

    cfg: dict[str, Any] = {
        "log": {"level": "warn"},
        "inbounds": [
            {
                "type": "tproxy",
                "tag": "tproxy-in",
                "listen": "0.0.0.0",
                "listen_port": tproxy_port,
            }
        ],
        "outbounds": outbounds,
        "route": route_block,
        "dns": {
            "servers": all_dns_servers,
            "rules": dns_rules,
            "final": DNS_DIRECT_TAG
            if (fallback_enabled and rules_cfg)
            else (all_dns_servers[-1]["tag"] if len(all_dns_servers) > 1 else "local-dns"),
            "strategy": "prefer_ipv4",
            "independent_cache": True,
        },
    }
    _append_client_ingress(
        cfg,
        client_ingress,
        fallback_enabled=fallback_enabled,
        intl_dns=intl_dns,
        dns_state=dns_state,
    )
    return cfg


def _render_client_ingress_only(
    dataplane: dict[str, Any],
    client_ingress: dict[str, Any],
    dns_state: dict[str, Any] | None = None,
) -> dict[str, Any]:
    """Client-box ingress only (no VyOS TPROXY) — matches production validated layout."""
    reality = client_ingress.get("reality") or {}
    private_key = (reality.get("privateKey") or "").strip()
    if not private_key:
        raise ValueError("client ingress enabled but reality privateKey missing")

    server_names = reality.get("serverNames") or [REALITY_DEFAULT_SNI]
    server_name = (server_names[0] if server_names else REALITY_DEFAULT_SNI).strip()
    short_ids = [s for s in (reality.get("shortIds") or []) if str(s).strip()]
    if not short_ids:
        short_ids = [""]
    listen_port = int(reality.get("listenPort") or REALITY_DEFAULT_PORT)
    dest_host, dest_port = _parse_reality_dest(reality.get("dest") or "", server_name)

    fallback_enabled = _dns_fallback_enabled(dataplane)
    intl_dns = _intl_dns_server(dataplane)
    dns_state = dns_state or {}

    outbounds: list[dict[str, Any]] = [{"type": "direct", "tag": "direct"}]
    route_rules: list[dict[str, Any]] = []
    dns_servers: list[dict[str, Any]] = [{"type": "local", "tag": "local-dns"}]
    dns_rules: list[dict[str, Any]] = []
    vless_users: list[dict[str, Any]] = []
    tproxy_port = int(dataplane.get("tproxyPort") or 12345)
    has_awg_user = any(
        (u.get("transport") or "") == "awg" and (u.get("awgInnerIp") or "").strip()
        for u in (client_ingress.get("users") or [])
    )

    if fallback_enabled:
        # Node-WAN DoH: used by direct lines and by SOCKS lines when health fails.
        dns_servers.append(_intl_doh_server(DNS_DIRECT_TAG, intl_dns))

    for user in client_ingress.get("users") or []:
        line_id = user.get("lineId")
        name = f"client-{line_id}"
        vless_users.append(
            {
                "name": name,
                "uuid": user["uuid"],
                "flow": user.get("flow") or "xtls-rprx-vision",
            }
        )
        outbound = user.get("outbound") or {"mode": "direct"}
        mode = (outbound.get("mode") or "direct").strip().lower()
        route_out = "direct"
        dns_server = DNS_DIRECT_TAG if fallback_enabled else "local-dns"
        line_dns = user.get("dns") if isinstance(user.get("dns"), dict) else None

        if mode == "socks" and outbound.get("host"):
            tag = name
            if not any(o.get("tag") == tag for o in outbounds):
                outbounds.append(_build_client_socks_outbound(tag, outbound))
            route_out = tag

        if line_dns is not None:
            # 线路级 DNS：SOCKS 主 → WAN 主 → WAN 备 → local，按健康探测级别选上游。
            line_servers, line_levels = _line_dns_servers(
                name,
                outbound_socks=route_out == name,
                dns_cfg=line_dns,
                default_server=intl_dns,
                fallback_global=fallback_enabled,
            )
            for srv in line_servers.values():
                if not any(s.get("tag") == srv["tag"] for s in dns_servers):
                    dns_servers.append(srv)
            level = _dns_entry_level(dns_state, name, line_levels[0])
            dns_server = _dns_server_for_level(
                line_servers,
                line_levels,
                level,
                _dns_state_entry(dns_state, name),
            )
        elif mode == "socks" and outbound.get("host"):
            # 旧 payload（无线路 DNS 块）：沿用全局 DoH + SOCKS 健康开关。
            if _socks_dns_ok(dns_state, name):
                dns_tag = f"dns-{name}"
                if not any(s.get("tag") == dns_tag for s in dns_servers):
                    dns_servers.append(_intl_doh_server(dns_tag, intl_dns, detour=name))
                dns_server = dns_tag
            # SOCKS DoH 不可用 => 节点 WAN DoH（fallback_enabled）或 local-dns。

        user_route = _vless_auth_user_route(name, outbound=route_out)
        route_rules.append(user_route)
        # DNS 规则：VLESS 走 auth_user，AWG 走源内层 IP，二者命中同一条线路。
        dns_rules.append(_vless_auth_user_route(name, server=dns_server))
        inner_ip = (user.get("awgInnerIp") or "").strip()
        if inner_ip and (user.get("transport") or "reality") == "awg":
            route_rules.append(_awg_source_route(inner_ip, outbound=route_out))
            dns_rules.append(
                {
                    "source_ip_cidr": [inner_ip if "/" in inner_ip else f"{inner_ip}/32"],
                    "action": "route",
                    "server": dns_server,
                }
            )

    inbounds: list[dict[str, Any]] = [
        {
            "type": "vless",
            "tag": "vless-reality-in",
            "listen": "0.0.0.0",
            "listen_port": listen_port,
            "users": vless_users,
            "tls": {
                "enabled": True,
                "server_name": server_name,
                "reality": {
                    "enabled": True,
                    "handshake": {
                        "server": dest_host,
                        "server_port": dest_port,
                    },
                    "private_key": private_key,
                    "short_id": short_ids,
                },
            },
        }
    ]

    # sniff 必须先于 hijack-dns，否则 protocol=dns 无法识别。
    if has_awg_user:
        # AWG boxes reach this node purely via awg0 + nft TPROXY (:tproxy_port).
        # Without a tproxy inbound the redirected TCP/UDP is dropped while ICMP
        # still forwards, so the tunnel looks "up" but nothing gets through.
        inbounds.insert(
            0,
            {
                "type": "tproxy",
                "tag": "tproxy-in",
                "listen": "0.0.0.0",
                "listen_port": tproxy_port,
            },
        )
        route_rules.insert(0, {"inbound": "tproxy-in", "action": "sniff"})
    route_rules.insert(
        len([r for r in route_rules if r.get("action") == "sniff"]),
        {"inbound": "vless-reality-in", "action": "sniff"},
    )
    # 节点本地终结 DNS：盒子侧明文 53（AWG/UDP 或 VLESS/TCP）在此转为 DoH。
    # 必须在按线路路由之前，避免 DNS 被当作 UDP 流量送进不承载 UDP 的 SOCKS。
    route_rules.insert(
        len([r for r in route_rules if r.get("action") == "sniff"]),
        {"protocol": "dns", "action": "hijack-dns"},
    )

    _prepend_bypass_rules(
        route_rules,
        _collect_bypass_cidrs(dataplane, client_ingress),
        tproxy_port=tproxy_port,
    )

    cfg: dict[str, Any] = {
        "log": {"level": "warn"},
        "inbounds": inbounds,
        "outbounds": outbounds,
        "route": _client_ingress_route_block(route_rules),
        "dns": {
            "servers": dns_servers,
            "rules": dns_rules,
            "final": DNS_DIRECT_TAG if fallback_enabled else "local-dns",
            "strategy": "prefer_ipv4",
            "independent_cache": True,
        },
    }
    return cfg


def _parse_reality_dest(dest: str, fallback_host: str) -> tuple[str, int]:
    text = (dest or "").strip() or f"{fallback_host}:443"
    if ":" in text:
        host, port_s = text.rsplit(":", 1)
        try:
            return host.strip(), int(port_s)
        except ValueError:
            return host.strip(), 443
    return text, 443


def _build_client_socks_outbound(tag: str, socks: dict[str, Any]) -> dict[str, Any]:
    ob: dict[str, Any] = {
        "type": "socks",
        "tag": tag,
        "server": socks["host"],
        "server_port": int(socks["port"]),
        "version": "5",
        "domain_resolver": "local-dns",
    }
    user = (socks.get("username") or "").strip()
    pw = (socks.get("password") or "").strip()
    if user:
        ob["username"] = user
        ob["password"] = pw
    _apply_socks_udp_over_tcp(ob, socks)
    return ob


def _append_client_ingress(
    cfg: dict[str, Any],
    client_ingress: dict[str, Any] | None,
    *,
    fallback_enabled: bool,
    intl_dns: str,
    dns_state: dict[str, Any] | None,
) -> None:
    if not client_ingress or not client_ingress.get("enabled"):
        return

    users_cfg = client_ingress.get("users") or []
    if not users_cfg:
        return

    reality = client_ingress.get("reality") or {}
    private_key = (reality.get("privateKey") or "").strip()
    if not private_key:
        return

    server_names = reality.get("serverNames") or [REALITY_DEFAULT_SNI]
    server_name = (server_names[0] if server_names else REALITY_DEFAULT_SNI).strip()
    short_ids = [s for s in (reality.get("shortIds") or []) if str(s).strip()]
    if not short_ids:
        short_ids = [""]
    listen_port = int(reality.get("listenPort") or REALITY_DEFAULT_PORT)
    dest_host, dest_port = _parse_reality_dest(reality.get("dest") or "", server_name)

    vless_users: list[dict[str, Any]] = []
    for user in users_cfg:
        line_id = user.get("lineId")
        name = f"client-{line_id}"
        vless_users.append(
            {
                "name": name,
                "uuid": user["uuid"],
                "flow": user.get("flow") or "xtls-rprx-vision",
            }
        )

    cfg["inbounds"].append(
        {
            "type": "vless",
            "tag": "vless-reality-in",
            "listen": "0.0.0.0",
            "listen_port": listen_port,
            "users": vless_users,
            "tls": {
                "enabled": True,
                "server_name": server_name,
                "reality": {
                    "enabled": True,
                    "handshake": {
                        "server": dest_host,
                        "server_port": dest_port,
                    },
                    "private_key": private_key,
                    "short_id": short_ids,
                },
            },
        }
    )

    route_rules: list[dict[str, Any]] = cfg["route"]["rules"]
    dns_servers: list[dict[str, Any]] = cfg["dns"]["servers"]
    dns_rules: list[dict[str, Any]] = cfg["dns"]["rules"]
    outbounds: list[dict[str, Any]] = cfg["outbounds"]
    dns_state = dns_state or {}

    insert_at = 1 if route_rules and route_rules[0].get("inbound") == "tproxy-in" else 0
    route_rules.insert(insert_at, {"inbound": "vless-reality-in", "action": "sniff"})

    for user in users_cfg:
        line_id = user.get("lineId")
        name = f"client-{line_id}"
        tag = name
        outbound = user.get("outbound") or {"mode": "direct"}
        mode = (outbound.get("mode") or "direct").strip().lower()
        route_out = "direct"
        primary_dns = DNS_DIRECT_TAG if fallback_enabled else "local-dns"
        line_dns = user.get("dns") if isinstance(user.get("dns"), dict) else None

        if mode == "socks" and outbound.get("host"):
            if not any(o.get("tag") == tag for o in outbounds):
                outbounds.append(_build_client_socks_outbound(tag, outbound))
            route_out = tag

        if line_dns is not None:
            line_servers, line_levels = _line_dns_servers(
                name,
                outbound_socks=route_out == tag,
                dns_cfg=line_dns,
                default_server=intl_dns,
                fallback_global=fallback_enabled,
            )
            for srv in line_servers.values():
                if not any(s.get("tag") == srv["tag"] for s in dns_servers):
                    dns_servers.append(srv)
            level = _dns_entry_level(dns_state, name, line_levels[0])
            primary_dns = _dns_server_for_level(
                line_servers,
                line_levels,
                level,
                _dns_state_entry(dns_state, name),
            )
            dns_rules.append(_vless_auth_user_route(name, server=primary_dns))
        elif mode == "socks" and outbound.get("host"):
            proxy_dns_ok = _socks_dns_ok(dns_state, tag)
            dns_tag = f"dns-{tag}"
            if proxy_dns_ok and not any(s.get("tag") == dns_tag for s in dns_servers):
                dns_servers.append(_intl_doh_server(dns_tag, intl_dns, detour=tag))
            primary_dns = dns_tag if proxy_dns_ok else (
                DNS_DIRECT_TAG if fallback_enabled else "local-dns"
            )
            if primary_dns == DNS_DIRECT_TAG and not any(
                s.get("tag") == DNS_DIRECT_TAG for s in dns_servers
            ):
                dns_servers.append(_intl_doh_server(DNS_DIRECT_TAG, intl_dns))
            dns_rules.append(_vless_auth_user_route(name, server=primary_dns))

        route_rules.append(_vless_auth_user_route(name, outbound=route_out))
        inner_ip = (user.get("awgInnerIp") or "").strip()
        if inner_ip and (user.get("transport") or "reality") == "awg":
            route_rules.append(_awg_source_route(inner_ip, outbound=route_out))
            if line_dns is not None or (mode == "socks" and outbound.get("host")):
                dns_rules.append({"source_ip_cidr": [inner_ip], "server": primary_dns})

    if not any(r.get("action") == "hijack-dns" for r in route_rules):
        hijack_at = min(2, len(route_rules))
        route_rules.insert(hijack_at, {"protocol": "dns", "action": "hijack-dns"})

    cfg["outbounds"] = outbounds
    cfg["route"]["rules"] = route_rules
    cfg["dns"]["servers"] = dns_servers
    cfg["dns"]["rules"] = dns_rules
