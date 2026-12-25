"""Client device API (activation, heartbeat, config pull)."""
from __future__ import annotations

import datetime as dt
import json
import logging
import os
import re
import secrets
from typing import Any

from fastapi import APIRouter, Depends, Header, HTTPException, Query
from sqlalchemy import delete, select, update
from sqlalchemy.exc import IntegrityError, OperationalError
from sqlalchemy.ext.asyncio import AsyncSession
from sqlalchemy.orm import selectinload

from .client_config import (
    build_client_disabled_payload,
    build_client_payload,
    build_client_payload_async,
    client_payload_version,
)
from .client_health import check_device_resource_alerts
from .line_code import decode_line_code as _decode_line_code
from .db import get_session
from .oplog import get_request_ip
from .artifacts import artifacts_root, _artifact_to_out
from .models import (
    AwgPeer,
    ClientDevice,
    ClientDeviceTombstone,
    ClientToken,
    ConfigBundle,
    DeviceEgress,
    FlowStat,
    Line,
    Node,
    OperationLog,
    RuntimeArtifact,
    TransportSwitchLog,
)
from .awg_util import (
    allocate_inner_ip,
    encrypt_secret,
    ensure_node_awg_config,
    generate_keypair,
    generate_preshared_key,
)
from .schemas import (
    ClientActivateIn,
    ClientActivateResponse,
    ClientConfigAckIn,
    ClientPingIn,
    ClientPingOut,
    ClientEgressStatus,
    ClientHeartbeatRequest,
    ClientHeartbeatResponse,
    ClientRuntimeUpdateIn,
    ConfigBundleOut,
    DeviceCommandOut,
    ReverseSSHCommandOut,
    ReverseSSHPortsOut,
    RuntimeArtifactOut,
    UpgradePlanOut,
)
from .reverse_ssh import (
    build_reverse_ssh_command,
    ensure_device_reverse_ports,
    resolve_bastion_host,
    session_active,
    sync_authorized_keys,
    validate_ssh_public_key,
)
from .webssh_keys import webssh_public_key_line
from .security import hash_token, load_token_secrets, new_token
from .settings import settings
from .timeutil import ensure_utc, utc_now

router = APIRouter(prefix="/clients", tags=["clients"])
logger = logging.getLogger(__name__)


def _version_tuple(text: str | None) -> tuple[int, int, int] | None:
    nums = re.findall(r"\d+", text or "")
    if not nums:
        return None
    padded = (nums + ["0", "0"])[:3]
    return tuple(int(n) for n in padded)  # type: ignore[return-value]


def _device_supports_transport(device: ClientDevice, line: Line) -> bool:
    """Unknown versions are allowed; only an explicit lower version blocks."""
    minimum = getattr(line, "min_firmware_version", None) or "2.1.0"
    current = _version_tuple(getattr(device, "agent_version", None))
    required = _version_tuple(minimum)
    if current is None or required is None:
        return True
    return current >= required


async def _auth_client(
    session: AsyncSession,
    authorization: str | None,
) -> ClientDevice:
    if not authorization or not authorization.lower().startswith("bearer "):
        raise HTTPException(status_code=401, detail="missing client token")
    token = authorization.split(" ", 1)[1].strip()
    secrets_cfg = load_token_secrets()
    token_h = hash_token(token, secrets_cfg.salt)
    stmt = (
        select(ClientDevice)
        .join(ClientToken, ClientToken.device_id == ClientDevice.id)
        .where(
            ClientToken.token_hash == token_h,
            ClientToken.revoked_at.is_(None),
            ClientDevice.is_active.is_(True),
        )
        .options(selectinload(ClientDevice.line).selectinload(Line.node))
    )
    device = (await session.execute(stmt)).scalars().first()
    if not device:
        raise HTTPException(status_code=401, detail="invalid client token")
    return device


def _device_key_from_mac(lan_mac: str | None, device_id: str | None) -> str:
    if device_id:
        return device_id.strip().upper()
    if lan_mac:
        return lan_mac.replace(":", "").replace("-", "").upper()
    return secrets.token_hex(8).upper()


_PLACEHOLDER_DEVICE_NAMES = frozenset(
    {
        "",
        "(none)",
        "none",
        "openwrt",
        "immortalwrt",
        "localhost",
        "gfc-client",
    }
)


def _is_placeholder_device_name(name: str | None) -> bool:
    return (name or "").strip().lower() in _PLACEHOLDER_DEVICE_NAMES


def _initial_device_name(requested: str | None, tid: str) -> str:
    """Prefer a real client name; otherwise use line TID for easy identification."""
    name = (requested or "").strip()
    if _is_placeholder_device_name(name):
        return tid
    return name


def _name_source(device: ClientDevice) -> str:
    return (getattr(device, "name_source", None) or "auto").strip().lower()


async def _active_tombstone(
    session: AsyncSession, device_key: str
) -> ClientDeviceTombstone | None:
    return (
        await session.execute(
            select(ClientDeviceTombstone).where(
                ClientDeviceTombstone.device_key == device_key,
                ClientDeviceTombstone.reclaimed_at.is_(None),
            )
        )
    ).scalars().first()


async def _ensure_reverse_ports(session: AsyncSession, device: ClientDevice) -> None:
    await ensure_device_reverse_ports(session, device)


