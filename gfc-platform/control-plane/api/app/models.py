from __future__ import annotations

import datetime as dt

from sqlalchemy import (
    Boolean,
    DateTime,
    Float,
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
    # 节点出口探针（node-agent 上报）：overseas/cn 真实 HTTPS 可达性。
    # egress_ok=False 时平台拒绝在该节点上新激活设备，避免把被阻断的线路发给客户。
    egress_ok: Mapped[bool] = mapped_column(Boolean, default=True)
    egress_reason: Mapped[str | None] = mapped_column(String(128), nullable=True)
    egress_checked_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    agent_version: Mapped[str | None] = mapped_column(String(32), nullable=True)
    static_routes_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    reality_config_json: Mapped[str | None] = mapped_column(Text, nullable=True)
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
    last_probe_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    last_probe_ms: Mapped[int | None] = mapped_column(Integer, nullable=True)
    last_exit_ip: Mapped[str | None] = mapped_column(String(64), nullable=True)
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
    # ADR-0007: AWG 线路 WSS(wstunnel) 传输回退。仅 transport=awg 时可启用；
    # path_prefix 生成后不可变，既是节点 443 的鉴权密钥，也是 restrict.yaml 的路由判别符。
    wstunnel_enabled: Mapped[bool] = mapped_column(Boolean, default=False)
    wstunnel_path_prefix: Mapped[str | None] = mapped_column(String(96), nullable=True)
    wstunnel_sni: Mapped[str | None] = mapped_column(String(128), nullable=True)
    min_firmware_version: Mapped[str | None] = mapped_column(String(32), nullable=True)
    # 线路级国际 DNS（权威写入点在平台；盒子本地修改经 /clients/me/runtime 回写）。
    # mode: doh = HTTPS/443；plain = 明文 53（当地 DNS 常只支持明文）。
    # secondary 为空表示不启用备份；fallback = SOCKS 出口解析失败时回退节点 WAN。
    dns_intl_primary: Mapped[str] = mapped_column(String(64), default="1.1.1.1")
    dns_intl_secondary: Mapped[str] = mapped_column(String(64), default="")
    dns_intl_mode: Mapped[str] = mapped_column(String(16), default="doh")
    dns_intl_fallback: Mapped[bool] = mapped_column(Boolean, default=True)
    dns_updated_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    dns_updated_by: Mapped[str | None] = mapped_column(String(32), nullable=True)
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
    # 盒子 Web 后台（gfc-api admin 模式 :8080）的反向隧道端口；与 80 端口的刷码页分离。
    reverse_web_port: Mapped[int | None] = mapped_column(Integer, nullable=True, unique=True)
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
    # 盒子实际安装的产品版本（读 /gfc-client/app/VERSION，由心跳上报）。
    agent_version: Mapped[str | None] = mapped_column(String(32), nullable=True)
    # 底层固件/底包版本与硬件信息（心跳上报），用于判断能否直接 OTA。
    base_version: Mapped[str | None] = mapped_column(String(64), nullable=True)
    board_model: Mapped[str | None] = mapped_column(String(64), nullable=True)
    device_arch: Mapped[str | None] = mapped_column(String(16), nullable=True)
    last_seen_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    last_metrics_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    # 期望出口与实际策略路由不一致的起始时间；恢复一致或 agent 未上报时清空。
    egress_drift_since: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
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
    # 设备被硬退库后仍上电时，由 /clients/ping 上报的最后存活时间。
    # 用于已退库列表展示在线/离线状态，并约束离线时禁止删除（防误删在客户现场的设备）。
    last_seen_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )


class ClientDeviceGroup(Base):
    """Platform-side device grouping for batch operations (many-to-many).

    分组只是平台的组织维度，不下发给盒子；设备可同时属于多个分组。
    批量改代理模式 / 对象组订阅仍落在 client_devices 字段上，由盒子轮询生效。
    """

    __tablename__ = "client_device_groups"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    name: Mapped[str] = mapped_column(String(64), unique=True, index=True)
    description: Mapped[str | None] = mapped_column(String(512), nullable=True)
    color: Mapped[str | None] = mapped_column(String(16), nullable=True)
    created_by: Mapped[str | None] = mapped_column(String(64), nullable=True)
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )
    updated_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True),
        default=lambda: dt.datetime.now(dt.timezone.utc),
        onupdate=lambda: dt.datetime.now(dt.timezone.utc),
    )


