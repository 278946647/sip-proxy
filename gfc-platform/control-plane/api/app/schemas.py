from __future__ import annotations

import datetime as dt
from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field, model_validator

from .socks_parse import parse_socks_address


class ActivateRequest(BaseModel):
    bootstrap_token: str = Field(min_length=1)
    node_name: str = Field(min_length=1, max_length=128)
    region: str = Field(min_length=1, max_length=64)
    public_ip: str | None = None
    agent_version: str | None = None
    hostname: str | None = None


class ActivateResponse(BaseModel):
    node_id: int
    node_key: str
    node_token: str


class HeartbeatRequest(BaseModel):
    public_ip: str | None = None
    metrics: dict[str, Any] | None = None
    node_name: str | None = Field(default=None, max_length=128)
    agent_version: str | None = None


class StaticRouteIn(BaseModel):
    """Return-path route on forward node (traffic back to VyOS / customer CIDR)."""

    prefix: str = Field(min_length=1, description="Destination CIDR, e.g. 10.0.0.0/24")
    next_hop: str | None = Field(default=None, description="VyOS or tunnel gateway IP")
    device: str | None = Field(default=None, description="egress interface, e.g. eth1 or tun0")
    comment: str | None = None


class NodeUpdateIn(BaseModel):
    name: str | None = Field(default=None, max_length=128)
    region: str | None = None
    country: str | None = None
    connect_mode: str | None = Field(default=None, pattern="^(ethernet|openvpn)$")
    vpn_config: dict[str, Any] | None = None
    static_routes: list[StaticRouteIn] | None = None
    is_active: bool | None = None
    vless_listen_port: int | None = Field(default=None, ge=1, le=65535)
    awg_listen_port: int | None = Field(default=None, ge=1, le=65535)


class NodeVpnConfigIn(BaseModel):
    enabled: bool = True
    auth_mode: str = Field(
        default="pki",
        pattern="^(pki|static_key)$",
        description="pki = CA/client cert (TLS); static_key = OpenVPN pre-shared key (VyOS 1.2)",
    )
    remote: str = Field(min_length=1, description="VyOS / backbone WAN address")
    port: int = 1194
    proto: str = "udp"
    dev: str = "tun0"
    ca: str | None = None
    cert: str | None = None
    key: str | None = None
    static_key: str | None = Field(
        default=None,
        description="OpenVPN static key file content (BEGIN OpenVPN Static key V1)",
    )
    tls_auth: str | None = None
    remote_networks: list[str] = Field(
        default_factory=list,
        description="Customer/backbone CIDRs behind VyOS (auto return routes on node)",
    )
    tunnel_network: str | None = Field(
        default=None,
        description="Point-to-point tunnel subnet, e.g. 10.255.0.0/30 (VyOS export only)",
    )
    auto_static_routes: bool = Field(
        default=True,
        description="Merge line source_cidrs + remote_networks into node static return routes",
    )
    extra_config: str | None = None

    @model_validator(mode="after")
    def _validate_auth_material(self) -> "NodeVpnConfigIn":
        mode = (self.auth_mode or "pki").strip()
        if mode == "static_key":
            if not (self.static_key or "").strip():
                raise ValueError("static_key 模式下请填写 OpenVPN 静态密钥")
            return self
        for field_name, label in (("ca", "CA 证书"), ("cert", "客户端证书"), ("key", "客户端私钥")):
            if not (getattr(self, field_name) or "").strip():
                raise ValueError(f"PKI 模式下请填写{label}")
        return self


class VpnPkiIssueIn(BaseModel):
    common_name: str | None = Field(
        default=None,
        description="OpenVPN client CN; default gfc-node-<id>",
    )
    save: bool = Field(default=True, description="Write cert into node VPN config and push")


class VpnStaticKeyIssueIn(BaseModel):
    save: bool = Field(default=True, description="Write static key into node VPN config and push")


class HeartbeatResponse(BaseModel):
    ok: bool = True
    server_time: dt.datetime
    # 平台当前对外地址（节点角色），用于节点心跳后自动更新 gfc.env 的 SERVER_URL
    server_urls: list[str] | None = None


