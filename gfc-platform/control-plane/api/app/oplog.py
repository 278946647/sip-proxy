"""操作日志：动作字典、来源 IP 采集、保留策略设置。"""
from __future__ import annotations

import contextvars
import datetime as dt
import json
from typing import Any

from sqlalchemy import delete, select
from sqlalchemy.ext.asyncio import AsyncSession

from .models import OperationLog, PlatformSetting
from .timeutil import utc_now

# ---------- 请求来源 IP ----------
_request_ip: contextvars.ContextVar[str | None] = contextvars.ContextVar(
    "gfc_request_ip", default=None
)


def set_request_ip(ip: str | None) -> contextvars.Token:
    return _request_ip.set(ip)


def reset_request_ip(token: contextvars.Token) -> None:
    _request_ip.reset(token)


def get_request_ip() -> str | None:
    return _request_ip.get()


# ---------- 动作字典 ----------
MODULES: dict[str, str] = {
    "node": "转发节点",
    "line": "代理线路",
    "socks": "代理配置",
    "client": "客户端管理",
    "device_group": "设备分组",
    "object": "对象目录",
    "traffic": "节点流量",
    "user": "用户权限",
    "settings": "系统设置",
    "alert": "告警",
    "system": "其他",
}

# action -> (中文名, 模块, 风险级别 high/normal)
ACTION_META: dict[str, tuple[str, str, str]] = {
    # 转发节点
    "update_node": ("更新节点", "node", "normal"),
    "delete_node": ("删除节点", "node", "high"),
    "set_node_routes": ("设置节点静态路由", "node", "normal"),
    "set_node_vpn": ("配置节点 VPN", "node", "normal"),
    "clear_node_vpn": ("清除节点 VPN", "node", "high"),
    "issue_node_vpn_pki": ("签发节点 VPN 证书", "node", "normal"),
    "issue_node_vpn_static_key": ("签发节点静态密钥", "node", "high"),
    # 代理线路
    "create_line": ("创建线路", "line", "normal"),
    "update_line": ("更新线路", "line", "normal"),
    "delete_line": ("删除线路", "line", "high"),
    "switch_transport": ("切换传输方式", "line", "high"),
    "verify_transport_switch": ("验证传输切换", "line", "normal"),
    "reapply_awg": ("重新应用 AWG", "line", "high"),
    "refresh_line_code": ("刷新线路码", "line", "high"),
    # 代理配置
    "create_socks": ("创建代理", "socks", "normal"),
    "update_socks": ("更新代理", "socks", "normal"),
    "delete_socks": ("删除代理", "socks", "high"),
    # 客户端管理
    "update_client_device": ("更新客户端", "client", "normal"),
    "batch_update_client_devices": ("批量更新客户端", "client", "normal"),
    "reclaim_client_device": ("回收客户端", "client", "normal"),
    "purge_client_device_tombstones": ("清理客户端墓碑", "client", "high"),
    "queue_runtime_upgrade": ("下发固件升级", "client", "high"),
    "soft_factory_reset": ("软恢复出厂", "client", "high"),
    "hard_retire_client_device": ("强制退役客户端", "client", "high"),
    "reverse_ssh_session_start": ("开启反向 SSH", "client", "high"),
    "reverse_ssh_session_stop": ("关闭反向 SSH", "client", "normal"),
    # 设备分组
    "create_device_group": ("创建设备分组", "device_group", "normal"),
    "update_device_group": ("更新设备分组", "device_group", "normal"),
    "delete_device_group": ("删除设备分组", "device_group", "high"),
    "add_device_group_members": ("添加分组成员", "device_group", "normal"),
    "remove_device_group_members": ("移除分组成员", "device_group", "normal"),
    # 对象目录
    "import_object_groups": ("导入对象组", "object", "normal"),
    "export_object_groups": ("导出对象组", "object", "normal"),
    "batch_object_groups": ("批量操作对象组", "object", "high"),
    # 节点流量
    "update_node_traffic_billing": ("修改流量计费", "traffic", "normal"),
    "reset_node_traffic_cycle": ("重置计费周期", "traffic", "high"),
    # 用户权限
    "create_user": ("创建用户", "user", "high"),
    "update_user": ("更新用户", "user", "high"),
    "delete_user": ("删除用户", "user", "high"),
    "batch_users": ("批量启停用户", "user", "high"),
    # 系统设置
    "update_email_settings": ("修改邮件设置", "settings", "high"),
    "update_security_settings": ("修改安全设置", "settings", "high"),
    "update_node_health_settings": ("修改节点健康阈值", "settings", "normal"),
    "update_operation_log_settings": ("修改日志保留策略", "settings", "high"),
    # 设备出口（ADR-0004）
    "egress_bind": ("绑定分流出口", "client", "normal"),
    "egress_update": ("修改分流出口", "client", "normal"),
    "egress_unbind": ("解绑分流出口", "client", "normal"),
    "egress_force_clean": ("强制清理分流出口", "client", "high"),
    # 告警
    "clear_alerts": ("清除告警", "alert", "normal"),
    "alert_ack": ("确认告警", "alert", "normal"),
    "alert_snooze": ("挂起告警", "alert", "normal"),
    "alert_defer": ("延后告警", "alert", "normal"),
    "alert_resume": ("恢复告警", "alert", "normal"),
}