class ClientDeviceGroupMember(Base):
    __tablename__ = "client_device_group_members"
    __table_args__ = (
        UniqueConstraint("group_id", "device_id", name="uq_device_group_member"),
    )

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    group_id: Mapped[int] = mapped_column(
        ForeignKey("client_device_groups.id", ondelete="CASCADE"), index=True
    )
    device_id: Mapped[int] = mapped_column(
        ForeignKey("client_devices.id", ondelete="CASCADE"), index=True
    )
    added_by: Mapped[str | None] = mapped_column(String(64), nullable=True)
    added_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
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
    # runtime = 可 OTA 的运行时包；firmware = 整机固件镜像（需 sysupgrade）；
    # base = 底包/依赖包（必须先于 runtime 安装）。
    kind: Mapped[str] = mapped_column(String(16), default="runtime")
    # 产品版本 vX.Y.Z（用于升级路径推演），与内部构建号 version 分离。
    product_version: Mapped[str | None] = mapped_column(String(32), nullable=True)
    release_tag: Mapped[str | None] = mapped_column(String(32), nullable=True)
    channel: Mapped[str] = mapped_column(String(16), default="stable")
    # 安装该制品要求的最低底包版本；低于此值必须先刷固件。
    requires_base: Mapped[str | None] = mapped_column(String(64), nullable=True)
    notes: Mapped[str | None] = mapped_column(Text, nullable=True)
    is_enabled: Mapped[bool] = mapped_column(Boolean, default=True)
    created_by: Mapped[str] = mapped_column(String(64), default="admin")
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )


class VersionRelease(Base):
    """版本发布行（由 docs/releases/VERSION_MATRIX.json 导入，平台可覆盖运营字段）。"""

    __tablename__ = "version_releases"
    __table_args__ = (UniqueConstraint("version", name="uq_version_release_version"),)

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    version: Mapped[str] = mapped_column(String(32), index=True)  # vX.Y.Z
    status: Mapped[str] = mapped_column(String(16), default="supported")
    git_tag: Mapped[str | None] = mapped_column(String(64), nullable=True)
    released: Mapped[str | None] = mapped_column(String(32), nullable=True)
    # components/floors/upgrade_path/channels 原样保存 JSON，避免矩阵升级时丢字段。
    components_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    floors_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    upgrade_path_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    channels_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    # 平台可覆盖：要求的最低底包版本 / 推荐版本标记。
    requires_base: Mapped[str | None] = mapped_column(String(64), nullable=True)
    is_recommended: Mapped[bool] = mapped_column(Boolean, default=False)
    source: Mapped[str] = mapped_column(String(16), default="imported")  # imported | manual
    notes: Mapped[str | None] = mapped_column(Text, nullable=True)
    updated_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    updated_by: Mapped[str | None] = mapped_column(String(64), nullable=True)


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
    device_id: Mapped[int | None] = mapped_column(
        ForeignKey("client_devices.id", ondelete="SET NULL"), nullable=True
    )
    level: Mapped[str] = mapped_column(String(16))
    type: Mapped[str] = mapped_column(String(64))
    message: Mapped[str] = mapped_column(String(512))
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )


class AlertHandling(Base):
    """告警处理状态：确认 / 挂起 / 延后。按 dedup_key 关联实时告警。"""

    __tablename__ = "alert_handlings"
    __table_args__ = (UniqueConstraint("dedup_key", name="uq_alert_handling_key"),)

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    dedup_key: Mapped[str] = mapped_column(String(191), index=True)
    alert_type: Mapped[str] = mapped_column(String(64))
    node_id: Mapped[int | None] = mapped_column(Integer, nullable=True)
    line_id: Mapped[int | None] = mapped_column(Integer, nullable=True)
    device_id: Mapped[int | None] = mapped_column(Integer, nullable=True)
    # ack | snoozed | deferred
    status: Mapped[str] = mapped_column(String(16))
    handled_by: Mapped[str] = mapped_column(String(64))
    created_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )
    updated_at: Mapped[dt.datetime] = mapped_column(
        DateTime(timezone=True), default=lambda: dt.datetime.now(dt.timezone.utc)
    )
    # None 且 status != ack 表示挂起不自动解除（需手动恢复）
    expires_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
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