@router.post("/activate", response_model=ClientActivateResponse)
async def activate_client(
    body: ClientActivateIn,
    session: AsyncSession = Depends(get_session),
) -> ClientActivateResponse:
    try:
        payload = _decode_line_code(body.line_code_b32)
    except (ValueError, json.JSONDecodeError) as exc:
        raise HTTPException(400, f"invalid line code: {exc}") from exc

    line_id = payload.get("lineId")
    if not line_id:
        raise HTTPException(400, "line code missing lineId")

    stmt = (
        select(Line)
        .where(Line.id == int(line_id))
        .options(selectinload(Line.node), selectinload(Line.client_device))
    )
    line = (await session.execute(stmt)).scalars().first()
    if not line or not line.is_enabled:
        raise HTTPException(400, "line not found or disabled")
    if line.client_uuid and payload.get("uuid") and line.client_uuid != payload.get("uuid"):
        raise HTTPException(400, "line code uuid mismatch")

    # 节点出口被阻断时拒绝激活：这类线路能解析但请求被 RST，
    # 只会在客户现场表现为"上不了外网"，必须在平台侧拦住并换节点。
    node = line.node
    if node is not None and getattr(node, "egress_ok", True) is False:
        reason = node.egress_reason or "egress probe failed"
        raise HTTPException(
            409,
            f"node egress unavailable ({reason}); ask an admin to move this line to a healthy node",
        )

    device_key = _device_key_from_mac(body.lan_mac, body.device_id)

    tombstone = await _active_tombstone(session, device_key)
    if tombstone:
        raise HTTPException(
            403,
            "device was hard-retired; ask an admin to reclaim it before activating",
        )

    existing = (
        await session.execute(select(ClientDevice).where(ClientDevice.device_key == device_key))
    ).scalars().first()

    # Platform binding is authoritative: revoked devices must not re-bind via line code.
    if existing and existing.binding_revoked_at is not None and existing.line_id is None:
        raise HTTPException(
            403,
            "line binding revoked; assign a line from the control platform",
        )

    # If already bound on platform, keep platform line — do not let stale code override.
    if existing and existing.line_id and existing.line_id != line.id:
        raise HTTPException(
            409,
            "device already bound to another line; unbind or rebind from the control platform",
        )

    bound = line.client_device
    if bound and (not existing or bound.id != existing.id):
        if existing and existing.line_id and existing.line_id != line.id:
            raise HTTPException(409, "device already bound to another line")
        bound.line_id = None
        bound.binding_revoked_at = utc_now()
        session.add(bound)
        await session.flush()

    if existing:
        device = existing
        # Prefer existing platform binding when set.
        if existing.line_id is None:
            device.line_id = line.id
        device.binding_revoked_at = None
        device.code_cleared_at = None
        if _name_source(device) != "admin":
            device.name = _initial_device_name(body.device_name, line.tid)
            device.name_source = "auto"
        device.lan_mac = body.lan_mac
        device.device_id = body.device_id or device_key
        device.proxy_mode = body.proxy_mode
        device.agent_version = body.agent_version
        device.is_active = True
        await _ensure_reverse_ports(session, device)
    else:
        device = ClientDevice(
            device_key=device_key,
            name=_initial_device_name(body.device_name, line.tid),
            name_source="auto",
            lan_mac=body.lan_mac,
            device_id=body.device_id or device_key,
            line_id=line.id,
            proxy_mode=body.proxy_mode,
            agent_version=body.agent_version,
        )
        session.add(device)
        await session.flush()
        await _ensure_reverse_ports(session, device)

    # 重激活/换绑后强制盒子重新拉取新线路配置；current_config_version 置 None 标记
    # 「配置未应用」收敛窗口——期间心跳 egress.actual 是旧线路残留，不能回写
    # line.transport（见 _sync_line_transport_from_device 的 applied_version 守卫）。
    # 与 admin 改线（admin.py update_client_device）保持一致。
    device.current_config_version = None

    raw_token = new_token("client")
    secrets_cfg = load_token_secrets()
    session.add(
        ClientToken(
            device_id=device.id,
            token_hash=hash_token(raw_token, secrets_cfg.salt),
            expires_at=utc_now() + dt.timedelta(days=365),
        )
    )
    node = line.node
    if node and not node.reality_config_json:
        try:
            from .reality_util import default_reality_config

            node.reality_config_json = json.dumps(
                default_reality_config(), ensure_ascii=False
            )
            session.add(node)
        except RuntimeError as exc:
            logger.warning("reality keygen deferred: %s", exc)

    try:
        await session.commit()
    except IntegrityError as exc:
        await session.rollback()
        raise HTTPException(409, "device or line binding conflict") from exc
    except OperationalError as exc:
        await session.rollback()
        raise HTTPException(
            503,
            "client database not ready — restart control-plane API to apply migrations",
        ) from exc

    await session.refresh(device)

    return ClientActivateResponse(
        device_id=device.id,
        device_key=device.device_key,
        client_token=raw_token,
        line_id=device.line_id or line.id,
        tid=line.tid,
    )


@router.post("/me/release-for-rebind")
async def client_release_for_rebind(
    authorization: str | None = Header(default=None),
    session: AsyncSession = Depends(get_session),
) -> dict[str, Any]:
    """盒子自助申请释放当前线路绑定，以便二次刷码换绑（同平台 / 跨平台）。

    鉴权：盒子 client token（_auth_client）。

    安全：已被管理员吊销（``binding_revoked_at`` 置位）的设备拒绝自助释放（403），
    管理员吊销权威不削弱；仅“正常托管态”设备可申请一次换绑窗口。

    幂等：已处于 ``line_id=None 且 binding_revoked_at=None`` 时返回 ``released=false``。
    释放后设备进入“可重绑态”，下一次 ``/clients/activate`` 会绑定到新线路
    （命中 activate 的 ``existing.line_id is None`` 分支）。

    与 ping 重新认领协作：盒子清除激活后被 ping 重新签发 token，凭该 token 调用本接口
    通知平台释放原线路；刷入新码后即可完成换绑。
    """
    device = await _auth_client(session, authorization)

    # 管理员吊销的设备不得自助取消吊销——吊销是平台权威动作。
    if device.binding_revoked_at is not None:
        raise HTTPException(
            403,
            "device binding revoked by admin; cannot self-release, "
            "ask an admin to reassign a line",
        )

    prev_line_id = device.line_id
    already_ready = device.line_id is None
    if not already_ready:
        device.line_id = None
    device.binding_revoked_at = None
    device.code_cleared_at = None
    session.add(
        OperationLog(
            username=("box:" + (device.name or device.device_key))[:64],
            action="release_for_rebind",
            target=f"client_device:{device.id}",
            detail=f"previous_line_id={prev_line_id}",
            source_ip=get_request_ip(),
            result="success",
        )
    )
    try:
        await session.commit()
    except OperationalError as exc:
        await session.rollback()
        raise HTTPException(
            503,
            "client database not ready — restart control-plane API to apply migrations",
        ) from exc

    return {
        "ok": True,
        "released": not already_ready,
        "previous_line_id": prev_line_id,
    }