# 历史遗留/未登记动作归入对应模块的兜底映射
_ACTION_PREFIX_MODULE: list[tuple[str, str]] = [
    ("node", "node"),
    ("line", "line"),
    ("socks", "socks"),
    ("client", "client"),
    ("device_group", "device_group"),
    ("object", "object"),
    ("traffic", "traffic"),
    ("user", "user"),
    ("email_settings", "settings"),
    ("security_settings", "settings"),
    ("alert", "alert"),
]


def action_meta(action: str) -> dict[str, Any]:
    label, module, risk = ACTION_META.get(action, (action, "", "normal"))
    if not module:
        module = "system"
        for prefix, mod in _ACTION_PREFIX_MODULE:
            if action.startswith(prefix):
                module = mod
                break
    return {
        "action_label": label,
        "module": module,
        "module_label": MODULES.get(module, "其他"),
        "risk": risk,
    }


def actions_for_module(module: str) -> set[str]:
    return {a for a, (_, m, _) in ACTION_META.items() if m == module}


def high_risk_actions() -> set[str]:
    return {a for a, (_, _, r) in ACTION_META.items() if r == "high"}


def action_catalog() -> list[dict[str, Any]]:
    return [
        {
            "value": action,
            "label": label,
            "module": module,
            "module_label": MODULES.get(module, "其他"),
            "risk": risk,
        }
        for action, (label, module, risk) in sorted(ACTION_META.items())
    ]


# ---------- 保留策略 ----------
SETTINGS_KEY = "operation_log_settings"
DEFAULT_RETENTION_DAYS = 90
MIN_RETENTION_DAYS = 7
MAX_RETENTION_DAYS = 3650


async def load_operation_log_settings(session: AsyncSession) -> dict[str, Any]:
    row = (
        await session.execute(
            select(PlatformSetting).where(PlatformSetting.key == SETTINGS_KEY)
        )
    ).scalars().first()
    data: dict[str, Any] = {"retention_days": DEFAULT_RETENTION_DAYS}
    if row:
        try:
            parsed = json.loads(row.value_json)
            if isinstance(parsed, dict) and parsed.get("retention_days"):
                data["retention_days"] = int(parsed["retention_days"])
        except (json.JSONDecodeError, TypeError, ValueError):
            pass
    return data


async def save_operation_log_settings(
    session: AsyncSession, retention_days: int
) -> dict[str, Any]:
    days = max(MIN_RETENTION_DAYS, min(MAX_RETENTION_DAYS, int(retention_days)))
    payload = {"retention_days": days}
    row = (
        await session.execute(
            select(PlatformSetting).where(PlatformSetting.key == SETTINGS_KEY)
        )
    ).scalars().first()
    now = dt.datetime.now(dt.timezone.utc)
    if row:
        row.value_json = json.dumps(payload, ensure_ascii=False)
        row.updated_at = now
    else:
        session.add(
            PlatformSetting(
                key=SETTINGS_KEY,
                value_json=json.dumps(payload, ensure_ascii=False),
                updated_at=now,
            )
        )
    await session.commit()
    return payload


async def cleanup_operation_logs(session: AsyncSession) -> int:
    """删除超过保留天数的日志；返回删除条数。"""
    data = await load_operation_log_settings(session)
    days = int(data.get("retention_days") or DEFAULT_RETENTION_DAYS)
    cutoff = utc_now() - dt.timedelta(days=days)
    result = await session.execute(
        delete(OperationLog).where(OperationLog.created_at < cutoff)
    )
    await session.commit()
    return int(result.rowcount or 0)
