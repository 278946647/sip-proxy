from __future__ import annotations

import asyncio
import csv
import datetime as dt
import io
import json
import re
import secrets
import string
import uuid
from typing import Any

from fastapi import APIRouter, Depends, HTTPException, Query
from fastapi.responses import Response
from sqlalchemy import delete, func, or_, select
from sqlalchemy.ext.asyncio import AsyncSession
from sqlalchemy.orm import selectinload

from .active_alerts import compute_active_alerts
from .alert_handling import (
    alert_dedup_key,
    handling_public,
    load_handlings,
    set_handling,
)
from .alerts import send_test_email
from .auth_deps import get_current_user, require_action, require_admin
from .db import get_session
from .email_settings import (
    _dict_to_config,
    load_smtp_settings,
    normalize_alert_filter,
    save_smtp_settings,
    smtp_to_public,
)
from .platform_secrets import (
    load_security_settings,
    password_change_required,
    save_security_settings,
    security_to_public,
)
from .client_config import (
    encode_platform_bootstrap_code,
    line_code_fingerprint,
    refresh_line_code,
    secondary_egress_ref,
)
from .artifacts import queue_device_upgrade
from .tunnel_health import evaluate_tunnel
from .models import (
    AlertEvent,
    AwgPeer,
    ClientDevice,
    ClientDeviceGroupMember,
    ClientDeviceTombstone,
    DeviceEgress,
    FlowStat,
    Line,
    Node,
    NodeHealthSample,
    ObjectGroup,
    OperationLog,
    PlatformUser,
    RuntimeArtifact,
    SocksProfile,
    TransportSwitchLog,
    VersionRelease,
)
from .awg_util import (
    AwgPoolExhausted,
    allocate_inner_ip,
    encrypt_secret,
    ensure_node_awg_config,
    generate_keypair,
    generate_preshared_key,
    validate_inner_ip,
)
from .reality_util import default_reality_config
from .reverse_ssh import (
    ensure_device_reverse_ports,
    parse_session_targets,
    release_device_reverse_ports,
    session_active,
    session_state,
    sync_authorized_keys,
    tunnel_ready,
)
from .oplog import (
    action_catalog,
    action_meta,
    actions_for_module,
    cleanup_operation_logs,
    get_request_ip,
    high_risk_actions,
    load_operation_log_settings,
    save_operation_log_settings,
)
from .policies import (
    assert_client_device_deletable,
    assert_line_code_refresh_allowed,
    filter_client_device_update,
    filter_line_update,
    filter_node_update,
)
from .permissions import assert_role_action, user_out
from .security import hash_password
from .timeutil import ensure_utc, parse_json_field, seconds_ago, utc_now
from .metrics_util import sanitize_last_metrics
from .node_online import node_is_online
from .node_ports import apply_ingress_ports, node_ingress_ports, validate_ingress_ports
from .node_config import build_node_payload
from .node_health_settings import load_health_thresholds, save_health_thresholds
from .tombstone_settings import force_offline_allowed, load_policy, save_policy
from .node_traffic import build_node_traffic_overview, ensure_billing_defaults
from .schemas import (
    AlertHandleIn,
    AlertOut,
    DeviceEgressIn,
    DeviceEgressOut,
    DeviceEgressPatchIn,
    DashboardOut,
    FlowStatOut,
    LineCreateIn,
    LineDetailOut,
    LineHealthOut,
    LineListItem,
    LineUpdateIn,
    ReapplyAwgIn,
    WstunnelToggleIn,
    NodeTrafficBillingIn,
    NodeTrafficOverviewOut,
    NodeHealthSampleOut,
    NodeHealthThresholdsIn,
    NodeUpdateIn,
    NodeVpnConfigIn,
    OperationLogOut,
    PaginatedOperationLogs,
    OperationLogStats,
    OperationLogSettingsIn,
    ClientDeviceBatchIn,
    ClientDeviceBatchResult,
    ClientDeviceDetailOut,
    ClientDeviceListItem,
    ClientDeviceReclaimIn,
    ClientDeviceTombstoneOut,
    ClientDeviceTombstonePurgeIn,
    ClientDeviceUpdateIn,
    TombstonePolicyIn,
    TombstonePolicyOut,
    ClientDeviceUpgradeIn,
    PaginatedLines,
    PaginatedClientDevices,
    ReverseSSHPortsOut,
    ReverseSSHSessionIn,
    ReverseSSHSessionOut,
    SocksProfileIn,
    SocksProfileOut,
    SocksProfileUpdate,
    EmailSettingsIn,
    SecuritySettingsIn,
    StaticRouteIn,
    TransportSwitchIn,
    TransportSwitchOut,
    TransportVerifyIn,
    UserIn,
    UserBatchIn,
    UserOut,
    UserUpdateIn,
    VpnPkiIssueIn,
    VpnStaticKeyIssueIn,
)
from .settings import settings
from .socks_parse import format_socks_address, parse_socks_address
from .socks_probe import probe_socks, socks_profile_fields
from .tunnel_pool import (
    TUNNEL_POOL,
    allocate_tunnel_network,
    normalize_tunnel_network,
    parse_tunnel_network,
    tunnel_conflicts,
)
from .vpn_pki import PkiError, generate_static_key, issue_client_cert, pki_status
from .vyos_template import render_vyos_openvpn_server

router = APIRouter(prefix="/admin", tags=["admin"], dependencies=[Depends(get_current_user)])

# 已认领墓碑保留天数（历史记录，超期自动清理）
TOMBSTONE_RETENTION_DAYS = 90


def _sanitize_tid_label(raw: str) -> str:
    """Keep TID-safe characters from user-provided line name."""
    s = (raw or "").strip()
    s = re.sub(r"\s+", "-", s)
    s = re.sub(r"[^A-Za-z0-9._-]+", "", s)
    s = s.strip("-._")
    return s[:48]


def _gen_tid(name: str | None = None) -> str:
    """TID-{YYYYMMDD}-{label}. Label from name when provided, else random."""
    day = dt.datetime.now(dt.timezone(dt.timedelta(hours=8))).strftime("%Y%m%d")
    label = _sanitize_tid_label(name or "")
    if label:
        return f"TID-{day}-{label}"
    suffix = "".join(secrets.choice(string.ascii_letters + string.digits) for _ in range(6))
    return f"TID-{day}-{suffix}"


async def _unique_tid(session: AsyncSession, base: str) -> str:
    tid = base
    for _ in range(12):
        exists = (
            await session.execute(select(Line.id).where(Line.tid == tid).limit(1))
        ).scalar_one_or_none()
        if exists is None:
            return tid
        tid = f"{base}-{secrets.token_hex(2)}"
    return f"{base}-{secrets.token_hex(3)}"


def _line_code_response(line: Line, code: str) -> dict[str, str]:
    return {
        "line_code_b32": code,
        "client_uuid": line.client_uuid or "",
        "tid": line.tid,
        "line_id": str(line.id),
        "fingerprint": line_code_fingerprint(code),
    }


async def _sync_line_code(
    session: AsyncSession,
    line: Line,
    node: Node,
    *,
    commit: bool = True,
) -> str:
    """Re-encode line code from current DB fields; persist when stale."""
    code = await refresh_line_code(session, line, node)
    if code != (line.line_code_b32 or ""):
        line.line_code_b32 = code
        session.add(line)
        if commit:
            await session.commit()
    return code


async def _log_op(
    session: AsyncSession,
    username: Any,
    action: str,
    target: str,
    detail: str | None = None,
) -> None:
    # 兼容历史调用点：部分 handler 直接传入 PlatformUser 对象而非 username 字符串，
    # 这里统一提取 .username，避免操作日志 username 字段被序列化成整个用户 JSON（B-7）。
    uname = getattr(username, "username", None) or username
    session.add(
        OperationLog(
            username=uname,
            action=action,
            target=target,
            detail=detail,
            source_ip=get_request_ip(),
            result="success",
        )
    )


async def _awg_peers_for_node(
    session: AsyncSession, node_id: int
) -> list[AwgPeer]:
    rows = await session.execute(
        select(AwgPeer).where(AwgPeer.node_id == node_id)
    )
    return list(rows.scalars().all())


async def _awg_peer_for_line(
    session: AsyncSession, line_id: int
) -> AwgPeer | None:
    row = await session.execute(
        select(AwgPeer).where(AwgPeer.line_id == line_id).limit(1)
    )
    return row.scalars().first()


def _line_health_status(line: Line, node: Node | None) -> str:
    """Display-only health; never used to change transport."""
    return evaluate_tunnel(line, node, line.client_device).status


def _transport_snapshot(line: Line) -> dict[str, Any]:
    return {
        "line_id": line.id,
        "tid": line.tid,
        "name": line.name,
        "node_id": line.node_id,
        "transport": getattr(line, "transport", None) or "reality",
        "transport_override": getattr(line, "transport_override", None),
        "awg_inner_ip": getattr(line, "awg_inner_ip", None),
        "awg_params_version": getattr(line, "awg_params_version", None),
        "min_firmware_version": getattr(line, "min_firmware_version", None),
    }


def _vpn_summary(vpn_raw: str | None) -> dict[str, Any] | None:
    if not vpn_raw:
        return None
    try:
        vpn = json.loads(vpn_raw)
    except json.JSONDecodeError:
        return None
    if not isinstance(vpn, dict):
        return None
    return {
        "enabled": vpn.get("enabled", True),
        "remote": vpn.get("remote"),
        "port": vpn.get("port", 1194),
        "proto": vpn.get("proto", "udp"),
        "dev": vpn.get("dev", "tun0"),
        "remoteNetworks": vpn.get("remote_networks") or [],
        "tunnelNetwork": vpn.get("tunnel_network"),
        "autoStaticRoutes": vpn.get("auto_static_routes", True),
        "authMode": vpn.get("auth_mode") or "pki",
        "hasCerts": bool(vpn.get("ca") and vpn.get("cert") and vpn.get("key")),
        "hasStaticKey": bool((vpn.get("static_key") or "").strip()),
    }


async def _gather_reserved_networks(
    session: AsyncSession,
    *,
    exclude_node_id: int | None = None,
) -> list[str]:
    """CIDRs that tunnel /30 allocations must not overlap."""
    reserved: list[str] = []
    seen: set[str] = set()

    def add(cidr: str | None) -> None:
        norm = normalize_tunnel_network(cidr) if cidr and "/" in cidr else (cidr or "").strip()
        if not norm or norm in seen:
            return
        seen.add(norm)
        reserved.append(norm)

    nodes = (await session.execute(select(Node))).scalars().all()
    for node in nodes:
        if exclude_node_id is not None and node.id == exclude_node_id:
            continue
        vpn = parse_json_field(node.vpn_config_json)
        if isinstance(vpn, dict):
            add(vpn.get("tunnel_network"))
            for c in vpn.get("remote_networks") or []:
                add(str(c))
        for route in _parse_static_routes_json(node.static_routes_json):
            add(route.get("prefix"))

    lines = (await session.execute(select(Line))).scalars().all()
    for line in lines:
        for c in (line.source_cidrs or "").split(","):
            add(c.strip())

    return reserved


def _resolve_tunnel_network(
    requested: str | None,
    reserved: list[str],
) -> str:
    tunnel = (requested or "").strip()
    if not tunnel:
        return allocate_tunnel_network(reserved)
    reason = tunnel_conflicts(tunnel, reserved)
    if reason:
        raise HTTPException(400, f"隧道网段冲突: {reason}")
    norm = normalize_tunnel_network(tunnel)
    if not norm:
        raise HTTPException(400, "无效的隧道网段 CIDR")
    return norm


def _parse_static_routes_json(raw: str | None) -> list[dict[str, Any]]:
    if not raw:
        return []
    try:
        data = json.loads(raw)
        return data if isinstance(data, list) else []
    except json.JSONDecodeError:
        return []


def _socks_to_out(sp: SocksProfile, *, line_binding_count: int = 0) -> SocksProfileOut:
    return SocksProfileOut(
        id=sp.id,
        name=sp.name,
        host=sp.host,
        port=sp.port,
        username=sp.username,
        password=sp.password,
        country=sp.country,
        channel=sp.channel,
        remark=sp.remark,
        address_display=format_socks_address(sp.host, sp.port, sp.username, sp.password),
        is_healthy=sp.is_healthy,
        last_probe_at=sp.last_probe_at,
        last_probe_ms=sp.last_probe_ms,
        last_exit_ip=sp.last_exit_ip,
        line_binding_count=line_binding_count,
        created_at=sp.created_at,
    )


async def _socks_line_binding_counts(session: AsyncSession) -> dict[int, int]:
    rows = (
        await session.execute(
            select(Line.socks_profile_id, func.count(Line.id))
            .where(Line.socks_profile_id.isnot(None))
            .group_by(Line.socks_profile_id)
        )
    ).all()
    return {int(sid): int(cnt) for sid, cnt in rows if sid is not None}


def parse_line_labels(line: Line) -> list[str]:
    raw = getattr(line, "labels_json", None)
    if not raw:
        return []
    try:
        data = json.loads(raw)
    except (json.JSONDecodeError, TypeError):
        return []
    if not isinstance(data, list):
        return []
    out: list[str] = []
    seen: set[str] = set()
    for item in data:
        label = str(item).strip()
        if label and label not in seen:
            seen.add(label)
            out.append(label)
    return out


def normalize_line_labels(labels: list[str] | None) -> str | None:
    if labels is None:
        return None
    out: list[str] = []
    seen: set[str] = set()
    for item in labels:
        label = str(item).strip()[:32]
        if label and label not in seen:
            seen.add(label)
            out.append(label)
        if len(out) >= 20:
            break
    return json.dumps(out, ensure_ascii=False) if out else None


async def _egress_occupancy_map(
    session: AsyncSession, line_ids: list[int]
) -> dict[int, dict[str, Any]]:
    """统计给定线路被哪些设备当作分流出口（device_egress）占用。

    只统计 is_enabled=True 的出口（orphan 的会被盒子清理，不计入有效占用）。
    device_egress.line_id 有唯一约束，故每条线路最多一个占用者。
    用于线路列表/详情展示，避免把已被出口占用的线路误显示为「未绑定」。
    """
    if not line_ids:
        return {}
    stmt = (
        select(DeviceEgress.line_id, DeviceEgress.role, ClientDevice.id, ClientDevice.name)
        .join(ClientDevice, ClientDevice.id == DeviceEgress.device_id)
        .where(DeviceEgress.line_id.in_(line_ids))
        .where(DeviceEgress.is_enabled.is_(True))
    )
    out: dict[int, dict[str, Any]] = {}
    for row in (await session.execute(stmt)).all():
        out[row.line_id] = {"device_id": row.id, "device_name": row.name, "role": row.role}
    return out


def _line_to_list_item(line: Line, egress: dict | None = None) -> LineListItem:
    device = line.client_device
    # ADR-0005 / AC-11：把盒子心跳上报的主出口 actual 透出给前端，用于展示
    # 平台选择与盒子实际是否一致（盒子值为 awg/vless，前端再映射到 reality）。
    box_egress_actual: str | None = None
    if device is not None and device.last_metrics_json:
        parsed = parse_json_field(device.last_metrics_json)
        if isinstance(parsed, dict):
            egress = parsed.get("egress")
            if isinstance(egress, dict):
                v = egress.get("actual")
                if isinstance(v, str) and v.strip():
                    box_egress_actual = v.strip()
    return LineListItem(
        id=line.id,
        tid=line.tid or f"TID-legacy-{line.id}",
        name=line.name,
        node_id=line.node_id,
        node_name=line.node.name if line.node else "",
        country=line.country,
        bandwidth_mbps=line.bandwidth_mbps,
        labels=parse_line_labels(line),
        remark=line.remark,
        is_enabled=line.is_enabled,
        status=line.status,
        created_at=line.created_at,
        socks_profile_id=line.socks_profile_id,
        socks_name=line.socks_profile.name if line.socks_profile else None,
        line_type=line.line_type or "client",
        client_device_id=device.id if device else None,
        client_device_name=device.name if device else None,
        egress_device_id=egress.get("device_id") if egress else None,
        egress_device_name=egress.get("device_name") if egress else None,
        egress_role=egress.get("role") if egress else None,
        transport=getattr(line, "transport", None) or "reality",
        awg_inner_ip=getattr(line, "awg_inner_ip", None),
        awg_params_version=getattr(line, "awg_params_version", None),
        wstunnel_enabled=bool(getattr(line, "wstunnel_enabled", False)),
        health_status=_line_health_status(line, line.node if line.node else None),
        transport_updated_by=getattr(line, "transport_updated_by", None),
        transport_updated_at=getattr(line, "transport_updated_at", None),
        device_egress_actual=box_egress_actual,
    )


@router.get("/dashboard", response_model=DashboardOut)
async def dashboard(session: AsyncSession = Depends(get_session)) -> DashboardOut:
    now = utc_now()
    offline_threshold = now - dt.timedelta(seconds=settings.node_offline_threshold_seconds)

    nodes = (await session.execute(select(Node))).scalars().all()
    node_online = sum(
        1
        for n in nodes
        if (seen := ensure_utc(n.last_seen_at)) is not None and seen >= offline_threshold
    )

    lines = (await session.execute(select(Line))).scalars().all()
    line_active = sum(1 for l in lines if l.is_enabled)

    socks_rows = (await session.execute(select(SocksProfile))).scalars().all()
    socks_total = len(socks_rows)
    socks_online = sum(1 for s in socks_rows if s.is_healthy)
    socks_offline = socks_total - socks_online

    active = await compute_active_alerts(session)
    alert_open = len(active)
    socks_alert_open = sum(1 for a in active if str(a["type"]).startswith("socks_down_"))

    return DashboardOut(
        node_total=len(nodes),
        node_online=node_online,
        line_total=len(lines),
        line_active=line_active,
        socks_total=socks_total,
        socks_online=socks_online,
        socks_offline=socks_offline,
        alert_open=alert_open,
        socks_alert_open=socks_alert_open,
    )