class NodeHealthSample(Base):
    __tablename__ = "node_health_samples"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    node_id: Mapped[int] = mapped_column(ForeignKey("nodes.id", ondelete="CASCADE"), index=True)
    sampled_at: Mapped[dt.datetime] = mapped_column(DateTime(timezone=True), index=True)
    cpu_percent: Mapped[float | None] = mapped_column(Float, nullable=True)
    mem_percent: Mapped[float | None] = mapped_column(Float, nullable=True)
    swap_percent: Mapped[float | None] = mapped_column(Float, nullable=True)
    disk_percent: Mapped[float | None] = mapped_column(Float, nullable=True)
    inode_percent: Mapped[float | None] = mapped_column(Float, nullable=True)
    load1: Mapped[float | None] = mapped_column(Float, nullable=True)
    mem_used_bytes: Mapped[int | None] = mapped_column(Integer, nullable=True)
    mem_total_bytes: Mapped[int | None] = mapped_column(Integer, nullable=True)
    disk_used_bytes: Mapped[int | None] = mapped_column(Integer, nullable=True)
    disk_total_bytes: Mapped[int | None] = mapped_column(Integer, nullable=True)
    uptime_seconds: Mapped[int | None] = mapped_column(Integer, nullable=True)


class PlatformUser(Base):
    __tablename__ = "platform_users"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    username: Mapped[str] = mapped_column(String(64), unique=True, index=True)
    password_hash: Mapped[str | None] = mapped_column(String(255), nullable=True)
    role: Mapped[str] = mapped_column(String(32), default="operator")
    is_active: Mapped[bool] = mapped_column(Boolean, default=True)
    must_change_password: Mapped[bool] = mapped_column(Boolean, default=False)
    last_login_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    last_login_ip: Mapped[str | None] = mapped_column(String(64), nullable=True)
    created_by: Mapped[str | None] = mapped_column(String(64), nullable=True)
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


class OperationLog(Base):
    __tablename__ = "operation_logs"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    username: Mapped[str] = mapped_column(String(64))
    action: Mapped[str] = mapped_column(String(64))
    target: Mapped[str] = mapped_column(String(128))
    detail: Mapped[str | None] = mapped_column(Text, nullable=True)
    source_ip: Mapped[str | None] = mapped_column(String(64), nullable=True)
    result: Mapped[str] = mapped_column(String(16), default="success")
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


class DeviceEgress(Base):
    """设备出口：主出口（role=primary）+ 分流出口（role=secondary，ADR-0004）。

    一条线路仍只服务一个设备（line_id 唯一）；一个设备可挂多条分流出口。
    """

    __tablename__ = "device_egress"
    __table_args__ = (UniqueConstraint("line_id", name="uq_device_egress_line"),)

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    device_id: Mapped[int] = mapped_column(
        ForeignKey("client_devices.id", ondelete="CASCADE"), index=True
    )
    line_id: Mapped[int] = mapped_column(ForeignKey("lines.id", ondelete="RESTRICT"))
    # primary | secondary
    role: Mapped[str] = mapped_column(String(16), default="secondary")
    label: Mapped[str | None] = mapped_column(String(64), nullable=True)
    is_enabled: Mapped[bool] = mapped_column(Boolean, default=True)
    # 盒子心跳上报的隧道运行态快照（ADR-0004 §4.4），JSON 原样保存。
    runtime_json: Mapped[str | None] = mapped_column(Text, nullable=True)
    runtime_at: Mapped[dt.datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # 平台已解绑但盒子本地策略仍引用该隧道；需强制清理后才能重建同线路。
    orphan: Mapped[bool] = mapped_column(Boolean, default=False)
    created_by: Mapped[str] = mapped_column(String(64), default="admin")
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
