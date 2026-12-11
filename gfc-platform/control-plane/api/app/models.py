from __future__ import annotations

import datetime as dt

from sqlalchemy import (
    Boolean,
    DateTime,
    ForeignKey,
    Integer,
    String,
    Text,
    UniqueConstraint,
)
from sqlalchemy.orm import DeclarativeBase, Mapped, mapped_column, relationship


class Base(DeclarativeBase):
    pass


class Node(Base):
    __tablename__ = "nodes"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    node_key: Mapped[str] = mapped_column(String(64), unique=True, index=True)
    name: Mapped[str] = mapped_column(String(128))
    region: Mapped[str] = mapped_column(String(64))
    country: Mapped[str | None] = mapped_column(String(64), nullable=True)
    public_ip: Mapped[str | None] = mapped_column(String(64), nullable=True)

    is_active: Mapped[bool] = mapped_column(Boolean, default=True)
    last_seen_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )

    current_config_version: Mapped[str | None] = mapped_column(String(64), nullable=True)
    connect_mode: Mapped[str] = mapped_column(String(32), default="ethernet")
    vpn_config_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    last_metrics_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    agent_version: Mapped[str | None] = mapped_column(String(32), nullable=True)
    static_routes_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    reality_config_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    hysteria2_config_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    # AmneziaWG server-side config (keys, port, params, pool); see docs/PAYLOAD_SCHEMA.md
    awg_config_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    awg_capable: Mapped[bool] = mapped_column(Boolean, default=False)
    awg_kernel_version: Mapped[str | None] = mapped_column(String(64), nullable=True)
    awg_pool_cidr: Mapped[str] = mapped_column(String(64), default="10.66.0.0/16")

    traffic_monitor_iface: Mapped[str | None] = mapped_column(String(64), nullable=True)
    traffic_billing_start_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    traffic_billing_cycle_days: Mapped[int] = mapped_column(Integer, default=30)
    traffic_monthly_quota_gb: Mapped[int | None] = mapped_column(Integer, nullable=True)
    traffic_correction_bytes: Mapped[int] = mapped_column(Integer, default=0)
    traffic_pending_bytes_in: Mapped[int] = mapped_column(Integer, default=0)
    traffic_pending_bytes_out: Mapped[int] = mapped_column(Integer, default=0)
    traffic_last_sample_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )

    tokens: Mapped[list["NodeToken"]] = relationship(
        back_populates="node", cascade="all, delete-orphan"
    )


class NodeToken(Base):
    __tablename__ = "node_tokens"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    node_id: Mapped[int] = mapped_column(ForeignKey("nodes.id", ondelete="CASCADE"))
    token_hash: Mapped[str] = mapped_column(String(128), unique=True, index=True)
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )
    expires_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    revoked_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )

    node: Mapped["Node"] = relationship(back_populates="tokens")


class SocksProfile(Base):
    __tablename__ = "socks_profiles"
    __table_args__ = (UniqueConstraint("name", name="uq_socks_name"),)

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    name: Mapped[str] = mapped_column(String(128))
    host: Mapped[str] = mapped_column(String(255))
    port: Mapped[int] = mapped_column(Integer)
    username: Mapped[str | None] = mapped_column(String(255), nullable=True)
    password: Mapped[str | None] = mapped_column(String(255), nullable=True)
    country: Mapped[str | None] = mapped_column(String(128), nullable=True)
    channel: Mapped[str | None] = mapped_column(String(128), nullable=True)
    remark: Mapped[str | None] = mapped_column(Text, nullable=True)
    is_healthy: Mapped[bool] = mapped_column(Boolean, default=True)
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )


