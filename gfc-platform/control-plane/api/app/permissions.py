"""Platform RBAC: admin (super), operator (limited write), auditor (read-only)."""
from __future__ import annotations

from typing import Literal

from fastapi import HTTPException

from .models import PlatformUser
from .schemas import UserOut, UserPermissionsOut

Role = Literal["admin", "operator", "auditor"]
Action = Literal[
    "read",
    "read_sensitive",
    "write_safe",
    "write_critical",
    "delete",
    "admin",
]

VALID_ROLES: frozenset[str] = frozenset({"admin", "operator", "auditor"})

ROLE_ACTIONS: dict[str, frozenset[Action]] = {
    "admin": frozenset(
        {
            "read",
            "read_sensitive",
            "write_safe",
            "write_critical",
            "delete",
            "admin",
        }
    ),
    "operator": frozenset({"read", "read_sensitive", "write_safe"}),
    "auditor": frozenset({"read"}),
}

OPERATOR_LINE_PATCH_FIELDS = frozenset(
    {
        "remark",
        "socks_remark",
        "labels",
        "name",
        "country",
        "bandwidth_mbps",
        "is_enabled",
        "status",
        "socks_udp_over_tcp",
    }
)

OPERATOR_NODE_PATCH_FIELDS = frozenset({"name", "region", "country"})

OPERATOR_CLIENT_PATCH_FIELDS = frozenset({"name", "routing_scheme", "is_active"})

LINE_CRITICAL_PATCH_FIELDS = frozenset(
    {
        "node_id",
        "source_cidrs",
        "socks_profile_id",
        "flow_stats_enabled",
        "awg_inner_ip",
        "min_firmware_version",
    }
)

NODE_CRITICAL_PATCH_FIELDS = frozenset(
    {
        "connect_mode",
        "vpn_config",
        "static_routes",
        "is_active",
        "vless_listen_port",
        "awg_listen_port",
    }
)

CLIENT_CRITICAL_PATCH_FIELDS = frozenset({"line_id", "reverse_ssh_port"})

MENU_KEYS_BY_ROLE: dict[str, list[str]] = {
    "admin": [
        "dashboard",
        "alerts",
        "nodes",
    "lines",
    "client-devices",
    "device-groups",
        "traffic",
        "health",
        "proxies",
        "object-groups",
        "settings",
        "backup",
        "users",
        "logs",
        "help",
    ],
    "operator": [
        "dashboard",
        "alerts",
        "nodes",
    "lines",
    "client-devices",
    "device-groups",
        "traffic",
        "health",
        "proxies",
        "object-groups",
        "logs",
        "help",
    ],
    "auditor": [
        "dashboard",
        "alerts",
        "nodes",
    "lines",
    "client-devices",
    "device-groups",
        "traffic",
        "health",
        "proxies",
        "object-groups",
        "logs",
        "help",
    ],
}


def normalize_role(role: str | None) -> str:
    r = (role or "").strip().lower()
    if r not in VALID_ROLES:
        return "operator"
    return r


def role_allows(role: str | None, action: Action) -> bool:
    return action in ROLE_ACTIONS.get(normalize_role(role), frozenset())


def can_remote_access(role: str | None) -> bool:
    return normalize_role(role) in {"admin", "operator"}


def permissions_payload(role: str | None) -> UserPermissionsOut:
    r = normalize_role(role)
    actions = sorted(ROLE_ACTIONS.get(r, frozenset()))
    return UserPermissionsOut(
        actions=actions,
        menus=MENU_KEYS_BY_ROLE.get(r, MENU_KEYS_BY_ROLE["operator"]),
        can_remote_access=can_remote_access(r),
        can_delete_structural=r == "admin",
        can_write_traffic_billing=r == "admin",
    )


def user_out(user: PlatformUser) -> UserOut:
    return UserOut(
        id=user.id,
        username=user.username,
        role=normalize_role(user.role),
        is_active=user.is_active,
        created_at=user.created_at,
        permissions=permissions_payload(user.role),
        must_change_password=bool(getattr(user, "must_change_password", False)),
        last_login_at=getattr(user, "last_login_at", None),
        last_login_ip=getattr(user, "last_login_ip", None),
        created_by=getattr(user, "created_by", None),
    )


def assert_valid_role(role: str) -> str:
    r = role.strip().lower()
    if r not in VALID_ROLES:
        raise HTTPException(400, f"invalid role: {role}")
    return r


def assert_role_action(role: str | None, action: Action) -> None:
    if not role_allows(role, action):
        raise HTTPException(403, "permission denied")
