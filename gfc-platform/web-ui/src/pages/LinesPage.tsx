import {
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
  message,
} from "antd";
import { PlusOutlined, EyeOutlined } from "@ant-design/icons";
import { useCallback, useEffect, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { formatApiTime } from "../utils/datetime";
import { apiGet, apiPatch, apiPost } from "../api/client";
import { confirmLineEnableChange } from "../utils/lineEnableConfirm";
import {
  mapLineItem,
  mapNode,
  nodeOptionLabel,
  type LineListItem,
  type NodeRow,
  type SocksProfile,
} from "../types";
import { mapSocks } from "../types";
import { getUser } from "../api/auth";
import { canWrite } from "../utils/permissions";
import { SocksProfileSelect } from "../components/SocksProfileSelect";
import { ColumnSettings } from "../components/ColumnSettings";
import { TransportSwitchModal } from "../components/TransportSwitchModal";
import {
  isBoxInitiated,
  transportAgreement,
  transportShortLabel,
} from "../utils/transport";

const LABEL_PRESETS = ["直播", "电商", "VIP", "测试", "临时"];

const COLUMN_STORAGE_KEY = "gfc_lines_visible_columns";

// 可选的展示列：默认只保留运维高频项，其余按需勾选，避免表格过于纷杂。
const OPTIONAL_COLUMNS = [
  { key: "lineType", label: "类型" },
  { key: "nodeName", label: "节点" },
  { key: "country", label: "国家" },
  { key: "bandwidthMbps", label: "带宽" },
  { key: "transport", label: "传输" },
  { key: "tunnelState", label: "隧道" },
  { key: "clientDeviceName", label: "客户端" },
  { key: "labels", label: "标签" },
  { key: "remark", label: "备注" },
  { key: "isEnabled", label: "启用" },
  { key: "createdAt", label: "创建时间" },
] as const;

const DEFAULT_VISIBLE_COLUMNS = ["lineType", "nodeName", "transport", "tunnelState", "clientDeviceName", "labels", "isEnabled"];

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

const LINE_TYPE_META: Record<string, { label: string; color: string; hint: string }> = {
  client: { label: "盒子线路", color: "blue", hint: "GFC 盒子通过线路码激活接入" },
  forward: { label: "骨干源 IP", color: "orange", hint: "VyOS/骨干按源 IP 段匹配接入" },
};

// 隧道健康：后端按节点侧 AWG 握手 / 客户端 egress 上报综合判定。
const TUNNEL_STATE_META: Record<string, { label: string; color: string }> = {
  healthy: { label: "隧道正常", color: "green" },
  degraded: { label: "隧道异常", color: "orange" },
  critical: { label: "隧道不通", color: "red" },
  unknown: { label: "—", color: "default" },
};

export function LinesPage() {
  const nav = useNavigate();
  const [items, setItems] = useState<LineListItem[]>([]);
  const [total, setTotal] = useState(0);
  const [nodes, setNodes] = useState<NodeRow[]>([]);
  const [socks, setSocks] = useState<SocksProfile[]>([]);
  const [countries, setCountries] = useState<string[]>([]);
  const [loading, setLoading] = useState(false);
  const [visibleColumns, setVisibleColumns] = useState<string[]>(loadVisibleColumns);
  const [modalOpen, setModalOpen] = useState(false);
  const [switchLine, setSwitchLine] = useState<LineListItem | null>(null);
  const [form] = Form.useForm();
  const transportValue = Form.useWatch("transport", form);
  const lineTypeValue = Form.useWatch("lineType", form);
  const writable = canWrite(getUser());
  const openvpnNodes = nodes.filter((n) => n.connectMode === "openvpn");

  const [filters, setFilters] = useState({
    nodeId: undefined as number | undefined,
    country: undefined as string | undefined,
    status: undefined as string | undefined,
    enabled: undefined as string | undefined,
    bandwidthMbps: undefined as number | undefined,
    lineType: undefined as string | undefined,
    search: "",
    page: 1,
    pageSize: 50,
  });

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const q = new URLSearchParams();
      if (filters.nodeId) q.set("node_id", String(filters.nodeId));
      if (filters.country) q.set("country", filters.country);
      if (filters.enabled === "enabled") q.set("is_enabled", "true");
      if (filters.enabled === "disabled") q.set("is_enabled", "false");
      if (filters.bandwidthMbps) q.set("bandwidth_mbps", String(filters.bandwidthMbps));
      if (filters.lineType) q.set("line_type", filters.lineType);
      if (filters.search) q.set("search", filters.search);
      q.set("page", String(filters.page));
      q.set("page_size", String(filters.pageSize));

      const res = await apiGet<{ total: number; items: Record<string, unknown>[] }>(
        `/admin/lines?${q}`
      );
      setTotal(res.total);
      setItems(res.items.map(mapLineItem));
      const rawNodes = await apiGet<Record<string, unknown>[]>("/admin/nodes");
      setNodes(rawNodes.map(mapNode));
      const s = await apiGet<Record<string, unknown>[]>("/admin/socks");
      setSocks(s.map(mapSocks));
      setCountries(await apiGet<string[]>("/admin/meta/countries"));
    } catch (e) {
      message.error(String(e));
    } finally {
      setLoading(false);
    }
  }, [filters]);

  useEffect(() => {
    void load();
  }, [load]);

  const onCreate = async () => {
    const v = await form.validateFields();
    try {
      const created = await apiPost<Record<string, unknown>>("/admin/lines", {
        name: v.name,
        line_type: v.lineType || "client",
        transport: v.transport || "reality",
        source_cidrs: v.sourceCidrs
          ? (v.sourceCidrs as string).split(",").map((s) => s.trim()).filter(Boolean)
          : [],
        node_id: v.nodeId,
        socks_profile_id: v.socksProfileId ?? null,
        country: v.country,
        bandwidth_mbps: v.bandwidthMbps,
        labels: v.labels || [],
        remark: v.remark,
        created_by: localStorage.getItem("gfc_user") || "admin",
      });
      message.success("线路已创建");
      setModalOpen(false);
      form.resetFields();
      const newId = created.id as number | undefined;
      if (newId) {
        nav(`/lines/${newId}`);
      } else {
        void load();
      }
    } catch (e) {
      message.error(String(e));
    }
  };

  const updateVisibleColumns = (keys: string[]) => {
    setVisibleColumns(keys);
    try {
      localStorage.setItem(COLUMN_STORAGE_KEY, JSON.stringify(keys));
    } catch {
      /* 隐私模式下忽略存储失败 */
    }
  };

  return (
    <div>
      <div className="gfc-content-header" style={{ display: "flex", justifyContent: "space-between" }}>
        <Typography.Title level={4} style={{ margin: 0 }}>
          代理线路
        </Typography.Title>
        {writable && (
        <Button
          type="primary"
          icon={<PlusOutlined />}
          onClick={() => {
            setModalOpen(true);
            void load();
          }}
        >
          添加线路
        </Button>
        )}
      </div>

      <div className="gfc-filter-bar">
        <Space wrap>
          <ColumnSettings
            columns={OPTIONAL_COLUMNS.map((c) => ({ key: c.key, label: c.label }))}
            value={visibleColumns}
            onChange={updateVisibleColumns}
            onReset={() => updateVisibleColumns([...DEFAULT_VISIBLE_COLUMNS])}
          />
          <Select
            placeholder="节点"
            allowClear
            style={{ width: 160 }}
            options={[
              { label: "全部节点", value: undefined },
              ...nodes.map((n) => ({ label: nodeOptionLabel(n), value: n.id })),
            ]}
            value={filters.nodeId}
            onChange={(v) => setFilters((f) => ({ ...f, nodeId: v, page: 1 }))}
          />
          <Select
            placeholder="国家/地区"
            allowClear
            style={{ width: 140 }}
            options={[{ label: "全部国家", value: undefined }, ...countries.map((c) => ({ label: c, value: c }))]}
            value={filters.country}
            onChange={(v) => setFilters((f) => ({ ...f, country: v, page: 1 }))}
          />
          <Select
            placeholder="启用状态"
            allowClear
            style={{ width: 120 }}
            options={[
              { label: "已启用", value: "enabled" },
              { label: "已禁用", value: "disabled" },
            ]}
            value={filters.enabled}
            onChange={(v) => setFilters((f) => ({ ...f, enabled: v, page: 1 }))}
          />
          <Select
            placeholder="带宽等级"
            allowClear
            style={{ width: 120 }}
            options={[5, 10, 20, 50, 100].map((m) => ({ label: `${m}Mbps`, value: m }))}
            value={filters.bandwidthMbps}
            onChange={(v) => setFilters((f) => ({ ...f, bandwidthMbps: v, page: 1 }))}
          />
          <Select
            placeholder="线路类型"
            allowClear
            style={{ width: 150 }}
            options={[
              { label: "盒子线路", value: "client" },
              { label: "骨干源 IP 线路", value: "forward" },
            ]}
            value={filters.lineType}
            onChange={(v) => setFilters((f) => ({ ...f, lineType: v, page: 1 }))}
          />
          <Input.Search
            placeholder="TID / 名称 / 备注 / 标签"
            allowClear
            style={{ width: 220 }}
            onSearch={(v) => setFilters((f) => ({ ...f, search: v, page: 1 }))}
          />
          <Button type="primary" onClick={() => void load()}>
            筛选
          </Button>
        </Space>
        <div style={{ marginTop: 12, color: "#64748b", fontSize: 13 }}>
          共 {total} 条记录 | 客户端 Agent 轮询约 10 秒
        </div>
      </div>

      <Table
        rowKey="id"
        loading={loading}
        dataSource={items}
        pagination={{
          current: filters.page,
          pageSize: filters.pageSize,
          total,
          showSizeChanger: true,
          pageSizeOptions: ["20", "50", "100"],
          onChange: (page, pageSize) => setFilters((f) => ({ ...f, page, pageSize })),
        }}
        columns={[
          {
            key: "name",
            title: "线路",
            dataIndex: "name",
            render: (name: string, r: LineListItem) => (
              <Space direction="vertical" size={0}>
                <Link to={`/lines/${r.id}`}>
                  <Typography.Text strong>{name || r.tid}</Typography.Text>
                </Link>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {r.tid}
                </Typography.Text>
              </Space>
            ),
          },
          {
            key: "lineType",
            title: "类型",
            dataIndex: "lineType",
            width: 110,
            render: (t: string) => {
              const meta = LINE_TYPE_META[t] ?? LINE_TYPE_META.client;
              return <Tag color={meta.color}>{meta.label}</Tag>;
            },
          },
          { key: "nodeName", title: "节点", dataIndex: "nodeName" },
          { key: "country", title: "国家", dataIndex: "country" },
          {
            key: "bandwidthMbps",
            title: "带宽",
            dataIndex: "bandwidthMbps",
            render: (v: number) => <Tag color="purple">{v}Mbps</Tag>,
          },
          {
            key: "transport",
            title: "传输",
            dataIndex: "transport",
            render: (t: string, r: LineListItem) => {
              const agreement = transportAgreement(t, r.deviceEgressActual);
              const boxInitiated = isBoxInitiated(r);
              return (
                <Space direction="vertical" size={2}>
                  <Space size={4}>
                    <Tag color={t === "awg" ? "geekblue" : "default"}>
                      {transportShortLabel(t)}
                    </Tag>
                    {boxInitiated && <Tag color="purple">盒子发起</Tag>}
                  </Space>
                  {r.deviceEgressActual ? (
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      盒子: {r.deviceEgressActual}
                      {agreement === true
                        ? " ✓"
                        : agreement === false
                          ? " ✗ 不一致"
                          : ""}
                    </Typography.Text>
                  ) : null}
                  {t === "awg" && r.awgInnerIp ? (
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {r.awgInnerIp}
                    </Typography.Text>
                  ) : null}
                </Space>
              );
            },
          },
          {
            key: "tunnelState",
            title: "隧道",
            dataIndex: "healthStatus",
            width: 110,
            render: (v: string) => {
              const meta = TUNNEL_STATE_META[v] ?? TUNNEL_STATE_META.unknown;
              return <Tag color={meta.color}>{meta.label}</Tag>;
            },
          },
          {
            key: "clientDeviceName",
            title: "客户端",
            dataIndex: "clientDeviceName",
            render: (_name: string | null, r: LineListItem) => {
              if (r.clientDeviceId) {
                return (
                  <Link to={`/client-devices/${r.clientDeviceId}`}>
                    {r.clientDeviceName || `#${r.clientDeviceId}`}
                  </Link>
                );
              }
              // 主线路未绑定，但可能被某设备当作分流出口（secondary egress）独占占用，
              // 不能显示为「未绑定」误导管理员重复分配（device_egress.line_id 唯一）。
              if (r.egressDeviceId) {
                return (
                  <Tooltip title="该线路被设备用作分流出口，已被独占占用，不可再分配给其他设备">
                    <Tag color="orange">
                      出口占用：
                      <Link to={`/client-devices/${r.egressDeviceId}`}>
                        {r.egressDeviceName || `#${r.egressDeviceId}`}
                      </Link>
                    </Tag>
                  </Tooltip>
                );
              }
              return <Typography.Text type="secondary">未绑定</Typography.Text>;
            },
          },
          {
            key: "labels",
            title: "标签",
            dataIndex: "labels",
            width: 170,
            render: (labels: string[]) =>
              labels && labels.length > 0 ? (
                <Space size={4} wrap>
                  {labels.map((l) => (
                    <Tag key={l} color="cyan">
                      {l}
                    </Tag>
                  ))}
                </Space>
              ) : (
                <Typography.Text type="secondary">-</Typography.Text>
              ),
          },
          { key: "remark", title: "备注", dataIndex: "remark", ellipsis: true },
          {
            key: "isEnabled",
            title: "启用",
            dataIndex: "isEnabled",
            render: (v: boolean, r: LineListItem) => (
              <Switch
                checked={v}
                size="small"
                checkedChildren="开"
                unCheckedChildren="关"
                onChange={(checked) => {
                  confirmLineEnableChange(checked, r.tid, async () => {
                    await apiPatch(`/admin/lines/${r.id}?operator=${localStorage.getItem("gfc_user") || "admin"}`, {
                      is_enabled: checked,
                    });
                    message.success(checked ? "线路已启用" : "线路已禁用，绑定客户端将切换直连");
                    void load();
                  });
                }}
              />
            ),
          },
          {
            key: "createdAt",
            title: "创建时间",
            dataIndex: "createdAt",
            render: (v: string) => formatApiTime(v),
          },
          {
            key: "operation",
            title: "操作",
            width: 100,
            render: (_: unknown, r: LineListItem) => (
              <Space size={0}>
                {writable && r.lineType === "client" ? (
                  <Button
                    type="link"
                    size="small"
                    onClick={() => setSwitchLine(r)}
                    title={isBoxInitiated(r) ? "回退到平台选择" : "切换传输协议"}
                  >
                    切换
                  </Button>
                ) : null}
                <Button
                  type="link"
                  icon={<EyeOutlined />}
                  title="查看线路详情"
                  onClick={() => nav(`/lines/${r.id}`)}
                />
              </Space>
            ),
          },
        ].filter(
          (c) =>
            c.key === "name" ||
            c.key === "operation" ||
            visibleColumns.includes(String(c.key))
        )}
      />

      <Modal
        title="添加线路"
        open={modalOpen}
        onOk={() => void onCreate()}
        onCancel={() => setModalOpen(false)}
        width={560}
        destroyOnClose
      >
        <Form
          form={form}
          layout="vertical"
          initialValues={{ bandwidthMbps: 5, country: "", lineType: "client", transport: "reality" }}
        >
          <Form.Item name="lineType" label="线路类型" rules={[{ required: true }]}>
            <Select
              onChange={(v) => {
                // 骨干源 IP 线路只能走 Reality + OpenVPN 接入节点
                if (v === "forward") {
                  form.setFieldValue("transport", "reality");
                  const current = form.getFieldValue("nodeId");
                  if (!openvpnNodes.some((n) => n.id === current)) {
                    form.setFieldValue("nodeId", undefined);
                  }
                }
              }}
              options={[
                { label: "盒子线路（GFC 盒子接入）", value: "client" },
                {
                  label: "骨干源 IP 线路（VyOS 路由接入）",
                  value: "forward",
                  disabled: transportValue === "awg",
                },
              ]}
            />
          </Form.Item>
          <Form.Item
            name="transport"
            label="传输方式"
            rules={[{ required: true }]}
            extra="默认走 Reality / VLESS；AWG 隧道用于抗 UDP 封锁场景。创建 AWG 时会为线路分配一个隧道内层 /32。"
          >
            <Select
              disabled={lineTypeValue === "forward"}
              onChange={(v) => {
                if (v === "awg") form.setFieldValue("lineType", "client");
              }}
              options={[
                { label: "Reality / VLESS（默认）", value: "reality" },
                { label: "AWG 隧道（抗 UDP 封锁）", value: "awg" },
              ]}
            />
          </Form.Item>
          <Form.Item
            name="name"
            label="线路名称（可选）"
            extra="仅作显示名称，创建后可修改；TID 由平台自动生成且不可变"
          >
            <Input placeholder="例如 JP-Tokyo-Live-01" maxLength={48} allowClear />
          </Form.Item>
          <Form.Item noStyle shouldUpdate={(p, c) => p.lineType !== c.lineType}>
            {({ getFieldValue }) =>
              getFieldValue("lineType") === "forward" ? (
                <Form.Item name="sourceCidrs" label="源 IP 段（逗号分隔）" rules={[{ required: true }]}>
                  <Input placeholder="10.1.0.0/24,10.1.1.0/24" />
                </Form.Item>
              ) : null
            }
          </Form.Item>
          <Form.Item
            name="nodeId"
            label="绑定节点"
            rules={[{ required: true }]}
            extra={
              lineTypeValue === "forward"
                ? "仅可选择 OpenVPN 接入骨干的节点；以太网直通节点没有骨干链路，无法承接骨干源 IP 流量"
                : undefined
            }
          >
            <Select
              disabled={lineTypeValue === "forward" && openvpnNodes.length === 0}
              placeholder={
                lineTypeValue === "forward" && openvpnNodes.length === 0
                  ? "当前没有 OpenVPN 接入的节点"
                  : "选择节点"
              }
              options={(lineTypeValue === "forward" ? openvpnNodes : nodes).map((n) => ({
                label: nodeOptionLabel(n),
                value: n.id,
              }))}
            />
          </Form.Item>
          <Form.Item
            name="socksProfileId"
            label={
              lineTypeValue === "forward"
                ? "绑定 SOCKS（骨干源 IP 线路必填）"
                : "绑定 SOCKS（留空则走节点本地出口）"
            }
          >
            <SocksProfileSelect profiles={socks} />
          </Form.Item>
          <Form.Item
            name="labels"
            label="标签（可选）"
            extra="用于列表筛选与备注，最多 20 个；可直接输入新标签"
          >
            <Select
              mode="tags"
              tokenSeparators={[",", "，"]}
              placeholder="如：直播 / 电商 / VIP"
              options={LABEL_PRESETS.map((l) => ({ label: l, value: l }))}
            />
          </Form.Item>
          <Form.Item name="country" label="国家/地区">
            <Input placeholder="马来西亚" />
          </Form.Item>
          <Form.Item name="bandwidthMbps" label="带宽 (Mbps)">
            <InputNumber min={1} max={1000} style={{ width: "100%" }} />
          </Form.Item>
          <Form.Item name="remark" label="运营备注">
            <Input.TextArea rows={2} placeholder="客户、业务、工单号等说明" />
          </Form.Item>
        </Form>
      </Modal>

      <TransportSwitchModal
        open={!!switchLine}
        lineId={switchLine?.id ?? null}
        currentTransport={switchLine?.transport ?? "reality"}
        tid={switchLine?.tid ?? ""}
        onCancel={() => setSwitchLine(null)}
        onSwitched={() => {
          setSwitchLine(null);
          void load();
        }}
      />
    </div>
  );
}