@router.post("/ping", response_model=ClientPingOut)
async def client_ping(
    body: ClientPingIn,
    session: AsyncSession = Depends(get_session),
) -> ClientPingOut:
    """免鉴权保活探针——盒子无 token 时（退库后/认领前）的生命线。

    三态返回：
      - retired: 命中未认领墓碑，仅刷新 tombstone.last_seen_at（已退库列表可见在线）；
      - claimed: 命中在用 client_device（含管理员刚认领的 revoked 设备），吊销旧 token
                 并签发新 token 下发，盒子写入 state 后即可恢复心跳/拉配置/reverse SSH；
      - unknown: 平台无此 device_key 记录，忽略（全新未刷码设备）。

    安全：ping 不携带任何业务能力；只有管理员先 reclaim 创建了 client_device 记录，
    才会下发 token，且 token 仅能用于管理通道（revoked 设备拉不到业务线路配置）。
    """
    if body.device_key and body.device_key.strip():
        device_key = body.device_key.strip().upper()
    else:
        device_key = _device_key_from_mac(body.lan_mac, body.device_id)
    now = utc_now()

    # 1) 未认领墓碑：纯保活，不下发凭据。
    tomb = await _active_tombstone(session, device_key)
    if tomb:
        tomb.last_seen_at = now
        if body.lan_mac:
            tomb.lan_mac = body.lan_mac
        session.add(tomb)
        await session.commit()
        return ClientPingOut(
            status="retired",
            device_key=device_key,
            last_seen_at=now,
            server_time=now,
        )

    # 2) 在用设备（含已认领）：下发 token 恢复管理通道。
    device = (
        await session.execute(
            select(ClientDevice).where(
                ClientDevice.device_key == device_key,
                ClientDevice.is_active.is_(True),
            )
        )
    ).scalars().first()
    if device:
        if body.lan_mac:
            device.lan_mac = body.lan_mac
        if body.agent_version:
            device.agent_version = body.agent_version
        device.last_seen_at = now
        await ensure_device_reverse_ports(session, device)

        # 吊销该设备现有有效 token，签发新 token（认领后盒子已丢 token，需重新下发）。
        raw_token = new_token("client")
        secrets_cfg = load_token_secrets()
        await session.execute(
            update(ClientToken).where(
                ClientToken.device_id == device.id,
                ClientToken.revoked_at.is_(None),
            ).values(revoked_at=now)
        )
        session.add(
            ClientToken(
                device_id=device.id,
                token_hash=hash_token(raw_token, secrets_cfg.salt),
                expires_at=now + dt.timedelta(days=365),
            )
        )
        try:
            await session.commit()
        except IntegrityError:
            await session.rollback()
            raise HTTPException(409, "token issuance conflict") from None
        return ClientPingOut(
            status="claimed",
            device_key=device_key,
            last_seen_at=now,
            device_id=device.id,
            client_token=raw_token,
            server_time=now,
            message="device reclaimed; token issued, restore management channel",
        )

    # 3) 平台无记录。
    return ClientPingOut(
        status="unknown",
        device_key=device_key,
        last_seen_at=None,
        server_time=now,
    )


def _egress_reports_drift(metrics: dict[str, Any] | None) -> bool:
    """agent 心跳里的出口漂移标记；老版本无 egress 字段时按无漂移处理。"""
    if not isinstance(metrics, dict):
        return False
    egress = metrics.get("egress")
    if not isinstance(egress, dict):
        return False
    return bool(egress.get("drift"))


async def _record_tunnel_flow(
    session: AsyncSession,
    device: ClientDevice,
    metrics: dict[str, Any] | None,
) -> None:
    if not metrics or not device.line_id:
        return
    tunnel = metrics.get("tunnel_traffic")
    if not isinstance(tunnel, dict):
        return
    try:
        bytes_in = int(tunnel.get("bytes_in") or 0)
        bytes_out = int(tunnel.get("bytes_out") or 0)
        window_seconds = int(tunnel.get("window_seconds") or 10)
        active_conns = int(tunnel.get("active_conns") or 0)
        iface = str(tunnel.get("iface") or "").strip()[:32] or None
    except (TypeError, ValueError):
        return
    if bytes_in < 0 or bytes_out < 0:
        return
    if bytes_in == 0 and bytes_out == 0 and active_conns == 0:
        return

    line = await session.get(Line, device.line_id)
    if not line:
        return

    now = utc_now()
    session.add(
        FlowStat(
            node_id=line.node_id,
            line_id=line.id,
            window_start=now,
            window_seconds=max(1, window_seconds),
            bytes_in=bytes_in,
            bytes_out=bytes_out,
            active_conns=active_conns,
            iface=iface,
        )
    )
    cutoff = now - dt.timedelta(hours=25)
    await session.execute(delete(FlowStat).where(FlowStat.window_start < cutoff))