class SocksProfileIn(BaseModel):
    """Either provide address (username:password@host:port) or host+port fields."""

    name: str
    address: str | None = Field(
        default=None,
        description="Optional combined URI: username:password@IP:Port",
    )
    host: str | None = None
    port: int | None = None
    username: str | None = None
    password: str | None = None
    country: str | None = None
    channel: str | None = None
    remark: str | None = None

    @model_validator(mode="after")
    def _resolve_address(self) -> "SocksProfileIn":
        if self.address:
            p = parse_socks_address(self.address)
            object.__setattr__(self, "host", p["host"])
            object.__setattr__(self, "port", p["port"])
            if p.get("username"):
                object.__setattr__(self, "username", p["username"])
            if p.get("password"):
                object.__setattr__(self, "password", p["password"])
        if not self.host or self.port is None:
            raise ValueError("请填写代理地址 (username:password@IP:Port) 或 host+port")
        return self


class SocksProfileUpdate(BaseModel):
    name: str | None = None
    address: str | None = None
    host: str | None = None
    port: int | None = None
    username: str | None = None
    password: str | None = None
    country: str | None = None
    channel: str | None = None
    remark: str | None = None


class SocksProfileOut(BaseModel):
    id: int
    name: str
    host: str
    port: int
    username: str | None = None
    password: str | None = None
    country: str | None = None
    channel: str | None = None
    remark: str | None = None
    address_display: str = ""
    is_healthy: bool = True
    last_probe_at: dt.datetime | None = None
    last_probe_ms: int | None = None
    last_exit_ip: str | None = None
    line_binding_count: int = 0
    created_at: dt.datetime | None = None


class LineCreateIn(BaseModel):
    name: str | None = None
    source_cidrs: list[str] = Field(default_factory=list)
    node_id: int
    socks_profile_id: int | None = None
    line_type: str = Field(default="client", pattern="^(client|forward)$")
    country: str = ""
    bandwidth_mbps: int = Field(default=5, ge=1, le=10000)
    labels: list[str] = Field(default_factory=list)
    remark: str | None = None
    socks_remark: str | None = None
    created_by: str = "admin"
    transport: str = Field(default="reality", pattern="^(reality|awg)$")
    awg_inner_ip: str | None = Field(default=None, pattern=r"^([0-9]{1,3}\.){3}[0-9]{1,3}(/32)?$")
    min_firmware_version: str | None = None
    dns_intl_primary: str = Field(default="1.1.1.1", max_length=64)
    dns_intl_secondary: str = Field(default="", max_length=64)
    dns_intl_mode: str = Field(default="doh", pattern="^(doh|plain)$")
    dns_intl_fallback: bool = True


class LineUpdateIn(BaseModel):
    remark: str | None = None
    socks_remark: str | None = None
    status: str | None = None
    is_enabled: bool | None = None
    bandwidth_mbps: int | None = Field(default=None, ge=1, le=10000)
    labels: list[str] | None = None
    country: str | None = None
    source_cidrs: list[str] | None = None
    socks_profile_id: int | None = None
    node_id: int | None = None
    name: str | None = None
    flow_stats_enabled: bool | None = None
    socks_udp_over_tcp: bool | None = None
    awg_inner_ip: str | None = Field(default=None, pattern=r"^([0-9]{1,3}\.){3}[0-9]{1,3}(/32)?$")
    min_firmware_version: str | None = None
    dns_intl_primary: str | None = Field(default=None, max_length=64)
    dns_intl_secondary: str | None = Field(default=None, max_length=64)
    dns_intl_mode: str | None = Field(default=None, pattern="^(doh|plain)$")
    dns_intl_fallback: bool | None = None


class LineListItem(BaseModel):
    id: int
    tid: str
    name: str
    node_id: int
    node_name: str
    country: str
    bandwidth_mbps: int
    labels: list[str] = Field(default_factory=list)
    remark: str | None
    is_enabled: bool
    status: str
    created_at: dt.datetime
    socks_profile_id: int | None
    socks_name: str | None
    line_type: str
    client_device_id: int | None = None
    client_device_name: str | None = None
    # 线路被某设备当作分流出口（device_egress，role=secondary）占用时的信息。
    # 一条线路在 device_egress.line_id 上唯一，故最多一个占用者；主线路绑定见 client_device_*。
    egress_device_id: int | None = None
    egress_device_name: str | None = None
    egress_role: str | None = None
    transport: str = "reality"
    awg_inner_ip: str | None = None
    awg_params_version: int | None = None
    # ADR-0007: AWG 线路 WSS(wstunnel) 传输回退开关；仅 transport=awg 时有意义。
    wstunnel_enabled: bool = False
    health_status: str = "unknown"
    transport_updated_by: str | None = None
    transport_updated_at: dt.datetime | None = None
    device_egress_actual: str | None = None  # 盒子心跳上报的主出口 actual（awg/vless），未绑定/未上报为 None


