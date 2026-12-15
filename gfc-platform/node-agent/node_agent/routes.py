from __future__ import annotations

import json
import os
import subprocess
from pathlib import Path
from typing import Any

GFC_ETC = Path(os.environ.get("GFC_ETC", "/etc/gfc-node"))
ROUTES_STATE = GFC_ETC / "static-routes.json"


def _run(cmd: list[str]) -> tuple[bool, str]:
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode == 0:
        return True, (r.stdout or "").strip()
    return False, (r.stderr or r.stdout or "failed").strip()


def default_route_iface() -> str | None:
    ok, out = _run(["ip", "-4", "route", "show", "default"])
    if not ok:
        return None
    for line in out.splitlines():
        parts = line.split()
        if "dev" in parts:
            return parts[parts.index("dev") + 1]
    return None


def resolve_snat_iface() -> str | None:
    raw = os.environ.get("GFC_SNAT_IFACE", "auto").strip().lower()
    if raw in ("", "0", "false", "no", "off", "none"):
        return None
    if raw == "auto":
        return default_route_iface()
    return raw


def egress_snat_active(iface: str) -> bool:
    ok, out = _run(["nft", "list", "table", "ip", "gfc-nat"])
    return ok and f'oifname "{iface}"' in out and "masquerade" in out


def apply_egress_snat(iface: str | None) -> tuple[bool, str]:
    if not iface:
        return True, "snat disabled"
    subprocess.run(["nft", "delete", "table", "ip", "gfc-nat"], capture_output=True, text=True)
    script = f"""#!/usr/sbin/nft -f
table ip gfc-nat {{
  chain postrouting {{
    type nat hook postrouting priority srcnat; policy accept;
    oifname "{iface}" masquerade
  }}
}}
"""
    path = GFC_ETC / "gfc-snat.nft"
    path.write_text(script, encoding="utf-8")
    r = subprocess.run(["nft", "-f", str(path)], capture_output=True, text=True)
    if r.returncode != 0:
        return False, f"snat fail: {r.stderr or r.stdout}"
    return True, f"snat masquerade oif {iface}"


def tproxy_policy_active() -> bool:
    """TPROXY reply path needs fwmark 0x100 -> table 100 with local default via lo."""
    ok, rules = _run(["ip", "rule", "show"])
    if not ok or "fwmark 0x100" not in rules or "lookup 100" not in rules:
        return False
    ok, routes = _run(["ip", "route", "show", "table", "100"])
    return ok and "local" in routes


def ensure_tproxy_policy(tproxy_port: int) -> list[str]:
    """Policy routing for TPROXY reply path (mark 0x100 -> local table)."""
    _ = tproxy_port
    msgs: list[str] = []
    ok, rules = _run(["ip", "rule", "show"])
    if ok and "fwmark 0x1" in rules and "fwmark 0x100" not in rules:
        _run(["ip", "rule", "del", "fwmark", "0x1", "lookup", "100"])
        msgs.append("removed legacy fwmark 0x1 -> table 100")
    if not tproxy_policy_active():
        ok, err = _run(["ip", "rule", "add", "fwmark", "0x100", "lookup", "100"])
        msgs.append("ip rule fwmark 0x100 -> table 100" if ok else f"ip rule warn: {err}")
    ok, routes = _run(["ip", "route", "show", "table", "100"])
    if "local" not in routes:
        ok, err = _run(
            ["ip", "route", "add", "local", "0.0.0.0/0", "dev", "lo", "table", "100"]
        )
        msgs.append("ip route table 100 local" if ok else f"route local warn: {err}")
    elif tproxy_policy_active():
        msgs.append("tproxy policy ok")
    else:
        msgs.append("tproxy policy incomplete")
    return msgs


def ensure_awg_return_route(pool_cidr: str, awg_iface: str) -> list[str]:
    """Make tproxy reply traffic to AWG boxes leave via awg0.

    TPROXY-marked TCP sockets inherit mark 0x100, and the tproxy policy routes
    that mark to ``local default dev lo`` (table 100). Replies addressed to the
    box's inner /32 would therefore go to lo instead of awg0, so SYN-ACK never
    reaches the box and every TCP connection times out (UDP uses its own NAT
    session and is unaffected). A high-priority rule that sends the whole pool
    to the main table — evaluated before the fwmark rule — fixes the return path.
    """
    msgs: list[str] = []
    cidr = (pool_cidr or "").strip()
    if "/" not in cidr:
        return msgs
    ok, err = _run(["ip", "-4", "route", "replace", cidr, "dev", awg_iface])
    msgs.append(f"awg route {cidr} dev {awg_iface}" if ok else f"awg route warn: {err}")
    want = f"to {cidr} lookup main"
    ok, rules = _run(["ip", "rule", "show"])
    if not ok or want not in rules:
        ok, err = _run(["ip", "-4", "rule", "add", "pref", "9000", "to", cidr, "lookup", "main"])
        msgs.append(f"ip rule to {cidr} -> main" if ok else f"ip rule warn: {err}")
    else:
        msgs.append(f"ip rule to {cidr} -> main ok")
    return msgs


