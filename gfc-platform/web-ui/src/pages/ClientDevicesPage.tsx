import {
  Alert,
  Button,
  Dropdown,
  Input,
  Modal,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  message,
} from "antd";
import type { MenuProps } from "antd";
import type { ColumnsType } from "antd/es/table";
import { DeleteOutlined, DownOutlined, EyeOutlined, ReloadOutlined } from "@ant-design/icons";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { apiDelete, apiGet, apiPost } from "../api/client";
import { ColumnSettings } from "../components/ColumnSettings";
import { formatApiTime, formatApiTimeFromNow, nowDisplay } from "../utils/datetime";
import { openRemoteTarget } from "../lib/openRemote";
import { confirmHardRetire } from "../utils/dangerousConfirm";
import {
  lineBindingLabel,
  mapClientDevice,
  mapDeviceGroup,
  mapLineItem,
  type ClientDeviceListItem,
  type DeviceGroup,
  type LineListItem,
} from "../types";
import { getUser } from "../api/auth";
import { canWrite, isOperatorDeletableClient, permissionsFromUser } from "../utils/permissions";

type DeviceTab = "attention" | "active" | "suspended" | "all";

type TombstoneRow = {
  id: number;
  deviceKey: string;
  formerName: string | null;
  lanMac: string | null;
  retiredAt: string;
  retiredBy: string | null;
  reclaimedAt: string | null;
  lastSeenAt: string | null;
  online: boolean;
};

type TombPolicy = {
  forceOfflinePurge: { enabled: boolean; afterDays: number };
};

const COLUMN_STORAGE_KEY = "gfc_client_devices_visible_columns";

// 可勾选的列（顺序即展示顺序）
const COLUMN_OPTIONS = [
  { key: "name", label: "设备名称" },
  { key: "group", label: "设备分组" },
  { key: "management", label: "管控状态" },
  { key: "service", label: "业务状态" },
  { key: "line", label: "关联线路" },
  { key: "routing", label: "代理模式" },
  { key: "agentVersion", label: "Agent 版本" },
  { key: "firmwareCompat", label: "固件兼容" },
  { key: "lastSeen", label: "最后在线" },
  { key: "actions", label: "操作" },
] as const;

const DEFAULT_VISIBLE_COLUMNS = [
  "name",
  "group",
  "management",
  "service",
  "line",
  "agentVersion",
  "firmwareCompat",
  "lastSeen",
  "actions",
];

function loadVisibleColumns(): string[] {
  try {
    const raw = localStorage.getItem(COLUMN_STORAGE_KEY);
    if (!raw) return DEFAULT_VISIBLE_COLUMNS;
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return DEFAULT_VISIBLE_COLUMNS;
    return parsed.filter(
      (k): k is string => typeof k === "string" && COLUMN_OPTIONS.some((c) => c.key === k)
    );
  } catch {
    return DEFAULT_VISIBLE_COLUMNS;
  }
}

// ===== 已退库弹窗表格列设置（独立于主表，单独持久化） =====
const TOMB_COLUMN_STORAGE_KEY = "gfc_tombstones_visible_columns";

const TOMB_COLUMN_OPTIONS = [
  { key: "formerName", label: "原名称" },
  { key: "deviceKey", label: "Device Key" },
  { key: "lanMac", label: "MAC" },
  { key: "retiredAt", label: "退库时间" },
  { key: "retiredBy", label: "操作人" },
  { key: "reclaimedStatus", label: "认领状态" },
  { key: "onlineStatus", label: "在线状态" },
  { key: "actions", label: "操作" },
] as const;

// 默认只展示关键列，避免表格过宽需要频繁横向滚动
const TOMB_DEFAULT_VISIBLE_COLUMNS = [
  "formerName",
  "deviceKey",
  "retiredAt",
  "reclaimedStatus",
  "onlineStatus",
  "actions",
];

