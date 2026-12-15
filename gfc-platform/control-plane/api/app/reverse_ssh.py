"""Reverse SSH session management, port allocation, and bastion key rendering."""
from __future__ import annotations

import datetime as dt
import json
import logging
import os
import socket
from pathlib import Path
from typing import Any
from urllib.parse import urlsplit

from sqlalchemy import delete, func, select
from sqlalchemy.ext.asyncio import AsyncSession

from .models import ClientDevice, ReleasedReversePort
from .settings import settings
from .timeutil import ensure_utc, utc_now

logger = logging.getLogger(__name__)


def ports_per_device() -> int:
    # ssh + 刷码页(80) + Web 后台(8080) 三个本地端口，必须连续分配。
    return max(3, settings.client_ports_per_device)


def ssh_port_min() -> int:
    return settings.client_ssh_port_base


def ssh_port_max() -> int:
    return settings.client_ssh_port_max - (ports_per_device() - 1)


def bastion_host() -> str:
    host = (settings.public_ip or "").strip()
    if host:
        return host
    url = (settings.public_url or "").strip()
    if "://" in url:
        url = url.split("://", 1)[1]
    return url.split(":")[0].split("/")[0] or "127.0.0.1"


async def resolve_bastion_host(session: Any) -> str:
    """反向 SSH 堡垒地址：联动「系统设置 → 控制平台对外公网地址 → 客户端盒子主地址」。

    换公网 IP 时只改平台设置即可，盒子下一次心跳自动拿到新地址；
    只有设置里压根没配时才回退到容器 env（GFC_PUBLIC_IP / GFC_PUBLIC_URL）。
    """
    try:
        from .platform_url_settings import ROLE_CLIENT
        from .server_url_util import public_server_urls_for_role

        for url in await public_server_urls_for_role(session, ROLE_CLIENT):
            host = (urlsplit(url).hostname or "").strip()
            # 127.0.0.1 只是 settings 的内部兜底，不是可用堡垒地址。
            if host and host != "127.0.0.1":
                return host
    except Exception:
        logger.exception("reverse-ssh: resolve bastion host from platform urls failed")
    return bastion_host()


def validate_ssh_public_key(key: str) -> str:
    key = " ".join(key.strip().split())
    if not key:
        raise ValueError("empty ssh public key")
    parts = key.split()
    if len(parts) < 2:
        raise ValueError("invalid ssh public key format")
    if parts[0] not in {"ssh-ed25519", "ssh-rsa", "ecdsa-sha2-nistp256"}:
        raise ValueError("unsupported ssh key type")
    return key


def port_release_cooldown_seconds() -> int:
    return max(0, settings.reverse_ssh_port_release_cooldown_seconds)


async def _cooling_ports(session: AsyncSession) -> set[int]:
    now = utc_now()
    await session.execute(
        delete(ReleasedReversePort).where(ReleasedReversePort.released_until <= now)
    )
    rows = (
        await session.execute(
            select(ReleasedReversePort.port).where(ReleasedReversePort.released_until > now)
        )
    ).scalars().all()
    return set(rows)


async def release_device_reverse_ports(
    session: AsyncSession,
    device: ClientDevice,
) -> None:
    """Put device ports into cooldown instead of immediate reuse."""
    cooldown = port_release_cooldown_seconds()
    ports: list[int] = []
    if device.reverse_ssh_port:
        ports.append(device.reverse_ssh_port)
    if device.reverse_http_port:
        ports.append(device.reverse_http_port)
    if device.reverse_web_port:
        ports.append(device.reverse_web_port)
    if not ports:
        return
    if cooldown <= 0:
        return
    now = utc_now()
    until = now + dt.timedelta(seconds=cooldown)
    for port in ports:
        row = await session.get(ReleasedReversePort, port)
        if row is None:
            row = ReleasedReversePort(port=port)
        row.former_device_id = device.id
        row.released_at = now
        row.released_until = until
        session.add(row)


async def _used_ports(session: AsyncSession) -> set[int]:
    used: set[int] = set()
    for col in (
        ClientDevice.reverse_ssh_port,
        ClientDevice.reverse_http_port,
        ClientDevice.reverse_web_port,
    ):
        used |= set((await session.execute(select(col))).scalars().all())
    used.discard(None)
    return used | await _cooling_ports(session)


async def allocate_reverse_ports(session: AsyncSession) -> tuple[int, int, int]:
    """Allocate sequential (ssh_port, http_port, web_port) from the pool."""
    step = ports_per_device()
    lo = ssh_port_min()
    hi = ssh_port_max()
    if hi < lo:
        raise RuntimeError("invalid reverse ssh port pool")

    cooled = await _cooling_ports(session)

    stmt = select(func.max(ClientDevice.reverse_ssh_port))
    current = (await session.execute(stmt)).scalar_one_or_none()
    next_port = lo if current is None else int(current) + step
    if next_port > hi:
        raise RuntimeError(f"reverse ssh port pool exhausted ({lo}-{settings.client_ssh_port_max})")

    used = await _used_ports(session) | cooled
    while next_port <= hi:
        pair = [next_port + i for i in range(step)]
        if all(p not in used for p in pair):
            return pair[0], pair[1], pair[2]
        next_port += step
    raise RuntimeError(f"reverse ssh port pool exhausted ({lo}-{settings.client_ssh_port_max})")