@router.get("/nodes")
async def list_nodes(session: AsyncSession = Depends(get_session)) -> list[dict[str, Any]]:
    rows = (await session.execute(select(Node).order_by(Node.id.desc()))).scalars().all()
    out: list[dict[str, Any]] = []
    for n in rows:
        seen = ensure_utc(n.last_seen_at)
        created = ensure_utc(n.created_at)
        ago = seconds_ago(n.last_seen_at)
        online = ago is not None and ago < settings.node_offline_threshold_seconds
        # 激活时会把 last_seen_at 初始化成当前时间；只有之后真正收到心跳才会继续前进。
        # 用 5s 容差区分「仅激活」与「已上报心跳」，供前端安装向导判断进度。
        heartbeat_seen = bool(
            seen and created and seen > created + dt.timedelta(seconds=5)
        )
        traffic = await build_node_traffic_overview(session, n)
        ports = node_ingress_ports(n)
        out.append(
            {
                "id": n.id,
                "nodeKey": n.node_key,
                "name": n.name,
                "displayName": f"{n.name} (#{n.id})",
                "region": n.region,
                "country": n.country or n.region,
                "publicIp": n.public_ip,
                "egressOk": n.egress_ok,
                "egressReason": n.egress_reason,
                "egressCheckedAt": (
                    ensure_utc(n.egress_checked_at).isoformat()
                    if n.egress_checked_at
                    else None
                ),
                "isActive": n.is_active,
                "online": online,
                "heartbeatSeen": heartbeat_seen,
                "lastSeenAt": seen.isoformat() if seen else None,
                "currentConfigVersion": n.current_config_version,
                "connectMode": n.connect_mode,
                "vpnSummary": _vpn_summary(n.vpn_config_json),
                "agentVersion": n.agent_version,
                "vlessListenPort": ports["vless_listen_port"],
                "awgListenPort": ports["awg_listen_port"],
                "lastMetrics": sanitize_last_metrics(
                    parse_json_field(n.last_metrics_json),
                    connect_mode=n.connect_mode,
                ),
                "staticRoutes": _parse_static_routes_json(n.static_routes_json),
                "createdAt": ensure_utc(n.created_at).isoformat() if n.created_at else None,
                "monthlyQuotaGb": traffic["monthly_quota_gb"],
                "quotaUsedPercent": traffic["quota_used_percent"],
            }
        )
    await session.commit()
    return out


@router.get("/nodes/{node_id}")
async def get_node(node_id: int, session: AsyncSession = Depends(get_session)) -> dict[str, Any]:
    n = await session.get(Node, node_id)
    if not n:
        raise HTTPException(404, "node not found")
    seen = ensure_utc(n.last_seen_at)
    ports = node_ingress_ports(n)
    return {
        "id": n.id,
        "nodeKey": n.node_key,
        "name": n.name,
        "region": n.region,
        "country": n.country,
        "publicIp": n.public_ip,
        "isActive": n.is_active,
        "vless_listen_port": ports["vless_listen_port"],
        "awg_listen_port": ports["awg_listen_port"],
        "connectMode": n.connect_mode,
        "vpnConfig": parse_json_field(n.vpn_config_json),
        "agentVersion": n.agent_version,
        "lastMetrics": sanitize_last_metrics(
            parse_json_field(n.last_metrics_json),
            connect_mode=n.connect_mode,
        ),
        "currentConfigVersion": n.current_config_version,
        "lastSeenAt": seen.isoformat() if seen else None,
        "staticRoutes": _parse_static_routes_json(n.static_routes_json),
    }