function loadTombVisibleColumns(): string[] {
  try {
    const raw = localStorage.getItem(TOMB_COLUMN_STORAGE_KEY);
    if (!raw) return TOMB_DEFAULT_VISIBLE_COLUMNS;
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return TOMB_DEFAULT_VISIBLE_COLUMNS;
    return parsed.filter(
      (k): k is string => typeof k === "string" && TOMB_COLUMN_OPTIONS.some((c) => c.key === k)
    );
  } catch {
    return TOMB_DEFAULT_VISIBLE_COLUMNS;
  }
}

const SERVICE_REASON_LABEL: Record<string, string> = {
  line_disabled: "线路已禁用",
  line_deleted: "线路已删除",
  line_unbound: "未绑线",
  awaiting_line: "托管·待分配",
  node_offline: "节点离线",
  agent_not_active: "Agent 未就绪",
};

const ROUTING_SCHEME_LABEL: Record<string, string> = {
  split: "规则分流",
  global: "全局代理",
  direct: "直连",
};

function managementTag(state: ClientDeviceListItem["managementState"]) {
  return state === "online" ? (
    <Tag color="green">在线</Tag>
  ) : (
    <Tag color="red">离线</Tag>
  );
}

const SERVICE_REASON_HINT: Record<string, string> = {
  line_disabled: "线路已禁用",
  line_deleted: "线路已删除",
  line_unbound: "未绑线",
  awaiting_line: "托管·待分配",
  node_offline: "节点离线",
  agent_not_active: "Agent 未就绪",
  tunnel_down: "客户端到转发节点隧道不通",
  tunnel_degraded: "客户端到转发节点隧道异常",
};

function serviceTag(item: ClientDeviceListItem) {
  if (item.serviceReason === "awaiting_line") {
    return <Tag color="blue">托管·待分配</Tag>;
  }
  const map: Record<ClientDeviceListItem["serviceState"], { color: string; label: string }> = {
    active: { color: "green", label: "业务正常" },
    suspended: { color: "orange", label: "业务关停" },
    unbound: { color: "default", label: "未绑线" },
    degraded: { color: "volcano", label: "业务异常" },
    unknown: { color: "default", label: "—" },
  };
  const meta = map[item.serviceState] ?? map.unknown;
  const hint = item.serviceReason ? SERVICE_REASON_HINT[item.serviceReason] : undefined;
  return (
    <Tag color={meta.color} title={hint}>
      {meta.label}
    </Tag>
  );
}

function matchesTab(item: ClientDeviceListItem, tab: DeviceTab) {
  if (tab === "all") return true;
  if (tab === "attention") {
    return item.managementState === "offline" || item.serviceState === "degraded";
  }
  if (tab === "active") {
    return item.managementState === "online" && item.serviceState === "active";
  }
  if (tab === "suspended") {
    return (
      item.managementState === "online" &&
      (item.serviceState === "suspended" || item.serviceState === "unbound")
    );
  }
  return true;
}

function resolveLine(row: ClientDeviceListItem, lines: LineListItem[]): LineListItem | null {
  if (!row.lineId) return null;
  return lines.find((l) => l.id === row.lineId) ?? null;
}

function LineSummary({
  row,
  lines,
}: {
  row: ClientDeviceListItem;
  lines: LineListItem[];
}) {
  if (!row.lineId) {
    return <Tag>未绑线</Tag>;
  }
  const line = resolveLine(row, lines);
  if (!line) {
    return <Tag color="orange">线路已删除</Tag>;
  }
  const label = lineBindingLabel(line.tid, line.nodeName, line.country);
  return (
    <Space direction="vertical" size={2}>
      <Link to={`/lines/${line.id}`}>{label}</Link>
      {!line.isEnabled ? (
        <Typography.Text type="warning" style={{ fontSize: 12 }}>
          线路已禁用
        </Typography.Text>
      ) : null}
    </Space>
  );
}

