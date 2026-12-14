"""Per-line international DNS probes with level-based failover.

探测链：SOCKS 出口（DoH）→ 节点 WAN 主 DNS → 节点 WAN 备 DNS → local-dns。
多域名 OR：任一域名解析成功即视为该级可用（单一域名被墙/下线不影响判定）。
"""
from __future__ import annotations

import json
import os
import random
import shutil
import socket
import struct
import subprocess
import time
from pathlib import Path
from typing import Any
from urllib.parse import quote

HEALTH_FILE = "socks_dns_health.json"
FAILS_TO_DOWN = max(1, int(os.environ.get("GFC_SOCKS_DNS_FAIL_THRESHOLD", "2")))
PROBE_INTERVAL = max(10, int(os.environ.get("GFC_SOCKS_DNS_PROBE_SECONDS", "30")))
PROBE_TIMEOUT = max(3, int(os.environ.get("GFC_SOCKS_DNS_PROBE_TIMEOUT", "8")))
DNS_INTL_DEFAULT = "1.1.1.1"

# 多域名 OR 探测：任一成功即通，避免单域名被封导致全域误判。
DEFAULT_PROBE_NAMES = ("example.com", "www.google.com", "cloudflare.com")

LEVEL_SOCKS = "socks"
LEVEL_WAN_PRIMARY = "wan-primary"
LEVEL_WAN_SECONDARY = "wan-secondary"
LEVEL_LOCAL = "local"
LEVELS = (LEVEL_SOCKS, LEVEL_WAN_PRIMARY, LEVEL_WAN_SECONDARY, LEVEL_LOCAL)

_last_probe_mono = 0.0
_last_result: dict[str, dict[str, Any]] = {}


def probe_names() -> list[str]:
    raw = (os.environ.get("GFC_DNS_PROBE_NAMES") or "").strip()
    if raw:
        names = [n.strip() for n in raw.split(",") if n.strip()]
        if names:
            return names
    return list(DEFAULT_PROBE_NAMES)


def _health_path(state_dir: Path) -> Path:
    return state_dir / HEALTH_FILE


def _normalize_entry(value: Any) -> dict[str, Any]:
    """兼容旧格式（bool：True=SOCKS DoH 可用）与新格式（dict）。"""
    if isinstance(value, dict):
        level = str(value.get("level") or "")
        if level not in LEVELS:
            level = LEVEL_SOCKS if value.get("ok", True) else LEVEL_WAN_PRIMARY
        entry = dict(value)
        entry["level"] = level
        entry.setdefault("optimal", level)
        return entry
    level = LEVEL_SOCKS if bool(value) else LEVEL_WAN_PRIMARY
    return {"level": level, "optimal": level, "legacy": True}


def load_dns_health(state_dir: Path) -> dict[str, dict[str, Any]]:
    path = _health_path(state_dir)
    if not path.is_file():
        return {}
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError, TypeError):
        return {}
    raw = data.get("lines")
    if raw is None:
        raw = data.get("ok") or {}
    if not isinstance(raw, dict):
        return {}
    return {str(k): _normalize_entry(v) for k, v in raw.items()}


def dns_health_changed(state_dir: Path, current: dict[str, dict[str, Any]]) -> bool:
    """只在“线路实际使用的 DNS 级别”变化时触发 reconcile。"""
    before = {k: v.get("level") for k, v in load_dns_health(state_dir).items()}
    after = {k: v.get("level") for k, v in current.items()}
    return before != after


def load_dns_health_report(state_dir: Path) -> dict[str, Any]:
    """Heartbeat view: per-line level + fallback counters (observability)."""
    path = _health_path(state_dir)
    if not path.is_file():
        return {}
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError, TypeError):
        return {}
    lines = load_dns_health(state_dir)
    if not lines:
        return {}
    return {
        "ok": lines,
        "levels": {tag: entry.get("level") for tag, entry in lines.items()},
        "fallback_active": sorted(
            tag for tag, entry in lines.items() if entry.get("level") != entry.get("optimal")
        ),
        "fallback_total": int(data.get("fallback_total") or 0),
        "probe_names": list(data.get("probe_names") or probe_names()),
        "updated_at": int(data.get("updated_at") or 0),
    }


def _load_counters(state_dir: Path) -> tuple[dict[str, int], int]:
    path = _health_path(state_dir)
    if not path.is_file():
        return {}, 0
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError, TypeError):
        return {}, 0
    streaks = {
        str(k): int(v) for k, v in (data.get("fail_streak") or {}).items()
    }
    return streaks, int(data.get("fallback_total") or 0)


def _save_health(
    state_dir: Path,
    lines: dict[str, dict[str, Any]],
    streaks: dict[str, int],
    fallback_total: int,
) -> None:
    state_dir.mkdir(parents=True, exist_ok=True)
    _health_path(state_dir).write_text(
        json.dumps(
            {
                "version": 2,
                "lines": lines,
                "fail_streak": streaks,
                "fallback_active": sorted(
                    tag for tag, e in lines.items() if e.get("level") != e.get("optimal")
                ),
                "fallback_total": fallback_total,
                "probe_names": probe_names(),
                "updated_at": int(time.time()),
            },
            ensure_ascii=False,
            indent=2,
        ),
        encoding="utf-8",
    )


