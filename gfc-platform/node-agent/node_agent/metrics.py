from __future__ import annotations

import json
import os
import shutil
import subprocess
from pathlib import Path
from typing import Any

_last_iface_counters: dict[str, tuple[int, int]] = {}
_last_cpu_sample: tuple[float, float] | None = None


def _systemd_active(unit: str) -> dict[str, Any]:
    try:
        r = subprocess.run(
            ["systemctl", "is-active", unit],
            capture_output=True,
            text=True,
            timeout=5,
        )
        active = r.stdout.strip() == "active"
        return {
            "active": active,
            "status": r.stdout.strip(),
            "message": None if active else (r.stderr.strip() or r.stdout.strip()),
        }
    except Exception as e:  # noqa: BLE001
        return {"active": False, "status": "unknown", "message": str(e)}


def _binary_exists(name: str) -> bool:
    return shutil.which(name) is not None


def _connect_mode(config_dir: Path | None) -> str:
    candidates: list[Path] = []
    if config_dir:
        candidates.append(config_dir / "config_bundle.json")
    gfc_root = os.environ.get("GFC_ROOT", "/opt/gfc-node").strip()
    if gfc_root:
        candidates.append(Path(gfc_root) / "node-agent/state/dataplane/config_bundle.json")
    for path in candidates:
        if not path.is_file():
            continue
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
            return (data.get("connectMode") or "ethernet").strip() or "ethernet"
        except (OSError, json.JSONDecodeError, TypeError, ValueError):
            continue
    return "ethernet"


def _read_iface_bytes(iface: str) -> tuple[int, int] | None:
    base = Path("/sys/class/net") / iface / "statistics"
    try:
        rx = int((base / "rx_bytes").read_text(encoding="utf-8").strip())
        tx = int((base / "tx_bytes").read_text(encoding="utf-8").strip())
        return rx, tx
    except (OSError, ValueError):
        return None


def _default_route_iface() -> str | None:
    try:
        with open("/proc/net/route", "r", encoding="utf-8") as f:
            for line in f.readlines()[1:]:
                parts = line.split()
                if len(parts) >= 11 and parts[1] == "00000000":
                    name = parts[0].strip()
                    if name and name != "lo":
                        return name
    except OSError:
        return None
    return None


def _resolve_traffic_iface(config_dir: Path | None) -> str | None:
    for key in ("GFC_TRAFFIC_IFACE", "GFC_WAN_IFACE", "GFC_TPROXY_IFACE"):
        val = os.environ.get(key, "").strip()
        if val:
            return val
    if config_dir:
        bundle = config_dir / "config_bundle.json"
        if bundle.is_file():
            try:
                data = json.loads(bundle.read_text(encoding="utf-8"))
                for field in ("tproxyIface", "wanIface"):
                    val = str(data.get(field) or "").strip()
                    if val:
                        return val
            except (OSError, json.JSONDecodeError, TypeError, ValueError):
                pass
    return _default_route_iface()


def sample_network_traffic(config_dir: Path | None, window_seconds: int) -> dict[str, Any] | None:
    iface = _resolve_traffic_iface(config_dir)
    if not iface:
        return None
    counters = _read_iface_bytes(iface)
    if counters is None:
        return None
    rx, tx = counters
    out: dict[str, Any] = {
        "iface": iface,
        "window_seconds": max(1, window_seconds),
        "bytes_in": 0,
        "bytes_out": 0,
        "cumulative_rx": rx,
        "cumulative_tx": tx,
    }
    prev = _last_iface_counters.get(iface)
    if prev is not None:
        prev_rx, prev_tx = prev
        if rx >= prev_rx:
            out["bytes_in"] = rx - prev_rx
        if tx >= prev_tx:
            out["bytes_out"] = tx - prev_tx
    _last_iface_counters[iface] = (rx, tx)
    return out


def _read_cpu_percent() -> float | None:
    """CPU 使用率：两次 /proc/stat 采样差分，首次调用返回 None。"""
    global _last_cpu_sample
    try:
        with open("/proc/stat", "r", encoding="utf-8") as f:
            parts = f.readline().split()
        values = [float(x) for x in parts[1:]]
    except (OSError, ValueError, IndexError):
        return None
    if len(values) < 4:
        return None
    idle = values[3] + (values[4] if len(values) > 4 else 0.0)
    total = sum(values)
    prev = _last_cpu_sample
    _last_cpu_sample = (total, idle)
    if prev is None:
        return None
    d_total = total - prev[0]
    d_idle = idle - prev[1]
    if d_total <= 0:
        return None
    return round(max(0.0, min(100.0, (1.0 - d_idle / d_total) * 100.0)), 1)


def _read_meminfo() -> dict[str, float]:
    out: dict[str, float] = {}
    try:
        with open("/proc/meminfo", "r", encoding="utf-8") as f:
            for line in f:
                key, _, rest = line.partition(":")
                if not rest:
                    continue
                try:
                    out[key.strip()] = float(rest.strip().split()[0]) * 1024.0
                except (ValueError, IndexError):
                    continue
    except OSError:
        return {}
    return out


