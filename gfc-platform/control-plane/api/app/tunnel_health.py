from __future__ import annotations

import json
from dataclasses import dataclass
from typing import Any

from .models import ClientDevice, Line, Node

# 握手年龄阈值：超过 warn 视为降级，超过 crit 视为隧道不通。
HANDSHAKE_WARN_SEC = 180
HANDSHAKE_CRIT_SEC = 600


@dataclass(frozen=True)
class TunnelHealth:
    """客户端 ↔ 转发节点隧道的连通判定结果。"""

    status: str  # healthy | degraded | critical | unknown
    reason: str | None
    handshake_age_sec: int | None
    transport: str
    source: str | None  # node_awg | client_egress | None

    @property
    def detail(self) -> str:
        if self.status == "unknown":
            return "未上报隧道状态"
        if self.reason == "iface_down":
            return "隧道接口未就绪"
        if self.reason == "service_down":
            return "隧道代理服务未运行"
        if self.reason == "peer_missing":
            return "节点侧未发现该设备隧道对端"
        if self.reason == "no_handshake":
            return "隧道尚未完成握手"
        if self.reason == "handshake_expired":
            return f"隧道握手已 {self.handshake_age_sec or 0} 秒未更新"
        if self.reason == "handshake_stale":
            return f"隧道握手老化（{self.handshake_age_sec or 0} 秒未更新）"
        return "隧道正常"


def _parse_metrics(device: ClientDevice | None) -> dict[str, Any]:
    if device is None or not device.last_metrics_json:
        return {}
    try:
        raw = json.loads(device.last_metrics_json)
    except (json.JSONDecodeError, TypeError):
        return {}
    return raw if isinstance(raw, dict) else {}


def _egress_of(metrics: dict[str, Any]) -> dict[str, Any]:
    egress = metrics.get("egress")
    return egress if isinstance(egress, dict) else {}


def _age_status(age: int) -> tuple[str, str]:
    if age <= 0:
        return "critical", "no_handshake"
    if age > HANDSHAKE_CRIT_SEC:
        return "critical", "handshake_expired"
    if age > HANDSHAKE_WARN_SEC:
        return "degraded", "handshake_stale"
    return "healthy", "ok"


def _node_awg_health(line: Line, node: Node | None) -> TunnelHealth | None:
    """节点侧 AWG peer 握手年龄（最贴近客户端→节点隧道的真实信号）。"""
    if node is None or not node.last_metrics_json:
        return None
    try:
        metrics = json.loads(node.last_metrics_json)
    except (json.JSONDecodeError, TypeError):
        return None
    if not isinstance(metrics, dict):
        return None
    awg = metrics.get("awg")
    if not isinstance(awg, dict):
        return None
    if awg.get("ifaceUp") is False:
        return TunnelHealth("critical", "iface_down", None, "awg", "node_awg")
    peers = awg.get("peers")
    inner = (line.awg_inner_ip or "").strip()
    if not isinstance(peers, list) or not peers or not inner:
        return None
    peer = next(
        (p for p in peers if isinstance(p, dict) and p.get("innerIp") == inner),
        None,
    )
    if peer is None:
        # 刚绑定/配置未下发的过渡态：交给客户端 egress 回退判断，避免误报。
        return None
    try:
        age = int(peer.get("handshakeAgeSec") or 0)
    except (TypeError, ValueError):
        return None
    status, reason = _age_status(age)
    return TunnelHealth(status, reason, age, "awg", "node_awg")


def _client_egress_health(egress: dict[str, Any], transport: str) -> TunnelHealth:
    if transport == "awg":
        if egress.get("awg_up") is False:
            return TunnelHealth("critical", "iface_down", None, "awg", "client_egress")
        age_raw = egress.get("awg_handshake_age_s")
        if age_raw is None:
            return TunnelHealth("unknown", "not_reported", None, "awg", "client_egress")
        try:
            age = int(age_raw)
        except (TypeError, ValueError):
            return TunnelHealth("unknown", "not_reported", None, "awg", "client_egress")
        status, reason = _age_status(age)
        return TunnelHealth(status, reason, age, "awg", "client_egress")

    # Reality/VLESS：没有握手概念，用隧道接口与代理服务是否就绪近似判断。
    # 两者同时不可用才判「不通」，单一不可用判降级，避免不同代理模式误报。
    tun_up = egress.get("tun_up")
    singbox_ok = egress.get("singbox_ok")
    if tun_up is None and singbox_ok is None:
        return TunnelHealth("unknown", "not_reported", None, "reality", "client_egress")
    if tun_up is False and singbox_ok is False:
        return TunnelHealth("critical", "iface_down", None, "reality", "client_egress")
    if tun_up is False:
        return TunnelHealth("degraded", "iface_down", None, "reality", "client_egress")
    if singbox_ok is False:
        return TunnelHealth("degraded", "service_down", None, "reality", "client_egress")
    return TunnelHealth("healthy", "ok", None, "reality", "client_egress")


def evaluate_tunnel(
    line: Line | None,
    node: Node | None,
    device: ClientDevice | None,
) -> TunnelHealth:
    """综合节点侧 AWG 握手与客户端 egress 上报，判定隧道连通状态。

    节点侧数据优先（更贴近「客户端→节点」链路），客户端上报作为回退。
    """
    if line is None:
        return TunnelHealth("unknown", "line_unbound", None, "unknown", None)
    transport = (line.transport or "reality").strip() or "reality"

    # 全直连模式不经隧道，不参与隧道判定。
    if device is not None and (device.routing_scheme or "split") == "direct":
        return TunnelHealth("unknown", "direct_mode", None, transport, None)

    if transport == "awg":
        from_node = _node_awg_health(line, node)
        if from_node is not None:
            return from_node

    egress = _egress_of(_parse_metrics(device))
    if egress:
        return _client_egress_health(egress, transport)

    return TunnelHealth("unknown", "not_reported", None, transport, None)