def _global_intl_server(payload: dict[str, Any]) -> str:
    dataplane = payload.get("dataplane") or {}
    return (
        dataplane.get("dnsIntlServer")
        or dataplane.get("dnsFallbackServer")
        or os.environ.get("GFC_DNS_INTL_SERVER")
        or os.environ.get("GFC_DNS_FALLBACK_SERVER")
        or DNS_INTL_DEFAULT
    ).strip()


def _global_fallback(payload: dict[str, Any]) -> bool:
    dataplane = payload.get("dataplane") or {}
    if "dnsFallbackEnabled" in dataplane:
        return bool(dataplane.get("dnsFallbackEnabled"))
    return os.environ.get("GFC_DNS_FALLBACK", "1").strip().lower() not in (
        "0",
        "false",
        "no",
        "off",
    )


def _parse_doh_answer(stdout: str) -> bool:
    """DoH JSON: Status 0 + 至少一条 Answer 才算解析成功。"""
    try:
        data = json.loads(stdout)
    except (json.JSONDecodeError, TypeError):
        return False
    if not isinstance(data, dict):
        return False
    if int(data.get("Status") or 0) != 0:
        return False
    return bool(data.get("Answer"))


def _build_dns_query(name: str, txid: int) -> bytes:
    header = struct.pack("!HHHHHH", txid, 0x0100, 1, 0, 0, 0)
    qname = b""
    for label in (name or "").rstrip(".").split("."):
        if not label:
            continue
        qname += bytes([len(label)]) + label.encode("ascii", "ignore")
    qname += b"\x00"
    return header + qname + struct.pack("!HH", 1, 1)


def _query_plain(server: str, name: str) -> bool:
    """明文 53 真实查询（dig 可能不存在，用 socket 直接构造查询包）。"""
    host = (server or "").strip()
    if not host:
        return False
    try:
        addr = socket.gethostbyname(host)
    except OSError:
        return False
    txid = random.randint(0, 0xFFFF)
    try:
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            sock.settimeout(PROBE_TIMEOUT)
            sock.sendto(_build_dns_query(name, txid), (addr, 53))
            data, _ = sock.recvfrom(2048)
    except OSError:
        return False
    if len(data) < 12:
        return False
    rid, flags, _qd, ancount, _ns, _ar = struct.unpack("!HHHHHH", data[:12])
    if rid != txid or (flags & 0x000F) != 0:
        return False
    return ancount > 0


def _probe_doh(server: str, name: str, proxy: dict[str, Any] | None = None) -> bool:
    """DoH A 查询；proxy 非空时经 SOCKS5 发出（校验证书与应答，而非只测端口）。"""
    if not shutil.which("curl"):
        return True
    target = (server or DNS_INTL_DEFAULT).strip() or DNS_INTL_DEFAULT
    url = f"https://{target}/dns-query?name={quote(name)}&type=A"
    cmd = [
        "curl",
        "-fsS",
        "--connect-timeout",
        str(PROBE_TIMEOUT),
        "--max-time",
        str(PROBE_TIMEOUT + 3),
        "-H",
        "accept: application/dns-json",
    ]
    if proxy:
        host = (proxy.get("host") or "").strip()
        port = int(proxy.get("port") or 0)
        if not host or not port:
            return False
        user = (proxy.get("username") or "").strip()
        pw = (proxy.get("password") or "").strip()
        if user:
            cmd += ["-x", f"socks5://{user}:{pw}@{host}:{port}"]
        else:
            cmd += ["-x", f"socks5://{host}:{port}"]
    cmd.append(url)
    try:
        r = subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            timeout=PROBE_TIMEOUT + 6,
        )
        if r.returncode != 0:
            return False
        return _parse_doh_answer(r.stdout or "")
    except (OSError, subprocess.TimeoutExpired):
        return False


def _probe_server(server: str, mode: str, proxy: dict[str, Any] | None = None) -> bool:
    mode = (mode or "doh").strip().lower()
    if mode == "plain":
        # 明文 UDP 无法经 SOCKS 可靠承载，只从节点 WAN 探测。
        if proxy:
            return False
        return any(_query_plain(server, name) for name in probe_names())
    return any(_probe_doh(server, name, proxy) for name in probe_names())


def probe_plain_udp(server: str, names: list[str] | None = None) -> bool:
    """供盒子/节点复用的明文探测（多域名 OR）。"""
    targets = names or probe_names()
    return any(_query_plain(server, name) for name in targets)


def probe_doh(server: str, name: str, proxy: dict[str, Any] | None = None) -> bool:
    return _probe_doh(server, name, proxy)