def _egress_flow_delta(
    prev: dict[str, Any] | None,
    report: ClientEgressStatus,
    now: dt.datetime,
    prev_at: dt.datetime | None,
) -> tuple[int, int, int] | None:
    """按两次心跳的累计计数算增量，返回 (bytes_in, bytes_out, window_seconds)。

    盒子 `wg show transfer` 的 rx/tx 是接口生命周期内的累计值；接口重建
    （reconcile / 重启）后计数归零，delta 为负，丢弃该样本并以本次计数为新基线。
    """
    if not isinstance(prev, dict) or prev_at is None:
        return None
    if report.rx_bytes is None or report.tx_bytes is None:
        return None
    try:
        prev_rx = int(prev.get("rx_bytes") or 0)
        prev_tx = int(prev.get("tx_bytes") or 0)
    except (TypeError, ValueError):
        return None
    delta_rx = report.rx_bytes - prev_rx
    delta_tx = report.tx_bytes - prev_tx
    if delta_rx < 0 or delta_tx < 0 or (delta_rx == 0 and delta_tx == 0):
        return None
    window = int((now - ensure_utc(prev_at)).total_seconds())
    if window < 1:
        return None
    return delta_rx, delta_tx, window


async def _apply_egress_reports(
    session: AsyncSession,
    device: ClientDevice,
    reports: list[ClientEgressStatus] | None,
) -> None:
    """保存分流出口运行态（ADR-0004 §4.4），并把流量增量归集到对应线路（D11）。"""
    if not reports:
        return
    rows = (
        await session.execute(
            select(DeviceEgress).where(DeviceEgress.device_id == device.id)
        )
    ).scalars().all()
    if not rows:
        return
    by_line = {r.line_id: r for r in rows}
    by_ref = {f"pline-{r.line_id}": r for r in rows}
    lines = {
        ln.id: ln
        for ln in (
            await session.execute(
                select(Line).where(Line.id.in_([r.line_id for r in rows]))
            )
        ).scalars().all()
    }
    now = utc_now()
    for report in reports:
        row = by_line.get(report.line_id) if report.line_id else None
        if row is None and report.platform_ref:
            row = by_ref.get(report.platform_ref.strip())
        if row is None:
            # 平台已强制清理、盒子尚未删除隧道：无行可写，下一轮 reconcile 自愈。
            continue
        prev: dict[str, Any] | None = None
        if row.runtime_json:
            try:
                raw = json.loads(row.runtime_json)
                if isinstance(raw, dict):
                    prev = raw
            except json.JSONDecodeError:
                prev = None
        flow = _egress_flow_delta(prev, report, now, row.runtime_at)
        row.runtime_json = json.dumps(report.model_dump(), ensure_ascii=False)
        row.runtime_at = now
        row.orphan = bool(report.orphan) or report.status == "orphan"
        session.add(row)
        line = lines.get(row.line_id)
        if flow and line is not None:
            delta_rx, delta_tx, window = flow
            session.add(
                FlowStat(
                    node_id=line.node_id,
                    line_id=line.id,
                    window_start=now,
                    window_seconds=window,
                    bytes_in=delta_rx,
                    bytes_out=delta_tx,
                    active_conns=0,
                    iface=report.iface,
                )
            )


def _box_egress_to_platform_transport(box_value: str) -> str | None:
    """盒子主出口取值（awg/vless）→ 平台 Line.transport 取值（awg/reality）。ADR-0005 D5。"""
    v = str(box_value or "").strip().lower()
    if v in ("vless", "reality", "singbox", "tun"):
        return "reality"
    if v in ("awg", "awg0", "amneziawg", "wireguard"):
        return "awg"
    return None


async def _ensure_active_awg_peer(session: AsyncSession, line: Line) -> bool:
    """保证线路存在一个 active 的 awg peer；缺失则就地预置。

    镜像 create_line / reapply_awg 的 transport=awg 预置块，守住不变量
    「transport=awg ⇔ 存在 active peer」。否则盒子 /me/config 会持续
    409（awg peer missing）死循环，隧道永远起不来。预置失败（节点不支持
    awg / 地址池耗尽）返回 False，调用方不应把 transport 翻到 awg。
    """
    peer = (
        await session.execute(
            select(AwgPeer).where(AwgPeer.line_id == line.id).limit(1)
        )
    ).scalars().first()
    if peer and (peer.status or "active") == "active":
        return True
    node = await session.get(Node, line.node_id)
    if not node:
        return False
    try:
        awg_cfg = ensure_node_awg_config(
            node.awg_config_json, node.awg_pool_cidr or "10.66.0.0/16"
        )
    except Exception:
        return False
    node.awg_config_json = json.dumps(awg_cfg, ensure_ascii=False)
    node.awg_capable = True
    session.add(node)
    existing = (
        await session.execute(select(AwgPeer).where(AwgPeer.node_id == node.id))
    ).scalars().all()
    used = [p.inner_ip for p in existing if (p.status or "active") != "revoked"]
    try:
        inner_ip = allocate_inner_ip(
            node.awg_pool_cidr or "10.66.0.0/16",
            used,
            server_inner_ip=str(awg_cfg.get("serverInnerIp") or "").split("/")[0],
        )
    except Exception:
        return False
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
    return True