class LineDetailOut(LineListItem):
    source_cidrs: list[str]
    socks_remark: str | None
    created_by: str
    socks_host: str | None = None
    socks_port: int | None = None
    socks_username: str | None = None
    socks_password: str | None = None
    client_socks_display: str = "N/A"
    current_config_version: str | None = None
    client_uuid: str | None = None
    line_code_b32: str | None = None
    flow_stats_enabled: bool = True
    socks_udp_over_tcp: bool = True
    awg_public_key: str | None = None
    min_firmware_version: str | None = None
    dns_intl_primary: str = "1.1.1.1"
    dns_intl_secondary: str = ""
    dns_intl_mode: str = "doh"
    dns_intl_fallback: bool = True
    dns_updated_at: dt.datetime | None = None
    dns_updated_by: str | None = None


class TransportSwitchIn(BaseModel):
    target: str = Field(pattern="^reality$")
    reason_category: str = Field(
        pattern="^(udp_blocked|packet_loss|latency|maintenance|other)$"
    )
    reason_text: str = Field(min_length=1, max_length=2000)
    confirm_impact: bool
    expected_from_transport: str = Field(pattern="^(reality|awg)$")


class TransportSwitchOut(BaseModel):
    switch_id: int
    line_id: int
    from_transport: str
    to_transport: str
    result: str
    before_state: dict[str, Any] = Field(default_factory=dict)
    after_state: dict[str, Any] = Field(default_factory=dict)


class TransportVerifyIn(BaseModel):
    verified: bool = True
    note: str | None = None


class ReapplyAwgIn(BaseModel):
    reason_text: str = Field(min_length=1, max_length=2000)
    confirm_impact: bool
    expected_from_transport: str = Field(pattern="^(reality|awg)$")


class WstunnelToggleIn(BaseModel):
    """ADR-0007: 手动开关 AWG 线路的 WSS(wstunnel) 传输回退。"""

    enabled: bool
    confirm_impact: bool
    # 乐观并发校验：若提供，需与当前 DB 值一致，否则 409。
    expected_wstunnel_enabled: bool | None = None


class LineHealthOut(BaseModel):
    line_id: int
    transport: str
    status: str = "unknown"
    metrics: dict[str, Any] = Field(default_factory=dict)
    thresholds: dict[str, Any] = Field(default_factory=dict)
    evaluated_at: dt.datetime | None = None


class LineOut(BaseModel):
    id: int
    tid: str
    name: str
    source_cidrs: list[str]
    node_id: int
    socks_profile_id: int


class ConfigBundleOut(BaseModel):
    version: str
    payload: dict[str, Any]


class ConfigAckIn(BaseModel):
    version: str
    status: str = Field(pattern="^(applied|failed)$")
    message: str | None = None


class DashboardOut(BaseModel):
    node_total: int
    node_online: int
    line_total: int
    line_active: int
    socks_total: int
    socks_online: int
    socks_offline: int
    alert_open: int
    socks_alert_open: int = 0


class AlertHandlingOut(BaseModel):
    status: str
    handled_by: str
    handled_at: dt.datetime
    expires_at: dt.datetime | None = None


class AlertOut(BaseModel):
    id: int
    node_id: int | None
    line_id: int | None
    device_id: int | None = None
    level: str
    type: str
    message: str
    created_at: dt.datetime
    dedup_key: str | None = None
    handling: AlertHandlingOut | None = None


class AlertHandleIn(BaseModel):
    """告警处理：确认 / 挂起 / 延后 / 恢复未处理。"""

    action: str = Field(pattern="^(ack|snooze|defer|resume)$")
    dedup_key: str | None = Field(default=None, max_length=191)
    alert_type: str | None = Field(default=None, max_length=64)
    node_id: int | None = None
    line_id: int | None = None
    device_id: int | None = None
    # 挂起/延后时长（分钟）；挂起为空表示不自动解除
    minutes: int | None = Field(default=None, ge=0, le=43200)


class FlowStatOut(BaseModel):
    id: int
    node_id: int
    line_id: int | None
    window_start: dt.datetime
    window_seconds: int
    bytes_in: int
    bytes_out: int
    active_conns: int
    iface: str | None = None


class NodeTrafficBillingIn(BaseModel):
    billing_cycle_start_at: dt.datetime | None = None
    billing_cycle_days: int | None = Field(default=None, ge=1, le=365)
    monthly_quota_gb: int | None = Field(default=None, ge=1, le=102400)
    correction_bytes: int | None = None
    monitor_iface: str | None = Field(default=None, max_length=64)