def _build_target(
    tag: str,
    outbound: dict[str, Any],
    dns_cfg: dict[str, Any],
    default_server: str,
    default_fallback: bool,
) -> dict[str, Any]:
    mode = (dns_cfg.get("mode") or "doh").strip().lower()
    if mode not in ("doh", "plain"):
        mode = "doh"
    is_socks = (outbound.get("mode") or "").strip().lower() == "socks" and bool(
        outbound.get("host")
    )
    return {
        "tag": tag,
        "socks": outbound if is_socks else None,
        "primary": (str(dns_cfg.get("primary") or "").strip() or default_server),
        "secondary": str(dns_cfg.get("secondary") or "").strip(),
        "mode": mode,
        "fallback": bool(dns_cfg.get("fallback", default_fallback)),
    }


def _probe_targets(payload: dict[str, Any]) -> list[dict[str, Any]]:
    default_server = _global_intl_server(payload)
    default_fallback = _global_fallback(payload)
    targets: list[dict[str, Any]] = []
    for idx, rule in enumerate((payload.get("dataplane") or {}).get("rules") or []):
        tag = f"socks-{rule.get('lineId', idx)}"
        targets.append(
            _build_target(tag, rule.get("socks") or {}, {}, default_server, default_fallback)
        )
    for user in (payload.get("clientIngress") or {}).get("users") or []:
        tag = f"client-{user.get('lineId')}"
        targets.append(
            _build_target(
                tag,
                user.get("outbound") or {},
                user.get("dns") or {},
                default_server,
                default_fallback,
            )
        )
    return targets


def _candidate_levels(target: dict[str, Any]) -> list[str]:
    levels: list[str] = []
    if target["socks"] and target["mode"] == "doh":
        levels.append(LEVEL_SOCKS)
    # 直出线路本身就走节点 WAN，主/备 DNS 必然可用，不受「允许回退」开关影响。
    if target["fallback"] or not target["socks"]:
        levels.append(LEVEL_WAN_PRIMARY)
        if target["secondary"]:
            levels.append(LEVEL_WAN_SECONDARY)
    levels.append(LEVEL_LOCAL)
    return levels


def _probe_level(target: dict[str, Any], level: str) -> bool:
    if level == LEVEL_LOCAL:
        return True
    if level == LEVEL_WAN_SECONDARY:
        return _probe_server(target["secondary"], target["mode"])
    if level == LEVEL_WAN_PRIMARY:
        return _probe_server(target["primary"], target["mode"])
    return _probe_server(target["primary"], "doh", proxy=target["socks"])


def _reason(optimal: str, level: str, checks: dict[str, bool]) -> str:
    if level == optimal:
        return "primary"
    if optimal == LEVEL_SOCKS and checks.get(LEVEL_SOCKS) is False:
        return "socks-dns-down"
    if not checks.get(LEVEL_WAN_PRIMARY, True):
        if level == LEVEL_LOCAL:
            return "upstream-down"
        if level == LEVEL_WAN_SECONDARY:
            return "primary-upstream-down"
    return "degraded"


def evaluate_dns_health(
    payload: dict[str, Any],
    state_dir: Path,
) -> dict[str, dict[str, Any]]:
    """返回每条线路当前应使用的 DNS 级别：socks/wan-primary/wan-secondary/local。"""
    global _last_probe_mono, _last_result

    targets = _probe_targets(payload)
    if not targets:
        return {}

    now = time.monotonic()
    if _last_result and now - _last_probe_mono < PROBE_INTERVAL:
        return {k: dict(v) for k, v in _last_result.items()}

    streaks, fallback_total = _load_counters(state_dir)
    previous = load_dns_health(state_dir)
    result: dict[str, dict[str, Any]] = {}

    for target in targets:
        tag = target["tag"]
        levels = _candidate_levels(target)
        optimal = levels[0]
        checks: dict[str, bool] = {}
        chosen = LEVEL_LOCAL
        for level in levels:
            ok = _probe_level(target, level)
            checks[level] = ok
            if ok:
                chosen = level
                break

        prev_level = (previous.get(tag) or {}).get("level")
        if chosen == optimal:
            streaks[tag] = 0
            final_level = optimal
        else:
            # 抖动抑制：从最优级降级需要连续 FAILS_TO_DOWN 次失败。
            streak = streaks.get(tag, 0) + 1
            streaks[tag] = streak
            if prev_level is not None and prev_level == optimal and streak < FAILS_TO_DOWN:
                final_level = optimal
            else:
                final_level = chosen

        if prev_level is None:
            prev_level = optimal
        if prev_level == optimal and final_level != optimal:
            fallback_total += 1

        result[tag] = {
            "level": final_level,
            "optimal": optimal,
            "checks": checks,
            "reason": _reason(optimal, final_level, checks),
            "checked_at": int(time.time()),
        }

    _save_health(state_dir, result, streaks, fallback_total)
    _last_probe_mono = now
    _last_result = {k: dict(v) for k, v in result.items()}
    return result


def format_dns_health_summary(lines: dict[str, dict[str, Any]]) -> str:
    if not lines:
        return "dns-health: n/a"
    parts = [f"{tag}={entry.get('level') or '?'}" for tag, entry in sorted(lines.items())]
    return "dns-health: " + ", ".join(parts)