class Line(Base):
    __tablename__ = "lines"
    __table_args__ = (UniqueConstraint("tid", name="uq_line_tid"),)

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    tid: Mapped[str] = mapped_column(String(64), index=True)
    name: Mapped[str] = mapped_column(String(128))
    source_cidrs: Mapped[str] = mapped_column(String(2048))

    node_id: Mapped[int] = mapped_column(ForeignKey("nodes.id", ondelete="CASCADE"))
    socks_profile_id: Mapped[int | None] = mapped_column(
        ForeignKey("socks_profiles.id", ondelete="RESTRICT"), nullable=True
    )
    line_type: Mapped[str] = mapped_column(String(32), default="client")
    client_uuid: Mapped[str | None] = mapped_column(String(64), nullable=True, index=True)
    line_code_b32: Mapped[str | None] = mapped_column(Text, nullable=True)

    country: Mapped[str] = mapped_column(String(64), default="")
    bandwidth_mbps: Mapped[int] = mapped_column(Integer, default=5)
    channel: Mapped[str] = mapped_column(String(128), default="")
    remark: Mapped[str | None] = mapped_column(Text, nullable=True)
    socks_remark: Mapped[str | None] = mapped_column(Text, nullable=True)
    status: Mapped[str] = mapped_column(String(32), default="active")
    is_enabled: Mapped[bool] = mapped_column(Boolean, default=True)
    flow_stats_enabled: Mapped[bool] = mapped_column(Boolean, default=True)
    socks_udp_over_tcp: Mapped[bool] = mapped_column(Boolean, default=True)
    # Line live transport mode (NOT device.proxy_mode gateway|bypass|transparent).
    live_mode: Mapped[str] = mapped_column(String(32), default="standard")
    hy2_password: Mapped[str | None] = mapped_column(String(128), nullable=True)
    hy2_brutal_enabled: Mapped[bool] = mapped_column(Boolean, default=True)
    # JSON array of LivePlatform.id slugs when live_mode == live_catalog.
    live_platforms_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    # JSON array of free-form operational labels (客户/业务/地区/工单等).
    labels_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    # Transport: reality (default) | awg. Only changeable via switch-transport API.
    transport: Mapped[str] = mapped_column(String(16), default="reality")
    awg_inner_ip: Mapped[str | None] = mapped_column(String(45), nullable=True)
    awg_params_version: Mapped[int | None] = mapped_column(Integer, nullable=True)
    transport_override: Mapped[str | None] = mapped_column(String(16), nullable=True)
    transport_updated_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    transport_updated_by: Mapped[str | None] = mapped_column(String(64), nullable=True)
    min_firmware_version: Mapped[str | None] = mapped_column(String(32), nullable=True)
    created_by: Mapped[str] = mapped_column(String(64), default="admin")
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )

    node: Mapped["Node"] = relationship()
    socks_profile: Mapped["SocksProfile"] = relationship()
    client_device: Mapped["ClientDevice | None"] = relationship(
        back_populates="line", uselist=False
    )


class ClientDevice(Base):
    __tablename__ = "client_devices"
    __table_args__ = (UniqueConstraint("device_key", name="uq_client_device_key"),)

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    device_key: Mapped[str] = mapped_column(String(64), index=True)
    name: Mapped[str] = mapped_column(String(128))
    lan_mac: Mapped[str | None] = mapped_column(String(32), nullable=True)
    device_id: Mapped[str | None] = mapped_column(String(32), nullable=True, index=True)
    line_id: Mapped[int | None] = mapped_column(
        ForeignKey("lines.id", ondelete="SET NULL"), nullable=True, unique=True
    )
    reverse_ssh_port: Mapped[int | None] = mapped_column(Integer, nullable=True, unique=True)
    reverse_http_port: Mapped[int | None] = mapped_column(Integer, nullable=True, unique=True)
    ssh_public_key: Mapped[str | None] = mapped_column(Text, nullable=True)
    reverse_ssh_session_expires_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    reverse_ssh_session_targets: Mapped[str | None] = mapped_column(Text, nullable=True)
    reverse_ssh_tunnel_reported_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    proxy_mode: Mapped[str] = mapped_column(String(32), default="gateway")
    routing_scheme: Mapped[str] = mapped_column(String(32), default="split")
    # Quick-hit config payload version. Matches ConfigBundle.version for last generated client payload.
    # None on first activate; set on every successful /clients/me/config response.
    current_config_version: Mapped[str | None] = mapped_column(String(64), nullable=True)
    # JSON array of object_group.id the admin has subscribed for this device.
    # Box pulls via /clients/me/object-groups (scope=me).
    # Null or [] → no subscription.
    subscribed_object_group_ids: Mapped[str | None] = mapped_column(Text, nullable=True)
    # auto = first activate / placeholder → TID; admin = platform rename is authoritative
    name_source: Mapped[str] = mapped_column(String(16), default="auto")
    # Set on unbind; cleared when admin assigns/rebinds a line. Blocks code re-activate.
    binding_revoked_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # Soft factory reset completed (local line code cleared / pending clear).
    code_cleared_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # Pending command delivered via heartbeat, e.g. {"action":"factory_reset_soft","requestId":"..."}
    pending_device_command_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    # Last runtime upgrade result: {status, version, artifact_id, message, at}
    last_upgrade_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    agent_version: Mapped[str | None] = mapped_column(String(32), nullable=True)
    last_seen_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    last_metrics_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    is_active: Mapped[bool] = mapped_column(Boolean, default=True)
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )

    line: Mapped["Line | None"] = relationship(back_populates="client_device")
    tokens: Mapped[list["ClientToken"]] = relationship(
        back_populates="device", cascade="all, delete-orphan"
    )