@router.put("/nodes/{node_id}/routes", dependencies=[Depends(require_action("write_critical"))])
async def set_node_routes(
    node_id: int,
    body: list[StaticRouteIn],
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> dict[str, Any]:
    n = await session.get(Node, node_id)
    if not n:
        raise HTTPException(404, "node not found")
    n.static_routes_json = json.dumps(
        [r.model_dump() for r in body], ensure_ascii=False
    )
    n.current_config_version = None
    session.add(n)
    await _log_op(session, operator, "set_node_routes", n.name, f"count={len(body)}")
    await session.commit()
    return await get_node(node_id, session)


@router.delete("/nodes/{node_id}", dependencies=[Depends(require_action("delete"))])
async def delete_node(
    node_id: int,
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> dict[str, bool]:
    n = await session.get(Node, node_id)
    if not n:
        raise HTTPException(404, "node not found")
    line = (
        await session.execute(select(Line).where(Line.node_id == node_id).limit(1))
    ).scalars().first()
    if line:
        raise HTTPException(
            400,
            f"节点仍绑定线路 {line.tid}，请先删除或改绑线路",
        )
    await _log_op(session, operator, "delete_node", n.name, f"id={node_id}")
    await session.delete(n)
    await session.commit()
    return {"ok": True}


@router.patch("/nodes/{node_id}", dependencies=[Depends(require_action("write_safe"))])
async def update_node(
    node_id: int,
    body: NodeUpdateIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    n = await session.get(Node, node_id)
    if not n:
        raise HTTPException(404, "node not found")
    body = filter_node_update(operator.role, body)
    data = body.model_dump(exclude_unset=True)
    port_changes: list[str] = []
    if "vless_listen_port" in data or "awg_listen_port" in data:
        vless = data.pop("vless_listen_port", None)
        awg = data.pop("awg_listen_port", None)
        err = validate_ingress_ports(vless, awg, n)
        if err:
            raise HTTPException(400, err)
        port_changes = apply_ingress_ports(n, vless, awg)
        if port_changes:
            n.current_config_version = None
    if "vpn_config" in data:
        vpn = data.pop("vpn_config")
        n.vpn_config_json = json.dumps(vpn, ensure_ascii=False) if vpn else None
        if vpn and body.connect_mode is None:
            n.connect_mode = "openvpn"
        n.current_config_version = None
    if "static_routes" in data:
        routes = data.pop("static_routes")
        n.static_routes_json = (
            json.dumps(routes, ensure_ascii=False) if routes is not None else None
        )
        n.current_config_version = None
    if "connect_mode" in data:
        n.current_config_version = None
    for k, v in data.items():
        setattr(n, k, v)
    session.add(n)
    await _log_op(
        session,
        operator.username,
        "update_node",
        n.name,
        "；".join(port_changes) if port_changes else None,
    )
    await session.commit()
    return await get_node(node_id, session)


@router.get("/nodes/{node_id}/vpn/tunnel-suggest")
async def suggest_node_vpn_tunnel(
    node_id: int,
    session: AsyncSession = Depends(get_session),
) -> dict[str, Any]:
    n = await session.get(Node, node_id)
    if not n:
        raise HTTPException(404, "node not found")
    reserved = await _gather_reserved_networks(session, exclude_node_id=node_id)
    tunnel = allocate_tunnel_network(reserved)
    vyos_ip, node_ip = parse_tunnel_network(tunnel)
    return {
        "tunnelNetwork": tunnel,
        "vyosTunnelIp": vyos_ip,
        "nodeTunnelIp": node_ip,
        "pool": str(TUNNEL_POOL),
        "reservedCount": len(reserved),
    }


@router.put("/nodes/{node_id}/vpn", dependencies=[Depends(require_action("write_critical"))])
async def set_node_vpn(
    node_id: int,
    body: NodeVpnConfigIn,
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> dict[str, Any]:
    n = await session.get(Node, node_id)
    if not n:
        raise HTTPException(404, "node not found")
    reserved = await _gather_reserved_networks(session, exclude_node_id=node_id)
    vpn_data = body.model_dump()
    vpn_data["tunnel_network"] = _resolve_tunnel_network(
        vpn_data.get("tunnel_network"),
        reserved,
    )
    n.connect_mode = "openvpn"
    n.vpn_config_json = json.dumps(vpn_data, ensure_ascii=False)
    n.current_config_version = None
    session.add(n)
    await _log_op(session, operator, "set_node_vpn", n.name)
    await session.commit()
    return await get_node(node_id, session)


@router.delete("/nodes/{node_id}/vpn", dependencies=[Depends(require_action("write_critical"))])
async def clear_node_vpn(
    node_id: int,
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> dict[str, Any]:
    n = await session.get(Node, node_id)
    if not n:
        raise HTTPException(404, "node not found")
    n.vpn_config_json = None
    n.connect_mode = "ethernet"
    n.current_config_version = None
    session.add(n)
    await _log_op(session, operator, "clear_node_vpn", n.name)
    await session.commit()
    return await get_node(node_id, session)


@router.get("/nodes/{node_id}/vpn/vyos")
async def export_vyos_vpn_config(
    node_id: int,
    session: AsyncSession = Depends(get_session),
) -> dict[str, str]:
    n = await session.get(Node, node_id)
    if not n:
        raise HTTPException(404, "node not found")
    vpn = parse_json_field(n.vpn_config_json)
    if not vpn:
        raise HTTPException(400, "节点未配置 OpenVPN")
    lines = (await session.execute(select(Line).where(Line.node_id == node.id))).scalars().all()
    line_cidrs: list[str] = []
    for line in lines:
        if not line.is_enabled:
            continue
        line_cidrs.extend(c.strip() for c in line.source_cidrs.split(",") if c.strip())
    text = render_vyos_openvpn_server(
        node_name=n.name,
        node_public_ip=n.public_ip,
        vpn=vpn,
        line_cidrs=line_cidrs,
    )
    return {"config": text}


@router.get("/vpn/pki/status")
async def vpn_pki_status() -> dict[str, Any]:
    from pathlib import Path

    return pki_status(Path(settings.pki_dir))


@router.post("/nodes/{node_id}/vpn/pki", dependencies=[Depends(require_action("write_critical"))])
async def issue_node_vpn_pki(
    node_id: int,
    body: VpnPkiIssueIn,
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> dict[str, Any]:
    from pathlib import Path

    n = await session.get(Node, node_id)
    if not n:
        raise HTTPException(404, "node not found")
    cn = (body.common_name or f"gfc-node-{n.id}").strip()
    try:
        material = issue_client_cert(Path(settings.pki_dir), cn)
    except PkiError as e:
        raise HTTPException(400, str(e)) from e

    result: dict[str, Any] = {
        "commonName": cn,
        "caReady": True,
        "saved": False,
    }
    if body.save:
        reserved = await _gather_reserved_networks(session, exclude_node_id=node_id)
        existing = parse_json_field(n.vpn_config_json) or {}
        if not (existing.get("tunnel_network") or "").strip():
            existing["tunnel_network"] = allocate_tunnel_network(reserved)
        existing.update(
            {
                "auth_mode": "pki",
                "ca": material["ca"],
                "cert": material["cert"],
                "key": material["key"],
                "enabled": existing.get("enabled", True),
            }
        )
        n.vpn_config_json = json.dumps(existing, ensure_ascii=False)
        n.connect_mode = "openvpn"
        n.current_config_version = None
        session.add(n)
        await _log_op(session, operator, "issue_node_vpn_pki", n.name, cn)
        await session.commit()
        result["saved"] = True
        result["node"] = await get_node(node_id, session)
    else:
        result["ca"] = material["ca"]
        result["cert"] = material["cert"]
        result["key"] = material["key"]
    return result


@router.post("/nodes/{node_id}/vpn/static-key", dependencies=[Depends(require_action("write_critical"))])
async def issue_node_vpn_static_key(
    node_id: int,
    body: VpnStaticKeyIssueIn,
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> dict[str, Any]:
    n = await session.get(Node, node_id)
    if not n:
        raise HTTPException(404, "node not found")

    material = generate_static_key()
    result: dict[str, Any] = {"saved": False}
    if body.save:
        reserved = await _gather_reserved_networks(session, exclude_node_id=node_id)
        existing = parse_json_field(n.vpn_config_json) or {}
        if not (existing.get("tunnel_network") or "").strip():
            existing["tunnel_network"] = allocate_tunnel_network(reserved)
        existing.update(
            {
                "auth_mode": "static_key",
                "static_key": material,
                "enabled": existing.get("enabled", True),
            }
        )
        n.vpn_config_json = json.dumps(existing, ensure_ascii=False)
        n.connect_mode = "openvpn"
        n.current_config_version = None
        session.add(n)
        await _log_op(session, operator, "issue_node_vpn_static_key", n.name)
        await session.commit()
        result["saved"] = True
        result["node"] = await get_node(node_id, session)
    else:
        result["static_key"] = material
    return result


@router.get("/nodes/{node_id}/config-preview")
async def preview_node_config(
    node_id: int,
    session: AsyncSession = Depends(get_session),
) -> dict[str, Any]:
    """Preview effective config bundle (incl. auto static routes) before node pull."""
    n = await session.get(Node, node_id)
    if not n:
        raise HTTPException(404, "node not found")
    lines = (await session.execute(select(Line).where(Line.node_id == node.id))).scalars().all()
    socks = (await session.execute(select(SocksProfile))).scalars().all()
    socks_by_id = {s.id: s for s in socks}
    peers = await _awg_peers_for_node(session, n.id)
    payload = build_node_payload(n, lines, socks_by_id, awg_peers=peers)
    return {"payload": payload}


@router.get("/lines", response_model=PaginatedLines)
async def list_lines(
    session: AsyncSession = Depends(get_session),
    node_id: int | None = None,
    country: str | None = None,
    status: str | None = None,
    is_enabled: bool | None = None,
    bandwidth_mbps: int | None = None,
    line_type: str | None = None,
    search: str | None = None,
    page: int = Query(1, ge=1),
    page_size: int = Query(50, ge=1, le=200),
) -> PaginatedLines:
    stmt = select(Line).options(
        selectinload(Line.node),
        selectinload(Line.socks_profile),
        selectinload(Line.client_device),
    )

    if node_id:
        stmt = stmt.where(Line.node_id == node_id)
    if country:
        stmt = stmt.where(Line.country == country)
    if status:
        stmt = stmt.where(Line.status == status)
    if is_enabled is not None:
        stmt = stmt.where(Line.is_enabled == is_enabled)
    if bandwidth_mbps:
        stmt = stmt.where(Line.bandwidth_mbps == bandwidth_mbps)
    if line_type:
        stmt = stmt.where(Line.line_type == line_type)
    if search:
        q = f"%{search}%"
        stmt = stmt.where(
            or_(
                Line.tid.ilike(q),
                Line.name.ilike(q),
                Line.remark.ilike(q),
                Line.labels_json.ilike(q),
            )
        )

    count_base = select(func.count(Line.id))
    if node_id:
        count_base = count_base.where(Line.node_id == node_id)
    if country:
        count_base = count_base.where(Line.country == country)
    if status:
        count_base = count_base.where(Line.status == status)
    if is_enabled is not None:
        count_base = count_base.where(Line.is_enabled == is_enabled)
    if bandwidth_mbps:
        count_base = count_base.where(Line.bandwidth_mbps == bandwidth_mbps)
    if line_type:
        count_base = count_base.where(Line.line_type == line_type)
    if search:
        q = f"%{search}%"
        count_base = count_base.where(
            or_(
                Line.tid.ilike(q),
                Line.name.ilike(q),
                Line.remark.ilike(q),
                Line.labels_json.ilike(q),
            )
        )
    total = (await session.execute(count_base)).scalar_one()

    stmt = stmt.order_by(Line.id.desc()).offset((page - 1) * page_size).limit(page_size)
    rows = (await session.execute(stmt)).scalars().all()
    egress_map = await _egress_occupancy_map(session, [r.id for r in rows])

    return PaginatedLines(
        total=total, items=[_line_to_list_item(r, egress_map.get(r.id)) for r in rows]
    )


@router.get("/lines/{line_id}", response_model=LineDetailOut)
async def get_line(line_id: int, session: AsyncSession = Depends(get_session)) -> LineDetailOut:
    stmt = (
        select(Line)
        .where(Line.id == line_id)
        .options(
            selectinload(Line.node),
            selectinload(Line.socks_profile),
            selectinload(Line.client_device),
        )
    )
    line = (await session.execute(stmt)).scalars().first()
    if not line:
        raise HTTPException(404, "line not found")

    sp = line.socks_profile
    node = line.node
    if (line.line_type or "client") == "client" and node:
        await _sync_line_code(session, line, node)
    peer = await _awg_peer_for_line(session, line.id)
    egress_map = await _egress_occupancy_map(session, [line.id])
    base = _line_to_list_item(line, egress_map.get(line.id))
    return LineDetailOut(
        **base.model_dump(),
        source_cidrs=[c.strip() for c in line.source_cidrs.split(",") if c.strip()],
        socks_remark=line.socks_remark,
        created_by=line.created_by,
        socks_host=sp.host if sp else None,
        socks_port=sp.port if sp else None,
        socks_username=sp.username if sp else None,
        socks_password=sp.password if sp else None,
        current_config_version=node.current_config_version if node else None,
        client_uuid=line.client_uuid,
        line_code_b32=line.line_code_b32,
        flow_stats_enabled=line.flow_stats_enabled,
        socks_udp_over_tcp=line.socks_udp_over_tcp,
        awg_public_key=peer.public_key if peer else None,
        min_firmware_version=getattr(line, "min_firmware_version", None),
        # transport_updated_at / transport_updated_by / device_egress_actual 已由 base.model_dump()
        # （_line_to_list_item 构造）带入，此处勿重复传，否则 Python 报 duplicate keyword argument。
        dns_intl_primary=getattr(line, "dns_intl_primary", None) or "1.1.1.1",
        dns_intl_secondary=getattr(line, "dns_intl_secondary", None) or "",
        dns_intl_mode=getattr(line, "dns_intl_mode", None) or "doh",
        dns_intl_fallback=bool(getattr(line, "dns_intl_fallback", True)),
        dns_updated_at=getattr(line, "dns_updated_at", None),
        dns_updated_by=getattr(line, "dns_updated_by", None),
    )


@router.post("/lines", response_model=LineDetailOut, dependencies=[Depends(require_action("write_safe"))])
async def create_line(
    body: LineCreateIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> LineDetailOut:
    node = await session.get(Node, body.node_id)
    if not node:
        raise HTTPException(400, "node not found")
    sp = None
    if body.socks_profile_id is not None:
        sp = await session.get(SocksProfile, body.socks_profile_id)
        if not sp:
            raise HTTPException(400, "socks profile not found")

    line_type = body.line_type or "client"
    if line_type == "forward" and not body.source_cidrs:
        raise HTTPException(400, "forward line requires source_cidrs")
    if line_type == "forward" and body.socks_profile_id is None:
        raise HTTPException(400, "forward line requires socks profile")
    # 骨干源 IP 线路依赖 VyOS 侧把流量路由到节点，只有 OpenVPN 接入骨干的节点才具备该链路。
    if line_type == "forward" and (node.connect_mode or "ethernet") != "openvpn":
        raise HTTPException(400, "骨干源 IP 线路只能绑定 OpenVPN 接入的节点")

    transport = (body.transport or "reality").strip().lower()
    if transport not in ("reality", "awg"):
        raise HTTPException(400, "transport 只接受 reality / awg")
    # AWG 仅适用于客户端线路；转发线路(VyOS 源 IP) 仍走 reality。
    if transport == "awg" and line_type != "client":
        transport = "reality"
    awg_cfg: dict[str, Any] | None = None
    if transport == "awg":
        awg_cfg = ensure_node_awg_config(
            node.awg_config_json, node.awg_pool_cidr or "10.66.0.0/16"
        )
        node.awg_config_json = json.dumps(awg_cfg, ensure_ascii=False)
        node.awg_capable = True
        session.add(node)

    tid = await _unique_tid(session, _gen_tid(body.name))
    name = (body.name or "").strip() or tid
    client_uuid = str(uuid.uuid4()) if line_type == "client" else None

    if line_type == "client" and not node.reality_config_json:
        node.reality_config_json = json.dumps(default_reality_config(), ensure_ascii=False)
        session.add(node)
    line = Line(
        tid=tid,
        name=name,
        source_cidrs=",".join(body.source_cidrs),
        node_id=body.node_id,
        socks_profile_id=body.socks_profile_id,
        line_type=line_type,
        client_uuid=client_uuid,
        country=body.country or (node.country or node.region),
        bandwidth_mbps=body.bandwidth_mbps,
        labels_json=normalize_line_labels(body.labels),
        remark=body.remark,
        socks_remark=body.socks_remark,
        status="active",
        is_enabled=True,
        created_by=operator.username,
        transport=transport,
        min_firmware_version=body.min_firmware_version
        or ("2.2.0" if transport == "awg" else None),
        dns_intl_primary=(body.dns_intl_primary or "1.1.1.1").strip(),
        dns_intl_secondary=(body.dns_intl_secondary or "").strip(),
        dns_intl_mode=body.dns_intl_mode or "doh",
        dns_intl_fallback=bool(body.dns_intl_fallback),
    )
    session.add(line)
    await session.flush()
    if transport == "awg":
        assert awg_cfg is not None
        peer_rows = await _awg_peers_for_node(session, node.id)
        used = [p.inner_ip for p in peer_rows if (p.status or "active") != "revoked"]
        try:
            if body.awg_inner_ip:
                inner_ip = validate_inner_ip(body.awg_inner_ip)
                if inner_ip in used:
                    raise HTTPException(400, f"awg_inner_ip 已被占用: {inner_ip}")
            else:
                inner_ip = allocate_inner_ip(
                    node.awg_pool_cidr or "10.66.0.0/16",
                    used,
                    server_inner_ip=str(awg_cfg.get("serverInnerIp") or "").split("/")[0],
                )
        except AwgPoolExhausted as exc:
            raise HTTPException(400, str(exc)) from exc
        except ValueError as exc:
            raise HTTPException(400, str(exc)) from exc
        private_key, public_key = generate_keypair()
        session.add(
            AwgPeer(
                line_id=line.id,
                node_id=node.id,
                inner_ip=inner_ip,
                public_key=public_key,
                private_key_enc=encrypt_secret(private_key),
                preshared_key_enc=encrypt_secret(generate_preshared_key()),
                status="active",
                key_version=1,
            )
        )
        line.awg_inner_ip = inner_ip
        line.awg_params_version = int(awg_cfg.get("paramsVersion") or 1)
        session.add(line)
    if line_type == "client":
        await _sync_line_code(session, line, node, commit=False)
    await _log_op(
        session,
        operator.username,
        "create_line",
        tid,
        f"node={node.name} transport={transport}",
    )
    await session.commit()
    await session.refresh(line)
    return await get_line(line.id, session)


@router.patch("/lines/{line_id}", response_model=LineDetailOut, dependencies=[Depends(require_action("write_safe"))])
async def update_line(
    line_id: int,
    body: LineUpdateIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> LineDetailOut:
    line = await session.get(Line, line_id)
    if not line:
        raise HTTPException(404, "line not found")

    body = filter_line_update(operator.role, body)
    data = body.model_dump(exclude_unset=True)
    if "labels" in data:
        data["labels_json"] = normalize_line_labels(data.pop("labels"))
    if (
        "node_id" in data
        and data["node_id"] is not None
        and (line.line_type or "client") == "forward"
    ):
        target = await session.get(Node, data["node_id"])
        if not target:
            raise HTTPException(400, "node not found")
        if (target.connect_mode or "ethernet") != "openvpn":
            raise HTTPException(400, "骨干源 IP 线路只能绑定 OpenVPN 接入的节点")
    if "source_cidrs" in data and data["source_cidrs"] is not None:
        data["source_cidrs"] = ",".join(data["source_cidrs"])
    if "is_enabled" in data:
        data["status"] = "active" if data["is_enabled"] else "inactive"
    if data.get("awg_inner_ip"):
        try:
            normalized_ip = validate_inner_ip(data["awg_inner_ip"])
        except ValueError as exc:
            raise HTTPException(400, str(exc)) from exc
        peer = await _awg_peer_for_line(session, line_id)
        if peer:
            dup = (
                await session.execute(
                    select(AwgPeer).where(
                        AwgPeer.node_id == peer.node_id,
                        AwgPeer.inner_ip == normalized_ip,
                        AwgPeer.id != peer.id,
                    )
                )
            ).scalars().first()
            if dup:
                raise HTTPException(400, f"awg_inner_ip 已被占用: {normalized_ip}")
            peer.inner_ip = normalized_ip
            session.add(peer)
        data["awg_inner_ip"] = normalized_ip
    # 线路级 DNS：主 DNS 永不为空；变更时记录审计来源，供盒子/平台双向同步追溯。
    if any(k.startswith("dns_intl_") for k in data):
        primary = str(data.get("dns_intl_primary", line.dns_intl_primary) or "").strip()
        data["dns_intl_primary"] = primary or "1.1.1.1"
        if "dns_intl_secondary" in data:
            data["dns_intl_secondary"] = str(data.get("dns_intl_secondary") or "").strip()
        data["dns_updated_at"] = dt.datetime.now(dt.timezone.utc)
        data["dns_updated_by"] = f"platform:{operator.username}"[:32]
    for k, v in data.items():
        setattr(line, k, v)
    session.add(line)
    await _log_op(session, operator.username, "update_line", line.tid)
    await session.commit()
    return await get_line(line_id, session)


async def _dispatch_egress_switch(
    session: AsyncSession,
    line_id: int,
    target: str,
    *,
    invalidate_config: bool,
) -> ClientDevice | None:
    """向线路绑定设备下发 switch_egress 指令（ADR-0005 D2）。

    target 为盒子侧归一化枚举（awg / vless），由心跳响应 device_command 携带；
    盒子 ack 后 pending_device_command_json 被清除（clients.py 按 requestId 匹配）。
    invalidate_config=True 时置空 current_config_version，触发盒子重拉配置包：
    reality 需刷新 transport 字段使 unbound 切 TCP/53；awg 需拿新 peer 参数。
    线路未绑定设备时返回 None（不报错）。
    """
    device = (
        await session.execute(
            select(ClientDevice).where(ClientDevice.line_id == line_id)
        )
    ).scalar_one_or_none()
    if device is None:
        return None
    cmd = {
        "action": "switch_egress",
        "requestId": str(uuid.uuid4()),
        "target": target,
    }
    device.pending_device_command_json = json.dumps(cmd, ensure_ascii=False)
    if invalidate_config:
        device.current_config_version = None
    session.add(device)
    return device


@router.post(
    "/lines/{line_id}/switch-transport",
    response_model=TransportSwitchOut,
    dependencies=[Depends(require_action("write_critical"))],
)
async def switch_transport(
    line_id: int,
    body: TransportSwitchIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> TransportSwitchOut:
    """Manual transport switch — the only writer of Line.transport (target=reality)."""
    line = await session.get(Line, line_id)
    if not line:
        raise HTTPException(404, "line not found")
    if not body.confirm_impact:
        raise HTTPException(400, "confirm_impact 必须为 true")
    current = getattr(line, "transport", None) or "reality"
    if current != body.expected_from_transport:
        raise HTTPException(409, f"transport 已变化: current={current}")
    if current == "reality":
        raise HTTPException(400, "当前已是 reality，无需切换")
    before = _transport_snapshot(line)
    after = dict(before)
    now = utc_now()
    line.transport = "reality"
    line.transport_override = "reality"
    line.transport_updated_at = now
    line.transport_updated_by = operator.username
    after.update(
        {
            "transport": "reality",
            "transport_override": "reality",
            "transport_updated_at": now.isoformat(),
            "transport_updated_by": operator.username,
        }
    )
    log = TransportSwitchLog(
        line_id=line.id,
        operator_id=operator.username,
        from_transport=current,
        to_transport="reality",
        reason_category=body.reason_category,
        reason_text=body.reason_text,
        before_state_json=json.dumps(before, ensure_ascii=False),
        after_state_json=json.dumps(after, ensure_ascii=False),
        result="applied",
        applied_at=now,
    )
    session.add(line)
    session.add(log)
    await session.flush()
    await _log_op(
        session,
        operator.username,
        "switch_transport",
        line.tid,
        f"{current}->reality reason={body.reason_category}",
    )
    # ADR-0005 D2/D8：下发 switch_egress 给盒子执行；reality 也需刷新 bundle（unbound 切 TCP/53）。
    await _dispatch_egress_switch(
        session, line.id, target="vless", invalidate_config=True
    )
    await session.commit()
    return TransportSwitchOut(
        switch_id=log.id,
        line_id=line.id,
        from_transport=current,
        to_transport="reality",
        result=log.result,
        before_state=before,
        after_state=after,
    )


async def _invalidate_line_configs(session: AsyncSession, line: Line) -> None:
    """置空该线路绑定盒子 + 所属节点的 current_config_version，触发两端重拉配置。

    盒子重拉 bundle 后 apply awg endpoint 改写 / 启停 wstunnel client；
    节点重拉配置后 node-agent 重渲染 restrict.yaml（wstunnel server 热重载）。
    """
    device = (
        await session.execute(
            select(ClientDevice).where(ClientDevice.line_id == line.id)
        )
    ).scalar_one_or_none()
    if device is not None:
        device.current_config_version = None
        session.add(device)
    node = await session.get(Node, line.node_id)
    if node is not None:
        node.current_config_version = None
        session.add(node)


@router.put(
    "/lines/{line_id}/wstunnel",
    dependencies=[Depends(require_action("write_critical"))],
)
async def toggle_wstunnel(
    line_id: int,
    body: WstunnelToggleIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    """ADR-0007: 手动开关 AWG 线路的 WSS(wstunnel) 传输回退。

    仅 transport=awg 允许操作（reality 线路 400）。首次启用时生成不可变
    path_prefix，写库后同时：① 置空盒子绑定设备的 current_config_version 触发
    重拉 bundle（盒子起/停 wstunnel client 并改写 awg peer endpoint）；
    ② 置空节点 current_config_version 触发 node-agent 重渲染 restrict.yaml。
    关闭 WSS 不删除 prefix（留存以便快速重开，节点条目零开销）。
    """
    line = await session.get(Line, line_id)
    if not line:
        raise HTTPException(404, "line not found")
    if not body.confirm_impact:
        raise HTTPException(400, "confirm_impact 必须为 true")
    transport = (getattr(line, "transport", None) or "reality").strip().lower()
    if transport != "awg":
        raise HTTPException(
            400, "仅 AWG 线路支持 WSS 传输回退（reality 线路本身走 TCP，无需 WSS 包装）"
        )
    current = bool(getattr(line, "wstunnel_enabled", False))
    if (
        body.expected_wstunnel_enabled is not None
        and body.expected_wstunnel_enabled != current
    ):
        raise HTTPException(
            409, f"wstunnel 开关状态已变化: current={current}"
        )
    if body.enabled == current:
        return {"ok": True, "wstunnel_enabled": current, "changed": False}

    if body.enabled:
        prefix = (getattr(line, "wstunnel_path_prefix", None) or "").strip()
        if not prefix:
            prefix = f"line-{line.id}-{secrets.token_hex(16)}"
            line.wstunnel_path_prefix = prefix
        sni = (getattr(line, "wstunnel_sni", None) or "").strip()
        if not sni:
            line.wstunnel_sni = "www.cloudflare.com"
    line.wstunnel_enabled = body.enabled
    session.add(line)
    await _log_op(
        session,
        operator.username,
        "toggle_wstunnel",
        line.tid,
        f"{'enable' if body.enabled else 'disable'} WSS transport (transport=awg)",
    )
    await _invalidate_line_configs(session, line)
    await session.commit()
    return {"ok": True, "wstunnel_enabled": body.enabled, "changed": True}


@router.post(
    "/lines/{line_id}/switch-transport/{switch_id}/verify",
    response_model=TransportSwitchOut,
    dependencies=[Depends(require_action("write_critical"))],
)
async def verify_transport_switch(
    line_id: int,
    switch_id: int,
    body: TransportVerifyIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> TransportSwitchOut:
    log = await session.get(TransportSwitchLog, switch_id)
    if not log or log.line_id != line_id:
        raise HTTPException(404, "switch record not found")
    log.result = "verified" if body.verified else "failed"
    log.verified_at = utc_now() if body.verified else None
    log.note = body.note
    session.add(log)
    await _log_op(
        session,
        operator.username,
        "verify_transport_switch",
        f"line={line_id}",
        f"switch={switch_id} result={log.result}",
    )
    await session.commit()
    return TransportSwitchOut(
        switch_id=log.id,
        line_id=log.line_id,
        from_transport=log.from_transport,
        to_transport=log.to_transport,
        result=log.result,
        before_state=parse_json_field(log.before_state_json) or {},
        after_state=parse_json_field(log.after_state_json) or {},
    )


@router.post(
    "/lines/{line_id}/transport/reapply-awg",
    response_model=TransportSwitchOut,
    dependencies=[Depends(require_action("write_critical"))],
)
async def reapply_awg(
    line_id: int,
    body: ReapplyAwgIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> TransportSwitchOut:
    """Switch a line to AWG. Provisions an AWG peer on the node when the line
    (created as reality) has none yet, so an already-running line can move onto
    AWG without recreating it (recreating would change tid / client_uuid and
    break the box's existing line code)."""
    line = await session.get(Line, line_id)
    if not line:
        raise HTTPException(404, "line not found")
    if not body.confirm_impact:
        raise HTTPException(400, "confirm_impact 必须为 true")
    current = getattr(line, "transport", None) or "reality"
    if current != body.expected_from_transport:
        raise HTTPException(409, f"transport 已变化: current={current}")
    peer = await _awg_peer_for_line(session, line.id)
    has_active_peer = bool(peer) and (peer.status or "active") == "active"
    # transport=awg 但无 active peer 是半残态（不变量被破坏，/me/config 会
    # 409 死循环），允许进入本流程修复（预置 peer）；已有 active peer 才拒绝。
    if current == "awg" and has_active_peer:
        raise HTTPException(400, "当前已是 awg")
    if not peer or (peer.status or "active") != "active":
        # Reality line with no live AWG peer yet: provision one now instead of
        # forcing a recreate. Mirrors the transport=awg branch of create_line.
        node = await session.get(Node, line.node_id)
        if not node:
            raise HTTPException(400, "line node not found")
        awg_cfg = ensure_node_awg_config(
            node.awg_config_json, node.awg_pool_cidr or "10.66.0.0/16"
        )
        node.awg_config_json = json.dumps(awg_cfg, ensure_ascii=False)
        node.awg_capable = True
        session.add(node)
        existing = await _awg_peers_for_node(session, node.id)
        used = [p.inner_ip for p in existing if (p.status or "active") != "revoked"]
        try:
            inner_ip = allocate_inner_ip(
                node.awg_pool_cidr or "10.66.0.0/16",
                used,
                server_inner_ip=str(awg_cfg.get("serverInnerIp") or "").split("/")[0],
            )
        except (AwgPoolExhausted, ValueError) as exc:
            raise HTTPException(400, str(exc)) from exc
        private_key, public_key = generate_keypair()
        peer = AwgPeer(
            line_id=line.id,
            node_id=node.id,
            inner_ip=inner_ip,
            public_key=public_key,
            private_key_enc=encrypt_secret(private_key),
            preshared_key_enc=encrypt_secret(generate_preshared_key()),
            status="active",
            key_version=1,
        )
        session.add(peer)
        line.awg_inner_ip = inner_ip
        line.awg_params_version = int(awg_cfg.get("paramsVersion") or 1)
    before = _transport_snapshot(line)
    now = utc_now()
    line.transport = "awg"
    line.transport_override = "awg"
    line.transport_updated_at = now
    line.transport_updated_by = operator.username
    after = {
        **before,
        "transport": "awg",
        "transport_override": "awg",
        "transport_updated_at": now.isoformat(),
        "transport_updated_by": operator.username,
    }
    log = TransportSwitchLog(
        line_id=line.id,
        operator_id=operator.username,
        from_transport=current,
        to_transport="awg",
        reason_category="maintenance",
        reason_text=body.reason_text,
        before_state_json=json.dumps(before, ensure_ascii=False),
        after_state_json=json.dumps(after, ensure_ascii=False),
        result="applied",
        applied_at=now,
    )
    session.add(line)
    session.add(log)
    await session.flush()
    await _log_op(
        session, operator.username, "reapply_awg", line.tid, "reality->awg"
    )
    # ADR-0005 D2/D8：下发 switch_egress；awg 新建 peer 需刷新 bundle 拿新参数。
    await _dispatch_egress_switch(
        session, line.id, target="awg", invalidate_config=True
    )
    await session.commit()
    return TransportSwitchOut(
        switch_id=log.id,
        line_id=line.id,
        from_transport=current,
        to_transport="awg",
        result=log.result,
        before_state=before,
        after_state=after,
    )


@router.get("/lines/{line_id}/health", response_model=LineHealthOut)
async def line_health(
    line_id: int, session: AsyncSession = Depends(get_session)
) -> LineHealthOut:
    line = (
        await session.execute(
            select(Line)
            .where(Line.id == line_id)
            .options(selectinload(Line.node), selectinload(Line.client_device))
        )
    ).scalars().first()
    if not line:
        raise HTTPException(404, "line not found")
    node = line.node
    metrics: dict[str, Any] = {}
    if node and node.last_metrics_json:
        parsed = parse_json_field(node.last_metrics_json)
        if isinstance(parsed, dict):
            awg = parsed.get("awg")
            if isinstance(awg, dict):
                peers = awg.get("peers") if isinstance(awg.get("peers"), list) else []
                inner = getattr(line, "awg_inner_ip", None)
                metrics = next(
                    (p for p in peers if isinstance(p, dict) and p.get("innerIp") == inner),
                    {},
                )
    return LineHealthOut(
        line_id=line.id,
        transport=getattr(line, "transport", None) or "reality",
        status=_line_health_status(line, node),
        metrics=metrics if isinstance(metrics, dict) else {},
        thresholds={
            "handshakeAgeWarnSec": 180,
            "handshakeAgeCritSec": 600,
            "probeFailCount": 3,
            "lossWarnPct": 5,
        },
        evaluated_at=node.last_seen_at if node else None,
    )


@router.get("/lines/{line_id}/switch-history")
async def switch_history(
    line_id: int, session: AsyncSession = Depends(get_session)
) -> list[dict[str, Any]]:
    rows = (
        await session.execute(
            select(TransportSwitchLog)
            .where(TransportSwitchLog.line_id == line_id)
            .order_by(TransportSwitchLog.id.desc())
            .limit(100)
        )
    ).scalars().all()
    return [
        {
            "id": row.id,
            "operator_id": row.operator_id,
            "from_transport": row.from_transport,
            "to_transport": row.to_transport,
            "reason_category": row.reason_category,
            "reason_text": row.reason_text,
            "result": row.result,
            "requested_at": row.requested_at,
            "applied_at": row.applied_at,
            "verified_at": row.verified_at,
            "note": row.note,
        }
        for row in rows
    ]


@router.delete("/lines/{line_id}", dependencies=[Depends(require_action("delete"))])
async def delete_line(
    line_id: int,
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> dict[str, bool]:
    stmt = (
        select(Line)
        .where(Line.id == line_id)
        .options(selectinload(Line.client_device))
    )
    line = (await session.execute(stmt)).scalars().first()
    if not line:
        raise HTTPException(404, "line not found")
    bound = line.client_device
    if bound:
        raise HTTPException(
            400,
            f"线路 {line.tid} 仍绑定客户端「{bound.name or bound.device_key}」，"
            "请先在客户端管理中解绑后再删除",
        )
    tid = line.tid
    peer = await _awg_peer_for_line(session, line.id)
    if peer:
        await session.delete(peer)
    await session.delete(line)
    await _log_op(session, operator, "delete_line", tid)
    await session.commit()
    return {"ok": True}


@router.get("/socks", response_model=list[SocksProfileOut])
async def list_socks(session: AsyncSession = Depends(get_session)) -> list[SocksProfileOut]:
    rows = (await session.execute(select(SocksProfile).order_by(SocksProfile.id.desc()))).scalars().all()
    bindings = await _socks_line_binding_counts(session)
    return [_socks_to_out(r, line_binding_count=bindings.get(r.id, 0)) for r in rows]


@router.post("/socks", response_model=SocksProfileOut, dependencies=[Depends(require_action("write_safe"))])
async def create_socks(
    body: SocksProfileIn,
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> SocksProfileOut:
    fields = body.model_dump(exclude={"address"})
    sp = SocksProfile(**fields)
    session.add(sp)
    await _log_op(session, operator, "create_socks", body.name)
    await session.commit()
    await session.refresh(sp)
    return _socks_to_out(sp)


@router.patch("/socks/{socks_id}", response_model=SocksProfileOut, dependencies=[Depends(require_action("write_safe"))])
async def update_socks(
    socks_id: int,
    body: SocksProfileUpdate,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> SocksProfileOut:
    sp = await session.get(SocksProfile, socks_id)
    if not sp:
        raise HTTPException(404, "socks not found")
    data = body.model_dump(exclude_unset=True)
    if data.get("address"):
        p = parse_socks_address(data.pop("address"))
        data["host"] = p["host"]
        data["port"] = p["port"]
        if p.get("username"):
            data["username"] = p["username"]
        if p.get("password"):
            data["password"] = p["password"]
    data.pop("address", None)
    for k, v in data.items():
        setattr(sp, k, v)
    session.add(sp)
    await _log_op(session, operator.username, "update_socks", sp.name)
    await session.commit()
    await session.refresh(sp)
    return _socks_to_out(sp)


@router.post("/socks/probe-all", dependencies=[Depends(require_action("write_safe"))])
async def probe_all_socks(session: AsyncSession = Depends(get_session)) -> dict[str, Any]:
    rows = (
        await session.execute(select(SocksProfile).order_by(SocksProfile.id.asc()))
    ).scalars().all()
    if not rows:
        return {"total": 0, "online": 0, "offline": 0, "results": []}
    probes = await asyncio.gather(
        *[
            asyncio.to_thread(
                probe_socks,
                sp.host,
                sp.port,
                sp.username,
                sp.password,
                probe_url=settings.socks_probe_url,
                timeout_seconds=settings.socks_probe_timeout_seconds,
            )
            for sp in rows
        ]
    )
    now = utc_now()
    results: list[dict[str, Any]] = []
    online = 0
    for sp, res in zip(rows, probes):
        sp.is_healthy = res.ok
        sp.last_probe_at = now
        sp.last_probe_ms = res.latency_ms
        sp.last_exit_ip = res.exit_ip
        session.add(sp)
        if res.ok:
            online += 1
        results.append(
            {
                "id": sp.id,
                "name": sp.name,
                "ok": res.ok,
                "detail": res.detail,
                "exit_ip": res.exit_ip,
                "latency_ms": res.latency_ms,
            }
        )
    await session.commit()
    return {
        "total": len(rows),
        "online": online,
        "offline": len(rows) - online,
        "results": results,
    }


@router.post("/socks/{socks_id}/probe", dependencies=[Depends(require_action("write_safe"))])
async def probe_socks_profile(
    socks_id: int,
    session: AsyncSession = Depends(get_session),
) -> dict[str, Any]:
    sp = await session.get(SocksProfile, socks_id)
    if not sp:
        raise HTTPException(404, "socks not found")
    res = await asyncio.to_thread(
        probe_socks,
        sp.host,
        sp.port,
        sp.username,
        sp.password,
        probe_url=settings.socks_probe_url,
        timeout_seconds=settings.socks_probe_timeout_seconds,
    )
    sp.is_healthy = res.ok
    sp.last_probe_at = utc_now()
    sp.last_probe_ms = res.latency_ms
    sp.last_exit_ip = res.exit_ip
    session.add(sp)
    await session.commit()
    return {
        "ok": res.ok,
        "detail": res.detail,
        "exit_ip": res.exit_ip,
        "latency_ms": res.latency_ms,
        "profile": _socks_to_out(sp).model_dump(),
    }


@router.delete("/socks/{socks_id}", dependencies=[Depends(require_action("delete"))])
async def delete_socks(
    socks_id: int,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, bool]:
    sp = await session.get(SocksProfile, socks_id)
    if not sp:
        raise HTTPException(404, "socks not found")
    name = sp.name
    await session.delete(sp)
    await _log_op(session, operator.username, "delete_socks", name, f"id={socks_id}")
    await session.commit()
    return {"ok": True}


@router.delete("/alerts", dependencies=[Depends(require_action("write_safe"))])
async def clear_alerts(
    session: AsyncSession = Depends(get_session),
    operator: str = Depends(get_current_user),
) -> dict[str, int]:
    result = await session.execute(delete(AlertEvent))
    await _log_op(session, operator.username, "clear_alerts", "alert_events")
    await session.commit()
    return {"deleted": result.rowcount or 0}


@router.get("/alerts", response_model=list[AlertOut])
async def list_alerts(
    session: AsyncSession = Depends(get_session),
    limit: int = Query(100, le=500),
    active_only: bool = Query(True, description="Only current faults (default)"),
) -> list[AlertOut]:
    if active_only:
        all_rows = await compute_active_alerts(session)
        handlings = await load_handlings(session)
        out: list[AlertOut] = []
        for a in all_rows[:limit]:
            key = alert_dedup_key(
                str(a["type"]), a.get("node_id"), a.get("line_id"), a.get("device_id")
            )
            out.append(
                AlertOut(
                    id=int(a["id"]),
                    node_id=a.get("node_id"),
                    line_id=a.get("line_id"),
                    device_id=a.get("device_id"),
                    level=a["level"],
                    type=a["type"],
                    message=a["message"],
                    created_at=a["created_at"],
                    dedup_key=key,
                    handling=handling_public(handlings.get(key)),
                )
            )
        return out
    hist = (
        await session.execute(select(AlertEvent).order_by(AlertEvent.id.desc()).limit(limit))
    ).scalars().all()
    return [
        AlertOut(
            id=a.id,
            node_id=a.node_id,
            line_id=a.line_id,
            device_id=a.device_id,
            level=a.level,
            type=a.type,
            message=a.message,
            created_at=a.created_at,
        )
        for a in hist
    ]


@router.post("/alerts/handle", dependencies=[Depends(require_action("write_safe"))])
async def handle_alert(
    body: AlertHandleIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    alert_type = (body.alert_type or "").strip()
    node_id, line_id, device_id = body.node_id, body.line_id, body.device_id

    if body.dedup_key:
        parts = body.dedup_key.split(":")
        if len(parts) != 4:
            raise HTTPException(400, "dedup_key 格式不正确")
        try:
            node_id = int(parts[1]) or None
            line_id = int(parts[2]) or None
            device_id = int(parts[3]) or None
        except ValueError as e:
            raise HTTPException(400, "dedup_key 格式不正确") from e
        alert_type = alert_type or parts[0]
    if not alert_type:
        raise HTTPException(400, "缺少 alert_type 或 dedup_key")

    handling = await set_handling(
        session,
        alert_type=alert_type,
        node_id=node_id,
        line_id=line_id,
        device_id=device_id,
        action=body.action,
        minutes=body.minutes,
        operator=operator.username,
    )
    await _log_op(
        session,
        operator.username,
        f"alert_{body.action}",
        alert_type,
        f"node={node_id} line={line_id} device={device_id} minutes={body.minutes}",
    )
    await session.commit()
    return {"ok": True, "handling": handling}


def _bucket_flow_stats(rows: list[FlowStat], *, max_points: int = 120) -> list[FlowStatOut]:
    """Downsample dense heartbeats so the chart API stays browser-safe."""
    if not rows:
        return []
    if len(rows) <= max_points:
        return [
            FlowStatOut(
                id=f.id,
                node_id=f.node_id,
                line_id=f.line_id,
                window_start=f.window_start,
                window_seconds=f.window_seconds,
                bytes_in=f.bytes_in,
                bytes_out=f.bytes_out,
                active_conns=f.active_conns,
                iface=f.iface,
            )
            for f in rows
        ]

    first = ensure_utc(rows[0].window_start) or rows[0].window_start
    last = ensure_utc(rows[-1].window_start) or rows[-1].window_start
    span = max(1.0, (last - first).total_seconds())
    bucket_seconds = max(60, int(span / max_points))

    buckets: list[FlowStatOut] = []
    cur_start = first
    cur_end = first + dt.timedelta(seconds=bucket_seconds)
    acc_in = 0
    acc_out = 0
    acc_conns = 0
    cur_iface: str | None = None
    first_id = rows[0].id
    node_id = rows[0].node_id
    line_id = rows[0].line_id

    def flush() -> None:
        nonlocal acc_in, acc_out, acc_conns, first_id, cur_iface
        buckets.append(
            FlowStatOut(
                id=first_id,
                node_id=node_id,
                line_id=line_id,
                window_start=cur_start,
                window_seconds=bucket_seconds,
                bytes_in=acc_in,
                bytes_out=acc_out,
                active_conns=acc_conns,
                iface=cur_iface,
            )
        )
        acc_in = 0
        acc_out = 0
        acc_conns = 0
        cur_iface = None

    for f in rows:
        ts = ensure_utc(f.window_start) or f.window_start
        while ts >= cur_end:
            flush()
            cur_start = cur_end
            cur_end = cur_start + dt.timedelta(seconds=bucket_seconds)
            first_id = f.id
        if acc_in == 0 and acc_out == 0 and acc_conns == 0:
            first_id = f.id
        acc_in += int(f.bytes_in or 0)
        acc_out += int(f.bytes_out or 0)
        acc_conns = max(acc_conns, int(f.active_conns or 0))
        if f.iface:
            if cur_iface is None:
                cur_iface = f.iface
            elif cur_iface != f.iface:
                cur_iface = "mixed"

    if acc_in or acc_out or acc_conns or not buckets:
        flush()
    return buckets[: max(1, max_points)]


@router.get("/lines/{line_id}/flow-stats", response_model=list[FlowStatOut])
async def line_flow_stats(
    line_id: int,
    session: AsyncSession = Depends(get_session),
    hours: int = Query(24, ge=1, le=168),
    max_points: int = Query(120, ge=24, le=288),
) -> list[FlowStatOut]:
    line = await session.get(Line, line_id)
    if not line:
        raise HTTPException(404, "line not found")
    cutoff = utc_now() - dt.timedelta(hours=hours)
    rows = (
        await session.execute(
            select(FlowStat)
            .where(FlowStat.line_id == line_id, FlowStat.window_start >= cutoff)
            .order_by(FlowStat.window_start.asc())
        )
    ).scalars().all()
    return _bucket_flow_stats(list(rows), max_points=max_points)


@router.get("/flow-stats", response_model=list[FlowStatOut])
async def list_flow_stats(
    session: AsyncSession = Depends(get_session),
    limit: int = Query(200, le=1000),
) -> list[FlowStatOut]:
    rows = (
        await session.execute(select(FlowStat).order_by(FlowStat.id.desc()).limit(limit))
    ).scalars().all()
    return [
        FlowStatOut(
            id=f.id,
            node_id=f.node_id,
            line_id=f.line_id,
            window_start=f.window_start,
            window_seconds=f.window_seconds,
            bytes_in=f.bytes_in,
            bytes_out=f.bytes_out,
            active_conns=f.active_conns,
        )
        for f in rows
    ]


@router.get("/settings/node-health")
async def get_node_health_settings(
    session: AsyncSession = Depends(get_session),
) -> dict[str, Any]:
    return await load_health_thresholds(session, use_cache=False)


@router.put("/settings/node-health", dependencies=[Depends(require_action("write_critical"))])
async def update_node_health_settings(
    body: NodeHealthThresholdsIn,
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> dict[str, Any]:
    resolved = await save_health_thresholds(session, body.model_dump())
    await _log_op(
        session,
        operator,
        "update_node_health_settings",
        "node_health_thresholds",
        json.dumps(resolved, ensure_ascii=False),
    )
    await session.commit()
    return resolved


@router.get("/settings/platform-urls")
async def get_platform_urls(
    session: AsyncSession = Depends(get_session),
) -> dict[str, Any]:
    from .platform_url_settings import load_platform_urls

    return await load_platform_urls(session, use_cache=False)


@router.put("/settings/platform-urls", dependencies=[Depends(require_action("write_critical"))])
async def update_platform_urls(
    body: dict[str, Any],
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> dict[str, Any]:
    from .platform_url_settings import save_platform_urls

    resolved = await save_platform_urls(session, body)
    await _log_op(
        session,
        operator,
        "update_platform_urls",
        "platform_public_urls",
        json.dumps(resolved, ensure_ascii=False),
    )
    await session.commit()
    return resolved


@router.get("/settings/tombstone-policy", response_model=TombstonePolicyOut)
async def get_tombstone_policy(
    session: AsyncSession = Depends(get_session),
) -> TombstonePolicyOut:
    policy = await load_policy(session, use_cache=False)
    fop = policy.get("force_offline_purge") or {}
    return TombstonePolicyOut(
        force_offline_purge={
            "enabled": bool(fop.get("enabled")),
            "after_days": int(fop.get("after_days") or 90),
        }
    )


@router.put(
    "/settings/tombstone-policy",
    response_model=TombstonePolicyOut,
    dependencies=[Depends(require_action("write_critical"))],
)
async def update_tombstone_policy(
    body: TombstonePolicyIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> TombstonePolicyOut:
    resolved = await save_policy(
        session,
        {
            "force_offline_purge": {
                "enabled": body.force_offline_purge.enabled,
                "after_days": body.force_offline_purge.after_days,
            }
        },
    )
    await _log_op(
        session,
        operator.username,
        "update_tombstone_policy",
        "tombstone_policy",
        json.dumps(resolved, ensure_ascii=False),
    )
    await session.commit()
    fop = resolved["force_offline_purge"]
    return TombstonePolicyOut(force_offline_purge=fop)


@router.get("/settings/platform-urls/defaults")
async def get_platform_urls_defaults(
    session: AsyncSession = Depends(get_session),
) -> dict[str, Any]:
    """给前端创建节点/生线路码时的默认值：按角色取一组 URL。"""
    from .platform_url_settings import load_platform_urls, ROLE_CLIENT, ROLE_NODE

    data = await load_platform_urls(session, use_cache=False)
    out: dict[str, Any] = {}
    for role in (ROLE_CLIENT, ROLE_NODE):
        row = data.get(role) or {}
        primary = (row.get("primary") or "").strip()
        fallback = (row.get("fallback") or "").strip()
        if not primary:
            # 兜底 legacy env / settings.public_url（load_platform_urls 里已经处理）
            primary = f"http://127.0.0.1:8181"
        out[role] = {
            "primary": primary,
            "fallback": fallback,
        }
    return out


@router.get("/nodes/{node_id}/health-samples", response_model=list[NodeHealthSampleOut])
async def node_health_samples(
    node_id: int,
    hours: int = Query(24, ge=1, le=168),
    limit: int = Query(500, ge=1, le=2000),
    session: AsyncSession = Depends(get_session),
) -> list[NodeHealthSampleOut]:
    node = await session.get(Node, node_id)
    if not node:
        raise HTTPException(404, "node not found")
    since = utc_now() - dt.timedelta(hours=hours)
    rows = (
        await session.execute(
            select(NodeHealthSample)
            .where(NodeHealthSample.node_id == node_id)
            .where(NodeHealthSample.sampled_at >= since)
            .order_by(NodeHealthSample.sampled_at.asc())
            .limit(limit)
        )
    ).scalars().all()
    return [
        NodeHealthSampleOut(
            id=r.id,
            sampled_at=r.sampled_at,
            cpu_percent=r.cpu_percent,
            mem_percent=r.mem_percent,
            swap_percent=r.swap_percent,
            disk_percent=r.disk_percent,
            inode_percent=r.inode_percent,
            load1=r.load1,
            mem_used_bytes=r.mem_used_bytes,
            mem_total_bytes=r.mem_total_bytes,
            disk_used_bytes=r.disk_used_bytes,
            disk_total_bytes=r.disk_total_bytes,
            uptime_seconds=r.uptime_seconds,
        )
        for r in rows
    ]


@router.get("/node-traffic/overview", response_model=list[NodeTrafficOverviewOut])
async def node_traffic_overview(
    session: AsyncSession = Depends(get_session),
) -> list[NodeTrafficOverviewOut]:
    nodes = (await session.execute(select(Node).order_by(Node.id.asc()))).scalars().all()
    items: list[NodeTrafficOverviewOut] = []
    for node in nodes:
        row = await build_node_traffic_overview(session, node)
        items.append(NodeTrafficOverviewOut(**row))
    await session.commit()
    return items


@router.patch("/nodes/{node_id}/traffic-billing", response_model=NodeTrafficOverviewOut, dependencies=[Depends(require_action("write_critical"))])
async def update_node_traffic_billing(
    node_id: int,
    body: NodeTrafficBillingIn,
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> NodeTrafficOverviewOut:
    node = await session.get(Node, node_id)
    if not node:
        raise HTTPException(404, "node not found")
    data = body.model_dump(exclude_unset=True)
    field_map = {
        "billing_cycle_start_at": "traffic_billing_start_at",
        "billing_cycle_days": "traffic_billing_cycle_days",
        "monthly_quota_gb": "traffic_monthly_quota_gb",
        "correction_bytes": "traffic_correction_bytes",
    }
    if "monitor_iface" in data:
        node.traffic_monitor_iface = data.pop("monitor_iface")
    for key, val in data.items():
        attr = field_map.get(key, key)
        setattr(node, attr, val)
    ensure_billing_defaults(node)
    session.add(node)
    await _log_op(session, operator, "update_node_traffic_billing", node.name)
    await session.commit()
    row = await build_node_traffic_overview(session, node)
    return NodeTrafficOverviewOut(**row)


@router.post("/nodes/{node_id}/traffic-billing/reset-cycle", response_model=NodeTrafficOverviewOut, dependencies=[Depends(require_action("write_critical"))])
async def reset_node_traffic_billing_cycle(
    node_id: int,
    session: AsyncSession = Depends(get_session),
    operator: str = Query("admin"),
) -> NodeTrafficOverviewOut:
    node = await session.get(Node, node_id)
    if not node:
        raise HTTPException(404, "node not found")
    node.traffic_billing_start_at = utc_now()
    node.traffic_correction_bytes = 0
    node.traffic_pending_bytes_in = 0
    node.traffic_pending_bytes_out = 0
    session.add(node)
    await _log_op(session, operator, "reset_node_traffic_cycle", node.name)
    await session.commit()
    row = await build_node_traffic_overview(session, node)
    return NodeTrafficOverviewOut(**row)


@router.get("/settings/email")
async def get_email_settings(session: AsyncSession = Depends(get_session)) -> dict[str, Any]:
    data = await load_smtp_settings(session)
    return smtp_to_public(data)


@router.put("/settings/email", dependencies=[Depends(require_admin)])
async def put_email_settings(
    body: EmailSettingsIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    existing = await load_smtp_settings(session) or {}
    raw_filter = (
        body.alert_filter.model_dump()
        if body.alert_filter is not None
        else (existing.get("alert_filter") or existing.get("alertFilter"))
    )
    stored = {
        "host": body.host.strip(),
        "port": body.port,
        "username": (body.username or "").strip() or None,
        "password": body.password if body.password else existing.get("password"),
        "mail_from": body.mail_from.strip(),
        "mail_to": body.mail_to.strip(),
        "starttls": body.starttls,
        "alert_filter": normalize_alert_filter(raw_filter),
    }
    await save_smtp_settings(session, stored)
    await _log_op(session, operator.username, "update_email_settings", "smtp")
    await session.commit()
    return smtp_to_public(stored)


@router.get("/settings/security", dependencies=[Depends(require_action("read_sensitive"))])
async def get_security_settings(session: AsyncSession = Depends(get_session)) -> dict[str, Any]:
    data = await load_security_settings(session)
    if not data:
        from .platform_secrets import ensure_platform_secrets

        data = await ensure_platform_secrets(session)
    return security_to_public(data)


@router.put("/settings/security", dependencies=[Depends(require_admin)])
async def put_security_settings(
    body: SecuritySettingsIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    if not body.confirm:
        raise HTTPException(400, "请勾选确认后再保存（confirm=true）")
    if not any([body.bootstrap_tokens, body.auth_secret, body.admin_password]):
        raise HTTPException(400, "未提交任何要修改的字段")
    try:
        data = await save_security_settings(
            session,
            bootstrap_tokens=body.bootstrap_tokens,
            auth_secret=body.auth_secret,
            admin_password=body.admin_password,
        )
    except ValueError as e:
        raise HTTPException(400, str(e)) from e
    await _log_op(session, operator.username, "update_security_settings", "platform")
    await session.commit()
    return security_to_public(data)


@router.post("/settings/email/test", dependencies=[Depends(require_admin)])
async def test_email_settings(
    session: AsyncSession = Depends(get_session),
) -> dict[str, bool]:
    data = await load_smtp_settings(session)
    cfg = _dict_to_config(data or {})
    if not cfg:
        raise HTTPException(400, "SMTP 未配置，请先保存邮件设置")
    try:
        send_test_email(cfg)
    except OSError as e:
        raise HTTPException(400, f"发送失败: {e}") from e
    return {"ok": True}


@router.get("/users", response_model=list[UserOut], dependencies=[Depends(require_admin)])
async def list_users(session: AsyncSession = Depends(get_session)) -> list[UserOut]:
    rows = (await session.execute(select(PlatformUser).order_by(PlatformUser.id))).scalars().all()
    return [user_out(u) for u in rows]


@router.post("/users", response_model=UserOut, dependencies=[Depends(require_admin)])
async def create_user(
    body: UserIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> UserOut:
    exists = (
        await session.execute(
            select(PlatformUser.id).where(PlatformUser.username == body.username.strip())
        )
    ).scalar_one_or_none()
    if exists:
        raise HTTPException(400, "用户名已存在")
    u = PlatformUser(
        username=body.username.strip(),
        role=body.role,
        password_hash=hash_password(body.password),
        created_by=operator.username,
    )
    session.add(u)
    await _log_op(session, operator.username, "create_user", u.username)
    await session.commit()
    await session.refresh(u)
    return user_out(u)


@router.patch("/users/{user_id}", response_model=UserOut, dependencies=[Depends(require_admin)])
async def update_user(
    user_id: int,
    body: UserUpdateIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> UserOut:
    u = await session.get(PlatformUser, user_id)
    if not u:
        raise HTTPException(404, "user not found")
    data = body.model_dump(exclude_unset=True)
    changes: list[str] = []

    def _other_active_admins() -> Any:
        return (
            select(func.count())
            .select_from(PlatformUser)
            .where(
                PlatformUser.role == "admin",
                PlatformUser.is_active.is_(True),
                PlatformUser.id != u.id,
            )
        )

    # Built-in username 'admin' may be disabled but never deleted (see delete_user).
    if data.get("is_active") is False:
        if u.id == operator.id:
            raise HTTPException(400, "不能禁用当前登录账号")
        if u.role == "admin" and u.is_active:
            if int((await session.execute(_other_active_admins())).scalar_one() or 0) == 0:
                raise HTTPException(400, "不能禁用最后一个启用的超级管理员")
        changes.append("禁用账号")

    # 角色变更保护：不能降级自己，不能移除最后一个管理员
    new_role = data.get("role")
    if new_role and new_role != u.role:
        if u.id == operator.id:
            raise HTTPException(400, "不能修改自己的角色")
        if u.role == "admin" and new_role != "admin":
            if int((await session.execute(_other_active_admins())).scalar_one() or 0) == 0:
                raise HTTPException(400, "不能降级最后一个启用的超级管理员")
        changes.append(f"角色 {u.role} → {new_role}")

    if "password" in data:
        u.password_hash = hash_password(data.pop("password"))
        changes.append("重置密码")
    force_change = data.pop("must_change_password", None)
    if force_change is not None:
        u.must_change_password = bool(force_change)
        changes.append("要求下次登录修改密码" if force_change else "取消强制修改密码")
    for k, v in data.items():
        setattr(u, k, v)
    if data.get("is_active") is True:
        changes.append("启用账号")
    session.add(u)
    await _log_op(
        session,
        operator.username,
        "update_user",
        u.username,
        "；".join(changes) if changes else None,
    )
    await session.commit()
    await session.refresh(u)
    return user_out(u)


@router.post("/users/batch", dependencies=[Depends(require_admin)])
async def batch_users(
    body: UserBatchIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    """批量启用/禁用账号，自动跳过自己与最后一个管理员。"""
    if body.action not in ("enable", "disable"):
        raise HTTPException(400, "action 必须是 enable/disable")
    if not body.ids:
        raise HTTPException(400, "ids 不能为空")
    done = 0
    skipped: list[dict[str, Any]] = []
    for uid in body.ids:
        u = await session.get(PlatformUser, uid)
        if not u:
            skipped.append({"id": uid, "message": "用户不存在"})
            continue
        if body.action == "disable":
            if u.id == operator.id:
                skipped.append({"id": uid, "message": "不能禁用当前登录账号"})
                continue
            if u.role == "admin" and u.is_active:
                other = (
                    await session.execute(
                        select(func.count())
                        .select_from(PlatformUser)
                        .where(
                            PlatformUser.role == "admin",
                            PlatformUser.is_active.is_(True),
                            PlatformUser.id != u.id,
                        )
                    )
                ).scalar_one()
                if int(other or 0) == 0:
                    skipped.append({"id": uid, "message": "不能禁用最后一个启用的超级管理员"})
                    continue
        u.is_active = body.action == "enable"
        session.add(u)
        done += 1
    await _log_op(
        session,
        operator.username,
        "batch_users",
        f"count={len(body.ids)}",
        f"action={body.action} done={done} skipped={len(skipped)}",
    )
    await session.commit()
    return {"done": done, "skipped": skipped}


@router.delete("/users/{user_id}", dependencies=[Depends(require_admin)])
async def delete_user(
    user_id: int,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, bool]:
    """Delete any user except the built-in username 'admin' (disable-only)."""
    u = await session.get(PlatformUser, user_id)
    if not u:
        raise HTTPException(404, "user not found")
    if u.id == operator.id:
        raise HTTPException(400, "不能删除当前登录账号")
    if u.username.strip().lower() == "admin":
        raise HTTPException(400, "内置账号 admin 不能删除，只能禁用")
    label = u.username
    await session.delete(u)
    await _log_op(session, operator.username, "delete_user", label, f"id={user_id}")
    await session.commit()
    return {"ok": True}


def _oplog_conditions(
    start: dt.datetime | None,
    end: dt.datetime | None,
    username: str | None,
    module: str | None,
    action: str | None,
    risk: str | None,
    keyword: str | None,
) -> list[Any]:
    conds: list[Any] = []
    if start is not None:
        conds.append(OperationLog.created_at >= ensure_utc(start))
    if end is not None:
        conds.append(OperationLog.created_at <= ensure_utc(end))
    if username:
        conds.append(OperationLog.username == username)
    if action:
        conds.append(OperationLog.action == action)
    elif module:
        target_actions = actions_for_module(module)
        if target_actions:
            conds.append(OperationLog.action.in_(sorted(target_actions)))
        else:
            conds.append(OperationLog.action.like(f"{module}%"))
    if risk == "high":
        high = high_risk_actions()
        if high:
            conds.append(OperationLog.action.in_(sorted(high)))
    if keyword:
        kw = f"%{keyword.strip()}%"
        conds.append(
            or_(
                OperationLog.target.like(kw),
                OperationLog.detail.like(kw),
                OperationLog.username.like(kw),
                OperationLog.action.like(kw),
            )
        )
    return conds


def _oplog_out(o: OperationLog) -> OperationLogOut:
    meta = action_meta(o.action)
    return OperationLogOut(
        id=o.id,
        username=o.username,
        action=o.action,
        target=o.target,
        detail=o.detail,
        created_at=o.created_at,
        action_label=meta["action_label"],
        module=meta["module"],
        module_label=meta["module_label"],
        risk=meta["risk"],
        source_ip=getattr(o, "source_ip", None),
        result=getattr(o, "result", None) or "success",
    )


_oplog_last_cleanup: dt.datetime | None = None


async def _maybe_cleanup_operation_logs(session: AsyncSession) -> None:
    global _oplog_last_cleanup
    now = utc_now()
    if _oplog_last_cleanup and (now - _oplog_last_cleanup).total_seconds() < 3600:
        return
    _oplog_last_cleanup = now
    try:
        await cleanup_operation_logs(session)
    except Exception:  # 清理失败不影响日志查询
        await session.rollback()


async def _oplog_stats(session: AsyncSession) -> OperationLogStats:
    cst = dt.timezone(dt.timedelta(hours=8))
    today = utc_now().astimezone(cst).replace(hour=0, minute=0, second=0, microsecond=0)
    today_utc = today.astimezone(dt.timezone.utc)
    high = high_risk_actions()
    today_total = (
        await session.execute(
            select(func.count())
            .select_from(OperationLog)
            .where(OperationLog.created_at >= today_utc)
        )
    ).scalar_one()
    today_high = 0
    if high:
        today_high = (
            await session.execute(
                select(func.count())
                .select_from(OperationLog)
                .where(
                    OperationLog.created_at >= today_utc,
                    OperationLog.action.in_(sorted(high)),
                )
            )
        ).scalar_one()
    today_users = (
        await session.execute(
            select(func.count(func.distinct(OperationLog.username))).where(
                OperationLog.created_at >= today_utc
            )
        )
    ).scalar_one()
    total = (
        await session.execute(select(func.count()).select_from(OperationLog))
    ).scalar_one()
    return OperationLogStats(
        today_total=int(today_total or 0),
        today_high_risk=int(today_high or 0),
        today_users=int(today_users or 0),
        total=int(total or 0),
    )


@router.get("/operation-logs", response_model=PaginatedOperationLogs)
async def list_operation_logs(
    page: int = Query(1, ge=1),
    page_size: int = Query(20, ge=1, le=200),
    start: dt.datetime | None = None,
    end: dt.datetime | None = None,
    username: str | None = None,
    module: str | None = None,
    action: str | None = None,
    risk: str | None = None,
    keyword: str | None = None,
    session: AsyncSession = Depends(get_session),
) -> PaginatedOperationLogs:
    await _maybe_cleanup_operation_logs(session)
    conds = _oplog_conditions(start, end, username, module, action, risk, keyword)
    total = (
        await session.execute(
            select(func.count()).select_from(OperationLog).where(*conds)
        )
    ).scalar_one()
    rows = (
        await session.execute(
            select(OperationLog)
            .where(*conds)
            .order_by(OperationLog.id.desc())
            .offset((page - 1) * page_size)
            .limit(page_size)
        )
    ).scalars().all()
    return PaginatedOperationLogs(
        items=[_oplog_out(o) for o in rows],
        total=int(total or 0),
        page=page,
        page_size=page_size,
        stats=await _oplog_stats(session),
    )


@router.get("/operation-logs/meta")
async def operation_log_meta(
    session: AsyncSession = Depends(get_session),
) -> dict[str, Any]:
    users = (
        await session.execute(
            select(OperationLog.username).distinct().order_by(OperationLog.username)
        )
    ).scalars().all()
    return {
        "users": [u for u in users if u and len(u) <= 64 and "{" not in u],
        "actions": action_catalog(),
    }


@router.get("/operation-logs/export")
async def export_operation_logs(
    start: dt.datetime | None = None,
    end: dt.datetime | None = None,
    username: str | None = None,
    module: str | None = None,
    action: str | None = None,
    risk: str | None = None,
    keyword: str | None = None,
    session: AsyncSession = Depends(get_session),
) -> Response:
    conds = _oplog_conditions(start, end, username, module, action, risk, keyword)
    rows = (
        await session.execute(
            select(OperationLog)
            .where(*conds)
            .order_by(OperationLog.id.desc())
            .limit(5000)
        )
    ).scalars().all()
    buf = io.StringIO()
    writer = csv.writer(buf, lineterminator="\n")
    writer.writerow(
        ["时间", "用户", "模块", "操作", "风险", "对象", "详情", "来源IP", "结果"]
    )
    for o in rows:
        meta = action_meta(o.action)
        writer.writerow(
            [
                o.created_at.isoformat() if o.created_at else "",
                o.username,
                meta["module_label"],
                meta["action_label"],
                "高危" if meta["risk"] == "high" else "普通",
                o.target,
                o.detail or "",
                getattr(o, "source_ip", None) or "",
                getattr(o, "result", None) or "success",
            ]
        )
    return Response(
        content="\ufeff" + buf.getvalue(),
        media_type="text/csv; charset=utf-8",
        headers={"Content-Disposition": 'attachment; filename="operation-logs.csv"'},
    )


@router.get("/settings/summary")
async def settings_summary(
    session: AsyncSession = Depends(get_session),
    user: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    """系统设置首页卡片摘要：制品、版本矩阵、邮件、节点健康与安全状态。"""
    artifacts = (await session.execute(select(RuntimeArtifact))).scalars().all()
    enabled_artifacts = [a for a in artifacts if a.is_enabled]
    runtime_versions = {
        (a.product_version or a.version)
        for a in enabled_artifacts
        if (a.kind or "runtime") == "runtime"
    }

    releases = (await session.execute(select(VersionRelease))).scalars().all()
    missing_artifacts: list[str] = []
    for r in releases:
        try:
            channels = json.loads(r.channels_json or "{}")
        except (json.JSONDecodeError, TypeError):
            channels = {}
        if not isinstance(channels, dict):
            channels = {}
        if r.status in ("current", "supported") and channels.get("client_runtime", "ota") == "ota":
            if r.version not in runtime_versions:
                missing_artifacts.append(r.version)
    recommended = next((r.version for r in releases if r.is_recommended), None)

    smtp = await load_smtp_settings(session) or {}
    recipients = [
        x.strip()
        for x in str(smtp.get("mail_to") or "").replace(";", ",").split(",")
        if x.strip()
    ]
    security = await load_security_settings(session)
    thresholds = await load_health_thresholds(session)
    nodes = (await session.execute(select(Node))).scalars().all()
    warn_nodes = 0
    for n in nodes:
        try:
            metrics = json.loads(n.last_metrics_json or "{}")
        except (json.JSONDecodeError, TypeError):
            metrics = {}
        system = metrics.get("system") if isinstance(metrics, dict) else None
        if not isinstance(system, dict):
            continue
        disk = system.get("disk_root") if isinstance(system.get("disk_root"), dict) else {}
        cpu = system.get("cpu_percent")
        mem = system.get("mem_percent")
        disk_pct = disk.get("percent")
        if (
            (cpu is not None and cpu >= thresholds["cpu_warn_percent"])
            or (mem is not None and mem >= thresholds["mem_warn_percent"])
            or (disk_pct is not None and disk_pct >= thresholds["disk_warn_percent"])
        ):
            warn_nodes += 1

    return {
        "security": (
            {"initial_password_changed": not password_change_required(security)}
            if user.role == "admin"
            else None
        ),
        "email": {"configured": bool(smtp.get("host") and recipients), "recipients": len(recipients)},
        "artifacts": {
            "count": len(artifacts),
            "enabled": len(enabled_artifacts),
            "total_bytes": int(sum(a.size_bytes or 0 for a in artifacts)),
        },
        "releases": {
            "count": len(releases),
            "recommended": recommended,
            "missing_artifacts": len(missing_artifacts),
        },
        "node_health": {
            "enabled": bool(thresholds.get("enabled")),
            "warn_nodes": warn_nodes,
            "total_nodes": len(nodes),
        },
    }


@router.get("/settings/operation-log")
async def get_operation_log_settings(
    session: AsyncSession = Depends(get_session),
) -> dict[str, Any]:
    return await load_operation_log_settings(session)


@router.put("/settings/operation-log", dependencies=[Depends(require_admin)])
async def put_operation_log_settings(
    body: OperationLogSettingsIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    data = await save_operation_log_settings(session, body.retention_days)
    await _log_op(
        session,
        operator.username,
        "update_operation_log_settings",
        "operation_logs",
        f"retention_days={data['retention_days']}",
    )
    await session.commit()
    return data


@router.get("/meta/countries")
async def list_countries(session: AsyncSession = Depends(get_session)) -> list[str]:
    rows = (await session.execute(select(Line.country).distinct())).all()
    return sorted({r[0] for r in rows if r[0]})


def _client_device_online(device: ClientDevice) -> bool:
    if not device.last_seen_at:
        return False
    return seconds_ago(device.last_seen_at) <= settings.client_offline_threshold_seconds


def _tombstone_online(tomb: ClientDeviceTombstone) -> bool:
    if not tomb.last_seen_at:
        return False
    return seconds_ago(tomb.last_seen_at) <= settings.client_offline_threshold_seconds


def _derive_client_device_states(
    device: ClientDevice,
) -> tuple[str, str, str | None, bool | None]:
    online = _client_device_online(device)
    management_state = "online" if online else "offline"
    if not online:
        return management_state, "unknown", None, None

    line = device.line
    if device.line_id is None:
        if device.code_cleared_at is not None:
            return management_state, "unbound", "awaiting_line", None
        return management_state, "unbound", "line_unbound", None
    if line is None:
        return management_state, "suspended", "line_deleted", None
    if not line.is_enabled:
        return management_state, "suspended", "line_disabled", False

    node = line.node
    if node and not node_is_online(node):
        return management_state, "degraded", "node_offline", True

    if device.last_metrics_json:
        try:
            metrics = json.loads(device.last_metrics_json)
            agent_state = str(metrics.get("agent_state") or "").strip()
            if agent_state and agent_state != "active":
                return management_state, "degraded", "agent_not_active", True
        except json.JSONDecodeError:
            pass

    # 隧道连通性：客户端与节点都在线时，再用两端上报的握手/接口状态判定。
    tunnel = evaluate_tunnel(line, node, device)
    if tunnel.status == "critical":
        return management_state, "degraded", "tunnel_down", True
    if tunnel.status == "degraded":
        return management_state, "degraded", "tunnel_degraded", True

    return management_state, "active", None, True


def _reverse_session_urls(device: ClientDevice) -> dict[str, str | None]:
    urls: dict[str, str | None] = {
        "ssh": None,
        "web": None,
        "flash": None,
    }
    if device.reverse_ssh_port:
        urls["ssh"] = f"ssh://127.0.0.1:{device.reverse_ssh_port}"
    if device.id:
        urls["web"] = f"/remote/{device.id}/web/"
        urls["flash"] = f"/remote/{device.id}/flash/"
    return urls


def _reverse_session_out(device: ClientDevice) -> ReverseSSHSessionOut:
    state = session_state(device)
    ready = tunnel_ready(device) if session_active(device) else False
    if session_active(device) and not ready:
        state = "connecting"
    if ready:
        state = "ready"
    ports = None
    if device.reverse_ssh_port or device.reverse_http_port or device.reverse_web_port:
        ports = ReverseSSHPortsOut(
            ssh=device.reverse_ssh_port,
            http=device.reverse_http_port,
            web=device.reverse_web_port,
        )
    targets: list[str] = []
    raw = device.reverse_ssh_session_targets or ""
    if raw:
        try:
            targets = json.loads(raw)
        except json.JSONDecodeError:
            targets = [t.strip() for t in raw.split(",") if t.strip()]
    msg = None
    if not device.ssh_public_key:
        msg = "设备尚未注册 SSH 公钥"
    elif not device.reverse_ssh_port:
        msg = "未分配反代端口"
    return ReverseSSHSessionOut(
        state=state,
        expires_at=device.reverse_ssh_session_expires_at,
        tunnel_ready=ready,
        ports=ports,
        targets=targets,
        urls=_reverse_session_urls(device),
        message=msg,
    )


def _client_device_list_item(
    device: ClientDevice, *, group_ids: list[int] | None = None
) -> ClientDeviceListItem:
    line = device.line
    management_state, service_state, service_reason, line_enabled = _derive_client_device_states(device)
    last_upgrade = None
    if device.last_upgrade_json:
        try:
            last_upgrade = json.loads(device.last_upgrade_json)
        except json.JSONDecodeError:
            last_upgrade = None
    subscribed_ids: list[int] | None = None
    if device.subscribed_object_group_ids:
        try:
            subscribed_ids = [int(i) for i in json.loads(device.subscribed_object_group_ids)]
        except (json.JSONDecodeError, ValueError, TypeError):
            subscribed_ids = None
    min_fv = getattr(line, "min_firmware_version", None) if line is not None else None
    if line is None or not device.agent_version:
        firmware_compat = "unknown"
    elif _firmware_supports(device, line):
        firmware_compat = "ok"
    else:
        firmware_compat = "too_old"
    return ClientDeviceListItem(
        id=device.id,
        name=device.name,
        device_key=device.device_key,
        lan_mac=device.lan_mac,
        device_id=device.device_id,
        line_id=device.line_id,
        line_tid=line.tid if line else None,
        reverse_ssh_port=device.reverse_ssh_port,
        reverse_http_port=device.reverse_http_port,
        reverse_web_port=device.reverse_web_port,
        ssh_public_key_registered=bool(device.ssh_public_key),
        reverse_ssh_session_state=session_state(device),
        proxy_mode=device.proxy_mode or "gateway",
        routing_scheme=device.routing_scheme or "split",
        name_source=(device.name_source or "auto"),
        code_cleared=device.code_cleared_at is not None,
        last_upgrade=last_upgrade,
        online=_client_device_online(device),
        binding_revoked_at=device.binding_revoked_at,
        management_state=management_state,
        service_state=service_state,
        service_reason=service_reason,
        line_enabled=line_enabled,
        last_seen_at=device.last_seen_at,
        agent_version=device.agent_version,
        base_version=device.base_version,
        board_model=device.board_model,
        device_arch=device.device_arch,
        min_firmware_version=min_fv,
        firmware_compat=firmware_compat,
        created_at=device.created_at,
        subscribed_object_group_ids=subscribed_ids,
        group_ids=group_ids or [],
    )


async def _device_group_map(
    session: AsyncSession, device_ids: list[int]
) -> dict[int, list[int]]:
    """device_id -> 所属分组 id 列表（多对多）。"""
    if not device_ids:
        return {}
    rows = (
        await session.execute(
            select(
                ClientDeviceGroupMember.device_id,
                ClientDeviceGroupMember.group_id,
            )
            .where(ClientDeviceGroupMember.device_id.in_(device_ids))
            .order_by(ClientDeviceGroupMember.group_id)
        )
    ).all()
    out: dict[int, list[int]] = {}
    for device_id, group_id in rows:
        out.setdefault(int(device_id), []).append(int(group_id))
    return out


@router.get("/client-devices", response_model=PaginatedClientDevices)
async def list_client_devices(
    session: AsyncSession = Depends(get_session),
    search: str | None = None,
    online: bool | None = None,
    page: int = Query(1, ge=1),
    page_size: int = Query(50, ge=1, le=200),
) -> PaginatedClientDevices:
    stmt = select(ClientDevice).options(
        selectinload(ClientDevice.line).selectinload(Line.node)
    )
    count_base = select(func.count(ClientDevice.id))

    if search:
        q = f"%{search}%"
        filt = or_(
            ClientDevice.name.ilike(q),
            ClientDevice.device_key.ilike(q),
            ClientDevice.device_id.ilike(q),
            ClientDevice.lan_mac.ilike(q),
        )
        stmt = stmt.where(filt)
        count_base = count_base.where(filt)

    rows = (await session.execute(stmt.order_by(ClientDevice.id.desc()))).scalars().all()
    group_map = await _device_group_map(session, [d.id for d in rows])
    items = [
        _client_device_list_item(d, group_ids=group_map.get(d.id)) for d in rows
    ]
    if online is not None:
        items = [i for i in items if i.online == online]
    total = len(items)
    start = (page - 1) * page_size
    page_items = items[start : start + page_size]
    return PaginatedClientDevices(total=total, items=page_items)


@router.get(
    "/client-devices/tombstones",
    response_model=list[ClientDeviceTombstoneOut],
    dependencies=[Depends(require_action("read"))],
)
async def list_client_device_tombstones(
    session: AsyncSession = Depends(get_session),
    include_reclaimed: bool = Query(False),
    search: str | None = Query(None, description="按 device_key / 原名称 / MAC 模糊搜索"),
) -> list[ClientDeviceTombstoneOut]:
    # 已认领墓碑只作历史记录，超过保留期自动清理；不影响任何在用黑名单（未认领记录永不自动删）。
    await session.execute(
        delete(ClientDeviceTombstone).where(
            ClientDeviceTombstone.reclaimed_at.is_not(None),
            ClientDeviceTombstone.reclaimed_at
            < utc_now() - dt.timedelta(days=TOMBSTONE_RETENTION_DAYS),
        )
    )
    await session.commit()
    stmt = select(ClientDeviceTombstone).order_by(ClientDeviceTombstone.retired_at.desc())
    if not include_reclaimed:
        stmt = stmt.where(ClientDeviceTombstone.reclaimed_at.is_(None))
    if search and search.strip():
        like = f"%{search.strip()}%"
        stmt = stmt.where(
            or_(
                ClientDeviceTombstone.device_key.ilike(like),
                ClientDeviceTombstone.former_name.ilike(like),
                ClientDeviceTombstone.lan_mac.ilike(like),
            )
        )
    rows = (await session.execute(stmt)).scalars().all()
    return [
        ClientDeviceTombstoneOut(
            id=r.id,
            device_key=r.device_key,
            former_device_id=r.former_device_id,
            former_name=r.former_name,
            lan_mac=r.lan_mac,
            retired_at=r.retired_at,
            retired_by=r.retired_by,
            reclaimed_at=r.reclaimed_at,
            last_seen_at=r.last_seen_at,
            online=_tombstone_online(r),
        )
        for r in rows
    ]


@router.post(
    "/client-devices/tombstones/delete",
    dependencies=[Depends(require_action("delete"))],
)
async def purge_client_device_tombstones(
    body: ClientDeviceTombstonePurgeIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    """删除已退库墓碑。删除即解除 device_key 黑名单：设备再次上线会被当作新设备。

    安全约束（防误删在客户现场、运维无法物理接触的设备）：
      - 在线设备（last_seen_at 新鲜）：可直接删除；
      - 离线设备：默认禁止；仅当系统设置开启「离线强制删除」、退库时间超过阈值，
        且请求带 force=true（需 write_critical 权限）时才放行；
      - 已认领墓碑（reclaimed_at 非空）只是历史记录，设备已回到在用列表，删除无副作用，不受约束。
    """
    if not body.confirm:
        raise HTTPException(400, "destructive action requires confirm=true")
    # 带 force 删除离线设备需要更高权限。
    if body.force:
        assert_role_action(operator.role, "write_critical")

    ids = [int(i) for i in body.ids]
    rows = (
        await session.execute(
            select(ClientDeviceTombstone).where(ClientDeviceTombstone.id.in_(ids))
        )
    ).scalars().all()
    if not rows:
        raise HTTPException(404, "tombstone not found")

    policy = await load_policy(session)
    force_enabled, force_days = force_offline_allowed(policy)
    now = utc_now()
    blocked: list[str] = []
    for row in rows:
        if row.reclaimed_at is not None:
            continue  # 已认领历史记录，删除无副作用
        if _tombstone_online(row):
            continue  # 在线，允许删除
        # 离线：默认禁止。
        retired_dt = ensure_utc(row.retired_at)
        retired_days = (now - retired_dt).days if retired_dt else 0
        timeout_ok = force_enabled and retired_days >= force_days
        if not (body.force and timeout_ok):
            if not force_enabled:
                blocked.append(f"{row.device_key}（离线，系统未开启离线删除）")
            else:
                blocked.append(
                    f"{row.device_key}（离线，退库 {retired_days} 天，未满 {force_days} 天）"
                )
    if blocked:
        suffix = "" if len(blocked) <= 5 else f" 等 {len(blocked)} 条"
        raise HTTPException(
            409,
            "存在离线退库设备，禁止删除：需待设备上线并确认在控后再删除；"
            "或在系统设置开启「离线强制删除」并满足超时后带 force 删除。"
            " 被拦：" + "；".join(blocked[:5]) + suffix,
        )

    keys = ", ".join(r.device_key for r in rows[:5])
    for row in rows:
        await session.delete(row)
    await _log_op(
        session,
        operator.username,
        "purge_client_device_tombstones",
        keys,
        f"count={len(rows)} ids={ids} force={body.force}",
    )
    await session.commit()
    return {
        "ok": True,
        "deleted": len(rows),
        "message": (
            f"已删除 {len(rows)} 条退库记录；对应 device_key 黑名单已解除，"
            "设备再次上线会作为新设备入库（需重新分配线路）。"
        ),
    }


@router.post(
    "/client-devices/reclaim",
    response_model=ClientDeviceDetailOut,
    dependencies=[Depends(require_action("write_safe"))],
)
async def reclaim_client_device(
    body: ClientDeviceReclaimIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> ClientDeviceDetailOut:
    """Re-admit a hard-retired device_key into platform custody (unbound / awaiting line)."""
    device_key = body.device_key.strip().upper()
    tomb = (
        await session.execute(
            select(ClientDeviceTombstone).where(
                ClientDeviceTombstone.device_key == device_key,
                ClientDeviceTombstone.reclaimed_at.is_(None),
            )
        )
    ).scalars().first()
    if not tomb:
        raise HTTPException(404, "no active tombstone for this device_key")

    existing = (
        await session.execute(select(ClientDevice).where(ClientDevice.device_key == device_key))
    ).scalars().first()
    if existing:
        raise HTTPException(409, "device already exists in inventory")

    name = (body.name or "").strip() or (tomb.former_name or device_key)
    device = ClientDevice(
        device_key=device_key,
        name=name,
        name_source="admin" if body.name else "auto",
        lan_mac=tomb.lan_mac,
        device_id=device_key,
        line_id=None,
        binding_revoked_at=utc_now(),
        code_cleared_at=utc_now(),
        is_active=True,
    )
    session.add(device)
    await session.flush()
    await ensure_device_reverse_ports(session, device)

    tomb.reclaimed_at = utc_now()
    session.add(tomb)
    await _log_op(
        session,
        operator.username,
        "reclaim_client_device",
        device_key,
        f"former_id={tomb.former_device_id}",
    )
    await session.commit()
    return await get_client_device(device.id, session)


# ---------- 设备出口（主出口 + 分流出口，ADR-0004） ----------

MAX_DEVICE_EGRESSES = 5  # 含主出口（ADR-0004 D6）


def _version_tuple(text: str | None) -> tuple[int, int, int] | None:
    nums = re.findall(r"\d+", text or "")
    if not nums:
        return None
    padded = (nums + ["0", "0"])[:3]
    return tuple(int(n) for n in padded)  # type: ignore[return-value]


def _firmware_supports(device: ClientDevice, line: Line) -> bool:
    """未知版本放行；显式低于线路 min_firmware_version 才拦截。"""
    minimum = getattr(line, "min_firmware_version", None)
    if not minimum:
        return True
    current = _version_tuple(getattr(device, "agent_version", None))
    required = _version_tuple(minimum)
    if current is None or required is None:
        return True
    return current >= required


async def _egress_rows_out(
    session: AsyncSession,
    device: ClientDevice,
    rows: list[DeviceEgress],
) -> list[DeviceEgressOut]:
    line_ids = [r.line_id for r in rows]
    primary = await session.get(Line, device.line_id) if device.line_id else None
    if primary is not None:
        line_ids.append(primary.id)
    lines = {
        ln.id: ln
        for ln in (
            await session.execute(
                select(Line).where(Line.id.in_(line_ids)).options(selectinload(Line.node))
            )
        ).scalars().all()
    }

    out: list[DeviceEgressOut] = []
    if primary is not None:
        tunnel = evaluate_tunnel(primary, primary.node, device)
        out.append(
            DeviceEgressOut(
                id=0,
                device_id=device.id,
                line_id=primary.id,
                role="primary",
                label="主出口",
                is_enabled=primary.is_enabled,
                platform_ref=None,
                line_name=primary.name,
                node_id=primary.node_id,
                node_name=primary.node.name if primary.node else None,
                country=primary.country,
                transport=primary.transport,
                bandwidth_mbps=primary.bandwidth_mbps,
                created_by="system",
                created_at=primary.created_at,
                tunnel_status=tunnel.status,
                last_handshake_age_sec=tunnel.handshake_age_sec,
                message=tunnel.detail,
            )
        )
    for row in rows:
        line = lines.get(row.line_id)
        runtime = _egress_runtime(row)
        status = str(runtime.get("status") or "").strip() or None
        if status is None:
            status = "orphan" if row.orphan else ("disabled" if not row.is_enabled else None)
        handshake_age: int | None = None
        try:
            handshake_at = int(runtime.get("last_handshake") or 0)
        except (TypeError, ValueError):
            handshake_at = 0
        if handshake_at > 0:
            seen = dt.datetime.fromtimestamp(handshake_at, dt.timezone.utc)
            handshake_age = max(0, int((utc_now() - seen).total_seconds()))
        out.append(
            DeviceEgressOut(
                id=row.id,
                device_id=device.id,
                line_id=row.line_id,
                role=row.role,
                label=row.label,
                is_enabled=row.is_enabled,
                platform_ref=secondary_egress_ref(row.line_id),
                line_name=line.name if line else None,
                node_id=line.node_id if line else None,
                node_name=line.node.name if line and line.node else None,
                country=line.country if line else None,
                transport=line.transport if line else None,
                bandwidth_mbps=line.bandwidth_mbps if line else None,
                created_by=row.created_by,
                created_at=row.created_at,
                tunnel_status=status,
                iface=runtime.get("iface") or None,
                mark=runtime.get("mark") or None,
                table=runtime.get("table") or None,
                pref=runtime.get("pref") or None,
                last_handshake_age_sec=handshake_age,
                rx_bytes=runtime.get("rx_bytes"),
                tx_bytes=runtime.get("tx_bytes"),
                message=runtime.get("message") or None,
                orphan=bool(row.orphan),
                runtime_at=row.runtime_at,
            )
        )
    return out


def _egress_runtime(row: DeviceEgress) -> dict[str, Any]:
    """解析心跳写入的出口运行态快照；损坏或缺失时返回空字典。"""
    if not row.runtime_json:
        return {}
    try:
        raw = json.loads(row.runtime_json)
    except json.JSONDecodeError:
        return {}
    return raw if isinstance(raw, dict) else {}


@router.get("/client-devices/{device_id}/egresses", response_model=list[DeviceEgressOut])
async def list_device_egresses(
    device_id: int,
    session: AsyncSession = Depends(get_session),
) -> list[DeviceEgressOut]:
    device = await session.get(ClientDevice, device_id)
    if not device:
        raise HTTPException(404, "client device not found")
    rows = (
        await session.execute(
            select(DeviceEgress)
            .where(DeviceEgress.device_id == device_id)
            .order_by(DeviceEgress.role.asc(), DeviceEgress.id.asc())
        )
    ).scalars().all()
    return await _egress_rows_out(session, device, list(rows))


@router.post(
    "/client-devices/{device_id}/egresses",
    response_model=DeviceEgressOut,
    dependencies=[Depends(require_action("write_safe"))],
)
async def bind_device_egress(
    device_id: int,
    body: DeviceEgressIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> DeviceEgressOut:
    device = await session.get(ClientDevice, device_id)
    if not device:
        raise HTTPException(404, "client device not found")
    if not device.line_id:
        raise HTTPException(400, "设备尚未绑定主出口线路，无法绑定分流出口")
    line = await session.get(Line, body.line_id)
    if not line:
        raise HTTPException(404, "line not found")
    if not line.is_enabled:
        raise HTTPException(400, "线路未启用，无法作为分流出口")
    if (line.transport or "reality").strip().lower() != "awg":
        raise HTTPException(400, "首期仅支持 awg 线路作为分流出口")
    # 节点按 peer 内网 IP 选择该线路的 SOCKS 出口，只有 client 类型线路
    # 会进入节点的 client_ingress 用户表；forward 类型按 source_cidrs 匹配，
    # 绑定过来会变成无出口的黑洞流量。
    if (getattr(line, "line_type", None) or "client").strip().lower() != "client":
        raise HTTPException(
            400, "仅 client 类型线路可作为分流出口（节点按 peer 内网 IP 选择 SOCKS 出口）"
        )

    existing_rows = (
        await session.execute(
            select(DeviceEgress).where(DeviceEgress.device_id == device_id)
        )
    ).scalars().all()
    if line.id == device.line_id:
        raise HTTPException(409, "该线路已是设备主出口，无需重复绑定")
    if any(r.line_id == line.id for r in existing_rows):
        raise HTTPException(409, "该线路已绑定（或待清理），请先解绑/强制清理")
    enabled_count = sum(1 for r in existing_rows if r.is_enabled)
    if enabled_count + 1 >= MAX_DEVICE_EGRESSES:  # +1 = 主出口
        raise HTTPException(400, f"设备出口数量已达上限 {MAX_DEVICE_EGRESSES}（含主出口）")

    # 线路不能被其他设备占用（含被当作主出口）
    holder = (
        await session.execute(
            select(ClientDevice.id)
            .where(ClientDevice.line_id == line.id)
            .where(ClientDevice.id != device_id)
            .limit(1)
        )
    ).scalar_one_or_none()
    if holder is not None:
        raise HTTPException(409, f"线路已绑定到设备 #{holder}")

    # 出口允许共用同一转发节点（如一个马来西亚节点挂多条越南/泰国 SOCKS 线路），
    # 节点侧按每条线路的 peer inner IP 区分 SOCKS 出口；这里只要求线路不重复。
    if not _firmware_supports(device, line):
        raise HTTPException(
            400, "设备固件低于该线路要求，请先升级固件后再绑定分流出口"
        )

    peer = await _awg_peer_for_line(session, line.id)
    if peer is None or (peer.status or "active") != "active":
        raise HTTPException(400, "线路缺少可用的 AWG peer，请先在线路上完成 AWG 参数下发")

    egress = DeviceEgress(
        device_id=device_id,
        line_id=line.id,
        role="secondary",
        label=(body.label or "").strip() or line.name,
        is_enabled=True,
        created_by=operator.username,
    )
    session.add(egress)
    await session.flush()
    rows_out = await _egress_rows_out(session, device, [egress])
    created_out = next(r for r in rows_out if r.role == "secondary")
    await _log_op(
        session,
        operator.username,
        "egress_bind",
        f"device#{device_id}",
        f"line={line.id} ref={secondary_egress_ref(line.id)}",
    )
    await session.commit()
    return created_out


@router.patch(
    "/client-devices/{device_id}/egresses/{egress_id}",
    response_model=DeviceEgressOut,
    dependencies=[Depends(require_action("write_safe"))],
)
async def update_device_egress(
    device_id: int,
    egress_id: int,
    body: DeviceEgressPatchIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> DeviceEgressOut:
    device = await session.get(ClientDevice, device_id)
    egress = await session.get(DeviceEgress, egress_id)
    if not device or not egress or egress.device_id != device_id:
        raise HTTPException(404, "egress not found")
    if body.label is not None:
        egress.label = body.label.strip() or None
    if body.is_enabled is not None:
        egress.is_enabled = body.is_enabled
    session.add(egress)
    await session.flush()
    rows_out = await _egress_rows_out(session, device, [egress])
    updated_out = next(r for r in rows_out if r.role == "secondary")
    await _log_op(
        session,
        operator.username,
        "egress_update",
        f"device#{device_id}",
        f"line={egress.line_id} enabled={egress.is_enabled}",
    )
    await session.commit()
    return updated_out


@router.delete(
    "/client-devices/{device_id}/egresses/{egress_id}",
    dependencies=[Depends(require_action("write_safe"))],
)
async def unbind_device_egress(
    device_id: int,
    egress_id: int,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    """软解绑：保留记录并禁用，等待盒子侧确认隧道已清理（或 orphan）。"""
    egress = await session.get(DeviceEgress, egress_id)
    if not egress or egress.device_id != device_id:
        raise HTTPException(404, "egress not found")
    line_id = egress.line_id
    egress.is_enabled = False
    session.add(egress)
    await _log_op(
        session,
        operator.username,
        "egress_unbind",
        f"device#{device_id}",
        f"line={line_id} ref={secondary_egress_ref(line_id)}",
    )
    await session.commit()
    return {
        "ok": True,
        "pending_cleanup": True,
        "platform_ref": secondary_egress_ref(line_id),
        "message": (
            "已停止下发该分流出口；若盒子端仍有策略引用，隧道会保留并标记 orphan，"
            "清理策略后可执行强制清理。"
        ),
    }


@router.post(
    "/client-devices/{device_id}/egresses/{egress_id}/force-clean",
    dependencies=[Depends(require_action("write_safe"))],
)
async def force_clean_device_egress(
    device_id: int,
    egress_id: int,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    """强制清理：删除平台记录，释放线路占用（需确认盒子端策略已解除）。"""
    egress = await session.get(DeviceEgress, egress_id)
    if not egress or egress.device_id != device_id:
        raise HTTPException(404, "egress not found")
    if egress.is_enabled:
        raise HTTPException(400, "请先解绑再强制清理")
    line_id = egress.line_id
    await session.delete(egress)
    await _log_op(
        session,
        operator.username,
        "egress_force_clean",
        f"device#{device_id}",
        f"line={line_id} ref={secondary_egress_ref(line_id)}",
    )
    await session.commit()
    return {"ok": True, "line_id": line_id}


async def _client_metrics_thresholds(session: AsyncSession) -> dict[str, Any]:
    """设备详情页按阈值染色用的精简阈值（与盒子资源告警同源）。"""
    thresholds = await load_health_thresholds(session)
    return {
        "enabled": bool(thresholds.get("enabled", True)),
        "cpu_warn": int(thresholds["cpu_warn_percent"]),
        "cpu_critical": int(thresholds["cpu_critical_percent"]),
        "mem_warn": int(thresholds["mem_warn_percent"]),
        "mem_critical": int(thresholds["mem_critical_percent"]),
        "conn_enabled": bool(thresholds.get("client_conn_enabled", False)),
        "conn_warn": int(thresholds["client_conn_warn_count"]),
        "conn_critical": int(thresholds["client_conn_critical_count"]),
    }


@router.get("/client-devices/{device_id}", response_model=ClientDeviceDetailOut)
async def get_client_device(
    device_id: int,
    session: AsyncSession = Depends(get_session),
) -> ClientDeviceDetailOut:
    stmt = (
        select(ClientDevice)
        .where(ClientDevice.id == device_id)
        .options(selectinload(ClientDevice.line).selectinload(Line.node))
    )
    device = (await session.execute(stmt)).scalars().first()
    if not device:
        raise HTTPException(404, "client device not found")

    group_map = await _device_group_map(session, [device.id])
    base = _client_device_list_item(device, group_ids=group_map.get(device.id))
    # 推荐版本由升级中心按版本矩阵 + 设备底包/架构计算（平台为事实源）。
    from .upgrade_center import recommend_for_device

    base.recommended_version = await recommend_for_device(session, device)
    metrics = None
    if device.last_metrics_json:
        try:
            metrics = json.loads(device.last_metrics_json)
        except json.JSONDecodeError:
            metrics = None

    line = device.line
    tunnel = evaluate_tunnel(line, line.node if line else None, device)
    ssh_url = None
    web_url = None
    flash_url = None
    if device.reverse_ssh_port:
        ssh_url = f"ssh://127.0.0.1:{device.reverse_ssh_port}"
    if device.id:
        web_url = f"/remote/{device.id}/web/"
        flash_url = f"/remote/{device.id}/flash/"

    return ClientDeviceDetailOut(
        **base.model_dump(),
        metrics=metrics,
        line_name=line.name if line else None,
        line_country=line.country if line else None,
        line_transport=line.transport if line else None,
        node_name=line.node.name if line and line.node else None,
        tunnel_state=tunnel.status,
        tunnel_detail=tunnel.detail,
        tunnel_handshake_age_sec=tunnel.handshake_age_sec,
        egress_drift_since=device.egress_drift_since,
        transport_updated_by=line.transport_updated_by if line else None,
        transport_updated_at=line.transport_updated_at if line else None,
        ssh_connect_url=ssh_url,
        web_remote_url=web_url,
        flash_remote_url=flash_url,
        metrics_thresholds=await _client_metrics_thresholds(session),
    )


@router.patch("/client-devices/{device_id}", response_model=ClientDeviceDetailOut, dependencies=[Depends(require_action("write_safe"))])
async def update_client_device(
    device_id: int,
    body: ClientDeviceUpdateIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> ClientDeviceDetailOut:
    device = await session.get(ClientDevice, device_id)
    if not device:
        raise HTTPException(404, "client device not found")

    body = filter_client_device_update(operator.role, body)
    data = body.model_dump(exclude_unset=True)
    if "line_id" in data and data["line_id"] is not None:
        line = await session.get(Line, data["line_id"])
        if not line:
            raise HTTPException(400, "line not found")
        bound = (
            await session.execute(
                select(ClientDevice).where(
                    ClientDevice.line_id == data["line_id"],
                    ClientDevice.id != device_id,
                )
            )
        ).scalars().first()
        if bound:
            raise HTTPException(409, "line already bound to another device")

    if "name" in data and data["name"] is not None:
        trimmed = str(data["name"]).strip()
        if not trimmed:
            raise HTTPException(400, "device name cannot be empty")
        data["name"] = trimmed
        device.name_source = "admin"

    if "line_id" in data:
        if data["line_id"] is None:
            device.binding_revoked_at = utc_now()
        else:
            device.binding_revoked_at = None
            device.code_cleared_at = None

    if "subscribed_object_group_ids" in data:
        # list[int] → JSON text for DB Text column
        ids = data.pop("subscribed_object_group_ids")
        if ids is None:
            device.subscribed_object_group_ids = None
        else:
            ids = [int(i) for i in ids]
            # validate these groups actually exist
            existing = (await session.execute(
                select(ObjectGroup.id).where(ObjectGroup.id.in_(ids))
            )).scalars().all()
            missing = [i for i in ids if i not in existing]
            if missing:
                raise HTTPException(400, f"object group(s) not found: {missing}")
            device.subscribed_object_group_ids = json.dumps(ids)

    prev_line_id = device.line_id
    for k, v in data.items():
        setattr(device, k, v)
    session.add(device)

    # 改线后把新线路码推送给盒子（复用 ADR-0005 的 pending_device_command / 心跳下发通道）。
    # 盒子的 activation.b32 是线路意图权威存储（PROJECT_CONSTRAINTS），平台只改 DB line_id
    # 而不同步本地码，盒子 tick 会因本地码与 state 不一致强制重激活，撞上 409 死循环（Issue 1）。
    # 这里先确保 line_code_b32 已生成再排队 flash_line_code；平台 DB line_id 已先更新为该线路，
    # 盒子收到后重激活不会再 409。
    if (
        "line_id" in data
        and data["line_id"] is not None
        and data["line_id"] != prev_line_id
        and line is not None
    ):
        node = await session.get(Node, line.node_id)
        code = line.line_code_b32 or ""
        if node is not None:
            code = await _sync_line_code(session, line, node, commit=False)
        if code:
            device.current_config_version = None  # 强制盒子重新拉取新线路配置
            device.pending_device_command_json = json.dumps(
                {
                    "action": "flash_line_code",
                    "requestId": str(uuid.uuid4()),
                    "lineCode": code,
                },
                ensure_ascii=False,
            )
            session.add(device)

    await _log_op(session, operator.username, "update_client_device", device.device_key)
    await session.commit()
    return await get_client_device(device_id, session)


@router.post(
    "/client-devices/batch",
    response_model=ClientDeviceBatchResult,
    dependencies=[Depends(require_action("write_safe"))],
)
async def batch_update_client_devices(
    body: ClientDeviceBatchIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> ClientDeviceBatchResult:
    """批量改代理模式 / 对象组订阅。只改平台字段，盒子下次轮询（约 3s）生效。"""
    if body.routing_scheme is None and body.object_group_ids is None:
        raise HTTPException(400, "no fields to update")

    # 复用单台设备的字段级权限：operator 只能改 routing_scheme。
    probe: dict[str, Any] = {}
    if body.routing_scheme is not None:
        probe["routing_scheme"] = body.routing_scheme
    if body.object_group_ids is not None:
        probe["subscribed_object_group_ids"] = body.object_group_ids
    filter_client_device_update(operator.role, ClientDeviceUpdateIn(**probe))

    target_group_ids: list[int] | None = None
    if body.object_group_ids is not None:
        target_group_ids = sorted({int(i) for i in body.object_group_ids})
        if body.object_group_mode in ("append", "replace") and target_group_ids:
            existing = set(
                (
                    await session.execute(
                        select(ObjectGroup.id).where(
                            ObjectGroup.id.in_(target_group_ids)
                        )
                    )
                ).scalars().all()
            )
            missing_groups = [i for i in target_group_ids if i not in existing]
            if missing_groups:
                raise HTTPException(400, f"object group(s) not found: {missing_groups}")

    wanted_ids = list(dict.fromkeys(int(i) for i in body.device_ids))
    rows = (
        await session.execute(select(ClientDevice).where(ClientDevice.id.in_(wanted_ids)))
    ).scalars().all()
    found_ids = {d.id for d in rows}
    missing_devices = [i for i in wanted_ids if i not in found_ids]

    updated = 0
    unchanged = 0
    for device in rows:
        changed = False
        if (
            body.routing_scheme is not None
            and (device.routing_scheme or "split") != body.routing_scheme
        ):
            device.routing_scheme = body.routing_scheme
            changed = True

        if target_group_ids is not None:
            try:
                current = (
                    [int(i) for i in json.loads(device.subscribed_object_group_ids)]
                    if device.subscribed_object_group_ids
                    else []
                )
            except (json.JSONDecodeError, ValueError, TypeError):
                current = []
            if body.object_group_mode == "replace":
                next_ids = target_group_ids
            elif body.object_group_mode == "remove":
                removed = set(target_group_ids)
                next_ids = [i for i in current if i not in removed]
            else:
                next_ids = list(dict.fromkeys(current + target_group_ids))
            if next_ids != current:
                device.subscribed_object_group_ids = json.dumps(next_ids)
                changed = True

        if changed:
            session.add(device)
            updated += 1
        else:
            unchanged += 1

    detail_parts: list[str] = []
    if body.routing_scheme is not None:
        detail_parts.append(f"routing_scheme={body.routing_scheme}")
    if target_group_ids is not None:
        detail_parts.append(
            f"object_groups[{body.object_group_mode}]={target_group_ids}"
        )
    detail_parts.append(f"updated={updated}/{len(rows)}")
    await _log_op(
        session,
        operator.username,
        "batch_update_client_devices",
        f"devices={len(wanted_ids)}",
        "; ".join(detail_parts),
    )
    await session.commit()

    msg = f"已更新 {updated} 台设备，{unchanged} 台无需变更。"
    if missing_devices:
        msg += f" {len(missing_devices)} 台设备不存在已跳过。"
    return ClientDeviceBatchResult(
        updated=updated,
        unchanged=unchanged,
        missing=missing_devices,
        routing_scheme=body.routing_scheme,
        object_group_mode=(
            body.object_group_mode if target_group_ids is not None else None
        ),
        message=msg,
    )


@router.post(
    "/client-devices/{device_id}/upgrade",
    response_model=ClientDeviceDetailOut,
    dependencies=[Depends(require_action("write_safe"))],
)
async def upgrade_client_device(
    device_id: int,
    body: ClientDeviceUpgradeIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> ClientDeviceDetailOut:
    """Queue a single-device runtime OTA (delivered on next heartbeat)."""
    device = await session.get(ClientDevice, device_id)
    if not device:
        raise HTTPException(404, "client device not found")
    artifact = await session.get(RuntimeArtifact, body.artifact_id)
    if not artifact:
        raise HTTPException(404, "artifact not found")
    await queue_device_upgrade(session, device, artifact, operator.username)
    await _log_op(
        session,
        operator.username,
        "queue_runtime_upgrade",
        device.device_key,
        f"artifact={artifact.id} version={artifact.version}",
    )
    await session.commit()
    return await get_client_device(device_id, session)


@router.post(
    "/client-devices/{device_id}/factory-reset-soft",
    response_model=ClientDeviceDetailOut,
    dependencies=[Depends(require_action("write_safe"))],
)
async def soft_factory_reset_client_device(
    device_id: int,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> ClientDeviceDetailOut:
    """Unbind + clear local line code via heartbeat command; keep token / platform custody."""
    device = await session.get(ClientDevice, device_id)
    if not device:
        raise HTTPException(404, "client device not found")

    request_id = str(uuid.uuid4())
    device.line_id = None
    device.binding_revoked_at = utc_now()
    # code_cleared_at 只在盒子 ACK 时由心跳置位（clients.py）；这里若立即置位，
    # 硬退库校验就形同虚设 —— 设备记录被删后盒子再也拿不到这条命令。
    device.pending_device_command_json = json.dumps(
        {"action": "factory_reset_soft", "requestId": request_id},
        ensure_ascii=False,
    )
    session.add(device)
    await _log_op(
        session,
        operator.username,
        "soft_factory_reset",
        device.device_key,
        f"id={device_id} request_id={request_id}",
    )
    await session.commit()
    return await get_client_device(device_id, session)


@router.delete("/client-devices/{device_id}", dependencies=[Depends(require_action("write_safe"))])
async def delete_client_device(
    device_id: int,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
    confirm: bool = Query(False, description="Must be true to hard-retire device"),
    force: bool = Query(False, description="Hard-retire even if the box has not acked the soft reset"),
) -> dict[str, str | bool]:
    """Hard retire: requires soft factory reset first; writes tombstone + port cooldown."""
    if not confirm:
        raise HTTPException(
            400,
            "destructive action requires confirm=true — hard retire releases remote ports into cooldown",
        )
    device = await session.get(ClientDevice, device_id)
    if not device:
        raise HTTPException(404, "client device not found")

    assert_client_device_deletable(
        operator.role,
        device,
        online=_client_device_online(device),
    )

    if device.line_id is not None:
        raise HTTPException(
            400,
            "硬退库前须先执行软恢复出厂（解除线路绑定并清除线路码）",
        )
    if device.code_cleared_at is None and not force:
        raise HTTPException(
            400,
            "盒子尚未确认已清除线路码（软恢复出厂 ACK）；请等设备在线完成一次心跳，"
            "设备已离线/退网时可加 force=true 强制退库",
        )

    label = device.name or device.device_key
    device_key = device.device_key
    await release_device_reverse_ports(session, device)

    existing_tomb = (
        await session.execute(
            select(ClientDeviceTombstone).where(ClientDeviceTombstone.device_key == device_key)
        )
    ).scalars().first()
    if existing_tomb is None:
        session.add(
            ClientDeviceTombstone(
                device_key=device_key,
                former_device_id=device.id,
                former_name=device.name,
                lan_mac=device.lan_mac,
                retired_at=utc_now(),
                retired_by=operator.username,
                reclaimed_at=None,
            )
        )
    else:
        existing_tomb.former_device_id = device.id
        existing_tomb.former_name = device.name
        existing_tomb.lan_mac = device.lan_mac
        existing_tomb.retired_at = utc_now()
        existing_tomb.retired_by = operator.username
        existing_tomb.reclaimed_at = None
        session.add(existing_tomb)

    await _log_op(
        session,
        operator.username,
        "hard_retire_client_device",
        label,
        f"id={device_id}" + (" forced_without_ack" if device.code_cleared_at is None else ""),
    )
    # SQLite 默认不强制外键级联，硬退库时显式清理分组归属，避免孤儿成员。
    await session.execute(
        delete(ClientDeviceGroupMember).where(
            ClientDeviceGroupMember.device_id == device_id
        )
    )
    await session.delete(device)
    await session.commit()
    await sync_authorized_keys(session)
    cooldown = settings.reverse_ssh_port_release_cooldown_seconds
    return {
        "ok": True,
        "message": (
            "设备已硬退库；平台不再管控。同 MAC 须管理员「重新认领」后方可入库。"
            f" 远程端口已进入 {cooldown}s 冷却期。"
        ),
    }


@router.post("/client-devices/{device_id}/reverse-ssh/session", response_model=ReverseSSHSessionOut, dependencies=[Depends(require_action("write_safe"))])
async def start_reverse_ssh_session(
    device_id: int,
    body: ReverseSSHSessionIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> ReverseSSHSessionOut:
    device = await session.get(ClientDevice, device_id)
    if not device:
        raise HTTPException(404, "client device not found")
    if not _client_device_online(device):
        raise HTTPException(400, "device offline")
    if not device.ssh_public_key:
        raise HTTPException(400, "device ssh public key not registered")
    try:
        await ensure_device_reverse_ports(session, device)
    except RuntimeError as exc:
        raise HTTPException(503, str(exc)) from exc
    if not device.reverse_ssh_port or not device.reverse_http_port:
        raise HTTPException(400, "reverse ports not allocated")

    targets = [t.strip().lower() for t in (body.targets or ["ssh"]) if t.strip()]
    allowed = {"ssh", "web", "flash"}
    targets = [t for t in targets if t in allowed] or ["ssh"]
    # Always forward SSH + HTTP together so Web 管理 does not require a second reconnect.
    merged: list[str] = []
    for t in list(dict.fromkeys(targets + ["ssh", "web"])):
        if t in allowed:
            merged.append(t)

    prev_targets = parse_session_targets(device) if session_active(device) else []
    targets_changed = set(merged) != set(prev_targets)

    prev_json = device.reverse_ssh_session_targets
    device.reverse_ssh_session_targets = json.dumps(merged)
    already_ready = session_active(device) and tunnel_ready(device)
    device.reverse_ssh_session_targets = prev_json

    ttl = body.ttl_seconds or settings.reverse_ssh_session_ttl_seconds
    device.reverse_ssh_session_expires_at = utc_now() + dt.timedelta(seconds=ttl)
    device.reverse_ssh_session_targets = json.dumps(merged)
    if not already_ready or targets_changed:
        device.reverse_ssh_tunnel_reported_at = None
    session.add(device)
    await _log_op(session, operator.username, "reverse_ssh_session_start", device.device_key, ",".join(merged))
    await session.commit()
    return _reverse_session_out(device)


@router.get("/client-devices/{device_id}/reverse-ssh/session", response_model=ReverseSSHSessionOut)
async def get_reverse_ssh_session(
    device_id: int,
    session: AsyncSession = Depends(get_session),
) -> ReverseSSHSessionOut:
    device = await session.get(ClientDevice, device_id)
    if not device:
        raise HTTPException(404, "client device not found")
    exp = ensure_utc(device.reverse_ssh_session_expires_at)
    if exp is not None and utc_now() >= exp:
        device.reverse_ssh_session_expires_at = None
        device.reverse_ssh_tunnel_reported_at = None
        session.add(device)
        await session.commit()
    return _reverse_session_out(device)


@router.delete("/client-devices/{device_id}/reverse-ssh/session", response_model=ReverseSSHSessionOut, dependencies=[Depends(require_action("write_safe"))])
async def stop_reverse_ssh_session(
    device_id: int,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> ReverseSSHSessionOut:
    device = await session.get(ClientDevice, device_id)
    if not device:
        raise HTTPException(404, "client device not found")
    device.reverse_ssh_session_expires_at = None
    device.reverse_ssh_tunnel_reported_at = None
    device.reverse_ssh_session_targets = None
    session.add(device)
    await _log_op(session, operator.username, "reverse_ssh_session_stop", device.device_key)
    await session.commit()
    return _reverse_session_out(device)


@router.get("/lines/{line_id}/line-code", dependencies=[Depends(require_action("read_sensitive"))])
async def get_line_code(
    line_id: int,
    session: AsyncSession = Depends(get_session),
) -> dict[str, str]:
    stmt = select(Line).where(Line.id == line_id).options(selectinload(Line.node))
    line = (await session.execute(stmt)).scalars().first()
    if not line or not line.node:
        raise HTTPException(404, "line not found")
    if (line.line_type or "client") != "client":
        raise HTTPException(400, "not a client line")
    code = await _sync_line_code(session, line, line.node)
    return _line_code_response(line, code)


@router.post("/lines/{line_id}/line-code/refresh", dependencies=[Depends(require_action("write_safe"))])
async def refresh_line_code_endpoint(
    line_id: int,
    rotate_uuid: bool = Query(False, description="生成新 UUID 并使旧线码失效"),
    force: bool = Query(False, description="节点出口异常时仍强制刷新"),
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, str]:
    """Re-encode line code from current DB fields (uuid/node/server). Fixes uuid mismatch."""
    assert_line_code_refresh_allowed(operator.role, rotate_uuid=rotate_uuid)
    stmt = select(Line).where(Line.id == line_id).options(selectinload(Line.node))
    line = (await session.execute(stmt)).scalars().first()
    if not line or not line.node:
        raise HTTPException(404, "line not found")
    if (line.line_type or "client") != "client":
        raise HTTPException(400, "not a client line")
    if not force and getattr(line.node, "egress_ok", True) is False:
        raise HTTPException(
            409,
            f"node egress unavailable ({line.node.egress_reason or 'probe failed'}); "
            "move this line to a healthy node, or pass force=true to override",
        )
    if rotate_uuid or not line.client_uuid:
        line.client_uuid = str(uuid.uuid4())
    code = await _sync_line_code(session, line, line.node, commit=False)
    detail = "forced with degraded egress" if force and not getattr(line.node, "egress_ok", True) else None
    await _log_op(session, operator.username, "refresh_line_code", line.tid, detail=detail)
    await session.commit()
    return _line_code_response(line, code)


@router.get("/platform/bootstrap-code", dependencies=[Depends(require_action("read_sensitive"))])
async def get_platform_bootstrap_code() -> dict[str, str]:
    """Platform-only flash code (control-plane URL); client line codes already embed the same URLs."""
    return {"bootstrap_code_b32": encode_platform_bootstrap_code()}


