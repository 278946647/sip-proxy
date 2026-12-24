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

from sqlalchemy import select

from .awg_util import decrypt_secret, ensure_node_awg_config
from .line_code import encode_line_code
from .models import AwgPeer, ClientDevice, DeviceEgress, Line, Node, SocksProfile
from .reality_util import REALITY_DEFAULT_PORT, REALITY_DEFAULT_SNI, ensure_node_reality_config
from .server_url_util import public_server_urls
from .server_url_util import public_server_urls_for_role
from .platform_url_settings import ROLE_CLIENT, ROLE_NODE


def public_server_url() -> str:
    urls = public_server_urls()
    return urls[0] if urls else "http://127.0.0.1:8181"


async def public_server_url_for(session: Any, role: str = ROLE_CLIENT) -> str:
    urls = await public_server_urls_for_role(session, role)
    return urls[0] if urls else "http://127.0.0.1:8181"


async def build_line_code_payload_async(
    session: Any,
    line: Line,
    node: Node,
) -> dict[str, Any]:
    """Client line code: 按 client 角色选 URL + line binding。"""
    servers = await public_server_urls_for_role(session, ROLE_CLIENT)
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


def build_line_code_payload(line: Line, node: Node) -> dict[str, Any]:
    """同步 legacy 版本：用 legacy env / settings.public_url。"""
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


async def refresh_line_code(
    session: Any,
    line: Line,
    node: Node,
) -> str:
    return encode_line_code(await build_line_code_payload_async(session, line, node))


def line_code_fingerprint(code: str) -> str:
    """Short hash for UI / ops to verify line code changed."""
    return hashlib.sha256(code.encode("utf-8")).hexdigest()[:12]


def encode_platform_bootstrap_code() -> str:
    return encode_line_code(build_platform_bootstrap_payload())


def normalize_routing_scheme(raw: str | None) -> str:
    """平台三档语义：split（规则分流）| global（全局）| direct（直连）。"""
    scheme = (raw or "split").strip().lower()
    return scheme if scheme in ("split", "global", "direct") else "split"


def build_client_disabled_payload(
    device: ClientDevice,
    reason: str = "line_disabled",
) -> dict[str, Any]:
    """Direct-egress mode: keep DNS hijack + SNAT, disable proxy dataplane."""
    scheme = normalize_routing_scheme(device.routing_scheme)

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
    egresses = await build_secondary_egresses(session, device)
    # 缺省字段等价于空数组：无分流出口的老设备 payload 保持不变，避免触发多余重下发。
    if egresses:
        payload["secondary_egresses"] = egresses
    return payload


def secondary_egress_ref(line_id: int) -> str:
    """分流出口在盒子上对应的隧道标识（ADR-0004 D5）。"""
    return f"pline-{line_id}"


async def build_secondary_egresses(
    session: Any,
    device: ClientDevice,
) -> list[dict[str, Any]]:
    """设备的分流出口（role=secondary，已启用）。

    只下发隧道参数；落地出口（SOCKS/直连）由转发节点按线路配置完成。
    iface/mark/table/pref 由盒子分配器决定（ADR-0004 D4），平台不下发。
    """
    rows = (
        await session.execute(
            select(DeviceEgress)
            .where(DeviceEgress.device_id == device.id)
            .where(DeviceEgress.role == "secondary")
            .where(DeviceEgress.is_enabled.is_(True))
            .order_by(DeviceEgress.id)
        )
    ).scalars().all()

    out: list[dict[str, Any]] = []
    for egress in rows:
        line = await session.get(Line, egress.line_id)
        if line is None or not line.is_enabled:
            continue
        if (getattr(line, "transport", None) or "reality").strip().lower() != "awg":
            continue
        node = await session.get(Node, line.node_id)
        if node is None or not (node.public_ip or "").strip():
            continue
        peer = (
            await session.execute(
                select(AwgPeer)
                .where(AwgPeer.line_id == line.id, AwgPeer.status == "active")
                .limit(1)
            )
        ).scalars().first()
        if peer is None:
            continue

        awg = _build_awg_client_block(line, node, peer)
        awg.pop("iface", None)  # 盒子上由分配器赋 awgN
        node_awg = ensure_node_awg_config(
            node.awg_config_json, node.awg_pool_cidr or "10.66.0.0/16"
        )
        out.append(
            {
                "lineId": line.id,
                "platformRef": secondary_egress_ref(line.id),
                "label": egress.label or line.name,
                "transport": "awg",
                "bandwidthMbps": line.bandwidth_mbps,
                "node": {
                    "id": node.id,
                    "name": node.name,
                    "address": (node.public_ip or "").strip(),
                    "port": int(node_awg.get("listenPort") or 51820),
                },
                "awg": awg,
            }
        )
    return out