class ClientDeviceTombstone(Base):
    """Hard-retired device identity — blocks silent re-activate until admin reclaim."""

    __tablename__ = "client_device_tombstones"
    __table_args__ = (UniqueConstraint("device_key", name="uq_tombstone_device_key"),)

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    device_key: Mapped[str] = mapped_column(String(64), index=True)
    former_device_id: Mapped[int | None] = mapped_column(Integer, nullable=True)
    former_name: Mapped[str | None] = mapped_column(String(128), nullable=True)
    lan_mac: Mapped[str | None] = mapped_column(String(32), nullable=True)
    retired_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )
    retired_by: Mapped[str | None] = mapped_column(String(64), nullable=True)
    reclaimed_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )


class RuntimeArtifact(Base):
    """Uploaded GFC client runtime packages for OTA."""

    __tablename__ = "runtime_artifacts"
    __table_args__ = (
        UniqueConstraint("version", "arch", name="uq_runtime_artifact_version_arch"),
    )

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    version: Mapped[str] = mapped_column(String(64), index=True)
    arch: Mapped[str] = mapped_column(String(32), index=True)  # amd64 | arm64
    filename: Mapped[str] = mapped_column(String(255))
    sha256: Mapped[str] = mapped_column(String(64))
    size_bytes: Mapped[int] = mapped_column(Integer, default=0)
    storage_name: Mapped[str] = mapped_column(String(255))  # file under artifacts_dir
    notes: Mapped[str | None] = mapped_column(Text, nullable=True)
    is_enabled: Mapped[bool] = mapped_column(Boolean, default=True)
    created_by: Mapped[str] = mapped_column(String(64), default="admin")
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )


class ClientToken(Base):
    __tablename__ = "client_tokens"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    device_id: Mapped[int] = mapped_column(
        ForeignKey("client_devices.id", ondelete="CASCADE")
    )
    token_hash: Mapped[str] = mapped_column(String(128), unique=True, index=True)
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )
    expires_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    revoked_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )

    device: Mapped["ClientDevice"] = relationship(back_populates="tokens")


class ReleasedReversePort(Base):
    """Ports kept out of allocation for a cooldown after device deletion."""

    __tablename__ = "released_reverse_ports"

    port: Mapped[int] = mapped_column(Integer, primary_key=True)
    former_device_id: Mapped[int | None] = mapped_column(Integer, nullable=True)
    released_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )
    released_until: Mapped[dt.datetime] = mapped_column(DateTime(timezone=True))


class ConfigBundle(Base):
    """Generated config payload cache.

    scope: "node"  — per forwarding node (node_id populated, device_id NULL)
           "device" — per client device (device_id populated, node_id points to line's node)
    """

    __tablename__ = "config_bundles"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    node_id: Mapped[int] = mapped_column(ForeignKey("nodes.id", ondelete="CASCADE"))
    scope: Mapped[str] = mapped_column(String(16), default="node", index=True)
    device_id: Mapped[int | None] = mapped_column(
        ForeignKey("client_devices.id", ondelete="CASCADE"), nullable=True, index=True
    )
    version: Mapped[str] = mapped_column(String(64), index=True)
    payload_json: Mapped[str] = mapped_column(String)
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )

    node: Mapped["Node"] = relationship()