async def _sync_line_transport_from_device(
    session: AsyncSession, device: ClientDevice, metrics: dict
) -> None:
    """盒子→平台自动同步（ADR-0005 D3/D4）。

    盒子心跳上报的主出口协议若与 line.transport 不一致，且设备无平台在途
    switch_egress 指令，则把 line.transport 对齐为盒子值，并记一条
    operator_id=system 的 TransportSwitchLog。不反向下发指令，避免回环。
    """
    if not device.line_id:
        return
    egress = (metrics or {}).get("egress")
    if not isinstance(egress, dict):
        return
    # ADR-0005 D10①：apply 期间 gfc-routing 重启会让 metrics.egress.actual
    # 瞬态为空（table 2022 默认路由消失）。此时不回退到 desired（可能是 stale
    # 值），直接忽略本次心跳，避免误判回退。actual 为 unknown（自定义出口）
    # 也无法确定，同样不同步。
    actual = egress.get("actual")
    if actual is None or str(actual).strip() in ("", "unknown"):
        return
    target = _box_egress_to_platform_transport(
        actual or egress.get("desired")
    )
    if target is None:
        return
    # 平台在途切换指令期间不覆盖平台意图（防回环）。
    # switch_egress：平台发起的协议切换在途；flash_line_code：平台改线在途——
    # 盒子尚未写码/重激活/拉取并应用新线路配置，其 egress.actual 仍是旧线路残留，
    # 不能同步到 device.line_id 指向的新线路上（vless 被翻成 awg 的根因）。
    if device.pending_device_command_json:
        try:
            action = str(
                json.loads(device.pending_device_command_json).get("action") or ""
            )
            if action in ("switch_egress", "flash_line_code"):
                return
        except (json.JSONDecodeError, ValueError):
            pass
    # 平台在途切换（ADR-0005 D4 防回环）：最近一条为平台发起（operator != system）、
    # 已 applied 未 verified，且盒子尚未上报对齐 → 不回写，给盒子 config apply 留窗口。
    # 盒子实际切换由 config bundle apply 异步完成（switch_egress 仅为快速路径），期间
    # metrics.egress.actual 可能仍是旧值，必须防止被误回写导致 bundle 翻回。
    SWITCH_INFLIGHT_TTL = 120
    latest = (
        await session.execute(
            select(TransportSwitchLog)
            .where(TransportSwitchLog.line_id == device.line_id)
            .order_by(TransportSwitchLog.id.desc())
            .limit(1)
        )
    ).scalar_one_or_none()
    if (
        latest is not None
        and latest.operator_id != "system"
        and latest.result == "applied"
        and latest.verified_at is None
        and latest.applied_at is not None
    ):
        intended = latest.to_transport or "reality"
        age = (utc_now() - ensure_utc(latest.applied_at)).total_seconds()
        if target != intended:
            if age < SWITCH_INFLIGHT_TTL:
                return
            prev = latest.note or ""
            latest.result = "failed"
            latest.note = (
                prev + "；超时未观测到盒子对齐，已放行同步"
                if prev
                else "超时未观测到盒子对齐，已放行同步"
            )
            session.add(latest)
        else:
            latest.verified_at = utc_now()
            if not latest.note:
                latest.note = "盒子心跳上报已对齐，自动确认"
            session.add(latest)
    # ADR-0005 D10②：平台发起的切换已 verified 后，仍保留一个 settle 窗口。
    # 期间盒子上报与目标不一致（多为 apply 末期路由重启瞬态）不覆盖平台意图，
    # 避免刚 verified 就被下一个心跳的瞬态值回退。settle 过期后才恢复正常同步。
    SWITCH_SETTLE_TTL = int(os.getenv("SWITCH_SETTLE_TTL", "15"))
    if (
        latest is not None
        and latest.operator_id != "system"
        and latest.verified_at is not None
        and latest.to_transport is not None
    ):
        intended = latest.to_transport
        settle_age = (utc_now() - ensure_utc(latest.verified_at)).total_seconds()
        if settle_age < SWITCH_SETTLE_TTL and target != intended:
            return
    # 收敛守卫（ADR-0005 D10 延伸，修复换线后 stale actual 污染新线路）：
    # 盒子 egress.actual 只有在盒子已应用「当前线路」配置时才可信。
    #   - current_config_version 守卫：device.current_config_version 为 None
    #     表示平台刚激活/改线/改配置，强制盒子重拉（见 activate / admin 改线写入
    #     current_config_version=None 的所有位置）。此时盒子实际仍跑旧线路数据面，
    #     actual 不可信，无条件跳过。注意：激活后、新 bundle 应用前盒子上报的
    #     applied_version 为空（activate 响应不带 applied_version，client_state
    #     尚未写入新版本），若把 None 判断嵌套在「盒子上报了 applied_version」
    #     条件内会漏过此窗口——这正是 2026-12-25 二次换码 awg→reality 仍发生
    #     翻转的根因（上一轮只在盒子已跑目标协议时验证，actual 与 line.transport
    #     本就一致，守卫未被触发，属假阳性）。
    #   - applied_version 守卫：盒子已上报 applied_version 时，与平台最后下发
    #     版本对比，不一致说明盒子拉到了新配置但尚未应用（pull→apply 窗口），跳过。
    #     老盒子不上报 applied_version 时不拦截（向后兼容，回退原有行为）。
    #   - drift 守卫：actual 与 desired 不一致（apply 窗口路由重启瞬态 / 换线 apply 中）
    #     时 actual 不可信，等盒子收敛后再同步。两者任一无法映射已知协议则不判定
    #     （空 actual 已在上方 D10① 返回，desired 缺失/不可映射不拦截）。
    cur = device.current_config_version
    if cur is None:
        return
    box_applied = (metrics or {}).get("applied_version")
    if isinstance(box_applied, str) and box_applied.strip():
        if str(cur).strip() != box_applied.strip():
            return
    desired_target = _box_egress_to_platform_transport(egress.get("desired"))
    if desired_target is not None and target != desired_target:
        return
    line = await session.get(Line, device.line_id)
    if line is None or (line.transport or "reality") == target:
        return
    # 不变量：翻到 awg 前必须有 active peer，否则 /me/config 409 死循环、
    # 隧道永不 up（line 15 事故根因）。预置失败则保持原 transport，不翻转。
    if target == "awg":
        if not await _ensure_active_awg_peer(session, line):
            return
    before = line.transport or "reality"
    before_override = line.transport_override
    now = utc_now()
    line.transport = target
    line.transport_override = target
    line.transport_updated_at = now
    line.transport_updated_by = "system"
    before_state = {"transport": before, "transport_override": before_override}
    after_state = {
        "transport": target,
        "transport_override": target,
        "transport_updated_at": now.isoformat(),
        "transport_updated_by": "system",
        "source": "box_auto_sync",
    }
    log = TransportSwitchLog(
        line_id=line.id,
        operator_id="system",
        from_transport=before,
        to_transport=target,
        reason_category="other",
        reason_text=f"box_auto_sync: device reported egress actual/desired={target}",
        before_state_json=json.dumps(before_state, ensure_ascii=False),
        after_state_json=json.dumps(after_state, ensure_ascii=False),
        result="applied",
        applied_at=now,
    )
    session.add(line)
    session.add(log)


