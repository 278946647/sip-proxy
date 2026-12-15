from __future__ import annotations

import shutil
import subprocess
import time
from dataclasses import dataclass
from typing import Any

from .socks_parse import format_socks_address


@dataclass(frozen=True, slots=True)
class SocksProbeResult:
    """SOCKS5 探测结果。

    刻意用对象而不是裸元组：调用方若写成 ``ok, detail = probe_socks(...)``
    会立刻抛 TypeError，而不是把 4 个返回值悄悄解包错位（monitor 曾因此每轮崩）。
    """

    ok: bool
    detail: str
    exit_ip: str | None = None
    latency_ms: int | None = None


def probe_socks(
    host: str,
    port: int,
    username: str | None,
    password: str | None,
    *,
    probe_url: str,
    timeout_seconds: int,
) -> SocksProbeResult:
    """Test SOCKS5 by curling probe_url through the proxy."""
    if not shutil.which("curl"):
        return SocksProbeResult(
            False, "curl not installed — install curl in API image/host"
        )
    host = (host or "").strip()
    if not host or not port:
        return SocksProbeResult(False, "missing host or port")

    user = (username or "").strip()
    pw = (password or "").strip()
    proxy = f"socks5://{host}:{port}"
    if user:
        proxy = f"socks5://{user}:{pw}@{host}:{port}"

    started = time.monotonic()
    try:
        r = subprocess.run(
            [
                "curl",
                "-fsS",
                "--connect-timeout",
                str(timeout_seconds),
                "-x",
                proxy,
                probe_url,
            ],
            capture_output=True,
            text=True,
            timeout=timeout_seconds + 5,
        )
        latency_ms = int((time.monotonic() - started) * 1000)
        if r.returncode == 0 and (r.stdout or "").strip():
            exit_ip = r.stdout.strip()
            return SocksProbeResult(True, f"exit_ip={exit_ip}", exit_ip, latency_ms)
        err = (r.stderr or r.stdout or "curl failed").strip()
        return SocksProbeResult(False, err[:240], None, latency_ms)
    except (OSError, subprocess.TimeoutExpired) as e:
        return SocksProbeResult(False, str(e)[:240])


def socks_profile_fields(sp: Any) -> dict[str, Any]:
    return {
        "host": sp.host,
        "port": sp.port,
        "username": sp.username,
        "password": sp.password,
        "address": format_socks_address(sp.host, sp.port, sp.username, sp.password),
    }
