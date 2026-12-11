import {
  AutoComplete,
  Button,
  Form,
  Input,
  Modal,
  Space,
  Statistic,
  Table,
  Tag,
  Typography,
  message,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import {
  CopyOutlined,
  EyeInvisibleOutlined,
  EyeOutlined,
  PlusOutlined,
  ThunderboltOutlined,
} from "@ant-design/icons";
import { useEffect, useMemo, useState } from "react";
import { formatApiTime } from "../utils/datetime";
import { apiDelete, apiGet, apiPatch, apiPost } from "../api/client";
import { confirmDeleteSocks } from "../utils/dangerousConfirm";
import { mapSocks, type SocksProfile } from "../types";
import { formatSocksAddress } from "../utils/socksAddress";
import { copyToClipboard } from "../utils/clipboard";
import { ColumnSettings } from "../components/ColumnSettings";
import { getUser } from "../api/auth";
import { canWrite, permissionsFromUser } from "../utils/permissions";

const COLUMN_STORAGE_KEY = "gfc_proxies_visible_columns";

// 地址列为固定首列，其余列可通过左上角齿轮按需勾选。
const OPTIONAL_COLUMNS = [
  { key: "id", label: "#" },
  { key: "name", label: "标签" },
  { key: "country", label: "国家" },
  { key: "channel", label: "渠道" },
  { key: "status", label: "状态" },
  { key: "lineBindingCount", label: "绑定线路" },
  { key: "exitIp", label: "出口 IP" },
  { key: "lastProbe", label: "最近检测" },
  { key: "remark", label: "备注" },
  { key: "createdAt", label: "创建时间" },
] as const;

const DEFAULT_VISIBLE_COLUMNS = [
  "name",
  "country",
  "channel",
  "status",
  "lineBindingCount",
  "exitIp",
  "lastProbe",
];

function loadVisibleColumns(): string[] {
  try {
    const raw = localStorage.getItem(COLUMN_STORAGE_KEY);
    if (!raw) return DEFAULT_VISIBLE_COLUMNS;
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return DEFAULT_VISIBLE_COLUMNS;
    return parsed.filter(
      (k): k is string => typeof k === "string" && OPTIONAL_COLUMNS.some((c) => c.key === k)
    );
  } catch {
    return DEFAULT_VISIBLE_COLUMNS;
  }
}

function fullAddress(r: SocksProfile): string {
  return r.addressDisplay || formatSocksAddress(r.host, r.port, r.username, r.password);
}

/** 默认隐藏密码，避免列表直接暴露凭据。 */
function maskedAddress(r: SocksProfile): string {
  if (r.username) return `${r.username}:***@${r.host}:${r.port}`;
  return `${r.host}:${r.port}`;
}

function statusTag(r: SocksProfile) {
  if (!r.lastProbeAt) return <Tag>未检测</Tag>;
  return r.isHealthy ? <Tag color="green">在线</Tag> : <Tag color="red">离线</Tag>;
}

type StatusFilter = "healthy" | "unhealthy" | undefined;

export function ProxiesPage() {
  const [rows, setRows] = useState<SocksProfile[]>([]);
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<SocksProfile | null>(null);
  const [visibleColumns, setVisibleColumns] = useState<string[]>(loadVisibleColumns);
  const [search, setSearch] = useState("");
  const [statusFilter, setStatusFilter] = useState<StatusFilter>(undefined);
  const [revealedIds, setRevealedIds] = useState<number[]>([]);
  const [probingAll, setProbingAll] = useState(false);
  const [form] = Form.useForm();
  const perms = permissionsFromUser(getUser());
  const writable = canWrite(getUser());

  const updateVisibleColumns = (keys: string[]) => {
    setVisibleColumns(keys);
    try {
      localStorage.setItem(COLUMN_STORAGE_KEY, JSON.stringify(keys));
    } catch {
      /* 隐私模式下忽略存储失败 */
    }
  };

  const load = async () => {
    const s = await apiGet<Record<string, unknown>[]>("/admin/socks");
    setRows(s.map(mapSocks));
  };

  useEffect(() => {
    void load().catch((e) => message.error(String(e)));
  }, []);

  const stats = useMemo(() => {
    const online = rows.filter((r) => r.isHealthy).length;
    return { total: rows.length, online, offline: rows.length - online };
  }, [rows]);

  const filteredRows = useMemo(() => {
    const q = search.trim().toLowerCase();
    return rows.filter((r) => {
      if (statusFilter === "healthy" && !r.isHealthy) return false;
      if (statusFilter === "unhealthy" && r.isHealthy) return false;
      if (!q) return true;
      const hay = `${r.name} ${r.country ?? ""} ${r.channel ?? ""} ${r.host} ${r.lastExitIp ?? ""}`;
      return hay.toLowerCase().includes(q);
    });
  }, [rows, search, statusFilter]);

  const countryOptions = useMemo(
    () =>
      Array.from(new Set(rows.map((r) => r.country).filter(Boolean) as string[])).map((v) => ({
        value: v,
      })),
    [rows]
  );
  const channelOptions = useMemo(
    () =>
      Array.from(new Set(rows.map((r) => r.channel).filter(Boolean) as string[])).map((v) => ({
        value: v,
      })),
    [rows]
  );

  const toggleReveal = (id: number) => {
    setRevealedIds((ids) => (ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id]));
  };

  const probeOne = async (r: SocksProfile) => {
    try {
      const res = await apiPost<{ ok: boolean; detail: string; latency_ms: number | null }>(
        `/admin/socks/${r.id}/probe`,
        {}
      );
      const ms = res.latency_ms != null ? ` · ${res.latency_ms}ms` : "";
      message[res.ok ? "success" : "error"](
        res.ok ? `在线：${res.detail}${ms}` : `离线：${res.detail}`
      );
      await load();
    } catch (e) {
      message.error(String(e));
    }
  };

  const probeAll = async () => {
    setProbingAll(true);
    try {
      const res = await apiPost<{ total: number; online: number; offline: number }>(
        "/admin/socks/probe-all",
        {}
      );
      message[res.offline > 0 ? "warning" : "success"](
        `检测完成：在线 ${res.online} / 离线 ${res.offline}`
      );
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setProbingAll(false);
    }
  };

  const submit = async () => {
    const v = await form.validateFields();
    try {
      const common = {
        name: v.name as string,
        country: (v.country as string) || null,
        channel: (v.channel as string) || null,
        remark: (v.remark as string) || null,
      };
      if (editing) {
        const body: Record<string, unknown> = { ...common };
        if (v.address) body.address = v.address;
        await apiPatch(`/admin/socks/${editing.id}`, body);
        message.success("已更新");
      } else {
        await apiPost("/admin/socks", {
          ...common,
          address: v.address as string,
        });
        message.success("已创建");
      }
      setOpen(false);
      setEditing(null);
      form.resetFields();
      await load();
    } catch (e) {
      message.error(String(e));
    }
  };

  const confirmDelete = (r: SocksProfile) => {
    const doDelete = async () => {
      await apiDelete(`/admin/socks/${r.id}`);
      message.success("已删除");
      await load();
    };
    if (r.lineBindingCount > 0) {
      Modal.confirm({
        title: `代理「${r.name}」已被 ${r.lineBindingCount} 条线路引用`,
        content: (
          <div>
            <p style={{ marginBottom: 8 }}>
              删除后这些线路将失去该出口，转发可能立即中断；已下发配置需等待客户端刷新。
            </p>
            <p style={{ margin: 0 }}>请确认已先将相关线路切换到其他代理。</p>
          </div>
        ),
        okText: "仍要删除",
        okButtonProps: { danger: true },
        cancelText: "取消",
        onOk: doDelete,
      });
      return;
    }
    confirmDeleteSocks(r.name || r.host, doDelete);
  };

  const allColumns = useMemo<Record<string, ColumnsType<SocksProfile>[number]>>(
    () => ({
      id: { title: "#", dataIndex: "id", width: 56 },
      name: { title: "标签", dataIndex: "name" },
      country: { title: "国家", dataIndex: "country", render: (v) => v || "-" },
      channel: { title: "渠道", dataIndex: "channel", render: (v) => v || "-" },
      status: {
        title: "状态",
        dataIndex: "isHealthy",
        render: (_, r) => statusTag(r),
      },
      lineBindingCount: {
        title: "绑定线路",
        dataIndex: "lineBindingCount",
        render: (v: number) => (v > 0 ? <Tag color="blue">{v} 条</Tag> : <Tag>未绑定</Tag>),
      },
      exitIp: {
        title: "出口 IP",
        dataIndex: "lastExitIp",
        render: (v: string | null) =>
          v ? (
            <Typography.Text code style={{ fontSize: 12 }}>
              {v}
            </Typography.Text>
          ) : (
            "-"
          ),
      },
      lastProbe: {
        title: "最近检测",
        dataIndex: "lastProbeAt",
        width: 150,
        render: (v: string | null, r) =>
          v ? (
            <Space direction="vertical" size={0}>
              <span style={{ fontSize: 12 }}>{formatApiTime(v, "MM-DD HH:mm:ss")}</span>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {r.lastProbeMs != null ? `${r.lastProbeMs} ms` : "-"}
              </Typography.Text>
            </Space>
          ) : (
            <Tag>未检测</Tag>
          ),
      },
      remark: { title: "备注", dataIndex: "remark", ellipsis: true },
      createdAt: {
        title: "创建时间",
        dataIndex: "createdAt",
        render: (v) => (v ? formatApiTime(v) : "-"),
      },
    }),
    []
  );

  const columns = useMemo<ColumnsType<SocksProfile>>(() => {
    const picked = OPTIONAL_COLUMNS.filter((c) => visibleColumns.includes(c.key)).map(
      (c) => allColumns[c.key]
    );
    return [
      {
        title: "地址",
        dataIndex: "addressDisplay",
        render: (_, r) => {
          const revealed = revealedIds.includes(r.id);
          return (
            <Space size={2}>
              <Typography.Text code style={{ wordBreak: "break-all" }}>
                {revealed ? fullAddress(r) : maskedAddress(r)}
              </Typography.Text>
              <Button
                type="text"
                size="small"
                title={revealed ? "隐藏密码" : "显示完整地址"}
                icon={revealed ? <EyeInvisibleOutlined /> : <EyeOutlined />}
                onClick={() => toggleReveal(r.id)}
              />
              <Button
                type="text"
                size="small"
                title="复制完整地址（含密码）"
                icon={<CopyOutlined />}
                onClick={() =>
                  void copyToClipboard(fullAddress(r))
                    .then(() => message.success("已复制完整地址"))
                    .catch((e) => message.error(String(e)))
                }
              />
            </Space>
          );
        },
      },
      ...picked,
      {
        title: "操作",
        render: (_, r) => (
          <>
            {writable && (
              <Button type="link" onClick={() => void probeOne(r)}>
                检测
              </Button>
            )}
            {writable && (
              <Button
                type="link"
                onClick={() => {
                  setEditing(r);
                  form.setFieldsValue({
                    name: r.name,
                    address: undefined,
                    country: r.country,
                    channel: r.channel,
                    remark: r.remark,
                  });
                  setOpen(true);
                }}
              >
                编辑
              </Button>
            )}
            {perms.canDeleteStructural && (
              <Button type="link" danger onClick={() => confirmDelete(r)}>
                删除
              </Button>
            )}
          </>
        ),
      },
    ];
  }, [visibleColumns, allColumns, revealedIds, writable, perms.canDeleteStructural]);

  return (
    <div>
      <div style={{ display: "flex", justifyContent: "space-between", marginBottom: 16 }}>
        <Typography.Title level={4} style={{ margin: 0 }}>
          Socks5 代理配置
        </Typography.Title>
        {writable && (
          <Space>
            <Button icon={<ThunderboltOutlined />} loading={probingAll} onClick={() => void probeAll()}>
              全部检测
            </Button>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing(null);
                form.resetFields();
                setOpen(true);
              }}
            >
              添加代理
            </Button>
          </Space>
        )}
      </div>

      <Space size="large" style={{ marginBottom: 16 }}>
        <div
          onClick={() => setStatusFilter(undefined)}
          style={{
            cursor: "pointer",
            padding: "4px 10px",
            borderRadius: 8,
            background: statusFilter === undefined ? "#e6f4ff" : undefined,
          }}
        >
          <Statistic title="总计" value={stats.total} />
        </div>
        <div
          onClick={() => setStatusFilter("healthy")}
          style={{
            cursor: "pointer",
            padding: "4px 10px",
            borderRadius: 8,
            background: statusFilter === "healthy" ? "#e6f4ff" : undefined,
          }}
        >
          <Statistic title="正常" value={stats.online} valueStyle={{ color: "#3f8600" }} />
        </div>
        <div
          onClick={() => setStatusFilter("unhealthy")}
          style={{
            cursor: "pointer",
            padding: "4px 10px",
            borderRadius: 8,
            background: statusFilter === "unhealthy" ? "#e6f4ff" : undefined,
          }}
        >
          <Statistic title="异常" value={stats.offline} valueStyle={{ color: "#cf1322" }} />
        </div>
      </Space>

      <div className="gfc-filter-bar">
        <Space wrap>
          <ColumnSettings
            columns={OPTIONAL_COLUMNS.map((c) => ({ key: c.key, label: c.label }))}
            value={visibleColumns}
            onChange={updateVisibleColumns}
            onReset={() => updateVisibleColumns([...DEFAULT_VISIBLE_COLUMNS])}
          />
          <Input.Search
            placeholder="标签 / 国家 / 渠道 / 主机 / 出口 IP"
            allowClear
            style={{ width: 260 }}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </Space>
      </div>

      <Table
        rowKey="id"
        dataSource={filteredRows}
        scroll={{ x: "max-content" }}
        columns={columns}
        locale={{
          emptyText:
            rows.length === 0 ? "暂无 Socks5 代理，点击右上角「添加代理」创建" : "没有匹配的代理",
        }}
      />

      <Modal
        title={editing ? "编辑 Socks5 代理" : "添加 Socks5 代理"}
        open={open}
        onOk={() => void submit()}
        onCancel={() => setOpen(false)}
        destroyOnClose
        width={560}
      >
        <Form form={form} layout="vertical">
          <Form.Item
            name="address"
            label="代理地址"
            rules={[{ required: !editing, message: "请填写代理地址" }]}
            extra={
              editing
                ? `留空保持当前地址不变（当前 ${maskedAddress(editing)}）；填写则整体替换为 username:password@IP:Port`
                : "格式: username:password@IP:Port（无认证: host:port）"
            }
          >
            <Input
              autoComplete="off"
              placeholder={
                editing ? "留空保持不变，填写则整体替换" : "username:password@103.129.196.241:9473"
              }
            />
          </Form.Item>
          <Form.Item name="name" label="标签" rules={[{ required: true }]}>
            <Input placeholder="如 momoproxy" />
          </Form.Item>
          <Form.Item name="country" label="国家">
            <AutoComplete options={countryOptions} placeholder="可选，如 马来西亚" allowClear>
              <Input />
            </AutoComplete>
          </Form.Item>
          <Form.Item name="channel" label="渠道">
            <AutoComplete options={channelOptions} placeholder="可选，如 上海-集萃" allowClear>
              <Input />
            </AutoComplete>
          </Form.Item>
          <Form.Item name="remark" label="备注">
            <Input.TextArea rows={2} />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