class ObjectGroup(Base):
    """Platform-maintained object group (static catalog for client subscription).

    group_type: ip       — CIDR 列表 (e.g. "192.168.0.0/16", "10.0.0.0/8")
                domain   — FQDN 域名列表 (e.g. "www.google.com", "*.github.com")
                app      — 应用组 (e.g. GitHub, OneDrive, Telegram); items 内可混合 ip/domain
                geosite  — GeoSite 分类 (e.g. "category-github")
                geoip    — GeoIP 国家码 (e.g. "CN", "US")
    items_json: JSON string. 格式取决于 group_type:
        ip     — ["192.168.0.0/16", "10.0.0.0/8"]
        domain — ["www.google.com", "*.github.com"]
        app    — [{"type": "ip", "value": "140.82.114.0/24"},
                  {"type": "domain", "value": "github.com"}]
        geosite/geoip — 空 (盒子侧按码自动查本地缓存)
    version: 每次编辑自动递增，盒子据此判断是否需要重新拉取
    """

    __tablename__ = "object_groups"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    name: Mapped[str] = mapped_column(String(128), unique=True, index=True)
    group_type: Mapped[str] = mapped_column(String(16), index=True)
    description: Mapped[str | None] = mapped_column(String(512), nullable=True)
    items_json: Mapped[str] = mapped_column(Text, default="[]")
    version: Mapped[int] = mapped_column(Integer, default=1)
    is_enabled: Mapped[bool] = mapped_column(Boolean, default=True, index=True)
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )
    updated_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True),
        default=lambda: dt.datetime.now(dt.timezone.utc),
        onupdate=lambda: dt.datetime.now(dt.timezone.utc),
    )


class AlertEvent(Base):
    __tablename__ = "alert_events"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    node_id: Mapped[int | None] = mapped_column(
        ForeignKey("nodes.id", ondelete="SET NULL"), nullable=True
    )
    line_id: Mapped[int | None] = mapped_column(
        ForeignKey("lines.id", ondelete="SET NULL"), nullable=True
    )
    level: Mapped[str] = mapped_column(String(16))
    type: Mapped[str] = mapped_column(String(64))
    message: Mapped[str] = mapped_column(String(512))
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )


class FlowStat(Base):
    __tablename__ = "flow_stats"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    node_id: Mapped[int] = mapped_column(ForeignKey("nodes.id", ondelete="CASCADE"))
    line_id: Mapped[int | None] = mapped_column(
        ForeignKey("lines.id", ondelete="SET NULL"), nullable=True
    )
    window_start: Mapped[dt.datetime] = mapped_column(DateTime(timezone=True), index=True)
    window_seconds: Mapped[int] = mapped_column(Integer)
    bytes_in: Mapped[int] = mapped_column(Integer, default=0)
    bytes_out: Mapped[int] = mapped_column(Integer, default=0)
    active_conns: Mapped[int] = mapped_column(Integer, default=0)
    # 采样网卡：awg0（AWG 出口）或 gfctun（VLESS 出口）
    iface: Mapped[str | None] = mapped_column(String(32), nullable=True)


class NodeTrafficSample(Base):
    __tablename__ = "node_traffic_samples"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    node_id: Mapped[int] = mapped_column(ForeignKey("nodes.id", ondelete="CASCADE"), index=True)
    sampled_at: Mapped[dt.datetime] = mapped_column(DateTime(timezone=True), index=True)
    window_seconds: Mapped[int] = mapped_column(Integer, default=300)
    bytes_in: Mapped[int] = mapped_column(Integer, default=0)
    bytes_out: Mapped[int] = mapped_column(Integer, default=0)
    iface: Mapped[str | None] = mapped_column(String(64), nullable=True)


class PlatformUser(Base):
    __tablename__ = "platform_users"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    username: Mapped[str] = mapped_column(String(64), unique=True, index=True)
    password_hash: Mapped[str | None] = mapped_column(String(255), nullable=True)
    role: Mapped[str] = mapped_column(String(32), default="operator")
    is_active: Mapped[bool] = mapped_column(Boolean, default=True)
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )


class PlatformSetting(Base):
    __tablename__ = "platform_settings"

    key: Mapped[str] = mapped_column(String(64), primary_key=True)
    value_json: Mapped[str] = mapped_column(Text)
    updated_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )


class LivePlatform(Base):
    __tablename__ = "live_platforms"

    id: Mapped[str] = mapped_column(String(64), primary_key=True)
    display_name: Mapped[str] = mapped_column(String(128))
    markets_json: Mapped[str] = mapped_column(Text, default="[]")
    live_strength: Mapped[str] = mapped_column(String(16), default="strong")
    is_enabled: Mapped[bool] = mapped_column(Boolean, default=True)
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )

    endpoints: Mapped[list["LiveEndpoint"]] = relationship(
        back_populates="platform", cascade="all, delete-orphan"
    )


class LiveEndpoint(Base):
    __tablename__ = "live_endpoints"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    platform_id: Mapped[str] = mapped_column(
        String(64), ForeignKey("live_platforms.id", ondelete="CASCADE"), index=True
    )
    role: Mapped[str] = mapped_column(String(32), default="ingest")
    match_type: Mapped[str] = mapped_column(String(32), default="fqdn")
    value: Mapped[str] = mapped_column(String(255))
    confidence: Mapped[str] = mapped_column(String(16), default="high")
    source: Mapped[str] = mapped_column(String(32), default="official_doc")
    status: Mapped[str] = mapped_column(String(16), default="draft")
    region: Mapped[str | None] = mapped_column(String(64), nullable=True)
    last_verified_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )

    platform: Mapped["LivePlatform"] = relationship(back_populates="endpoints")