def local_egress_policy_active(wan_iface: str) -> bool:
    ok, rules = _run(["ip", "rule", "show"])
    if not ok or "fwmark 0x1" not in rules or "lookup 1" not in rules:
        return False
    ok, routes = _run(["ip", "route", "show", "table", "1"])
    return ok and wan_iface in routes and "default" in routes


def _main_default_route() -> tuple[str | None, str | None]:
    """Read the main-table default route's gateway + device.

    table 1 must carry a *reachable* default. Writing ``default dev <wan>``
    without ``via <gateway>`` makes the kernel treat every public IP as
    on-link and ARP for it; on cloud VPCs nobody answers, so any packet
    routed via table 1 (including SSH replies, which the nft output chain
    marks 0x1) is blackholed and the SSH session drops.
    """
    ok, out = _run(["ip", "-4", "route", "show", "default"])
    if not ok or not out:
        return None, None
    # Take the first (highest-priority) default line.
    parts = out.splitlines()[0].split()
    via = parts[parts.index("via") + 1] if "via" in parts else None
    dev = parts[parts.index("dev") + 1] if "dev" in parts else None
    return via, dev


def ensure_local_egress_policy(wan_iface: str) -> list[str]:
    """Local process egress: fwmark 0x1 -> table 1 -> default via WAN.

    The default route mirrors the main table (gateway included) so marked
    traffic — including SSH reply packets — still leaves through the real
    gateway instead of a gateway-less on-link route.
    """
    msgs: list[str] = []
    via, main_dev = _main_default_route()
    if not via and not main_dev:
        msgs.append("WARN: 主表无默认路由，跳过 table 1（避免写入无网关路由导致断网）")
        return msgs
    if not local_egress_policy_active(wan_iface):
        ok, err = _run(["ip", "rule", "add", "fwmark", "0x1", "lookup", "1"])
        msgs.append("ip rule fwmark 0x1 -> table 1" if ok else f"ip rule local warn: {err}")
    cmd = ["ip", "route", "replace", "default"]
    if via:
        cmd += ["via", via]
    cmd += ["dev", main_dev or wan_iface, "table", "1"]
    ok, err = _run(cmd)
    route_desc = "default " + (f"via {via} " if via else "") + f"dev {main_dev or wan_iface}"
    msgs.append(f"ip route table 1 {route_desc}" if ok else f"route table 1 warn: {err}")
    return msgs


def apply_static_routes(routes: list[dict[str, Any]]) -> tuple[bool, str]:
    ROUTES_STATE.parent.mkdir(parents=True, exist_ok=True)
    previous: list[dict[str, Any]] = []
    if ROUTES_STATE.is_file():
        try:
            raw = json.loads(ROUTES_STATE.read_text(encoding="utf-8"))
            if isinstance(raw, list):
                previous = raw
        except (OSError, json.JSONDecodeError):
            previous = []

    ROUTES_STATE.write_text(json.dumps(routes, ensure_ascii=False, indent=2), encoding="utf-8")

    messages: list[str] = []
    ok_all = True
    new_prefixes = {(r.get("prefix") or "").strip() for r in routes if (r.get("prefix") or "").strip()}

    for r in previous:
        prefix = (r.get("prefix") or "").strip()
        if not prefix or prefix in new_prefixes:
            continue
        ok, err = _run(["ip", "route", "del", prefix])
        if ok:
            messages.append(f"route {prefix} removed (stale)")
        else:
            messages.append(f"route {prefix} stale del warn: {err}")

    for r in routes:
        prefix = (r.get("prefix") or "").strip()
        if not prefix:
            continue
        next_hop = (r.get("nextHop") or r.get("next_hop") or "").strip() or None
        device = (r.get("device") or r.get("iface") or "").strip() or None
        if not device:
            device = os.environ.get("GFC_TPROXY_IFACE", "").strip() or None
        cmd = ["ip", "route", "replace", prefix]
        if next_hop:
            cmd += ["via", next_hop]
        if device:
            cmd += ["dev", device]
        elif next_hop:
            gr = subprocess.run(
                ["ip", "route", "get", next_hop],
                capture_output=True,
                text=True,
                check=False,
            )
            parts = (gr.stdout or "").split()
            if "dev" in parts:
                cmd += ["dev", parts[parts.index("dev") + 1]]
        ok, err = _run(cmd)
        if ok:
            messages.append(f"route {prefix} ok")
        else:
            ok_all = False
            messages.append(f"route {prefix} fail: {err}")

    if not routes:
        messages.append("no static routes configured")
    return ok_all, "; ".join(messages)