@router.post("/heartbeat", response_model=ClientHeartbeatResponse)
async def client_heartbeat(
    body: ClientHeartbeatRequest,
    session: AsyncSession = Depends(get_session),
    authorization: str | None = Header(default=None),
) -> ClientHeartbeatResponse:
    device = await _auth_client(session, authorization)
    device.last_seen_at = utc_now()

    # Name sync: only auto-sourced names accept client reports / TID fill.
    if _name_source(device) != "admin":
        if body.device_name and not _is_placeholder_device_name(body.device_name):
            device.name = body.device_name.strip()
        elif _is_placeholder_device_name(device.name):
            line = device.line
            if line is None and device.line_id:
                line = await session.get(Line, device.line_id)
            if line and line.tid:
                device.name = line.tid

    if body.agent_version:
        device.agent_version = body.agent_version
    if body.base_version:
        device.base_version = body.base_version.strip()[:64]
    if body.board_model:
        device.board_model = body.board_model.strip()[:64]
    if body.arch:
        device.device_arch = body.arch.strip().lower()[:16]
    if body.proxy_mode:
        device.proxy_mode = body.proxy_mode

    await ensure_device_reverse_ports(session, device)

    key_updated = False
    if body.ssh_public_key:
        try:
            device.ssh_public_key = validate_ssh_public_key(body.ssh_public_key)
            key_updated = True
        except ValueError as exc:
            logger.warning("invalid ssh public key from device %s: %s", device.id, exc)

    if body.reverse_ssh_status and isinstance(body.reverse_ssh_status, dict):
        if body.reverse_ssh_status.get("active"):
            device.reverse_ssh_tunnel_reported_at = utc_now()
        elif session_active(device):
            device.reverse_ssh_tunnel_reported_at = None

    if not session_active(device):
        device.reverse_ssh_tunnel_reported_at = None

    just_acked_switch_egress = False
    # Acknowledge pending device command (e.g. soft factory reset).
    if body.device_command_ack and isinstance(body.device_command_ack, dict):
        ack_id = str(body.device_command_ack.get("request_id") or body.device_command_ack.get("requestId") or "")
        pending = None
        if device.pending_device_command_json:
            try:
                pending = json.loads(device.pending_device_command_json)
            except json.JSONDecodeError:
                pending = None
        if pending and ack_id and ack_id == str(pending.get("requestId") or pending.get("request_id") or ""):
            if str(pending.get("action") or "") == "switch_egress":
                just_acked_switch_egress = True
            device.pending_device_command_json = None
            ack_status = str(body.device_command_ack.get("status") or "ok")
            ack_message = str(body.device_command_ack.get("message") or "")
            if pending.get("action") == "factory_reset_soft":
                device.code_cleared_at = utc_now()
            if pending.get("action") == "runtime_upgrade":
                device.last_upgrade_json = json.dumps(
                    {
                        "status": ack_status,
                        "version": pending.get("version"),
                        "artifact_id": pending.get("artifactId"),
                        "request_id": ack_id,
                        "message": ack_message,
                        "at": utc_now().isoformat(),
                    },
                    ensure_ascii=False,
                )
                # 版本以盒子心跳上报为准（读 /gfc-client/app/VERSION），
                # 不再用目标版本乐观覆盖，避免平台显示与设备实际不一致。
                plan_target = str(pending.get("planTarget") or "").strip()
                if plan_target and ack_status in ("ok", "applied", "success"):
                    from .upgrade_center import norm_version, queue_plan_step

                    if norm_version(device.agent_version) != norm_version(
                        str(pending.get("version") or "")
                    ):
                        # 仅当版本真的前进后续跑，旧 agent 版本不变时不死循环。
                        await queue_plan_step(session, device, plan_target)

    if body.metrics is not None:
        device.last_metrics_json = json.dumps(body.metrics, ensure_ascii=False)
        if _egress_reports_drift(body.metrics):
            if device.egress_drift_since is None:
                device.egress_drift_since = utc_now()
        else:
            device.egress_drift_since = None
        await _record_tunnel_flow(session, device, body.metrics)
        # CPU/内存/连接数超阈告警（连续 N 次心跳，回落即清零）
        await check_device_resource_alerts(session, device, body.metrics)
        # ADR-0005 D3：盒子本地切换后自动把 line.transport 同步为盒子实际协议。
        # 防回环：本心跳若刚 ack 了平台 switch_egress，ack 已清空 pending，盒子可能
        # 尚未完成切换/上报新 actual，本次跳过对齐，避免把平台意图误回写为盒子旧值。
        if not just_acked_switch_egress:
            await _sync_line_transport_from_device(session, device, body.metrics)
    if body.egresses:
        await _apply_egress_reports(session, device, body.egresses)
    session.add(device)
    await session.commit()
    if key_updated:
        await sync_authorized_keys(session)

    # 堡垒地址跟着「平台对外公网地址 → 客户端盒子主地址」走，换 IP 时盒子心跳即自动切换。
    cmd = build_reverse_ssh_command(device, host=await resolve_bastion_host(session))
    reverse_ssh = None
    if cmd:
        reverse_ssh = ReverseSSHCommandOut(
            enabled=cmd["enabled"],
            host=cmd["host"],
            port=cmd.get("port", settings.reverse_ssh_sshd_port),
            user=cmd["user"],
            expires_at=device.reverse_ssh_session_expires_at,
            ports=ReverseSSHPortsOut(**cmd["ports"]) if cmd.get("ports") else None,
            targets=cmd.get("targets") or [],
        )

    device_command = None
    if device.pending_device_command_json:
        try:
            pending = json.loads(device.pending_device_command_json)
            action = str(pending.get("action") or "")
            req_id = str(pending.get("requestId") or pending.get("request_id") or "")
            if action and req_id:
                device_command = DeviceCommandOut(
                    action=action,
                    request_id=req_id,
                    artifact_id=pending.get("artifactId"),
                    version=pending.get("version"),
                    arch=pending.get("arch"),
                    sha256=pending.get("sha256"),
                    filename=pending.get("filename"),
                    download_path=pending.get("downloadPath"),
                    download_url=pending.get("downloadUrl"),
                    target=pending.get("target"),
                    line_code_b32=pending.get("lineCode"),
                )
        except json.JSONDecodeError:
            pass

    try:
        from .server_url_util import public_server_urls_for_role

        server_urls = await public_server_urls_for_role(session, "client")
    except Exception:
        server_urls = None

    return ClientHeartbeatResponse(
        server_time=utc_now(),
        reverse_ssh=reverse_ssh,
        webssh_authorized_key=webssh_public_key_line(),
        device_command=device_command,
        server_urls=server_urls,
    )


