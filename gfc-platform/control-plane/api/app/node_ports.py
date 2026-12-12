"""Per-node ingress ports (VLESS/Reality and AWG).

Source of truth remains the persisted config JSONs:
- nodes.reality_config_json.listenPort
- nodes.awg_config_json.listenPort
These helpers only read/update those values, so the payload builders and node
agent keep working unchanged.
"""
from __future__ import annotations

import json
from typing import Any

from .awg_util import ensure_node_awg_config
from .models import Node
from .reality_util import REALITY_DEFAULT_PORT, ensure_node_reality_config

AWG_DEFAULT_PORT = 51820
RESERVED_PORTS = frozenset({8181})  # 控制平台 API 端口（同机部署时避免冲突）


def _load_json(raw: str | None) -> dict[str, Any]:
    if not raw:
        return {}
    try:
        data = json.loads(raw)
    except (json.JSONDecodeError, TypeError):
        return {}
    return data if isinstance(data, dict) else {}


def _as_int(value: Any, default: int) -> int:
    try:
        port = int(value)
    except (TypeError, ValueError):
        return default
    return port if 1 <= port <= 65535 else default


def node_ingress_ports(node: Node) -> dict[str, int]:
    reality = _load_json(getattr(node, "reality_config_json", None))
    awg = _load_json(getattr(node, "awg_config_json", None))
    return {
        "vless_listen_port": _as_int(reality.get("listenPort"), REALITY_DEFAULT_PORT),
        "awg_listen_port": _as_int(awg.get("listenPort"), AWG_DEFAULT_PORT),
    }


def validate_ingress_ports(vless: int | None, awg: int | None, node: Node) -> str | None:
    """返回错误信息；合法返回 None。"""
    current = node_ingress_ports(node)
    vless = current["vless_listen_port"] if vless is None else int(vless)
    awg = current["awg_listen_port"] if awg is None else int(awg)
    for label, port in (("VLESS", vless), ("AWG", awg)):
        if port < 1 or port > 65535:
            return f"{label} 端口必须在 1-65535 之间"
        if port in RESERVED_PORTS:
            return f"{label} 端口 {port} 与平台保留端口冲突"
    if vless == awg:
        return "VLESS 与 AWG 端口不能相同"
    return None


def apply_ingress_ports(
    node: Node, vless: int | None, awg: int | None
) -> list[str]:
    """写入端口并返回变更说明；未变更的项不写库。"""
    changes: list[str] = []
    current = node_ingress_ports(node)
    if vless is not None and int(vless) != current["vless_listen_port"]:
        cfg = ensure_node_reality_config(node.reality_config_json)
        cfg["listenPort"] = int(vless)
        node.reality_config_json = json.dumps(cfg, ensure_ascii=False)
        changes.append(f"VLESS {current['vless_listen_port']} → {int(vless)}")
    if awg is not None and int(awg) != current["awg_listen_port"]:
        cfg = ensure_node_awg_config(
            node.awg_config_json,
            getattr(node, "awg_pool_cidr", None) or "10.66.0.0/16",
        )
        cfg["listenPort"] = int(awg)
        node.awg_config_json = json.dumps(cfg, ensure_ascii=False)
        changes.append(f"AWG {current['awg_listen_port']} → {int(awg)}")
    return changes
