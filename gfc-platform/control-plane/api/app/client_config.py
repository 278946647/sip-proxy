"""Client device config bundle builder.

Schema contract:
- configSchemaVersion: 顶层字段版本号；盒子 reconcile 据此做 schema 兼容迁移。
  所有 payload（无论 transport）必须显式携带。
- formatVersion: 盒子 reconcile 比对 payload 是否需要全量重建的格式版本。
  同一 formatVersion 内字段新增为向后兼容；变更 formatVersion 表示破坏性升级。
"""
from __future__ import annotations

import hashlib
import json
from typing import Any

# 当前盒子 payload schema 版本（所有 transport 统一）
CLIENT_CONFIG_SCHEMA_VERSION = 3
# 顶层格式版本（盒子 reconcile 比对此字段判断是否需要全量重建）
CLIENT_FORMAT_VERSION = "1.0"

from .awg_util import decrypt_secret, ensure_node_awg_config
from .hy2_util import (
    HY2_DEFAULT_PORT,
    HY2_DEFAULT_SNI,
    brutal_mbps,
    ensure_line_hy2_password,
    ensure_node_hy2_config,
    normalize_live_mode,
)
from .line_code import encode_line_code
from .live_catalog import build_client_live_ip, parse_line_platforms
from .models import ClientDevice, Line, Node, SocksProfile
from .reality_util import REALITY_DEFAULT_PORT, REALITY_DEFAULT_SNI, ensure_node_reality_config
from .server_url_util import public_server_urls


def public_server_url() -> str:
    urls = public_server_urls()
    return urls[0] if urls else "http://127.0.0.1:8181"


def build_line_code_payload(line: Line, node: Node) -> dict[str, Any]:
    """Client line code: control-plane URLs + line binding (one paste after box install)."""
    servers = public_server_urls()
    payload: dict[str, Any] = {
        "v": 2,
        "kind": "line",
        "server": servers[0],
        "lineId": line.id,
        "tid": line.tid,
        "uuid": line.client_uuid,
        "nodeId": node.id,
        "nodeName": node.name,
    }
    if len(servers) > 1:
        payload["serverFallback"] = servers[1]
        payload["servers"] = servers
    return payload


def build_platform_bootstrap_payload() -> dict[str, Any]:
    """Platform-only code: update control-plane URL without changing line binding."""
    servers = public_server_urls()
    payload: dict[str, Any] = {
        "v": 2,
        "kind": "platform",
        "server": servers[0],
    }
    if len(servers) > 1:
        payload["serverFallback"] = servers[1]
        payload["servers"] = servers
    return payload


def refresh_line_code(line: Line, node: Node) -> str:
    return encode_line_code(build_line_code_payload(line, node))


def line_code_fingerprint(code: str) -> str:
    """Short hash for UI / ops to verify line code changed."""
    return hashlib.sha256(code.encode("utf-8")).hexdigest()[:12]


def encode_platform_bootstrap_code() -> str:
    return encode_line_code(build_platform_bootstrap_payload())


def build_client_disabled_payload(
    device: ClientDevice,
    reason: str = "line_disabled",
) -> dict[str, Any]:
    """Direct-egress mode: keep DNS hijack + SNAT, disable proxy dataplane."""
    scheme = (device.routing_scheme or "split").strip().lower()
    if scheme not in ("split", "global"):
        scheme = "split"

    return {
        "formatVersion": CLIENT_FORMAT_VERSION,
        "configSchemaVersion": CLIENT_CONFIG_SCHEMA_VERSION,
        "transport": "reality",
        "deviceId": device.id,
        "deviceName": device.name,
        "lineId": device.line_id,
        "dataplaneMode": "direct",
        "reason": reason,
        "proxyMode": device.proxy_mode or "gateway",
        "routingScheme": scheme,
        "liveMode": "standard",
        "node": {"address": ""},
    }


async def build_client_payload_async(
    device: ClientDevice,
    line: Line,
    node: Node,
    socks: SocksProfile | None,
    session: Any,
    awg_peer: Any | None = None,
) -> dict[str, Any]:
    payload = build_client_payload(device, line, node, socks, awg_peer)
    live_ip = await build_client_live_ip(session, device.line_id or 0, line)
    if live_ip:
        if int(live_ip.get("lineId") or 0) != line.id:
            raise ValueError("V3 live_ip line_id mismatch")
        payload["liveIp"] = live_ip
    payload["livePlatforms"] = parse_line_platforms(line)
    return payload