class LiveCaptureCandidate(Base):
    __tablename__ = "live_capture_candidates"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    platform_id: Mapped[str] = mapped_column(
        String(64), ForeignKey("live_platforms.id", ondelete="CASCADE"), index=True
    )
    role: Mapped[str] = mapped_column(String(32), default="ingest")
    match_type: Mapped[str] = mapped_column(String(32), default="fqdn")
    value: Mapped[str] = mapped_column(String(255))
    confidence: Mapped[str] = mapped_column(String(16), default="medium")
    source: Mapped[str] = mapped_column(String(32), default="capture")
    status: Mapped[str] = mapped_column(String(16), default="pending")
    evidence_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    notes: Mapped[str | None] = mapped_column(Text, nullable=True)
    line_id: Mapped[int | None] = mapped_column(
        ForeignKey("lines.id", ondelete="SET NULL"), nullable=True
    )
    reviewed_by: Mapped[str | None] = mapped_column(String(64), nullable=True)
    reviewed_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    endpoint_id: Mapped[int | None] = mapped_column(
        ForeignKey("live_endpoints.id", ondelete="SET NULL"), nullable=True
    )
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )


class LiveResolveResult(Base):
    __tablename__ = "live_resolve_results"

    line_id: Mapped[int] = mapped_column(
        ForeignKey("lines.id", ondelete="CASCADE"), primary_key=True
    )
    node_id: Mapped[int | None] = mapped_column(
        ForeignKey("nodes.id", ondelete="SET NULL"), nullable=True
    )
    status: Mapped[str] = mapped_column(String(16), default="ok")
    payload_json: Mapped[str] = mapped_column(Text, default="{}")
    egress_hint: Mapped[str | None] = mapped_column(String(255), nullable=True)
    catalog_epoch: Mapped[str | None] = mapped_column(String(64), nullable=True)
    resolved_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    updated_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )


class OperationLog(Base):
    __tablename__ = "operation_logs"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    username: Mapped[str] = mapped_column(String(64))
    action: Mapped[str] = mapped_column(String(64))
    target: Mapped[str] = mapped_column(String(128))
    detail: Mapped[str | None] = mapped_column(Text, nullable=True)
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )


class AwgPeer(Base):
    """One AmneziaWG peer per line (box). Inner /32 is unique per node."""

    __tablename__ = "awg_peers"
    __table_args__ = (
        UniqueConstraint("line_id", name="uq_awg_peer_line"),
        UniqueConstraint("node_id", "inner_ip", name="uq_awg_peer_node_ip"),
    )

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    line_id: Mapped[int] = mapped_column(
        ForeignKey("lines.id", ondelete="CASCADE"), index=True
    )
    node_id: Mapped[int] = mapped_column(
        ForeignKey("nodes.id", ondelete="CASCADE"), index=True
    )
    inner_ip: Mapped[str] = mapped_column(String(45))
    public_key: Mapped[str] = mapped_column(String(64))
    private_key_enc: Mapped[str] = mapped_column(Text)
    preshared_key_enc: Mapped[str | None] = mapped_column(Text, nullable=True)
    status: Mapped[str] = mapped_column(String(16), default="active")
    key_version: Mapped[int] = mapped_column(Integer, default=1)
    rotated_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    revoked_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )


class TransportSwitchLog(Base):
    """Audit for manual transport changes. No automatic writes exist."""

    __tablename__ = "transport_switch_logs"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    line_id: Mapped[int] = mapped_column(
        ForeignKey("lines.id", ondelete="CASCADE"), index=True
    )
    operator_id: Mapped[str] = mapped_column(String(64))
    from_transport: Mapped[str] = mapped_column(String(16))
    to_transport: Mapped[str] = mapped_column(String(16))
    reason_category: Mapped[str] = mapped_column(String(32))
    reason_text: Mapped[str] = mapped_column(Text)
    before_state_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    after_state_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    result: Mapped[str] = mapped_column(String(16), default="pending")
    requested_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )
    applied_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    verified_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    note: Mapped[str | None] = mapped_column(Text, nullable=True)
