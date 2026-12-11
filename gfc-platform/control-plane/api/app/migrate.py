"""Lightweight SQLite migrations for dev (add missing columns)."""
from __future__ import annotations

from sqlalchemy import inspect, text
from sqlalchemy.engine import Connection
from sqlalchemy.ext.asyncio import AsyncEngine


def _table_exists(sync_conn: Connection, table: str) -> bool:
    return table in inspect(sync_conn).get_table_names()


def _cols(sync_conn: Connection, table: str) -> set[str]:
    return {c["name"] for c in inspect(sync_conn).get_columns(table)}


def _migrate_sync(sync_conn: Connection) -> None:
    if sync_conn.dialect.name != "sqlite":
        return

    node_cols = {
        "country": "ALTER TABLE nodes ADD COLUMN country VARCHAR(64)",
        "connect_mode": "ALTER TABLE nodes ADD COLUMN connect_mode VARCHAR(32) DEFAULT 'ethernet'",
        "vpn_config_json": "ALTER TABLE nodes ADD COLUMN vpn_config_json TEXT",
        "last_metrics_json": "ALTER TABLE nodes ADD COLUMN last_metrics_json TEXT",
        "agent_version": "ALTER TABLE nodes ADD COLUMN agent_version VARCHAR(32)",
        "static_routes_json": "ALTER TABLE nodes ADD COLUMN static_routes_json TEXT",
        "reality_config_json": "ALTER TABLE nodes ADD COLUMN reality_config_json TEXT",
        "hysteria2_config_json": "ALTER TABLE nodes ADD COLUMN hysteria2_config_json TEXT",
        "awg_config_json": "ALTER TABLE nodes ADD COLUMN awg_config_json TEXT",
        "awg_capable": "ALTER TABLE nodes ADD COLUMN awg_capable BOOLEAN DEFAULT 0",
        "awg_kernel_version": "ALTER TABLE nodes ADD COLUMN awg_kernel_version VARCHAR(64)",
        "awg_pool_cidr": (
            "ALTER TABLE nodes ADD COLUMN awg_pool_cidr VARCHAR(64) DEFAULT '10.66.0.0/16'"
        ),
    }
    line_cols = {
        "tid": "ALTER TABLE lines ADD COLUMN tid VARCHAR(64)",
        "country": "ALTER TABLE lines ADD COLUMN country VARCHAR(64) DEFAULT ''",
        "bandwidth_mbps": "ALTER TABLE lines ADD COLUMN bandwidth_mbps INTEGER DEFAULT 5",
        "channel": "ALTER TABLE lines ADD COLUMN channel VARCHAR(128) DEFAULT ''",
        "remark": "ALTER TABLE lines ADD COLUMN remark TEXT",
        "socks_remark": "ALTER TABLE lines ADD COLUMN socks_remark TEXT",
        "status": "ALTER TABLE lines ADD COLUMN status VARCHAR(32) DEFAULT 'active'",
        "is_enabled": "ALTER TABLE lines ADD COLUMN is_enabled BOOLEAN DEFAULT 1",
        "created_by": "ALTER TABLE lines ADD COLUMN created_by VARCHAR(64) DEFAULT 'admin'",
        "created_at": "ALTER TABLE lines ADD COLUMN created_at DATETIME",
        "line_type": "ALTER TABLE lines ADD COLUMN line_type VARCHAR(32) DEFAULT 'client'",
        "client_uuid": "ALTER TABLE lines ADD COLUMN client_uuid VARCHAR(64)",
        "line_code_b32": "ALTER TABLE lines ADD COLUMN line_code_b32 TEXT",
        "flow_stats_enabled": "ALTER TABLE lines ADD COLUMN flow_stats_enabled BOOLEAN DEFAULT 1",
        "socks_udp_over_tcp": "ALTER TABLE lines ADD COLUMN socks_udp_over_tcp BOOLEAN DEFAULT 1",
        "live_mode": "ALTER TABLE lines ADD COLUMN live_mode VARCHAR(32) DEFAULT 'standard'",
        "hy2_password": "ALTER TABLE lines ADD COLUMN hy2_password VARCHAR(128)",
        "hy2_brutal_enabled": "ALTER TABLE lines ADD COLUMN hy2_brutal_enabled BOOLEAN DEFAULT 1",
        "live_platforms_json": "ALTER TABLE lines ADD COLUMN live_platforms_json TEXT",
        "labels_json": "ALTER TABLE lines ADD COLUMN labels_json TEXT",
        "transport": "ALTER TABLE lines ADD COLUMN transport VARCHAR(16) DEFAULT 'reality'",
        "awg_inner_ip": "ALTER TABLE lines ADD COLUMN awg_inner_ip VARCHAR(45)",
        "awg_params_version": "ALTER TABLE lines ADD COLUMN awg_params_version INTEGER",
        "transport_override": "ALTER TABLE lines ADD COLUMN transport_override VARCHAR(16)",
        "transport_updated_at": "ALTER TABLE lines ADD COLUMN transport_updated_at DATETIME",
        "transport_updated_by": "ALTER TABLE lines ADD COLUMN transport_updated_by VARCHAR(64)",
        "min_firmware_version": (
            "ALTER TABLE lines ADD COLUMN min_firmware_version VARCHAR(32)"
        ),
    }
    node_traffic_cols = {
        "traffic_monitor_iface": "ALTER TABLE nodes ADD COLUMN traffic_monitor_iface VARCHAR(64)",
        "traffic_billing_start_at": "ALTER TABLE nodes ADD COLUMN traffic_billing_start_at DATETIME",
        "traffic_billing_cycle_days": "ALTER TABLE nodes ADD COLUMN traffic_billing_cycle_days INTEGER DEFAULT 30",
        "traffic_monthly_quota_gb": "ALTER TABLE nodes ADD COLUMN traffic_monthly_quota_gb INTEGER",
        "traffic_correction_bytes": "ALTER TABLE nodes ADD COLUMN traffic_correction_bytes INTEGER DEFAULT 0",
        "traffic_pending_bytes_in": "ALTER TABLE nodes ADD COLUMN traffic_pending_bytes_in INTEGER DEFAULT 0",
        "traffic_pending_bytes_out": "ALTER TABLE nodes ADD COLUMN traffic_pending_bytes_out INTEGER DEFAULT 0",
        "traffic_last_sample_at": "ALTER TABLE nodes ADD COLUMN traffic_last_sample_at DATETIME",
    }
    socks_cols = {
        "remark": "ALTER TABLE socks_profiles ADD COLUMN remark TEXT",
        "country": "ALTER TABLE socks_profiles ADD COLUMN country VARCHAR(128)",
        "channel": "ALTER TABLE socks_profiles ADD COLUMN channel VARCHAR(128)",
        "is_healthy": "ALTER TABLE socks_profiles ADD COLUMN is_healthy BOOLEAN DEFAULT 1",
        "created_at": "ALTER TABLE socks_profiles ADD COLUMN created_at DATETIME",
    }
    alert_cols = {
        "line_id": "ALTER TABLE alert_events ADD COLUMN line_id INTEGER",
    }
    user_cols = {
        "password_hash": "ALTER TABLE platform_users ADD COLUMN password_hash VARCHAR(255)",
    }
    flow_stat_cols = {
        "iface": "ALTER TABLE flow_stats ADD COLUMN iface VARCHAR(32)",
    }

    if _table_exists(sync_conn, "nodes"):
        existing = _cols(sync_conn, "nodes")
        for col, sql in node_cols.items():
            if col not in existing:
                sync_conn.execute(text(sql))
        existing = _cols(sync_conn, "nodes")
        for col, sql in node_traffic_cols.items():
            if col not in existing:
                sync_conn.execute(text(sql))

    if _table_exists(sync_conn, "lines"):
        existing = _cols(sync_conn, "lines")
        for col, sql in line_cols.items():
            if col not in existing:
                sync_conn.execute(text(sql))
        sync_conn.execute(
            text(
                "UPDATE lines SET tid = 'TID-legacy-' || id "
                "WHERE tid IS NULL OR tid = ''"
            )
        )

    if _table_exists(sync_conn, "socks_profiles"):
        existing = _cols(sync_conn, "socks_profiles")
        for col, sql in socks_cols.items():
            if col not in existing:
                sync_conn.execute(text(sql))

    if _table_exists(sync_conn, "alert_events"):
        existing = _cols(sync_conn, "alert_events")
        for col, sql in alert_cols.items():
            if col not in existing:
                sync_conn.execute(text(sql))

    if _table_exists(sync_conn, "platform_users"):
        existing = _cols(sync_conn, "platform_users")
        for col, sql in user_cols.items():
            if col not in existing:
                sync_conn.execute(text(sql))

    if _table_exists(sync_conn, "flow_stats"):
        existing = _cols(sync_conn, "flow_stats")
        for col, sql in flow_stat_cols.items():
            if col not in existing:
                sync_conn.execute(text(sql))

    client_device_cols = {
        "routing_scheme": (
            "ALTER TABLE client_devices ADD COLUMN routing_scheme VARCHAR(32) DEFAULT 'split'"
        ),
        "reverse_http_port": "ALTER TABLE client_devices ADD COLUMN reverse_http_port INTEGER",
        "ssh_public_key": "ALTER TABLE client_devices ADD COLUMN ssh_public_key TEXT",
        "reverse_ssh_session_expires_at": (
            "ALTER TABLE client_devices ADD COLUMN reverse_ssh_session_expires_at DATETIME"
        ),
        "reverse_ssh_session_targets": (
            "ALTER TABLE client_devices ADD COLUMN reverse_ssh_session_targets TEXT"
        ),
        "reverse_ssh_tunnel_reported_at": (
            "ALTER TABLE client_devices ADD COLUMN reverse_ssh_tunnel_reported_at DATETIME"
        ),
        "name_source": (
            "ALTER TABLE client_devices ADD COLUMN name_source VARCHAR(16) DEFAULT 'auto'"
        ),
        "binding_revoked_at": (
            "ALTER TABLE client_devices ADD COLUMN binding_revoked_at DATETIME"
        ),
        "code_cleared_at": (
            "ALTER TABLE client_devices ADD COLUMN code_cleared_at DATETIME"
        ),
        "pending_device_command_json": (
            "ALTER TABLE client_devices ADD COLUMN pending_device_command_json TEXT"
        ),
        "last_upgrade_json": (
            "ALTER TABLE client_devices ADD COLUMN last_upgrade_json TEXT"
        ),
        "current_config_version": (
            "ALTER TABLE client_devices ADD COLUMN current_config_version VARCHAR(64)"
        ),
        "subscribed_object_group_ids": (
            "ALTER TABLE client_devices ADD COLUMN subscribed_object_group_ids TEXT"
        ),
    }
    if _table_exists(sync_conn, "client_devices"):
        existing = _cols(sync_conn, "client_devices")
        for col, sql in client_device_cols.items():
            if col not in existing:
                sync_conn.execute(text(sql))
        sync_conn.execute(
            text(
                "UPDATE client_devices SET reverse_http_port = reverse_ssh_port + 1 "
                "WHERE reverse_ssh_port IS NOT NULL AND reverse_http_port IS NULL"
            )
        )

    if not _table_exists(sync_conn, "client_devices"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE client_devices (
                    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
                    device_key VARCHAR(64) NOT NULL,
                    name VARCHAR(128) NOT NULL,
                    lan_mac VARCHAR(32),
                    device_id VARCHAR(32),
                    line_id INTEGER,
                    reverse_ssh_port INTEGER,
                    reverse_http_port INTEGER,
                    ssh_public_key TEXT,
                    reverse_ssh_session_expires_at DATETIME,
                    reverse_ssh_session_targets TEXT,
                    reverse_ssh_tunnel_reported_at DATETIME,
                    proxy_mode VARCHAR(32) DEFAULT 'gateway',
                    routing_scheme VARCHAR(32) DEFAULT 'split',
                    name_source VARCHAR(16) DEFAULT 'auto',
                    binding_revoked_at DATETIME,
                    code_cleared_at DATETIME,
                    pending_device_command_json TEXT,
                    last_upgrade_json TEXT,
                    agent_version VARCHAR(32),
                    last_seen_at DATETIME,
                    last_metrics_json TEXT,
                    is_active BOOLEAN DEFAULT 1,
                    created_at DATETIME,
                    FOREIGN KEY(line_id) REFERENCES lines (id) ON DELETE SET NULL,
                    UNIQUE (device_key),
                    UNIQUE (line_id)
                )
                """
            )
        )

    if not _table_exists(sync_conn, "client_tokens"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE client_tokens (
                    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
                    device_id INTEGER NOT NULL,
                    token_hash VARCHAR(128) NOT NULL,
                    created_at DATETIME,
                    expires_at DATETIME,
                    revoked_at DATETIME,
                    FOREIGN KEY(device_id) REFERENCES client_devices (id) ON DELETE CASCADE,
                    UNIQUE (token_hash)
                )
                """
            )
        )

    if not _table_exists(sync_conn, "node_traffic_samples"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE node_traffic_samples (
                    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
                    node_id INTEGER NOT NULL,
                    sampled_at DATETIME NOT NULL,
                    window_seconds INTEGER DEFAULT 300,
                    bytes_in INTEGER DEFAULT 0,
                    bytes_out INTEGER DEFAULT 0,
                    iface VARCHAR(64),
                    FOREIGN KEY(node_id) REFERENCES nodes (id) ON DELETE CASCADE
                )
                """
            )
        )
        sync_conn.execute(
            text(
                "CREATE INDEX IF NOT EXISTS idx_node_traffic_node_ts "
                "ON node_traffic_samples(node_id, sampled_at)"
            )
        )
    elif _table_exists(sync_conn, "node_traffic_samples"):
        sync_conn.execute(
            text(
                "CREATE INDEX IF NOT EXISTS idx_node_traffic_node_ts "
                "ON node_traffic_samples(node_id, sampled_at)"
            )
        )

    if not _table_exists(sync_conn, "released_reverse_ports"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE released_reverse_ports (
                    port INTEGER NOT NULL PRIMARY KEY,
                    former_device_id INTEGER,
                    released_at DATETIME,
                    released_until DATETIME
                )
                """
            )
        )

    if not _table_exists(sync_conn, "client_device_tombstones"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE client_device_tombstones (
                    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
                    device_key VARCHAR(64) NOT NULL,
                    former_device_id INTEGER,
                    former_name VARCHAR(128),
                    lan_mac VARCHAR(32),
                    retired_at DATETIME,
                    retired_by VARCHAR(64),
                    reclaimed_at DATETIME,
                    UNIQUE (device_key)
                )
                """
            )
        )

    if not _table_exists(sync_conn, "runtime_artifacts"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE runtime_artifacts (
                    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
                    version VARCHAR(64) NOT NULL,
                    arch VARCHAR(32) NOT NULL,
                    filename VARCHAR(255) NOT NULL,
                    sha256 VARCHAR(64) NOT NULL,
                    size_bytes INTEGER DEFAULT 0,
                    storage_name VARCHAR(255) NOT NULL,
                    notes TEXT,
                    is_enabled BOOLEAN DEFAULT 1,
                    created_by VARCHAR(64) DEFAULT 'admin',
                    created_at DATETIME,
                    UNIQUE (version, arch)
                )
                """
            )
        )

    if not _table_exists(sync_conn, "live_platforms"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE live_platforms (
                    id VARCHAR(64) NOT NULL PRIMARY KEY,
                    display_name VARCHAR(128) NOT NULL,
                    markets_json TEXT DEFAULT '[]',
                    live_strength VARCHAR(16) DEFAULT 'strong',
                    is_enabled BOOLEAN DEFAULT 1,
                    created_at DATETIME
                )
                """
            )
        )

    if not _table_exists(sync_conn, "live_endpoints"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE live_endpoints (
                    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
                    platform_id VARCHAR(64) NOT NULL,
                    role VARCHAR(32) DEFAULT 'ingest',
                    match_type VARCHAR(32) DEFAULT 'fqdn',
                    value VARCHAR(255) NOT NULL,
                    confidence VARCHAR(16) DEFAULT 'high',
                    source VARCHAR(32) DEFAULT 'official_doc',
                    status VARCHAR(16) DEFAULT 'draft',
                    region VARCHAR(64),
                    last_verified_at DATETIME,
                    created_at DATETIME,
                    FOREIGN KEY(platform_id) REFERENCES live_platforms (id) ON DELETE CASCADE
                )
                """
            )
        )
        sync_conn.execute(
            text(
                "CREATE INDEX IF NOT EXISTS idx_live_endpoints_platform "
                "ON live_endpoints(platform_id)"
            )
        )

    if not _table_exists(sync_conn, "live_resolve_results"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE live_resolve_results (
                    line_id INTEGER NOT NULL PRIMARY KEY,
                    node_id INTEGER,
                    status VARCHAR(16) DEFAULT 'ok',
                    payload_json TEXT DEFAULT '{}',
                    egress_hint VARCHAR(255),
                    catalog_epoch VARCHAR(64),
                    resolved_at DATETIME,
                    updated_at DATETIME,
                    FOREIGN KEY(line_id) REFERENCES lines (id) ON DELETE CASCADE,
                    FOREIGN KEY(node_id) REFERENCES nodes (id) ON DELETE SET NULL
                )
                """
            )
        )

    if not _table_exists(sync_conn, "live_capture_candidates"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE live_capture_candidates (
                    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
                    platform_id VARCHAR(64) NOT NULL,
                    role VARCHAR(32) DEFAULT 'ingest',
                    match_type VARCHAR(32) DEFAULT 'fqdn',
                    value VARCHAR(255) NOT NULL,
                    confidence VARCHAR(16) DEFAULT 'medium',
                    source VARCHAR(32) DEFAULT 'capture',
                    status VARCHAR(16) DEFAULT 'pending',
                    evidence_json TEXT,
                    notes TEXT,
                    line_id INTEGER,
                    reviewed_by VARCHAR(64),
                    reviewed_at DATETIME,
                    endpoint_id INTEGER,
                    created_at DATETIME,
                    FOREIGN KEY(platform_id) REFERENCES live_platforms (id) ON DELETE CASCADE,
                    FOREIGN KEY(line_id) REFERENCES lines (id) ON DELETE SET NULL,
                    FOREIGN KEY(endpoint_id) REFERENCES live_endpoints (id) ON DELETE SET NULL
                )
                """
            )
        )
        sync_conn.execute(
            text(
                "CREATE INDEX IF NOT EXISTS idx_live_capture_platform "
                "ON live_capture_candidates(platform_id, status)"
            )
        )

    if not _table_exists(sync_conn, "awg_peers"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE awg_peers (
                    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
                    line_id INTEGER NOT NULL,
                    node_id INTEGER NOT NULL,
                    inner_ip VARCHAR(45) NOT NULL,
                    public_key VARCHAR(64) NOT NULL,
                    private_key_enc TEXT NOT NULL,
                    preshared_key_enc TEXT,
                    status VARCHAR(16) DEFAULT 'active',
                    key_version INTEGER DEFAULT 1,
                    rotated_at DATETIME,
                    revoked_at DATETIME,
                    created_at DATETIME,
                    FOREIGN KEY(line_id) REFERENCES lines (id) ON DELETE CASCADE,
                    FOREIGN KEY(node_id) REFERENCES nodes (id) ON DELETE CASCADE,
                    UNIQUE (line_id),
                    UNIQUE (node_id, inner_ip)
                )
                """
            )
        )
        sync_conn.execute(
            text(
                "CREATE INDEX IF NOT EXISTS idx_awg_peers_node "
                "ON awg_peers(node_id, status)"
            )
        )

    if not _table_exists(sync_conn, "transport_switch_logs"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE transport_switch_logs (
                    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
                    line_id INTEGER NOT NULL,
                    operator_id VARCHAR(64) NOT NULL,
                    from_transport VARCHAR(16) NOT NULL,
                    to_transport VARCHAR(16) NOT NULL,
                    reason_category VARCHAR(32) NOT NULL,
                    reason_text TEXT NOT NULL,
                    before_state_json TEXT,
                    after_state_json TEXT,
                    result VARCHAR(16) DEFAULT 'pending',
                    requested_at DATETIME,
                    applied_at DATETIME,
                    verified_at DATETIME,
                    note TEXT,
                    FOREIGN KEY(line_id) REFERENCES lines (id) ON DELETE CASCADE
                )
                """
            )
        )
        sync_conn.execute(
            text(
                "CREATE INDEX IF NOT EXISTS idx_transport_switch_line "
                "ON transport_switch_logs(line_id, requested_at)"
            )
        )

    # --- ConfigBundle scope/device_id (bundles older than this feature had no scope) ---
    if _table_exists(sync_conn, "config_bundles"):
        existing = _cols(sync_conn, "config_bundles")
        bundle_cols = {
            "scope": "ALTER TABLE config_bundles ADD COLUMN scope VARCHAR(16) DEFAULT 'node'",
            "device_id": "ALTER TABLE config_bundles ADD COLUMN device_id INTEGER",
        }
        for col, sql in bundle_cols.items():
            if col not in existing:
                sync_conn.execute(text(sql))
        sync_conn.execute(
            text(
                "CREATE INDEX IF NOT EXISTS idx_config_bundles_node_scope_version "
                "ON config_bundles(node_id, scope, version)"
            )
        )

    # --- ObjectGroup (platform object directory for client subscription) ---
    if not _table_exists(sync_conn, "object_groups"):
        sync_conn.execute(
            text(
                """
                CREATE TABLE object_groups (
                    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
                    name VARCHAR(128) NOT NULL UNIQUE,
                    group_type VARCHAR(16) NOT NULL,
                    description VARCHAR(512),
                    items_json TEXT DEFAULT '[]',
                    version INTEGER DEFAULT 1,
                    is_enabled BOOLEAN DEFAULT 1,
                    created_at DATETIME,
                    updated_at DATETIME
                )
                """
            )
        )
        sync_conn.execute(
            text(
                "CREATE INDEX IF NOT EXISTS idx_object_groups_type "
                "ON object_groups(group_type)"
            )
        )
        sync_conn.execute(
            text(
                "CREATE INDEX IF NOT EXISTS idx_object_groups_enabled "
                "ON object_groups(is_enabled)"
            )
        )


async def migrate_sqlite(engine: AsyncEngine) -> None:
    async with engine.begin() as conn:
        await conn.run_sync(_migrate_sync)