class NodeTrafficOverviewOut(BaseModel):
    node_id: int
    node_name: str
    country: str | None
    public_ip: str | None
    online: bool
    last_24h_bytes: int
    recent_increment_bytes: int
    billing_period_bytes: int
    billing_cycle_start_at: dt.datetime | None
    billing_cycle_end_at: dt.datetime | None
    billing_cycle_days: int
    monthly_quota_gb: int | None
    quota_used_percent: float | None
    correction_bytes: int
    pending_bytes: int = 0
    monitor_iface: str | None
    status: str
    last_sample_at: dt.datetime | None


class NodeHealthThresholdsIn(BaseModel):
    enabled: bool = True
    cpu_warn_percent: int = Field(default=85, ge=1, le=100)
    cpu_critical_percent: int = Field(default=95, ge=1, le=100)
    mem_warn_percent: int = Field(default=85, ge=1, le=100)
    mem_critical_percent: int = Field(default=95, ge=1, le=100)
    disk_warn_percent: int = Field(default=85, ge=1, le=100)
    disk_critical_percent: int = Field(default=92, ge=1, le=100)
    inode_warn_percent: int = Field(default=85, ge=1, le=100)
    inode_critical_percent: int = Field(default=95, ge=1, le=100)
    sustain_samples: int = Field(default=3, ge=1, le=10)
    # 客户端设备（gfc 盒子）连接数阈值；默认关闭
    client_conn_enabled: bool = False
    client_conn_warn_count: int = Field(default=1500, ge=1, le=100000)
    client_conn_critical_count: int = Field(default=3000, ge=1, le=100000)


class NodeHealthSampleOut(BaseModel):
    id: int
    sampled_at: dt.datetime
    cpu_percent: float | None = None
    mem_percent: float | None = None
    swap_percent: float | None = None
    disk_percent: float | None = None
    inode_percent: float | None = None
    load1: float | None = None
    mem_used_bytes: int | None = None
    mem_total_bytes: int | None = None
    disk_used_bytes: int | None = None
    disk_total_bytes: int | None = None
    uptime_seconds: int | None = None


class LoginIn(BaseModel):
    username: str = Field(min_length=1, max_length=64)
    password: str = Field(min_length=1)


class LoginOut(BaseModel):
    token: str
    user: "UserOut"
    must_change_password: bool = False


class SetupHintOut(BaseModel):
    username: str = "admin"
    initial_password: str | None = None
    password_change_required: bool = False


class InitialPasswordChangeIn(BaseModel):
    new_password: str = Field(min_length=8, max_length=128)
    confirm_password: str = Field(min_length=8, max_length=128)


class ChangePasswordIn(BaseModel):
    old_password: str = Field(min_length=1)
    new_password: str = Field(min_length=6, max_length=128)


class UserIn(BaseModel):
    username: str = Field(min_length=1, max_length=64)
    password: str = Field(min_length=6, max_length=128)
    role: str = Field(default="operator", pattern="^(admin|operator|auditor)$")


class UserUpdateIn(BaseModel):
    role: str | None = Field(default=None, pattern="^(admin|operator|auditor)$")
    is_active: bool | None = None
    password: str | None = Field(default=None, min_length=6, max_length=128)
    must_change_password: bool | None = None


class UserBatchIn(BaseModel):
    action: str  # enable / disable
    ids: list[int] = Field(default_factory=list)


class AlertQuietHoursIn(BaseModel):
    enabled: bool = False
    start: str = Field(default="22:00", max_length=5)
    end: str = Field(default="08:00", max_length=5)


class AlertFilterIn(BaseModel):
    min_level: str = Field(default="info", pattern="^(info|warn|critical)$")
    types_allow: list[str] = Field(default_factory=list)
    types_deny: list[str] = Field(default_factory=list)
    quiet_hours: AlertQuietHoursIn = Field(default_factory=AlertQuietHoursIn)


class EmailSettingsIn(BaseModel):
    host: str = Field(min_length=1)
    port: int = Field(default=587, ge=1, le=65535)
    username: str | None = None
    password: str | None = None
    mail_from: str = Field(min_length=1)
    mail_to: str = Field(min_length=1)
    starttls: bool = False
    alert_filter: AlertFilterIn | None = None