export function ClientDevicesPage() {
  const nav = useNavigate();
  const [items, setItems] = useState<ClientDeviceListItem[]>([]);
  const [lines, setLines] = useState<LineListItem[]>([]);
  const [groups, setGroups] = useState<DeviceGroup[]>([]);
  const [groupFilter, setGroupFilter] = useState<number | null>(null);
  const [loading, setLoading] = useState(false);
  const [lastRefresh, setLastRefresh] = useState(nowDisplay());
  const [activeTab, setActiveTab] = useState<DeviceTab>("all");
  const [queryDraft, setQueryDraft] = useState("");
  const [search, setSearch] = useState("");
  const [visibleColumns, setVisibleColumns] = useState<string[]>(loadVisibleColumns);
  const [tombOpen, setTombOpen] = useState(false);
  const [tombs, setTombs] = useState<TombstoneRow[]>([]);
  const [tombLoading, setTombLoading] = useState(false);
  const [tombSearch, setTombSearch] = useState("");
  const [tombOnlyReclaimed, setTombOnlyReclaimed] = useState<"unclaimed" | "reclaimed" | "all">("unclaimed");
  const [tombOnlineFilter, setTombOnlineFilter] = useState<"all" | "online" | "offline">("all");
  const [tombSelected, setTombSelected] = useState<number[]>([]);
  const [tombVisibleColumns, setTombVisibleColumns] = useState<string[]>(loadTombVisibleColumns);
  const [tombPolicy, setTombPolicy] = useState<TombPolicy | null>(null);
  const perms = permissionsFromUser(getUser());
  const writable = canWrite(getUser());

  useEffect(() => {
    const timer = window.setTimeout(() => setSearch(queryDraft.trim()), 400);
    return () => window.clearTimeout(timer);
  }, [queryDraft]);

  const updateVisibleColumns = (keys: string[]) => {
    setVisibleColumns(keys);
    localStorage.setItem(COLUMN_STORAGE_KEY, JSON.stringify(keys));
  };

  const updateTombVisibleColumns = (keys: string[]) => {
    setTombVisibleColumns(keys);
    localStorage.setItem(TOMB_COLUMN_STORAGE_KEY, JSON.stringify(keys));
  };

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const params = new URLSearchParams({ page_size: "200" });
      if (search) params.set("search", search);
      const res = await apiGet<{ total: number; items: Record<string, unknown>[] }>(
        `/admin/client-devices?${params.toString()}`
      );
      setItems(res.items.map(mapClientDevice));
      const lineRes = await apiGet<{ total: number; items: Record<string, unknown>[] }>(
        "/admin/lines?page_size=200"
      );
      setLines(lineRes.items.map(mapLineItem));
      const groupRes = await apiGet<Record<string, unknown>[]>("/admin/device-groups");
      setGroups(groupRes.map(mapDeviceGroup));
      setLastRefresh(nowDisplay());
    } catch (e) {
      message.error(String(e));
    } finally {
      setLoading(false);
    }
  }, [search]);

  const loadTombPolicy = async () => {
    try {
      const res = await apiGet<Record<string, unknown>>("/admin/settings/tombstone-policy");
      // 后端返回蛇形 force_offline_purge（FastAPI 默认按字段名序列化），
      // 前端 apiGet 不做 camelize，这里统一映射为驼峰 forceOfflinePurge，
      // 避免字段不匹配导致 forceOfflinePurge 为 undefined、渲染时读 .enabled 崩溃白屏。
      const raw = (res.forceOfflinePurge ?? res.force_offline_purge) as
        | { enabled?: unknown; afterDays?: unknown; after_days?: unknown }
        | undefined;
      if (raw && typeof raw === "object") {
        setTombPolicy({
          forceOfflinePurge: {
            enabled: Boolean(raw.enabled),
            afterDays: Number(raw.afterDays ?? raw.after_days ?? 90) || 90,
          },
        });
      } else {
        setTombPolicy(null);
      }
    } catch {
      // 策略加载失败不阻塞列表，按默认（禁止离线删除）处理
    }
  };

  // 退库至今的天数（离线强制删除超时判断用）
  const retiredDays = (retiredAt: string) => {
    const t = Date.parse(retiredAt);
    if (!Number.isFinite(t)) return 0;
    return Math.floor((Date.now() - t) / 86400000);
  };

  // 该行是否允许删除：在线 / 已认领历史 / 离线但满足策略超时
  const tombCanDelete = (row: TombstoneRow) => {
    if (row.reclaimedAt) return true;
    if (row.online) return true;
    if (!tombPolicy?.forceOfflinePurge?.enabled) return false;
    return retiredDays(row.retiredAt) >= tombPolicy?.forceOfflinePurge?.afterDays;
  };

  // 该行是否走 force 离线删除（离线且满足超时）
  const tombNeedsForce = (row: TombstoneRow) =>
    !row.reclaimedAt &&
    !row.online &&
    Boolean(tombPolicy?.forceOfflinePurge?.enabled) &&
    retiredDays(row.retiredAt) >= (tombPolicy?.forceOfflinePurge?.afterDays ?? 0);

  const tombDeleteDisabledReason = (row: TombstoneRow) => {
    if (row.reclaimedAt || row.online) return null;
    if (!tombPolicy?.forceOfflinePurge?.enabled) return "设备离线，需待设备上线并确认在控后再删除";
    const remain = tombPolicy?.forceOfflinePurge?.afterDays - retiredDays(row.retiredAt);
    if (remain > 0) return `设备离线，退库未满 ${tombPolicy?.forceOfflinePurge?.afterDays} 天（还差 ${remain} 天）`;
    return null;
  };

  const loadTombs = async (opts?: { onlyReclaimed?: "unclaimed" | "reclaimed" | "all"; search?: string }) => {
    setTombLoading(true);
    void loadTombPolicy();
    try {
      const mode = opts?.onlyReclaimed ?? tombOnlyReclaimed;
      const kw = (opts?.search ?? tombSearch).trim();
      const params = new URLSearchParams();
      if (mode !== "unclaimed") params.set("include_reclaimed", "true");
      if (kw) params.set("search", kw);
      const qs = params.toString();
      const rows = await apiGet<Record<string, unknown>[]>(
        `/admin/client-devices/tombstones${qs ? `?${qs}` : ""}`
      );
      setTombs(
        rows
          .filter((r) => (mode === "reclaimed" ? Boolean(r.reclaimed_at) : mode === "unclaimed" ? !r.reclaimed_at : true))
          .map((r) => ({
            id: r.id as number,
            deviceKey: r.device_key as string,
            formerName: (r.former_name as string | null) ?? null,
            lanMac: (r.lan_mac as string | null) ?? null,
            retiredAt: r.retired_at as string,
            retiredBy: (r.retired_by as string | null) ?? null,
            reclaimedAt: (r.reclaimed_at as string | null) ?? null,
            lastSeenAt: (r.last_seen_at as string | null) ?? null,
            online: Boolean(r.online),
          }))
      );
      setTombSelected([]);
    } catch (e) {
      message.error(String(e));
    } finally {
      setTombLoading(false);
    }
  };

  const purgeTombs = (ids: number[]) => {
    if (!ids.length) return;
    const rows = tombs.filter((t) => ids.includes(t.id));
    const blocked = rows.filter((r) => !tombCanDelete(r));
    if (blocked.length) {
      const reasons = blocked
        .slice(0, 3)
        .map((r) => `${r.deviceKey}：${tombDeleteDisabledReason(r) ?? "不可删除"}`);
      Modal.warning({
        title: "无法删除",
        content: (
          <Space direction="vertical">
            <Typography.Text>以下退库设备当前不可删除：</Typography.Text>
            {reasons.map((r, i) => (
              <Typography.Text key={i} type="danger">
                {r}
              </Typography.Text>
            ))}
            <Typography.Text type="secondary">
              需待设备上线并确认在控后删除，或在「系统设置」开启离线强制删除并满足超时。
            </Typography.Text>
          </Space>
        ),
      });
      return;
    }
    const force = rows.some((r) => tombNeedsForce(r));
    const target = ids.length === 1 ? (rows[0]?.deviceKey ?? "") : `${ids.length} 条记录`;
    Modal.confirm({
      title: force ? "强制删除离线退库设备" : "删除退库记录",
      okText: "确认删除",
      okButtonProps: { danger: true },
      content: (
        <Space direction="vertical" size={6}>
          <Typography.Text>
            将删除 <Typography.Text strong>{target}</Typography.Text> 的退库墓碑。
          </Typography.Text>
          {force ? (
            <Typography.Text type="warning">
              包含离线超过 {tombPolicy?.forceOfflinePurge?.afterDays} 天的设备，将以 force 方式删除。
              请确认设备已确认失联/损毁——删除后无法再通过平台看到该设备上线。
            </Typography.Text>
          ) : null}
          <Typography.Text type="danger">
            删除后 device_key 黑名单立即解除：该设备再次上线会被当成新设备入库，需要重新分配线路。
          </Typography.Text>
        </Space>
      ),
      onOk: async () => {
        try {
          const res = await apiPost<{ deleted: number; message?: string }>(
            "/admin/client-devices/tombstones/delete",
            { ids, confirm: true, force }
          );
          message.success(res.message || `已删除 ${res.deleted} 条`);
          await loadTombs();
          void load();
        } catch (e) {
          message.error(String(e));
        }
      },
    });
  };

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => void load(), 15000);
    return () => window.clearInterval(timer);
  }, [load]);

  const scopedItems = useMemo(
    () =>
      groupFilter == null
        ? items
        : items.filter((item) => item.groupIds.includes(groupFilter)),
    [items, groupFilter]
  );

  const counts = useMemo(() => {
    const attention = scopedItems.filter((i) => matchesTab(i, "attention")).length;
    const active = scopedItems.filter((i) => matchesTab(i, "active")).length;
    const suspended = scopedItems.filter((i) => matchesTab(i, "suspended")).length;
    return { attention, active, suspended, all: scopedItems.length };
  }, [scopedItems]);

  const visibleItems = useMemo(
    () => scopedItems.filter((item) => matchesTab(item, activeTab)),
    [scopedItems, activeTab]
  );

  const groupById = useMemo(
    () => new Map<number, DeviceGroup>(groups.map((g) => [g.id, g])),
    [groups]
  );

  // 已退库设备按在线/离线分组（纯前端过滤，online 字段已由后端返回）
  const filteredTombs = useMemo(() => {
    if (tombOnlineFilter === "all") return tombs;
    return tombs.filter((t) => (tombOnlineFilter === "online" ? t.online : !t.online));
  }, [tombs, tombOnlineFilter]);

  useEffect(() => {
    if (groupFilter != null && groups.length && !groups.some((g) => g.id === groupFilter)) {
      setGroupFilter(null);
    }
  }, [groups, groupFilter]);

  const deleteRow = async (row: ClientDeviceListItem, force = false) => {
    try {
      const res = await apiDelete<{ ok: boolean; message?: string }>(
        `/admin/client-devices/${row.id}?operator=${localStorage.getItem("gfc_user") || "admin"}&confirm=true${
          force ? "&force=true" : ""
        }`
      );
      message.success(res.message || "已硬退库");
      void load();
    } catch (e) {
      message.error(String(e));
    }
  };

  const reclaim = async (deviceKey: string) => {
    try {
      const raw = await apiPost<Record<string, unknown>>("/admin/client-devices/reclaim", {
        device_key: deviceKey,
      });
      const mapped = mapClientDevice(raw);
      message.success(`已重新认领「${mapped.name}」，请分配线路`);
      setTombOpen(false);
      void load();
      nav(`/client-devices/${mapped.id}`);
    } catch (e) {
      message.error(String(e));
    }
  };

  const remoteReady = (row: ClientDeviceListItem) =>
    row.managementState === "online" && row.sshPublicKeyRegistered && !!row.reverseSshPort;

  const remoteMenu = (row: ClientDeviceListItem): MenuProps => ({
    items: [
      {
        key: "ssh",
        label: "远程 SSH",
        disabled: !remoteReady(row),
        onClick: () => void openRemoteTarget(row.id, "ssh", row.name),
      },
      {
        key: "web",
        label: "Web 管理",
        disabled: !remoteReady(row),
        onClick: () => void openRemoteTarget(row.id, "web", row.name),
      },
      {
        key: "flash",
        label: "刷码协助",
        disabled: !remoteReady(row),
        onClick: () => void openRemoteTarget(row.id, "flash", row.name),
      },
    ],
  });

  const allColumns: ColumnsType<ClientDeviceListItem> = [
    {
      key: "name",
      title: "设备名称",
      render: (_, row) => (
        <Link to={`/client-devices/${row.id}`}>
          <Typography.Text strong>{row.name}</Typography.Text>
        </Link>
      ),
    },
    {
      key: "group",
      title: "设备分组",
      render: (_, row) => {
        const names = row.groupIds
          .map((id) => groupById.get(id)?.name)
          .filter((name): name is string => Boolean(name));
        if (!names.length) {
          return <Typography.Text type="secondary">—</Typography.Text>;
        }
        return (
          <Space wrap size={4}>
            {names.map((name) => (
              <Tag key={name} color="geekblue">
                {name}
              </Tag>
            ))}
          </Space>
        );
      },
    },
    {
      key: "management",
      title: "管控状态",
      render: (_, row) => managementTag(row.managementState),
    },
    {
      key: "service",
      title: "业务状态",
      render: (_, row) => (
        <Space direction="vertical" size={2}>
          {serviceTag(row)}
          {row.serviceReason ? (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {SERVICE_REASON_LABEL[row.serviceReason] ?? row.serviceReason}
            </Typography.Text>
          ) : null}
        </Space>
      ),
    },
    {
      key: "line",
      title: "关联线路",
      render: (_, row) => <LineSummary row={row} lines={lines} />,
    },
    {
      key: "routing",
      title: "代理模式",
      render: (_, row) => (
        <Tag
          color={
            row.routingScheme === "global"
              ? "purple"
              : row.routingScheme === "direct"
                ? "default"
                : "blue"
          }
        >
          {ROUTING_SCHEME_LABEL[row.routingScheme] ?? row.routingScheme}
        </Tag>
      ),
    },
    {
      key: "agentVersion",
      title: "Agent 版本",
      render: (_, row) => row.agentVersion || "—",
    },
    {
      key: "firmwareCompat",
      title: "固件兼容",
      render: (_, row) => {
        const c = row.firmwareCompat;
        if (c === "ok") return <Tag color="green">兼容</Tag>;
        if (c === "too_old")
          return (
            <Tag color="red">版本过低（要求 ≥ {row.minFirmwareVersion || "?"}）</Tag>
          );
        return <Tag>未知</Tag>;
      },
    },
    {
      key: "lastSeen",
      title: "最后在线",
      render: (_, row) =>
        row.lastSeenAt ? (
          <Space direction="vertical" size={0}>
            <span>{formatApiTime(row.lastSeenAt, "MM-DD HH:mm:ss")}</span>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {formatApiTimeFromNow(row.lastSeenAt)}
            </Typography.Text>
          </Space>
        ) : (
          "-"
        ),
    },
    {
      key: "actions",
      title: "操作",
      render: (_, row) => (
        <Space wrap>
          <Button
            size="small"
            icon={<EyeOutlined />}
            onClick={() => nav(`/client-devices/${row.id}`)}
          >
            详情
          </Button>
          {perms.canRemoteAccess && (
            <Dropdown menu={remoteMenu(row)} disabled={!remoteReady(row)}>
              <Button size="small">
                远程 <DownOutlined />
              </Button>
            </Dropdown>
          )}
          {(perms.canDeleteStructural || isOperatorDeletableClient(row)) && (
            <Button
              size="small"
              danger
              icon={<DeleteOutlined />}
              onClick={() =>
                confirmHardRetire(row.name, () => deleteRow(row), {
                  codeCleared: row.codeCleared,
                  lineBound: !!row.lineId,
                  onForce: () => deleteRow(row, true),
                })
              }
            >
              硬退库
            </Button>
          )}
        </Space>
      ),
    },
  ];

  const columns = allColumns.filter((c) => visibleColumns.includes(String(c.key)));

  // 已退库弹窗表格列（带 key，用于按勾选显隐）
  const tombColumns: ColumnsType<TombstoneRow> = [
    { key: "formerName", title: "原名称", dataIndex: "formerName", render: (v: string | null) => v || "—" },
    { key: "deviceKey", title: "Device Key", dataIndex: "deviceKey", render: (v: string) => <Typography.Text code>{v}</Typography.Text> },
    { key: "lanMac", title: "MAC", dataIndex: "lanMac", render: (v: string | null) => v || "—" },
    { key: "retiredAt", title: "退库时间", dataIndex: "retiredAt", render: (v: string) => formatApiTime(v) },
    { key: "retiredBy", title: "操作人", dataIndex: "retiredBy", render: (v: string | null) => v || "—" },
    {
      key: "reclaimedStatus",
      title: "认领状态",
      render: (_, row) =>
        row.reclaimedAt ? (
          <Tag color="green">已认领</Tag>
        ) : (
          <Tag color="orange">未认领</Tag>
        ),
    },
    {
      key: "onlineStatus",
      title: "在线状态",
      render: (_, row) => {
        if (row.reclaimedAt) return <Typography.Text type="secondary">—</Typography.Text>;
        return (
          <Space direction="vertical" size={0}>
            {row.online ? <Tag color="green">在线</Tag> : <Tag color="default">离线</Tag>}
            {row.lastSeenAt ? (
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                {formatApiTimeFromNow(row.lastSeenAt)}
              </Typography.Text>
            ) : null}
          </Space>
        );
      },
    },
    {
      key: "actions",
      title: "操作",
      render: (_, row) => {
        const canDel = tombCanDelete(row);
        const reason = tombDeleteDisabledReason(row);
        const delBtn = (
          <Button type="link" danger disabled={!canDel} onClick={() => purgeTombs([row.id])}>
            删除
          </Button>
        );
        return (
          <Space>
            {writable && !row.reclaimedAt ? (
              <Button type="link" onClick={() => void reclaim(row.deviceKey)}>
                重新认领
              </Button>
            ) : null}
            {perms.canDeleteStructural
              ? reason
                ? <Tooltip title={reason}>{delBtn}</Tooltip>
                : delBtn
              : null}
          </Space>
        );
      },
    },
  ];
  const visibleTombColumns = tombColumns.filter((c) => tombVisibleColumns.includes(String(c.key)));

  return (
    <div>
      <div className="gfc-content-header" style={{ display: "flex", justifyContent: "space-between" }}>
        <Typography.Title level={4} style={{ margin: 0 }}>
          客户端管理
        </Typography.Title>
        <Space>
          {writable ? (
            <Button
              onClick={() => {
                setTombOpen(true);
                void loadTombs();
              }}
            >
              已退库
            </Button>
          ) : null}
          <Button icon={<ReloadOutlined />} onClick={() => void load()}>
            立即刷新状态
          </Button>
        </Space>
      </div>

      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        message="列表展示设备管控与业务状态。更换线路、编辑名称、软恢复出厂请进入设备详情。硬退库须先软恢复；同 MAC 重新入库请在「已退库」认领。"
      />

      <div style={{ marginBottom: 12, color: "#64748b", fontSize: 13 }}>
        上次刷新：{lastRefresh.format("HH:mm:ss")} | 共 {scopedItems.length} 台设备
        {groupFilter != null ? "（已按分组筛选）" : ""}
      </div>

      <Tabs
        className="client-device-tabs"
        activeKey={activeTab}
        onChange={(key) => setActiveTab(key as DeviceTab)}
        items={[
          { key: "all", label: `全部 (${counts.all})` },
          { key: "attention", label: `需关注 (${counts.attention})` },
          { key: "active", label: `在线 · 业务正常 (${counts.active})` },
          { key: "suspended", label: `在线 · 业务关停 (${counts.suspended})` },
        ]}
      />

      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 12, marginBottom: 8 }}>
        <Space wrap>
          <ColumnSettings
            columns={COLUMN_OPTIONS.map((c) => ({ key: c.key, label: c.label }))}
            value={visibleColumns}
            onChange={updateVisibleColumns}
            onReset={() => updateVisibleColumns([...DEFAULT_VISIBLE_COLUMNS])}
          />
          <Input.Search
            allowClear
            placeholder="搜索名称 / Device Key / MAC"
            style={{ width: 280 }}
            value={queryDraft}
            onChange={(e) => setQueryDraft(e.target.value)}
          />
          <Select
            allowClear
            placeholder="全部分组"
            style={{ width: 200 }}
            value={groupFilter ?? undefined}
            onChange={(value) => setGroupFilter(value ?? null)}
            options={groups.map((g) => ({ value: g.id, label: g.name }))}
          />
        </Space>
      </div>

      <Table
        rowKey="id"
        loading={loading}
        dataSource={visibleItems}
        pagination={{ pageSize: 50 }}
        locale={{
          emptyText: (
            <>
              暂无设备，请在线路详情页复制{" "}
              <Link to="/lines">线路码</Link> 刷入客户端盒子。
            </>
          ),
        }}
        columns={columns}
      />

      <Modal
        title="已退库设备"
        open={tombOpen}
        onCancel={() => setTombOpen(false)}
        footer={null}
        width={860}
      >
        <Space wrap style={{ marginBottom: 12 }}>
          <Input.Search
            allowClear
            placeholder="搜索 Device Key / 名称 / MAC"
            style={{ width: 260 }}
            value={tombSearch}
            onChange={(e) => setTombSearch(e.target.value)}
            onSearch={(v) => void loadTombs({ search: v })}
          />
          <Space.Compact>
            {([
              { key: "unclaimed", label: "未认领" },
              { key: "reclaimed", label: "已认领" },
              { key: "all", label: "全部" },
            ] as const).map((opt) => (
              <Button
                key={opt.key}
                type={tombOnlyReclaimed === opt.key ? "primary" : "default"}
                onClick={() => {
                  setTombOnlyReclaimed(opt.key);
                  void loadTombs({ onlyReclaimed: opt.key });
                }}
              >
                {opt.label}
              </Button>
            ))}
          </Space.Compact>
          <Space.Compact>
            {([
              { key: "all", label: "全部" },
              { key: "online", label: "在线" },
              { key: "offline", label: "离线" },
            ] as const).map((opt) => {
              const cnt =
                opt.key === "all"
                  ? tombs.length
                  : tombs.filter((t) => (opt.key === "online" ? t.online : !t.online)).length;
              return (
                <Button
                  key={opt.key}
                  type={tombOnlineFilter === opt.key ? "primary" : "default"}
                  onClick={() => setTombOnlineFilter(opt.key)}
                >
                  {opt.label} ({cnt})
                </Button>
              );
            })}
          </Space.Compact>
          <ColumnSettings
            columns={TOMB_COLUMN_OPTIONS.map((c) => ({ key: c.key, label: c.label }))}
            value={tombVisibleColumns}
            onChange={updateTombVisibleColumns}
            onReset={() => updateTombVisibleColumns([...TOMB_DEFAULT_VISIBLE_COLUMNS])}
          />
          {perms.canDeleteStructural ? (
            <Tooltip
              title={
                tombSelected.some((id) => {
                  const r = tombs.find((t) => t.id === id);
                  return !!r && !tombCanDelete(r);
                })
                  ? "所选包含离线且未达删除条件的设备"
                  : undefined
              }
            >
              <Button
                danger
                disabled={
                  !tombSelected.length ||
                  tombSelected.some((id) => {
                    const r = tombs.find((t) => t.id === id);
                    return !!r && !tombCanDelete(r);
                  })
                }
                icon={<DeleteOutlined />}
                onClick={() => purgeTombs(tombSelected)}
              >
                删除所选 {tombSelected.length ? `(${tombSelected.length})` : ""}
              </Button>
            </Tooltip>
          ) : null}
        </Space>
        <Table
          rowKey="id"
          loading={tombLoading}
          dataSource={filteredTombs}
          scroll={{ x: "max-content" }}
          pagination={{ pageSize: 20, showSizeChanger: false }}
          rowSelection={
            perms.canDeleteStructural
              ? {
                  selectedRowKeys: tombSelected,
                  onChange: (keys) => setTombSelected(keys as number[]),
                }
              : undefined
          }
          locale={{ emptyText: "暂无已退库设备" }}
          columns={visibleTombColumns}
        />
      </Modal>
    </div>
  );
}