def _disk_usage(path: str) -> dict[str, Any] | None:
    try:
        st = os.statvfs(path)
    except OSError:
        return None
    total = float(st.f_blocks * st.f_frsize)
    free = float(st.f_bavail * st.f_frsize)
    used = max(0.0, total - free)
    inode_total = float(st.f_files)
    inode_free = float(st.f_ffree)
    return {
        "path": path,
        "total_bytes": int(total),
        "used_bytes": int(used),
        "percent": round(used / total * 100.0, 1) if total > 0 else None,
        "inode_percent": (
            round((inode_total - inode_free) / inode_total * 100.0, 1)
            if inode_total > 0
            else None
        ),
    }


def collect_system_metrics() -> dict[str, Any] | None:
    """采集 CPU/内存/Swap/负载/根分区与 /var 磁盘及 inode 使用率（仅标准库）。"""
    meminfo = _read_meminfo()
    mem_total = meminfo.get("MemTotal")
    if not mem_total:
        return None
    mem_avail = meminfo.get("MemAvailable")
    if mem_avail is None:
        mem_avail = (
            meminfo.get("MemFree", 0.0)
            + meminfo.get("Buffers", 0.0)
            + meminfo.get("Cached", 0.0)
        )
    mem_used = max(0.0, mem_total - mem_avail)
    swap_total = meminfo.get("SwapTotal", 0.0)
    swap_used = max(0.0, swap_total - meminfo.get("SwapFree", 0.0))

    loads: list[float] = []
    try:
        with open("/proc/loadavg", "r", encoding="utf-8") as f:
            loads = [float(x) for x in f.read().split()[:3]]
    except (OSError, ValueError):
        loads = []

    uptime_seconds: int | None = None
    try:
        with open("/proc/uptime", "r", encoding="utf-8") as f:
            uptime_seconds = int(float(f.read().split()[0]))
    except (OSError, ValueError, IndexError):
        uptime_seconds = None

    root = _disk_usage("/")
    var = _disk_usage("/var")
    if (
        root
        and var
        and root.get("total_bytes") == var.get("total_bytes")
        and root.get("used_bytes") == var.get("used_bytes")
    ):
        var = None  # /var 与 / 同一分区时去重

    return {
        "cpu_percent": _read_cpu_percent(),
        "cpu_count": os.cpu_count(),
        "load1": loads[0] if len(loads) > 0 else None,
        "load5": loads[1] if len(loads) > 1 else None,
        "load15": loads[2] if len(loads) > 2 else None,
        "mem_total_bytes": int(mem_total),
        "mem_used_bytes": int(mem_used),
        "mem_percent": round(mem_used / mem_total * 100.0, 1) if mem_total else None,
        "swap_total_bytes": int(swap_total),
        "swap_used_bytes": int(swap_used),
        "swap_percent": round(swap_used / swap_total * 100.0, 1) if swap_total > 0 else None,
        "disk_root": root,
        "disk_var": var,
        "uptime_seconds": uptime_seconds,
    }


def collect_metrics(
    server_url: str,
    client_reachable: bool,
    config_dir: Path | None = None,
    poll_seconds: int = 10,
) -> dict[str, Any]:
    services: dict[str, Any] = {
        "gfc-node-agent": {"active": True, "status": "running", "message": "self"},
        "sing-box": _systemd_active("gfc-sing-box.service"),
    }
    if _connect_mode(config_dir) == "openvpn":
        services["openvpn-backbone"] = _systemd_active("openvpn@gfc-backbone.service")
    if not _binary_exists("sing-box"):
        services["sing-box"] = {
            "active": False,
            "status": "missing_binary",
            "message": "sing-box not installed",
        }

    out: dict[str, Any] = {
        "control_plane_reachable": client_reachable,
        "services": services,
    }
    system = collect_system_metrics()
    if system is not None:
        out["system"] = system
    net = sample_network_traffic(config_dir, poll_seconds)
    if net is not None:
        out["network_traffic"] = net
    if config_dir:
        bundle = config_dir / "config_bundle.json"
        if bundle.exists():
            try:
                payload = json.loads(bundle.read_text(encoding="utf-8"))
                awg = payload.get("awg") if isinstance(payload, dict) else None
                if isinstance(awg, dict) and awg.get("enabled"):
                    from .awg import collect_awg_metrics

                    out["awg"] = collect_awg_metrics(awg)
            except (OSError, json.JSONDecodeError):
                pass
        from .socks_health import load_dns_health_report

        dns_report = load_dns_health_report(config_dir)
        if dns_report:
            out["dns"] = dns_report

    # 出口探针（非阻塞：后台线程周期探测，这里只读最近结果）
    from .egress_probe import latest_egress

    egress = latest_egress()
    if egress:
        out["egress"] = egress
    return out
