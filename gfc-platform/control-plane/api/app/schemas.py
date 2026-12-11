from __future__ import annotations

import datetime as dt
from typing import Any

from pydantic import BaseModel, Field, model_validator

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
    live_mode: str = Field(default="standard", pattern="^(standard|live_all_hy2|live_catalog)$")
    hy2_brutal_enabled: bool = True
    live_platforms: list[str] = Field(default_factory=list)
    labels: list[str] = Field(default_factory=list)
    remark: str | None = None
    socks_remark: str | None = None
    created_by: str = "admin"
    transport: str = Field(default="awg", pattern="^(reality|awg)$")
    awg_inner_ip: str | None = Field(default=None, pattern=r"^([0-9]{1,3}\.){3}[0-9]{1,3}(/32)?$")
    min_firmware_version: str | None = None


class LineUpdateIn(BaseModel):
    remark: str | None = None
    socks_remark: str | None = None
    status: str | None = None
    is_enabled: bool | None = None
    bandwidth_mbps: int | None = Field(default=None, ge=1, le=10000)
    live_mode: str | None = Field(
        default=None, pattern="^(standard|live_all_hy2|live_catalog)$"
    )
    hy2_brutal_enabled: bool | None = None
    live_platforms: list[str] | None = None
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


class LineListItem(BaseModel):
    id: int
    tid: str
    name: str
    node_id: int
    node_name: str
    country: str
    bandwidth_mbps: int
    live_mode: str = "standard"
    hy2_brutal_enabled: bool = True
    live_platforms: list[str] = Field(default_factory=list)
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
    transport: str = "reality"
    awg_inner_ip: str | None = None
    awg_params_version: int | None = None
    health_status: str = "unknown"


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
    hy2_port: int = 18443
    live_resolve_status: str | None = None
    live_resolve_at: dt.datetime | None = None
    awg_public_key: str | None = None
    min_firmware_version: str | None = None
    transport_updated_at: dt.datetime | None = None
    transport_updated_by: str | None = None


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


class LineHealthOut(BaseModel):
    line_id: int
    transport: str
    status: str = "unknown"
    metrics: dict[str, Any] = Field(default_factory=dict)
    thresholds: dict[str, Any] = Field(default_factory=dict)
    evaluated_at: dt.datetime | None = None


class LivePlatformOut(BaseModel):
    id: str
    display_name: str
    markets: list[str] = Field(default_factory=list)
    live_strength: str = "strong"
    is_enabled: bool = True
    endpoint_count: int = 0
    active_endpoint_count: int = 0
    draft_endpoint_count: int = 0
    pending_capture_count: int = 0


class LiveEndpointOut(BaseModel):
    id: int
    platform_id: str
    role: str
    match_type: str
    value: str
    confidence: str
    source: str
    status: str
    region: str | None = None
    last_verified_at: dt.datetime | None = None
    created_at: dt.datetime | None = None


class LiveEndpointCreateIn(BaseModel):
    platform_id: str
    role: str = Field(default="ingest", pattern="^(ingest|shop_api|cdn_play|control)$")
    match_type: str = Field(default="fqdn", pattern="^(fqdn|domain_suffix|ip_cidr)$")
    value: str = Field(min_length=1, max_length=255)
    confidence: str = Field(default="medium", pattern="^(high|medium|low)$")
    source: str = Field(default="manual", max_length=32)
    status: str = Field(default="draft", pattern="^(draft|active|retired)$")
    region: str | None = None


class LiveEndpointUpdateIn(BaseModel):
    role: str | None = Field(default=None, pattern="^(ingest|shop_api|cdn_play|control)$")
    match_type: str | None = Field(default=None, pattern="^(fqdn|domain_suffix|ip_cidr)$")
    value: str | None = Field(default=None, min_length=1, max_length=255)
    confidence: str | None = Field(default=None, pattern="^(high|medium|low)$")
    source: str | None = Field(default=None, max_length=32)
    status: str | None = Field(default=None, pattern="^(draft|active|retired)$")
    region: str | None = None


class LiveCaptureCandidateOut(BaseModel):
    id: int
    platform_id: str
    role: str
    match_type: str
    value: str
    confidence: str
    source: str
    status: str
    notes: str | None = None
    line_id: int | None = None
    evidence: dict[str, Any] = Field(default_factory=dict)
    reviewed_by: str | None = None
    reviewed_at: dt.datetime | None = None
    endpoint_id: int | None = None
    created_at: dt.datetime | None = None


class LiveCaptureCandidateCreateIn(BaseModel):
    platform_id: str
    role: str = Field(default="ingest", pattern="^(ingest|shop_api|cdn_play|control)$")
    match_type: str = Field(default="fqdn", pattern="^(fqdn|domain_suffix|ip_cidr)$")
    value: str = Field(min_length=1, max_length=255)
    confidence: str = Field(default="medium", pattern="^(high|medium|low)$")
    notes: str | None = None
    line_id: int | None = None
    evidence: dict[str, Any] = Field(default_factory=dict)