@router.get("/artifacts", response_model=list[RuntimeArtifactOut])
async def list_client_artifacts(
    session: AsyncSession = Depends(get_session),
    authorization: str | None = Header(default=None),
    arch: str | None = Query(None),
) -> list[RuntimeArtifactOut]:
    await _auth_client(session, authorization)
    stmt = (
        select(RuntimeArtifact)
        .where(RuntimeArtifact.is_enabled.is_(True))
        .where(
            (RuntimeArtifact.kind.is_(None)) | (RuntimeArtifact.kind == "runtime")
        )
        .order_by(RuntimeArtifact.id.desc())
    )
    if arch:
        stmt = stmt.where(RuntimeArtifact.arch == arch.strip().lower())
    rows = (await session.execute(stmt)).scalars().all()
    return [_artifact_to_out(r) for r in rows]


@router.get("/artifacts/{artifact_id}/download")
async def download_client_artifact(
    artifact_id: int,
    session: AsyncSession = Depends(get_session),
    authorization: str | None = Header(default=None),
):
    from fastapi.responses import FileResponse

    await _auth_client(session, authorization)
    row = await session.get(RuntimeArtifact, artifact_id)
    if not row or not row.is_enabled:
        raise HTTPException(404, "artifact not found")
    path = artifacts_root() / row.storage_name
    if not path.is_file():
        raise HTTPException(404, "artifact file missing on disk")
    return FileResponse(path, filename=row.filename, media_type="application/octet-stream")


@router.get("/me/upgrade-plan", response_model=UpgradePlanOut)
async def client_upgrade_plan(
    target_version: str | None = Query(None),
    session: AsyncSession = Depends(get_session),
    authorization: str | None = Header(default=None),
) -> UpgradePlanOut:
    """盒子检查更新：平台按版本矩阵 + 设备底包/架构推演升级路径。"""
    device = await _auth_client(session, authorization)
    from .upgrade_center import plan_for_device

    return await plan_for_device(session, device, target_version)


@router.patch("/me/runtime")
async def client_update_runtime(
    body: ClientRuntimeUpdateIn,
    session: AsyncSession = Depends(get_session),
    authorization: str | None = Header(default=None),
) -> dict[str, str | bool]:
    device = await _auth_client(session, authorization)
    data = body.model_dump(exclude_unset=True)
    if "proxy_mode" in data:
        device.proxy_mode = data["proxy_mode"]
    if "routing_scheme" in data:
        device.routing_scheme = data["routing_scheme"]

    dns_fields = {
        k: data[k]
        for k in (
            "dns_intl_primary",
            "dns_intl_secondary",
            "dns_intl_mode",
            "dns_intl_fallback",
        )
        if k in data
    }
    dns_synced = False
    if dns_fields and device.line_id:
        line = await session.get(Line, device.line_id)
        if line is not None:
            primary = (dns_fields.get("dns_intl_primary") or "").strip()
            if "dns_intl_primary" in dns_fields:
                line.dns_intl_primary = primary or "1.1.1.1"
            if "dns_intl_secondary" in dns_fields:
                line.dns_intl_secondary = (
                    dns_fields["dns_intl_secondary"] or ""
                ).strip()
            if "dns_intl_mode" in dns_fields:
                mode = (dns_fields["dns_intl_mode"] or "doh").strip().lower()
                line.dns_intl_mode = mode if mode in ("doh", "plain") else "doh"
            if "dns_intl_fallback" in dns_fields:
                line.dns_intl_fallback = bool(dns_fields["dns_intl_fallback"])
            line.dns_updated_at = utc_now()
            line.dns_updated_by = f"box:{device.device_id or device.id}"[:32]
            session.add(line)
            dns_synced = True

    session.add(device)
    await session.commit()
    return {
        "ok": True,
        "proxy_mode": device.proxy_mode or "gateway",
        "routing_scheme": device.routing_scheme or "split",
        "dns_synced": dns_synced,
    }