def build_client_payload(
    device: ClientDevice,
    line: Line,
    node: Node,
    socks: SocksProfile | None,
    awg_peer: Any | None = None,
) -> dict[str, Any]:
    reality = ensure_node_reality_config(node.reality_config_json)
    hy2 = ensure_node_hy2_config(node.hysteria2_config_json)
    live_mode = normalize_live_mode(getattr(line, "live_mode", None))
    hy2_password = ensure_line_hy2_password(getattr(line, "hy2_password", None))
    # Persist generated secrets onto ORM objects when callers flush/commit.
    if getattr(line, "hy2_password", None) != hy2_password:
        line.hy2_password = hy2_password
    try:
        old_hy2 = json.loads(node.hysteria2_config_json or "{}")
    except (json.JSONDecodeError, TypeError):
        old_hy2 = {}
    if not (isinstance(old_hy2, dict) and old_hy2.get("certificate") and old_hy2.get("key")):
        node.hysteria2_config_json = json.dumps(hy2, ensure_ascii=False)

    outbound: dict[str, Any] | None = None
    if socks:
        outbound = {
            "mode": "socks",
            "host": (socks.host or "").strip(),
            "port": socks.port,
            "username": ((socks.username or "").strip() or None),
            "password": ((socks.password or "").strip() or None),
        }
    else:
        outbound = {"mode": "direct"}

    scheme = (device.routing_scheme or "split").strip().lower()
    if scheme not in ("split", "global"):
        scheme = "split"

    brutal_on = bool(getattr(line, "hy2_brutal_enabled", True))
    bw = int(line.bandwidth_mbps or 5)
    hy2_mbps = brutal_mbps(bw, enabled=brutal_on)

    payload: dict[str, Any] = {
        "deviceId": device.id,
        "deviceName": device.name,
        "lineId": line.id,
        "tid": line.tid,
        "dataplaneMode": "proxy",
        "proxyMode": device.proxy_mode or "gateway",
        "routingScheme": scheme,
        "liveMode": live_mode,
        "livePlatforms": parse_line_platforms(line),
        "controlPlaneServers": public_server_urls(),
        "node": {
            "id": node.id,
            "name": node.name,
            "address": (node.public_ip or "").strip() or None,
            "port": int(reality.get("listenPort") or REALITY_DEFAULT_PORT),
            "hy2Port": int(hy2.get("listenPort") or HY2_DEFAULT_PORT),
        },
        "vless": {
            "uuid": line.client_uuid,
            "flow": "xtls-rprx-vision",
            "serverName": (reality.get("serverNames") or [REALITY_DEFAULT_SNI])[0],
            "publicKey": reality.get("publicKey"),
            "shortId": (reality.get("shortIds") or [""])[0],
        },
        "hysteria2": {
            "password": hy2_password,
            "serverName": hy2.get("serverName") or HY2_DEFAULT_SNI,
            "insecure": True,
            "brutal": brutal_on,
            "upMbps": hy2_mbps if brutal_on else bw,
            "downMbps": hy2_mbps if brutal_on else bw,
            "salamander": bool(hy2.get("salamanderEnabled")),
            "salamanderPassword": (hy2.get("salamanderPassword") or "").strip() or None,
        },
        "outbound": outbound,
        "bandwidthMbps": line.bandwidth_mbps,
        "dns": {
            "intlServer": "1.1.1.1",
            "domesticServer": "223.5.5.5",
        },
    }

    transport = (getattr(line, "transport", None) or "reality").strip().lower()
    if transport == "awg":
        if not awg_peer:
            raise ValueError("awg line has no active AwgPeer")
        payload["transport"] = "awg"
        payload["autoSwitch"] = False
        payload["manualSwitchTargets"] = ["reality"]
        # minFirmwareVersion 仅 AWG 下发；reality/GRE 线路不走此字段。
        payload["minFirmwareVersion"] = (
            getattr(line, "min_firmware_version", None) or "2.1.0"
        )
        payload["awg"] = _build_awg_client_block(line, node, awg_peer)
    else:
        # reality/GRE 线路：不设置 minFirmwareVersion（盒子侧可通过 transport 字段判断）
        payload["transport"] = transport if transport in ("reality", "gre") else "reality"

    # 所有 payload 统一显式携带 schema + format version，供盒子 reconcile 比对。
    payload.setdefault("configSchemaVersion", CLIENT_CONFIG_SCHEMA_VERSION)
    payload.setdefault("formatVersion", CLIENT_FORMAT_VERSION)
    return payload


def _build_awg_client_block(line: Line, node: Node, awg_peer: Any) -> dict[str, Any]:
    awg_cfg = ensure_node_awg_config(
        getattr(node, "awg_config_json", None),
        getattr(node, "awg_pool_cidr", None) or "10.66.0.0/16",
    )
    endpoint_host = (node.public_ip or "").strip()
    if not endpoint_host:
        raise ValueError("awg line requires node public_ip")
    return {
        "iface": "awg0",
        "innerIp": awg_peer.inner_ip,
        "endpoint": f"{endpoint_host}:{int(awg_cfg.get('listenPort') or 51820)}",
        "privateKey": decrypt_secret(awg_peer.private_key_enc),
        "serverPublicKey": str(awg_cfg.get("serverPublicKey") or ""),
        "presharedKey": decrypt_secret(awg_peer.preshared_key_enc) or None,
        "paramsVersion": int(awg_cfg.get("paramsVersion") or 1),
        "obfuscation": dict(awg_cfg.get("obfuscation") or {}),
        "checksum": str(awg_cfg.get("checksum") or ""),
        "mtu": int(awg_cfg.get("mtu") or 1280),
        "persistentKeepalive": 25,
    }


def client_payload_version(payload: dict[str, Any]) -> str:
    raw = json.dumps(payload, ensure_ascii=False, separators=(",", ":"), sort_keys=True)
    return hashlib.sha256(raw.encode()).hexdigest()[:16]