def _client_dns_block(line: Line) -> dict[str, Any]:
    """盒子侧 DNS：国际主/备与协议跟随线路；国内由盒子本地设置覆盖。"""
    primary = (getattr(line, "dns_intl_primary", None) or "").strip() or "1.1.1.1"
    secondary = (getattr(line, "dns_intl_secondary", None) or "").strip()
    mode = (getattr(line, "dns_intl_mode", None) or "doh").strip().lower()
    if mode not in ("doh", "plain"):
        mode = "doh"
    return {
        "intlServer": primary,
        "intlServerSecondary": secondary or None,
        "intlMode": mode,
        "intlFallback": bool(getattr(line, "dns_intl_fallback", True)),
        "domesticServer": "223.5.5.5",
        "domesticServerSecondary": "119.29.29.29",
    }


def build_client_payload(
    device: ClientDevice,
    line: Line,
    node: Node,
    socks: SocksProfile | None,
    awg_peer: Any | None = None,
) -> dict[str, Any]:
    reality = ensure_node_reality_config(node.reality_config_json)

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

    scheme = normalize_routing_scheme(device.routing_scheme)

    payload: dict[str, Any] = {
        "deviceId": device.id,
        "deviceName": device.name,
        "lineId": line.id,
        "tid": line.tid,
        "dataplaneMode": "proxy",
        "proxyMode": device.proxy_mode or "gateway",
        "routingScheme": scheme,
        "controlPlaneServers": public_server_urls(),
        "node": {
            "id": node.id,
            "name": node.name,
            "address": (node.public_ip or "").strip() or None,
            "port": int(reality.get("listenPort") or REALITY_DEFAULT_PORT),
        },
        "vless": {
            "uuid": line.client_uuid,
            "flow": "xtls-rprx-vision",
            "serverName": (reality.get("serverNames") or [REALITY_DEFAULT_SNI])[0],
            "publicKey": reality.get("publicKey"),
            "shortId": (reality.get("shortIds") or [""])[0],
        },
        "outbound": outbound,
        "bandwidthMbps": line.bandwidth_mbps,
        "dns": _client_dns_block(line),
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
        # ADR-0005 D11：线路若已有 active awg peer（曾切过 awg），reality bundle 也
        # 携带 awg 块，供盒子本地 reality→awg 切换直接拉起 awg0，无需等平台版本 bump。
        # transport=reality 时盒子 gfc-routing 跳过 awg 分支（load_transport != awg
        # 即 return），该块被忽略，对 reality 数据面无副作用。
        if awg_peer:
            payload["awg"] = _build_awg_client_block(line, node, awg_peer)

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
        # 节点隧道内网段（如 10.66.0.1/24）：盒子 gfc-awg.sh 起来后据此自动把
        # 该网段写入主路由表，盒子无需再手工配静态路由。
        "serverInnerIp": str(awg_cfg.get("serverInnerIp") or ""),
        "endpoint": f"{endpoint_host}:{int(awg_cfg.get('listenPort') or 51820)}",
        "privateKey": decrypt_secret(awg_peer.private_key_enc),
        "serverPublicKey": str(awg_cfg.get("serverPublicKey") or ""),
        "presharedKey": decrypt_secret(awg_peer.preshared_key_enc) or None,
        "paramsVersion": int(awg_cfg.get("paramsVersion") or 1),
        "obfuscation": dict(awg_cfg.get("obfuscation") or {}),
        "checksum": str(awg_cfg.get("checksum") or ""),
        "mtu": int(awg_cfg.get("mtu") or 1280),
        "persistentKeepalive": 25,
        # ADR-0007: WSS(wstunnel) 传输回退参数。enabled=false 时盒子保持 raw UDP，
        # 忽略本块；旧盒子不识别未知字段 → 安全降级为 raw UDP。localPort 由盒子本地
        # 分配并持久化（不依赖平台），平台恒下发 null。
        "wstunnel": {
            "enabled": bool(getattr(line, "wstunnel_enabled", False)),
            "nodeHost": endpoint_host,
            "nodePort": 443,
            "pathPrefix": (getattr(line, "wstunnel_path_prefix", None) or ""),
            "sni": (getattr(line, "wstunnel_sni", None) or "www.cloudflare.com"),
            "upstreamPort": int(awg_cfg.get("listenPort") or 51820),
            "localPort": None,
        },
    }


def client_payload_version(payload: dict[str, Any]) -> str:
    raw = json.dumps(payload, ensure_ascii=False, separators=(",", ":"), sort_keys=True)
    return hashlib.sha256(raw.encode()).hexdigest()[:16]