class SecuritySettingsIn(BaseModel):
    confirm: bool = Field(
        default=False,
        description="Must be true — confirms admin understands impact (node sync / logout).",
    )
    bootstrap_tokens: str | None = Field(
        default=None,
        description="Comma-separated bootstrap tokens for new nodes; synced to forward nodes.",
    )
    auth_secret: str | None = Field(
        default=None,
        min_length=16,
        description="JWT signing secret; changing logs out all Web sessions.",
    )
    admin_password: str | None = Field(
        default=None,
        min_length=8,
        description="New password for admin user.",
    )


class UserPermissionsOut(BaseModel):
    actions: list[str]
    menus: list[str]
    can_remote_access: bool = False
    can_delete_structural: bool = False
    can_write_traffic_billing: bool = False


class UserOut(BaseModel):
    id: int
    username: str
    role: str
    is_active: bool
    created_at: dt.datetime
    permissions: UserPermissionsOut | None = None
    must_change_password: bool = False
    last_login_at: dt.datetime | None = None
    last_login_ip: str | None = None
    created_by: str | None = None


class OperationLogOut(BaseModel):
    id: int
    username: str
    action: str
    target: str
    detail: str | None
    created_at: dt.datetime
    action_label: str = ""
    module: str = "system"
    module_label: str = "其他"
    risk: str = "normal"
    source_ip: str | None = None
    result: str = "success"


class OperationLogStats(BaseModel):
    today_total: int = 0
    today_high_risk: int = 0
    today_users: int = 0
    total: int = 0


class PaginatedOperationLogs(BaseModel):
    items: list[OperationLogOut]
    total: int
    page: int
    page_size: int
    stats: OperationLogStats


class OperationLogSettingsIn(BaseModel):
    retention_days: int = 90


class PaginatedLines(BaseModel):
    total: int
    items: list[LineListItem]


class ClientActivateIn(BaseModel):
    line_code_b32: str = Field(min_length=8)
    device_name: str = Field(min_length=1, max_length=128)
    lan_mac: str | None = None
    device_id: str | None = None
    agent_version: str | None = None
    proxy_mode: str = Field(default="gateway", pattern="^(gateway|bypass|transparent)$")


class ClientActivateResponse(BaseModel):
    device_id: int
    device_key: str
    client_token: str
    line_id: int
    tid: str


class ClientPingIn(BaseModel):
    """盒子无 token 时的免鉴权保活探针（退库/认领恢复管理通道的生命线）。"""

    device_key: str | None = Field(default=None, max_length=64)
    lan_mac: str | None = Field(default=None, max_length=32)
    device_id: str | None = Field(default=None, max_length=64)
    agent_version: str | None = Field(default=None, max_length=32)


class ClientPingOut(BaseModel):
    # retired: 命中未认领墓碑，仅保活；claimed: 已被管理员认领，下发 token 恢复管理；unknown: 平台无记录
    status: str
    device_key: str
    last_seen_at: dt.datetime | None = None
    # 仅 status=claimed 时返回：盒子写入 state 后即可走心跳/拉配置/reverse SSH。
    device_id: int | None = None
    client_token: str | None = None
    server_time: dt.datetime | None = None
    message: str | None = None


class ClientEgressStatus(BaseModel):
    """盒子心跳上报的分流出口运行态（ADR-0004 §4.4，camelCase 与 Go 侧一致）。"""

    model_config = ConfigDict(populate_by_name=True)

    platform_ref: str | None = Field(default=None, alias="platformRef", max_length=64)
    line_id: int | None = Field(default=None, alias="lineId")
    iface: str | None = Field(default=None, max_length=32)
    status: str = Field(default="unknown", max_length=16)
    last_handshake: int | None = Field(default=None, alias="lastHandshake")
    orphan: bool = False
    mark: str | None = Field(default=None, max_length=16)
    table: str | None = Field(default=None, max_length=16)
    pref: int | None = None
    rx_bytes: int | None = Field(default=None, alias="rxBytes")
    tx_bytes: int | None = Field(default=None, alias="txBytes")
    message: str | None = Field(default=None, max_length=256)


class ClientHeartbeatRequest(BaseModel):
    metrics: dict[str, Any] | None = None
    device_name: str | None = Field(default=None, max_length=128)
    agent_version: str | None = None
    base_version: str | None = Field(default=None, max_length=64)
    board_model: str | None = Field(default=None, max_length=64)
    arch: str | None = Field(default=None, max_length=16)
    reverse_ssh_port: int | None = None
    reverse_http_port: int | None = None
    ssh_public_key: str | None = None
    ssh_key_rotate: bool = False
    reverse_ssh_status: dict[str, Any] | None = None
    proxy_mode: str | None = Field(default=None, pattern="^(gateway|bypass|transparent)$")
    device_command_ack: dict[str, Any] | None = None
    # 分流出口运行态（ADR-0004）；老固件不带该字段，按“未上报”处理。
    egresses: list[ClientEgressStatus] | None = None