async def ensure_device_web_port(session: AsyncSession, device: ClientDevice) -> None:
    """Allocate a reverse port for the box Web console (:8080) when missing."""
    if device.reverse_web_port:
        return
    used = await _used_ports(session)
    for port in range(ssh_port_min(), settings.client_ssh_port_max + 1):
        if port not in used:
            device.reverse_web_port = port
            session.add(device)
            return
    raise RuntimeError("reverse ssh port pool exhausted (no free web port)")


async def ensure_device_reverse_ports(session: AsyncSession, device: ClientDevice) -> None:
    """Allocate reverse SSH/HTTP ports for legacy devices missing the port triple."""
    if not device.reverse_ssh_port or not device.reverse_http_port:
        ssh_port, http_port, web_port = await allocate_reverse_ports(session)
        device.reverse_ssh_port = device.reverse_ssh_port or ssh_port
        device.reverse_http_port = device.reverse_http_port or http_port
        device.reverse_web_port = device.reverse_web_port or web_port
        session.add(device)
    await ensure_device_web_port(session, device)


def session_active(device: ClientDevice) -> bool:
    exp = ensure_utc(device.reverse_ssh_session_expires_at)
    if exp is None:
        return False
    # SQLite may return naive UTC; never compare aware vs naive (TypeError → 500 on list).
    return utc_now() < exp


def session_state(device: ClientDevice) -> str:
    if not session_active(device):
        return "idle"
    if device.reverse_ssh_tunnel_reported_at:
        return "ready"
    return "connecting"


def parse_session_targets(device: ClientDevice) -> list[str]:
    raw = (device.reverse_ssh_session_targets or "").strip()
    if not raw:
        return []
    try:
        data = json.loads(raw)
        if isinstance(data, list):
            return [str(x) for x in data]
    except json.JSONDecodeError:
        pass
    return [t.strip() for t in raw.split(",") if t.strip()]


def build_reverse_ssh_command(
    device: ClientDevice, host: str | None = None
) -> dict[str, Any] | None:
    if not session_active(device):
        return None
    if not device.reverse_ssh_port or not device.ssh_public_key:
        return None
    targets = parse_session_targets(device) or ["ssh"]
    ports: dict[str, int] = {}
    if device.reverse_ssh_port:
        ports["ssh"] = device.reverse_ssh_port
    if device.reverse_http_port:
        ports["http"] = device.reverse_http_port
    if device.reverse_web_port:
        ports["web"] = device.reverse_web_port
    if not ports:
        return None
    return {
        "enabled": True,
        "host": host or bastion_host(),
        "port": settings.reverse_ssh_sshd_port,
        "user": settings.reverse_ssh_user,
        "expires_at": device.reverse_ssh_session_expires_at.isoformat()
        if device.reverse_ssh_session_expires_at
        else None,
        "ports": ports,
        "targets": targets,
    }


def probe_local_port(port: int, timeout: float = 0.8) -> bool:
    if port <= 0:
        return False
    try:
        with socket.create_connection(("127.0.0.1", port), timeout=timeout):
            return True
    except OSError:
        return False


def tunnel_ready(device: ClientDevice) -> bool:
    if not session_active(device):
        return False
    targets = parse_session_targets(device) or ["ssh"]
    if "ssh" in targets and device.reverse_ssh_port:
        if not probe_local_port(device.reverse_ssh_port):
            return False
    if any(t in targets for t in ("web", "flash")) and device.reverse_http_port:
        if not probe_local_port(device.reverse_http_port):
            return False
    return True


def render_authorized_keys(devices: list[ClientDevice]) -> str:
    lines: list[str] = []
    for dev in devices:
        if not dev.ssh_public_key:
            continue
        key = dev.ssh_public_key.strip()
        comment = f"device_id={dev.id}"
        lines.append(
            f'restrict,port-forwarding,permitlisten="127.0.0.1:*" {key} {comment}'
        )
    return "\n".join(lines) + ("\n" if lines else "")


async def sync_authorized_keys(session: AsyncSession) -> None:
    path = (settings.reverse_ssh_authorized_keys_path or "").strip()
    if not path:
        return
    try:
        stmt = select(ClientDevice).where(ClientDevice.ssh_public_key.is_not(None))
        devices = (await session.execute(stmt)).scalars().all()
        content = render_authorized_keys(list(devices))
        target = Path(path)
        if target.exists() and target.is_dir():
            logger.error(
                "authorized_keys path is a directory — on host run: "
                "rm -rf /var/lib/gfc/reverse-ssh/authorized_keys && "
                "install -m 600 /dev/null /var/lib/gfc/reverse-ssh/authorized_keys"
            )
            return
        target.parent.mkdir(parents=True, exist_ok=True)
        tmp = target.with_suffix(target.suffix + ".tmp")
        tmp.write_text(content, encoding="utf-8")
        os.replace(tmp, target)
        logger.info("updated reverse ssh authorized_keys (%d devices)", len(devices))
    except OSError as exc:
        logger.error("failed to sync authorized_keys at %s: %s", path, exc)
