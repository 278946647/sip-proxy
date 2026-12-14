import {
  Button,
  Card,
  Collapse,
  Descriptions,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Switch,
  Tag,
  Typography,
  message,
} from "antd";
import { ArrowLeftOutlined, EditOutlined } from "@ant-design/icons";
import { LineCodeField } from "../components/LineCodeField";
import { TrafficStatsPanel } from "../components/TrafficStatsPanel";
import { useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { formatApiTime, nowDisplay } from "../utils/datetime";
import { apiDelete, apiGet, apiPatch } from "../api/client";
import { confirmLineEnableChange } from "../utils/lineEnableConfirm";
import { confirmDeleteLine } from "../utils/dangerousConfirm";
import { mapLineDetail, type FlowStat, type LineDetail } from "../types";
import { getUser } from "../api/auth";
import { canWrite, permissionsFromUser } from "../utils/permissions";

const LABEL_PRESETS = ["直播", "电商", "VIP", "测试", "临时"];

const LINE_TYPE_META: Record<string, { label: string; color: string }> = {
  client: { label: "盒子线路", color: "blue" },
  forward: { label: "骨干源 IP", color: "orange" },
};

function mapFlowRows(flow: Record<string, unknown>[]) {
  return flow.map((x) => ({
    id: x.id as number,
    nodeId: x.node_id as number,
    lineId: x.line_id as number | null,
    windowStart: x.window_start as string,
    windowSeconds: x.window_seconds as number,
    bytesIn: x.bytes_in as number,
    bytesOut: x.bytes_out as number,
    activeConns: x.active_conns as number,
    iface: (x.iface as string) || null,
  }));
}

export function LineDetailPage() {
  const { id } = useParams();
  const nav = useNavigate();
  const [line, setLine] = useState<LineDetail | null>(null);
  const [form] = Form.useForm();
  const [saving, setSaving] = useState(false);
  const [bandwidthDraft, setBandwidthDraft] = useState<number | null>(null);
  const [bandwidthSaving, setBandwidthSaving] = useState(false);
  const [enableSaving, setEnableSaving] = useState(false);
  const [udpOverTcpSaving, setUdpOverTcpSaving] = useState(false);
  const [flowStats, setFlowStats] = useState<FlowStat[]>([]);
  const [flowUpdatedAt, setFlowUpdatedAt] = useState(nowDisplay().format("YYYY-MM-DD HH:mm:ss"));
  const [renameOpen, setRenameOpen] = useState(false);
  const [renameValue, setRenameValue] = useState("");
  const [renameSaving, setRenameSaving] = useState(false);
  const [dnsPrimary, setDnsPrimary] = useState("1.1.1.1");
  const [dnsSecondary, setDnsSecondary] = useState("");
  const [dnsMode, setDnsMode] = useState<"doh" | "plain">("doh");
  const [dnsFallback, setDnsFallback] = useState(true);
  const [dnsSaving, setDnsSaving] = useState(false);
  const perms = permissionsFromUser(getUser());

  const load = async () => {
    const raw = await apiGet<Record<string, unknown>>(`/admin/lines/${id}`);
    const d = mapLineDetail(raw);
    setLine(d);
    setBandwidthDraft(d.bandwidthMbps);
    setDnsPrimary(d.dnsIntlPrimary);
    setDnsSecondary(d.dnsIntlSecondary);
    setDnsMode(d.dnsIntlMode);
    setDnsFallback(d.dnsIntlFallback);
    form.setFieldsValue({
      remark: d.remark,
      labels: d.labels,
    });
    if (d.lineType === "client") {
      try {
        const flow = await apiGet<Record<string, unknown>[]>(`/admin/lines/${id}/flow-stats?hours=24`);
        setFlowStats(mapFlowRows(flow));
        setFlowUpdatedAt(nowDisplay().format("YYYY-MM-DD HH:mm:ss"));
      } catch (e) {
        console.warn("flow-stats load failed", e);
        setFlowStats([]);
      }
    } else {
      setFlowStats([]);
    }
  };

  const refreshFlowStats = async () => {
    if (!id) return;
    const flow = await apiGet<Record<string, unknown>[]>(`/admin/lines/${id}/flow-stats?hours=24`);
    setFlowStats(mapFlowRows(flow));
    setFlowUpdatedAt(nowDisplay().format("YYYY-MM-DD HH:mm:ss"));
  };

  useEffect(() => {
    setLine(null);
    void load().catch((e) => message.error(String(e)));
  }, [id]);

  // 只有盒子线路才有流量上报；骨干源 IP 线路不轮询 flow-stats。
  useEffect(() => {
    if (!id || line?.lineType !== "client") return;
    const timer = window.setInterval(() => {
      void refreshFlowStats().catch(() => undefined);
    }, 15_000);
    return () => window.clearInterval(timer);
  }, [id, line?.lineType]);

  const toggleEnabled = (checked: boolean) => {
    if (!id || !line) return;
    confirmLineEnableChange(checked, line.tid, async () => {
      setEnableSaving(true);
      try {
        await apiPatch(`/admin/lines/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}`, {
          is_enabled: checked,
        });
        message.success(checked ? "线路已启用，客户端将在下次拉取配置后恢复代理" : "线路已禁用，客户端将切换为直连模式");
        await load();
      } catch (e) {
        message.error(String(e));
      } finally {
        setEnableSaving(false);
      }
    });
  };

  const saveDns = async () => {
    if (!id) return;
    setDnsSaving(true);
    try {
      await apiPatch(`/admin/lines/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}`, {
        dns_intl_primary: dnsPrimary.trim() || "1.1.1.1",
        dns_intl_secondary: dnsSecondary.trim(),
        dns_intl_mode: dnsMode,
        dns_intl_fallback: dnsFallback,
      });
      message.success("国际 DNS 已保存，盒子与转发节点将在下次拉取配置后生效");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setDnsSaving(false);
    }
  };

  const toggleSocksUdpOverTcp = async (checked: boolean) => {
    if (!id) return;
    setUdpOverTcpSaving(true);
    try {
      await apiPatch(`/admin/lines/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}`, {
        socks_udp_over_tcp: checked,
      });
      message.success(
        checked
          ? "已启用 UDP over TCP，适用于不支持 UDP 穿透的 SOCKS 节点"
          : "已关闭 UDP over TCP，将使用 SOCKS 原生 UDP（适用于 L2TP/IPsec 等 VPN 场景）"
      );
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setUdpOverTcpSaving(false);
    }
  };

  const saveBandwidth = async () => {
    if (!id || bandwidthDraft == null) return;
    const mbps = Math.floor(bandwidthDraft);
    if (!Number.isFinite(mbps) || mbps < 1) {
      message.error("带宽须为正整数 (Mbps)");
      return;
    }
    setBandwidthSaving(true);
    try {
      await apiPatch(`/admin/lines/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}`, {
        bandwidth_mbps: mbps,
      });
      message.success("带宽已保存，客户端将在下次拉取配置后自动生效");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setBandwidthSaving(false);
    }
  };

  const saveMeta = async () => {
    const v = await form.validateFields();
    setSaving(true);
    try {
      await apiPatch(`/admin/lines/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}`, {
        remark: v.remark,
        labels: v.labels || [],
      });
      message.success("备注与标签已保存");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setSaving(false);
    }
  };

  const saveName = async () => {
    const name = renameValue.trim();
    if (!name) {
      message.error("请输入线路名称");
      return;
    }
    setRenameSaving(true);
    try {
      await apiPatch(`/admin/lines/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}`, {
        name,
      });
      message.success("线路名称已更新，节点/盒子将在下次拉取配置后显示新名称");
      setRenameOpen(false);
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setRenameSaving(false);
    }
  };

  if (!line) return null;

  const typeMeta = LINE_TYPE_META[line.lineType] ?? LINE_TYPE_META.client;
  const socksUri =
    line.socksHost && line.socksPort
      ? line.socksUsername && line.socksPassword
        ? `${line.socksUsername}:${line.socksPassword}@${line.socksHost}:${line.socksPort}`
        : `${line.socksHost}:${line.socksPort}`
      : "节点本地网络出局（未绑定 SOCKS）";

  return (
    <div>
      <div
        style={{
          display: "flex",
          justifyContent: "space-between",
          alignItems: "flex-start",
          gap: 12,
          flexWrap: "wrap",
          marginBottom: 16,
        }}
      >
        <Space direction="vertical" size={8}>
          <Button icon={<ArrowLeftOutlined />} onClick={() => nav("/lines")}>
            返回列表
          </Button>
          <Space wrap align="center">
            <Typography.Title level={4} style={{ margin: 0 }}>
              {line.name || line.tid}
            </Typography.Title>
            <Tag>{line.tid}</Tag>
            <Tag color={typeMeta.color}>{typeMeta.label}</Tag>
            <Tag color={line.transport === "awg" ? "geekblue" : "default"}>
              {line.transport === "awg" ? "AWG" : "Reality"}
            </Tag>
            <Tag color={line.isEnabled ? "green" : "default"}>
              {line.isEnabled ? "已启用" : "已停用"}
            </Tag>
          </Space>
        </Space>
        <Space>
          {canWrite(getUser()) && (
            <Button
              icon={<EditOutlined />}
              onClick={() => {
                setRenameValue(line.name || "");
                setRenameOpen(true);
              }}
            >
              编辑名称
            </Button>
          )}
          {perms.canDeleteStructural && (
            <Button
              danger
              onClick={() =>
                confirmDeleteLine(
                  line.tid,
                  async () => {
                    await apiDelete(`/admin/lines/${line.id}`);
                    message.success("已删除");
                    nav("/lines");
                  },
                  { boundDeviceName: line.clientDeviceName }
                )
              }
            >
              删除线路
            </Button>
          )}
        </Space>
      </div>

      <Card title="运行状态" size="small" style={{ marginBottom: 16 }}>
        <Descriptions column={{ xs: 1, sm: 1, md: 2, xl: 3 }} size="small">
          <Descriptions.Item label="启用状态">
            <Space>
              <Switch
                checked={line.isEnabled}
                loading={enableSaving}
                checkedChildren="启用"
                unCheckedChildren="禁用"
                onChange={(checked) => toggleEnabled(checked)}
              />
              <Typography.Text type="secondary">
                {line.isEnabled ? "代理可用" : "已停用代理"}
              </Typography.Text>
            </Space>
          </Descriptions.Item>
          <Descriptions.Item label="线路类型">
            <Tag color={typeMeta.color}>{typeMeta.label}</Tag>
          </Descriptions.Item>
          <Descriptions.Item label="转发节点">{line.nodeName}</Descriptions.Item>
          {line.lineType === "client" ? (
            <Descriptions.Item label="绑定客户端">
              {line.clientDeviceId ? (
                <Link to={`/client-devices/${line.clientDeviceId}`}>
                  {line.clientDeviceName || `#${line.clientDeviceId}`}
                </Link>
              ) : (
                "未绑定"
              )}
            </Descriptions.Item>
          ) : (
            <Descriptions.Item label="源 IP 段">{line.sourceCidrs.join(", ") || "-"}</Descriptions.Item>
          )}
          <Descriptions.Item label="传输方式">
            <Space size={4}>
              <Tag color={line.transport === "awg" ? "geekblue" : "default"}>
                {line.transport === "awg" ? "AWG" : "Reality / VLESS"}
              </Tag>
              {line.transport === "awg" && line.awgInnerIp ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {line.awgInnerIp}
                </Typography.Text>
              ) : null}
            </Space>
          </Descriptions.Item>
          <Descriptions.Item label="带宽">
            <Space>
              <InputNumber
                min={1}
                max={10000}
                precision={0}
                value={bandwidthDraft ?? line.bandwidthMbps}
                onChange={(v) => setBandwidthDraft(v == null ? null : Math.floor(v))}
                addonAfter="Mbps"
                style={{ width: 150 }}
              />
              <Button
                type="primary"
                size="small"
                loading={bandwidthSaving}
                disabled={
                  bandwidthDraft == null ||
                  !Number.isFinite(bandwidthDraft) ||
                  Math.floor(bandwidthDraft) === line.bandwidthMbps
                }
                onClick={() => void saveBandwidth()}
              >
                保存
              </Button>
            </Space>
          </Descriptions.Item>
          <Descriptions.Item label="国家/地区">{line.country || "-"}</Descriptions.Item>
          <Descriptions.Item label="当前配置版本">{line.currentConfigVersion || "-"}</Descriptions.Item>
          <Descriptions.Item label="创建时间">{formatApiTime(line.createdAt)}</Descriptions.Item>
        </Descriptions>
      </Card>

      {line.lineType === "client" && (
        <Card title="代理流量" size="small" style={{ marginBottom: 16 }}>
          <TrafficStatsPanel
            stats={flowStats}
            updatedAt={flowUpdatedAt}
            iface={flowStats.length > 0 ? flowStats[flowStats.length - 1].iface : null}
            transport={line.transport}
          />
        </Card>
      )}

      <Card title="连接与出站" size="small" style={{ marginBottom: 16 }}>
        {line.lineType === "client" && (
          <div style={{ marginBottom: 20 }}>
            <Typography.Title level={5} style={{ marginTop: 0 }}>
              线路码
            </Typography.Title>
            <LineCodeField value={line.lineCodeB32 || ""} />
          </div>
        )}
        <div className="line-detail-label">SOCKS / 出局方式</div>
        <div className="line-detail-value" style={{ wordBreak: "break-all" }}>
          {socksUri}
        </div>
        {line.socksProfileId != null && (
          <div style={{ marginTop: 16 }}>
            <Space align="start">
              <Switch
                checked={line.socksUdpOverTcp}
                loading={udpOverTcpSaving}
                checkedChildren="UDP over TCP"
                unCheckedChildren="原生 UDP"
                onChange={(checked) => void toggleSocksUdpOverTcp(checked)}
              />
              <div>
                <Typography.Text strong>SOCKS UDP 传输模式</Typography.Text>
                <div style={{ color: "var(--ant-color-text-secondary)", maxWidth: 520 }}>
                  默认开启 UDP over TCP，兼容不支持 UDP 穿透的 SOCKS 节点。
                  若需通过 SOCKS 拨号 L2TP/IPsec 等原生 UDP VPN，且上游 SOCKS 已开启 UDP 穿透，请关闭此项。
                </div>
              </div>
            </Space>
          </div>
        )}
        <div style={{ marginTop: 12 }}>
          <Link to="/proxies">在代理配置中编辑 SOCKS →</Link>
        </div>
      </Card>

      <Card title="国际 DNS（按线路）" size="small" style={{ marginBottom: 16 }}>
        <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
          节点按「SOCKS 出口 → 节点 WAN 主 → 节点 WAN 备 → 本地解析」逐级探测切换，任一域名解析成功即视为该级可用。
          国内 DNS 只在盒子本地配置（明文 53），不随线路下发。
        </Typography.Paragraph>
        <Space direction="vertical" size={12} style={{ width: "100%" }}>
          <Space wrap>
            <span>主 DNS</span>
            <Input
              value={dnsPrimary}
              onChange={(e) => setDnsPrimary(e.target.value)}
              style={{ width: 200 }}
              placeholder="1.1.1.1"
            />
            <span>备 DNS</span>
            <Input
              value={dnsSecondary}
              onChange={(e) => setDnsSecondary(e.target.value)}
              style={{ width: 200 }}
              placeholder="可选，如 9.9.9.9"
            />
          </Space>
          <Space wrap>
            <span>解析协议</span>
            <Select
              value={dnsMode}
              onChange={(v) => setDnsMode(v)}
              style={{ width: 220 }}
              options={[
                { value: "doh", label: "DoH（443，推荐）" },
                { value: "plain", label: "明文 53（当地 DNS）" },
              ]}
            />
            <Switch
              checked={dnsFallback}
              onChange={setDnsFallback}
              checkedChildren="允许回退"
              unCheckedChildren="禁止回退"
            />
            <Typography.Text type="secondary">
              允许回退：SOCKS/主 DNS 不可用时用节点 WAN 解析；禁止则直接本地解析
            </Typography.Text>
          </Space>
          <Space wrap>
            <Button type="primary" size="small" loading={dnsSaving} onClick={() => void saveDns()}>
              保存国际 DNS
            </Button>
            {line.dnsUpdatedBy ? (
              <Typography.Text type="secondary">
                最近修改：{line.dnsUpdatedBy} {line.dnsUpdatedAt ? formatApiTime(line.dnsUpdatedAt) : ""}
              </Typography.Text>
            ) : null}
          </Space>
        </Space>
      </Card>

      <Card title="备注与标签" size="small" style={{ marginBottom: 16 }}>
        <Form form={form} layout="vertical">
          <Form.Item
            name="labels"
            label="标签"
            extra="用于列表筛选；最多 20 个，可直接输入新标签"
          >
            <Select
              mode="tags"
              tokenSeparators={[",", "，"]}
              placeholder="如：直播 / 电商 / VIP"
              options={LABEL_PRESETS.map((l) => ({ label: l, value: l }))}
            />
          </Form.Item>
          <Form.Item name="remark" label="运营备注">
            <Input.TextArea rows={3} placeholder="客户、业务、工单号等说明" />
          </Form.Item>
          <Button type="primary" loading={saving} onClick={() => void saveMeta()}>
            保存备注与标签
          </Button>
        </Form>
      </Card>

      <Collapse
        ghost
        items={[
          {
            key: "advanced",
            label: "高级信息",
            children: (
              <Descriptions column={{ xs: 1, sm: 1, md: 2 }} size="small" bordered>
                <Descriptions.Item label="TID">{line.tid}</Descriptions.Item>
                <Descriptions.Item label="创建者">{line.createdBy}</Descriptions.Item>
                <Descriptions.Item label="创建时间">{formatApiTime(line.createdAt)}</Descriptions.Item>
                {line.lineType === "client" && (
                  <Descriptions.Item label="VLESS UUID">{line.clientUuid || "-"}</Descriptions.Item>
                )}
                {line.transport === "awg" && (
                  <Descriptions.Item label="AWG 参数版本">
                    {line.awgParamsVersion ?? "-"}
                  </Descriptions.Item>
                )}
                {line.lineType === "forward" && (
                  <Descriptions.Item label="源 IP 段">
                    {line.sourceCidrs.join(", ") || "-"}
                  </Descriptions.Item>
                )}
                <Descriptions.Item label="配置下发版本">
                  {line.currentConfigVersion || "-"}
                </Descriptions.Item>
              </Descriptions>
            ),
          },
        ]}
      />

      <Modal
        title="编辑线路名称"
        open={renameOpen}
        onOk={() => void saveName()}
        confirmLoading={renameSaving}
        onCancel={() => setRenameOpen(false)}
        okText="保存"
        cancelText="取消"
      >
        <Typography.Paragraph type="secondary">
          TID 保持不变；名称只影响平台、节点和盒子的显示，不会改变线路码或现有绑定。
        </Typography.Paragraph>
        <Input
          value={renameValue}
          maxLength={48}
          placeholder="例如 JP-Tokyo-Live-01"
          onChange={(e) => setRenameValue(e.target.value)}
          onPressEnter={() => void saveName()}
        />
      </Modal>
    </div>
  );
}