class ClientRuntimeUpdateIn(BaseModel):
    proxy_mode: str | None = Field(default=None, pattern="^(gateway|bypass|transparent)$")
    routing_scheme: str | None = Field(default=None, pattern="^(split|global|direct)$")
    # 盒子本地修改国际 DNS：平台写 Line 并双向下发（last-write-wins + 审计）。
    dns_intl_primary: str | None = None
    dns_intl_secondary: str | None = None
    dns_intl_mode: str | None = Field(default=None, pattern="^(doh|plain)$")
    dns_intl_fallback: bool | None = None


class ReverseSSHPortsOut(BaseModel):
    ssh: int | None = None
    http: int | None = None
    web: int | None = None


class ReverseSSHCommandOut(BaseModel):
    enabled: bool = False
    host: str | None = None
    port: int = 212
    user: str | None = None
    expires_at: dt.datetime | None = None
    ports: ReverseSSHPortsOut | None = None
    targets: list[str] = Field(default_factory=list)


class DeviceCommandOut(BaseModel):
    action: str
    request_id: str
    artifact_id: int | None = None
    version: str | None = None
    arch: str | None = None
    sha256: str | None = None
    filename: str | None = None
    download_path: str | None = None
    download_url: str | None = None
    target: str | None = None  # switch_egress 目标协议（awg/vless），ADR-0005 D2
    line_code_b32: str | None = None  # flash_line_code：平台改线后下发的新线路码，盒子写入 activation.b32


class ClientHeartbeatResponse(BaseModel):
    ok: bool = True
    server_time: dt.datetime
    reverse_ssh: ReverseSSHCommandOut | None = None
    webssh_authorized_key: str | None = None
    device_command: DeviceCommandOut | None = None
    # 平台当前对外地址（客户端角色），用于盒子心跳后自动更新 gfc.env 的 SERVER_URL
    server_urls: list[str] | None = None


class ClientConfigAckIn(BaseModel):
    version: str
    status: str = Field(pattern="^(applied|failed)$")
    message: str | None = None


class ClientDeviceUpdateIn(BaseModel):
    name: str | None = Field(default=None, max_length=128)
    line_id: int | None = None
    reverse_ssh_port: int | None = None
    proxy_mode: str | None = Field(default=None, pattern="^(gateway|bypass|transparent)$")
    routing_scheme: str | None = Field(default=None, pattern="^(split|global|direct)$")
    is_active: bool | None = None
    # JSON list of object_group.id, e.g. [1, 2, 3]. Set to [] or null to clear.
    subscribed_object_group_ids: list[int] | None = None


class ClientDeviceListItem(BaseModel):
    id: int
    name: str
    device_key: str
    lan_mac: str | None
    device_id: str | None
    line_id: int | None
    line_tid: str | None
    reverse_ssh_port: int | None
    reverse_http_port: int | None = None
    reverse_web_port: int | None = None
    ssh_public_key_registered: bool = False
    reverse_ssh_session_state: str = "idle"
    proxy_mode: str
    routing_scheme: str = "split"
    name_source: str = "auto"
    code_cleared: bool = False
    last_upgrade: dict[str, Any] | None = None
    online: bool
    # 线路绑定被撤销（解绑/软恢复/认领）且尚未重新分配线路时非空；前端据此展示"待分配线路"。
    binding_revoked_at: dt.datetime | None = None
    management_state: str = "offline"
    service_state: str = "unknown"
    service_reason: str | None = None
    line_enabled: bool | None = None
    last_seen_at: dt.datetime | None
    agent_version: str | None
    base_version: str | None = None
    board_model: str | None = None
    device_arch: str | None = None
    recommended_version: str | None = None
    # 线路要求的最低固件版本；无线路或未设置时为 None。
    min_firmware_version: str | None = None
    # 盒子固件与线路要求的兼容状态：ok / too_old / unknown。
    firmware_compat: str = "unknown"
    created_at: dt.datetime
    subscribed_object_group_ids: list[int] | None = None
    # 所属设备分组 id（多对多）；平台组织维度，不下发盒子。
    group_ids: list[int] = Field(default_factory=list)