class LiveCaptureReviewIn(BaseModel):
    activate: bool = True
    notes: str | None = None


class LivePlatformPatchIn(BaseModel):
    is_enabled: bool | None = None
    display_name: str | None = None


class LiveResolveReportIn(BaseModel):
    line_id: int
    detour_tag: str
    egress_hint: str = ""
    cidrs: list[str] = Field(default_factory=list)
    resolved_at: dt.datetime | None = None
    catalog_epoch: str = ""
    skipped_unhealthy: bool = False
    used_fallback_vantage: bool = False
    message: str | None = None


class LiveResolveBatchIn(BaseModel):
    catalog_epoch: str = ""
    reports: list[LiveResolveReportIn] = Field(default_factory=list)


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


class AlertOut(BaseModel):
    id: int
    node_id: int | None
    line_id: int | None
    level: str
    type: str
    message: str
    created_at: dt.datetime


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
    monitor_iface: str | None
    status: str
    last_sample_at: dt.datetime | None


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


class EmailSettingsIn(BaseModel):
    host: str = Field(min_length=1)
    port: int = Field(default=587, ge=1, le=65535)
    username: str | None = None
    password: str | None = None
    mail_from: str = Field(min_length=1)
    mail_to: str = Field(min_length=1)
    starttls: bool = False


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


class OperationLogOut(BaseModel):
    id: int
    username: str
    action: str
    target: str
    detail: str | None
    created_at: dt.datetime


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


class ClientHeartbeatRequest(BaseModel):
    metrics: dict[str, Any] | None = None
    device_name: str | None = Field(default=None, max_length=128)
    agent_version: str | None = None
    reverse_ssh_port: int | None = None
    reverse_http_port: int | None = None
    ssh_public_key: str | None = None
    ssh_key_rotate: bool = False
    reverse_ssh_status: dict[str, Any] | None = None
    proxy_mode: str | None = Field(default=None, pattern="^(gateway|bypass|transparent)$")
    device_command_ack: dict[str, Any] | None = None


class ClientRuntimeUpdateIn(BaseModel):
    proxy_mode: str | None = Field(default=None, pattern="^(gateway|bypass|transparent)$")
    routing_scheme: str | None = Field(default=None, pattern="^(split|global)$")
    # Bound line live transport mode (authoritative on Line.live_mode).
    live_mode: str | None = Field(
        default=None, pattern="^(standard|live_all_hy2|live_catalog)$"
    )


class ReverseSSHPortsOut(BaseModel):
    ssh: int | None = None
    http: int | None = None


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


class ClientHeartbeatResponse(BaseModel):
    ok: bool = True
    server_time: dt.datetime
    reverse_ssh: ReverseSSHCommandOut | None = None
    webssh_authorized_key: str | None = None
    device_command: DeviceCommandOut | None = None


class ClientConfigAckIn(BaseModel):
    version: str
    status: str = Field(pattern="^(applied|failed)$")
    message: str | None = None


class ClientDeviceUpdateIn(BaseModel):
    name: str | None = Field(default=None, max_length=128)
    line_id: int | None = None
    reverse_ssh_port: int | None = None
    proxy_mode: str | None = Field(default=None, pattern="^(gateway|bypass|transparent)$")
    routing_scheme: str | None = Field(default=None, pattern="^(split|global)$")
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
    ssh_public_key_registered: bool = False
    reverse_ssh_session_state: str = "idle"
    proxy_mode: str
    routing_scheme: str = "split"
    name_source: str = "auto"
    code_cleared: bool = False
    last_upgrade: dict[str, Any] | None = None
    online: bool
    management_state: str = "offline"
    service_state: str = "unknown"
    service_reason: str | None = None
    line_enabled: bool | None = None
    last_seen_at: dt.datetime | None
    agent_version: str | None
    created_at: dt.datetime
    subscribed_object_group_ids: list[int] | None = None


class ClientDeviceDetailOut(ClientDeviceListItem):
    metrics: dict[str, Any] | None = None
    line_name: str | None = None
    line_country: str | None = None
    node_name: str | None = None
    # Bound line live transport mode (NOT device routing_scheme split/global).
    line_live_mode: str | None = Field(
        default=None, pattern="^(standard|live_all_hy2|live_catalog)$"
    )
    ssh_connect_url: str | None = None
    web_remote_url: str | None = None
    flash_remote_url: str | None = None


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


class ClientDeviceReclaimIn(BaseModel):
    device_key: str = Field(min_length=1, max_length=64)
    name: str | None = Field(default=None, max_length=128)


class RuntimeArtifactOut(BaseModel):
    id: int
    version: str
    arch: str
    filename: str
    sha256: str
    size_bytes: int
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


class ClientDeviceUpgradeIn(BaseModel):
    artifact_id: int


class PaginatedClientDevices(BaseModel):
    total: int
    items: list[ClientDeviceListItem]


LoginOut.model_rebuild()