@router.get("/me/config", response_model=ConfigBundleOut)
async def client_config(
    session: AsyncSession = Depends(get_session),
    authorization: str | None = Header(default=None),
) -> ConfigBundleOut:
    device = await _auth_client(session, authorization)

    line: Line | None = None
    if device.line_id:
        stmt = (
            select(Line)
            .where(Line.id == device.line_id)
            .options(selectinload(Line.node), selectinload(Line.socks_profile))
        )
        line = (await session.execute(stmt)).scalars().first()

    if not device.line_id or not line or not line.node or not line.is_enabled:
        reason = "line_unbound"
        if line and not line.is_enabled:
            reason = "line_disabled"
        elif device.line_id and not line:
            reason = "line_deleted"
        payload = build_client_disabled_payload(device, reason)
        version = client_payload_version(payload)
        return ConfigBundleOut(version=version, payload=payload)

    # ADR-0005 D11：始终查询线路的 active awg peer。transport=awg 时 peer 必须存在
    # （否则 409）；reality 线路若曾切过 awg、peer 仍在，也把 awg 块随 bundle 下发，
    # 供盒子本地 reality→awg 切换直接拉起 awg0，无需等平台版本 bump。
    transport = (getattr(line, "transport", None) or "reality").strip().lower()
    awg_peer = (
        await session.execute(
            select(AwgPeer)
            .where(AwgPeer.line_id == line.id, AwgPeer.status == "active")
            .limit(1)
        )
    ).scalars().first()
    if transport == "awg":
        if not _device_supports_transport(device, line):
            raise HTTPException(
                409,
                "unsupported_transport: 设备固件低于 minFirmwareVersion，请先升级固件",
            )
        if not awg_peer:
            raise HTTPException(409, "awg peer missing for transport=awg line")

    payload = await build_client_payload_async(
        device, line, line.node, line.socks_profile, session, awg_peer
    )
    version = client_payload_version(payload)

    # Fast-hit: if the device has already seen this exact version, skip bundle query.
    if device.current_config_version == version:
        # Still record heartbeat side-effects (proxy_mode, etc.)
        session.add(device)
        await session.commit()
        return ConfigBundleOut(version=version, payload=payload)

    # Persist node TLS material generated by ensure_* helpers.
    session.add(line)
    session.add(line.node)
    await session.commit()

    bundle = (
        await session.execute(
            select(ConfigBundle)
            .where(
                ConfigBundle.node_id == line.node_id,
                ConfigBundle.scope == "device",
                ConfigBundle.device_id == device.id,
                ConfigBundle.version == version,
            )
            .limit(1)
        )
    ).scalars().first()
    if not bundle:
        session.add(
            ConfigBundle(
                node_id=line.node_id,
                scope="device",
                device_id=device.id,
                version=version,
                payload_json=json.dumps(payload, ensure_ascii=False),
            )
        )

    device.current_config_version = version
    session.add(device)
    await session.commit()

    return ConfigBundleOut(version=version, payload=payload)


@router.post("/me/config/ack")
async def client_config_ack(
    body: ClientConfigAckIn,
    session: AsyncSession = Depends(get_session),
    authorization: str | None = Header(default=None),
) -> dict[str, bool]:
    await _auth_client(session, authorization)
    return {"ok": True}


@router.get("/me/object-groups/meta")
async def client_object_groups_meta(
    session: AsyncSession = Depends(get_session),
    authorization: str | None = Header(default=None),
) -> dict[str, str]:
    """仅返回订阅指纹，供盒子高频轮询（默认 15s）。

    指纹 = sha256(排序后的 "id:version" 列表)，订阅变更、组版本变更、组被
    禁用/删除都会改变它。盒子只在指纹变化时才拉取完整对象组，避免高频
    全量传输。
    """
    import hashlib
    import json as _json

    from .models import ObjectGroup

    device = await _auth_client(session, authorization)
    raw = getattr(device, "subscribed_object_group_ids", None) or ""
    try:
        ids = [int(i) for i in _json.loads(raw)] if raw else []
    except (ValueError, TypeError, _json.JSONDecodeError):
        ids = []
    if not ids:
        return {"version": hashlib.sha256(b"").hexdigest()[:16]}

    rows = (await session.execute(
        select(ObjectGroup.id, ObjectGroup.version).where(
            ObjectGroup.id.in_(ids),
            ObjectGroup.is_enabled == True,  # noqa: E712
        )
    )).all()
    pairs = sorted((int(r[0]), int(r[1] or 0)) for r in rows)
    base = ",".join(f"{i}:{v}" for i, v in pairs)
    return {"version": hashlib.sha256(base.encode()).hexdigest()[:16]}


@router.get("/me/object-groups")
async def client_object_groups(
    session: AsyncSession = Depends(get_session),
    authorization: str | None = Header(default=None),
) -> list[dict]:
    """Box-side pull — only returns enabled groups that this device is subscribed to.

    Subscription is controlled by admin via PATCH /admin/client-devices/{id}
    with subscribed_object_group_ids=[...]. Returns empty list when device
    has no subscription (default).
    """
    import json as _json

    from .models import ObjectGroup

    device = await _auth_client(session, authorization)
    raw = getattr(device, "subscribed_object_group_ids", None) or ""
    try:
        ids = [int(i) for i in _json.loads(raw)] if raw else []
    except (ValueError, TypeError, _json.JSONDecodeError):
        ids = []
    if not ids:
        return []

    rows = (await session.execute(
        select(ObjectGroup).where(
            ObjectGroup.id.in_(ids),
            ObjectGroup.is_enabled == True,  # noqa: E712
        )
    )).scalars().all()

    out: list[dict] = []
    for g in rows:
        try:
            items = _json.loads(g.items_json or "[]")
        except _json.JSONDecodeError:
            items = []
        out.append({
            "id": g.id,
            "name": g.name,
            "group_type": g.group_type,
            "description": g.description,
            "items": items,
            "version": g.version,
            "is_enabled": bool(g.is_enabled),
            "created_at": g.created_at.isoformat() if g.created_at else None,
            "updated_at": g.updated_at.isoformat() if g.updated_at else None,
        })
    return out