class ClientDeviceDetailOut(ClientDeviceListItem):
    metrics: dict[str, Any] | None = None
    line_name: str | None = None
    line_country: str | None = None
    line_transport: str | None = None
    node_name: str | None = None
    # 客户端 ↔ 转发节点隧道连通判定（healthy/degraded/critical/unknown）
    tunnel_state: str = "unknown"
    tunnel_detail: str | None = None
    tunnel_handshake_age_sec: int | None = None
    # 出口漂移起始时间（期望出口与实际策略路由不一致时记录）
    egress_drift_since: dt.datetime | None = None
    # 当前线路传输协议最近一次变更来源（system=盒子自动同步，其余为平台操作员）+ 时间（ADR-0005）
    transport_updated_by: str | None = None
    transport_updated_at: dt.datetime | None = None
    ssh_connect_url: str | None = None
    web_remote_url: str | None = None
    flash_remote_url: str | None = None
    # 设备资源告警阈值（cpu/mem 百分比、连接数绝对值），页面据此染色
    metrics_thresholds: dict[str, Any] | None = None


class ReverseSSHSessionIn(BaseModel):
    targets: list[str] = Field(default_factory=lambda: ["ssh"])
    ttl_seconds: int | None = Field(default=None, ge=60, le=7200)


class ReverseSSHSessionOut(BaseModel):
    state: str
    expires_at: dt.datetime | None = None
    tunnel_ready: bool = False
    ports: ReverseSSHPortsOut | None = None
    targets: list[str] = Field(default_factory=list)
    urls: dict[str, str | None] = Field(default_factory=dict)
    message: str | None = None


class ClientDeviceTombstoneOut(BaseModel):
    id: int
    device_key: str
    former_device_id: int | None
    former_name: str | None
    lan_mac: str | None
    retired_at: dt.datetime
    retired_by: str | None
    reclaimed_at: dt.datetime | None = None
    # 退库后设备仍上电时由 /clients/ping 上报；online 由后端按阈值派生。
    last_seen_at: dt.datetime | None = None
    online: bool = False


class ClientDeviceReclaimIn(BaseModel):
    device_key: str = Field(min_length=1, max_length=64)
    name: str | None = Field(default=None, max_length=128)


class DeviceEgressIn(BaseModel):
    """绑定分流出口（ADR-0004）。"""

    line_id: int
    label: str | None = Field(default=None, max_length=64)


class DeviceEgressPatchIn(BaseModel):
    label: str | None = Field(default=None, max_length=64)
    is_enabled: bool | None = None


class DeviceEgressOut(BaseModel):
    id: int
    device_id: int
    line_id: int
    role: str
    label: str | None = None
    is_enabled: bool
    platform_ref: str | None = None
    line_name: str | None = None
    node_id: int | None = None
    node_name: str | None = None
    country: str | None = None
    transport: str | None = None
    bandwidth_mbps: int | None = None
    created_by: str
    created_at: dt.datetime
    # --- 运行态（ADR-0004 §4.4；盒子未上报时保持默认值） ---
    # up / down / orphan / conflict / invalid / disabled / unknown
    tunnel_status: str | None = None
    iface: str | None = None
    mark: str | None = None
    table: str | None = None
    pref: int | None = None
    last_handshake_age_sec: int | None = None
    rx_bytes: int | None = None
    tx_bytes: int | None = None
    message: str | None = None
    orphan: bool = False
    runtime_at: dt.datetime | None = None


class ClientDeviceTombstonePurgeIn(BaseModel):
    ids: list[int] = Field(min_length=1)
    # 删除墓碑 = 解除 device_key 黑名单，设备再上线会被当作新设备入库。
    confirm: bool = False
    # 离线设备默认禁止删除；仅当系统设置开启离线强制删除且退库超时时，force=true 才放行。
    force: bool = False


class TombstoneForceOfflinePurgeIn(BaseModel):
    enabled: bool = False
    # 退库超过该天数仍未上线的离线设备，允许 force 删除；范围 1~3650，默认 90。
    after_days: int = Field(default=90, ge=1, le=3650)


class TombstonePolicyIn(BaseModel):
    force_offline_purge: TombstoneForceOfflinePurgeIn


class TombstonePolicyOut(BaseModel):
    force_offline_purge: TombstoneForceOfflinePurgeIn


class ClientDeviceGroupIn(BaseModel):
    name: str = Field(min_length=1, max_length=64)
    description: str | None = Field(default=None, max_length=512)
    color: str | None = Field(default=None, pattern="^#[0-9a-fA-F]{6}$")


class ClientDeviceGroupUpdateIn(BaseModel):
    name: str | None = Field(default=None, min_length=1, max_length=64)
    description: str | None = Field(default=None, max_length=512)
    color: str | None = Field(default=None, pattern="^#[0-9a-fA-F]{6}$")


class ClientDeviceGroupOut(BaseModel):
    id: int
    name: str
    description: str | None = None
    color: str | None = None
    member_count: int = 0
    online_count: int = 0
    offline_count: int = 0
    degraded_count: int = 0
    suspended_count: int = 0
    routing_counts: dict[str, int] = Field(default_factory=dict)
    version_counts: dict[str, int] = Field(default_factory=dict)
    created_by: str | None = None
    created_at: dt.datetime | None = None
    updated_at: dt.datetime | None = None


class ClientDeviceGroupDetailOut(ClientDeviceGroupOut):
    items: list[ClientDeviceListItem] = Field(default_factory=list)


class ClientDeviceGroupMembersIn(BaseModel):
    device_ids: list[int] = Field(min_length=1, max_length=500)


class ClientDeviceBatchIn(BaseModel):
    device_ids: list[int] = Field(min_length=1, max_length=500)
    # 三档代理模式：split 规则分流 / global 全局代理 / direct 直连
    routing_scheme: str | None = Field(default=None, pattern="^(split|global|direct)$")
    object_group_ids: list[int] | None = None
    object_group_mode: Literal["append", "remove", "replace"] = "append"


class ClientDeviceBatchResult(BaseModel):
    ok: bool = True
    updated: int = 0
    unchanged: int = 0
    missing: list[int] = Field(default_factory=list)
    routing_scheme: str | None = None
    object_group_mode: str | None = None
    message: str = ""


class RuntimeArtifactOut(BaseModel):
    id: int
    version: str
    arch: str
    filename: str
    sha256: str
    size_bytes: int
    kind: str = "runtime"
    product_version: str | None = None
    release_tag: str | None = None
    channel: str = "stable"
    requires_base: str | None = None
    notes: str | None = None
    is_enabled: bool = True
    created_by: str = "admin"
    created_at: dt.datetime


class RuntimeArtifactMetaOut(BaseModel):
    """Read-only storage info for admin UI (path from GFC_ARTIFACTS_DIR)."""

    storage_dir: str
    max_size_bytes: int = 512 * 1024 * 1024


class RuntimeArtifactUpdateIn(BaseModel):
    notes: str | None = None
    is_enabled: bool | None = None
    kind: str | None = Field(default=None, pattern="^(runtime|firmware|base)$")
    product_version: str | None = None
    release_tag: str | None = None
    channel: str | None = Field(default=None, pattern="^(stable|beta|lab)$")
    requires_base: str | None = None


class VersionReleaseOut(BaseModel):
    id: int
    version: str
    status: str
    git_tag: str | None = None
    released: str | None = None
    components: dict[str, Any] = Field(default_factory=dict)
    floors: dict[str, Any] = Field(default_factory=dict)
    upgrade_path: dict[str, Any] = Field(default_factory=dict)
    channels: dict[str, Any] = Field(default_factory=dict)
    requires_base: str | None = None
    is_recommended: bool = False
    source: str = "imported"
    notes: str | None = None
    updated_at: dt.datetime | None = None
    updated_by: str | None = None


class VersionReleaseUpdateIn(BaseModel):
    status: str | None = Field(
        default=None, pattern="^(current|supported|planned|eol|archived)$"
    )
    channels: dict[str, Any] | None = None
    requires_base: str | None = None
    is_recommended: bool | None = None
    notes: str | None = None


class UpgradePlanStepOut(BaseModel):
    from_version: str
    to_version: str
    # ota = 可直接运行时升级；firmware = 必须刷固件/底包；manual = 缺制品需人工
    mode: str
    artifact_id: int | None = None
    requires_base: bool = False
    firmware_artifact_id: int | None = None
    firmware_download_path: str | None = None
    reason: str | None = None


class UpgradePlanOut(BaseModel):
    from_version: str
    to_version: str
    allowed: bool
    reason: str | None = None
    steps: list[UpgradePlanStepOut] = Field(default_factory=list)
    firmware_required: bool = False
    base_version: str | None = None
    arch: str | None = None


class ClientDeviceUpgradeIn(BaseModel):
    artifact_id: int


class PaginatedClientDevices(BaseModel):
    total: int
    items: list[ClientDeviceListItem]


LoginOut.model_rebuild()
