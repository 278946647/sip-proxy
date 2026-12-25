import {
  Button,
  Card,
  Collapse,
  Descriptions,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
  message,
} from "antd";
import { ArrowLeftOutlined, EditOutlined } from "@ant-design/icons";
import { LineCodeField } from "../components/LineCodeField";
import { TrafficStatsPanel } from "../components/TrafficStatsPanel";
import { useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { formatApiTime, nowDisplay } from "../utils/datetime";
import { apiDelete, apiGet, apiPatch, apiPost, apiPut } from "../api/client";
import { confirmLineEnableChange } from "../utils/lineEnableConfirm";
import { confirmDeleteLine } from "../utils/dangerousConfirm";
import { mapLineDetail, mapSwitchHistory, type FlowStat, type LineDetail, type SwitchHistoryRow } from "../types";
import { getUser } from "../api/auth";
import { canWrite, permissionsFromUser } from "../utils/permissions";
import { TransportSwitchModal } from "../components/TransportSwitchModal";
import { isBoxInitiated, transportAgreement, transportLabel } from "../utils/transport";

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
  const [switchHistory, setSwitchHistory] = useState<SwitchHistoryRow[]>([]);
  const [switchModalOpen, setSwitchModalOpen] = useState(false);
  const [verifying, setVerifying] = useState(false);
  const [verifyNote, setVerifyNote] = useState("");
  const [wstunnelSaving, setWstunnelSaving] = useState(false);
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
    try {
      const hist = await apiGet<Record<string, unknown>[]>(`/admin/lines/${id}/switch-history`);
      setSwitchHistory(hist.map(mapSwitchHistory));
    } catch {
      setSwitchHistory([]);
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

  // ADR-0007: 手动开关 AWG 线路的 WSS(wstunnel) 传输回退。
  const toggleWstunnel = async (next: boolean) => {
    if (!id || !line) return;
    try {
      setWstunnelSaving(true);
      await apiPut(`/admin/lines/${id}/wstunnel`, {
        enabled: next,
        confirm_impact: true,
        expected_wstunnel_enabled: line.wstunnelEnabled,
      });
      message.success(
        next
          ? "已开启 WSS 传输，盒子将在下次心跳重拉配置并切换（隧道短暂中断）"
          : "已关闭 WSS 传输，盒子将恢复直连 UDP（隧道短暂中断）",
      );
      void load().catch((e) => message.error(String(e)));
    } catch (e) {
      const msg = String(e);
      if (msg.includes("409") || msg.includes("已变化")) {
        message.warning("WSS 状态已变化，已刷新页面，请重新确认");
        void load().catch(() => undefined);
      } else {
        message.error(msg);
      }
    } finally {
      setWstunnelSaving(false);
    }
  };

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

  const verifySwitch = async (switchId: number, verified: boolean) => {
    if (!id) return;
    setVerifying(true);
    try {
      const note = verifyNote.trim();
      await apiPost(`/admin/lines/${id}/switch-transport/${switchId}/verify`, {
        verified,
        note: note || null,
      });
      setVerifyNote("");
      message.success(verified ? "已标记隧道验证通过" : "已标记切换失败（请人工排查，不会自动回滚）");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setVerifying(false);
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
              ) : line.egressDeviceId ? (
                <Tooltip title="该线路被设备用作分流出口，已被独占占用，不可再分配给其他设备">
                  <Tag color="orange">
                    出口占用：
                    <Link to={`/client-devices/${line.egressDeviceId}`}>
                      {line.egressDeviceName || `#${line.egressDeviceId}`}
                    </Link>
                  </Tag>
                </Tooltip>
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

      <Card
        title="传输协议与隧道切换"
        size="small"
        style={{ marginBottom: 16 }}
        extra={
          canWrite(getUser()) && line.lineType === "client" ? (
            <Space>
              {isBoxInitiated(line) ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  盒子已自动同步，可回退到平台选择
                </Typography.Text>
              ) : null}
              <Button type="primary" size="small" onClick={() => setSwitchModalOpen(true)}>
                切换协议
              </Button>
            </Space>
          ) : null
        }
      >
        <Descriptions column={{ xs: 1, sm: 2, md: 3 }} size="small" bordered>
          <Descriptions.Item label="平台选择">
            <Tag color={line.transport === "awg" ? "geekblue" : "default"}>
              {transportLabel(line.transport)}
            </Tag>
          </Descriptions.Item>
          <Descriptions.Item label="盒子上报">
            {line.deviceEgressActual ? (
              <Space size={4}>
                <Tag>{line.deviceEgressActual}</Tag>
                {transportAgreement(line.transport, line.deviceEgressActual) === true ? (
                  <Tag color="green">一致</Tag>
                ) : transportAgreement(line.transport, line.deviceEgressActual) === false ? (
                  <Tag color="red">不一致</Tag>
                ) : null}
              </Space>
            ) : (
              <Typography.Text type="secondary">未上报</Typography.Text>
            )}
          </Descriptions.Item>
          <Descriptions.Item label="最近变更来源">
            <Space size={4}>
              {isBoxInitiated(line) ? <Tag color="purple">盒子发起</Tag> : <Tag>平台</Tag>}
              <Typography.Text type="secondary">
                {line.transportUpdatedBy || "-"}
                {line.transportUpdatedAt ? ` · ${formatApiTime(line.transportUpdatedAt)}` : ""}
              </Typography.Text>
            </Space>
          </Descriptions.Item>
        </Descriptions>

        {line.transport === "awg" ? (
          <div style={{ marginTop: 16 }}>
            <Space size={12} align="center" wrap>
              <Popconfirm
                title={line.wstunnelEnabled ? "关闭 WSS 传输？" : "开启 WSS 传输？"}
                description={
                  line.wstunnelEnabled
                    ? "关闭后盒子将恢复 AWG 直连 UDP（51820），隧道会短暂中断后重连。"
                    : "开启后盒子的 AWG 将通过 wstunnel 经 WSS/TCP 443 连接节点，隧道会短暂中断后重连。仅在 UDP 被封锁/丢包严重时使用。"
                }
                okText="确认"
                cancelText="取消"
                okButtonProps={{ danger: line.wstunnelEnabled }}
                onConfirm={() => void toggleWstunnel(!line.wstunnelEnabled)}
                disabled={!canWrite(getUser()) || line.lineType !== "client" || wstunnelSaving}
              >
                <Switch
                  checked={line.wstunnelEnabled}
                  loading={wstunnelSaving}
                  disabled={!canWrite(getUser()) || line.lineType !== "client"}
                />
              </Popconfirm>
              <Typography.Text strong>WSS 传输（wstunnel 包装 AWG）</Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {line.wstunnelEnabled
                  ? "已启用：AWG 外层走 WSS / TCP 443"
                  : "已关闭：AWG 直连 UDP / 51820"}
              </Typography.Text>
            </Space>
          </div>
        ) : null}

        <Typography.Title level={5} style={{ marginTop: 16 }}>
          验证与历史
        </Typography.Title>
        {(() => {
          const latestApplied = [...switchHistory]
            .sort((a, b) => (b.id ?? 0) - (a.id ?? 0))
            .find((h) => h.result === "applied");
          return (
            <Space direction="vertical" size={8} style={{ width: "100%" }}>
              {latestApplied ? (
                <Space wrap>
                  <Typography.Text type="secondary">
                    最近切换 #{latestApplied.id}（{latestApplied.fromTransport}→
                    {latestApplied.toTransport}）已下发，确认隧道连通后标记验证结果：
                  </Typography.Text>
                  <Input
                    size="small"
                    style={{ width: 240 }}
                    placeholder="验证备注（可选）"
                    value={verifyNote}
                    onChange={(e) => setVerifyNote(e.target.value)}
                    maxLength={200}
                  />
                  <Button
                    type="primary"
                    size="small"
                    loading={verifying}
                    onClick={() => void verifySwitch(latestApplied.id, true)}
                  >
                    验证隧道正常
                  </Button>
                  <Button
                    size="small"
                    danger
                    loading={verifying}
                    onClick={() => void verifySwitch(latestApplied.id, false)}
                  >
                    标记失败
                  </Button>
                </Space>
              ) : (
                <Typography.Text type="secondary">暂无待验证的切换。</Typography.Text>
              )}
              <Collapse
                ghost
                size="small"
                style={{ marginTop: 4 }}
                items={[
                  {
                    key: "history",
                    label: `切换历史（共 ${switchHistory.length} 条）`,
                    children: (
                      <Table
                        size="small"
                        rowKey="id"
                        dataSource={switchHistory}
                        pagination={{
                          pageSize: 10,
                          showSizeChanger: true,
                          pageSizeOptions: [10, 20, 50],
                          showTotal: (t: number) => `共 ${t} 条`,
                        }}
                        scroll={{ x: 760 }}
                        columns={[
                          { title: "#", dataIndex: "id", width: 60 },
                          {
                            title: "方向",
                            width: 120,
                            render: (_: unknown, r: SwitchHistoryRow) =>
                              `${r.fromTransport} → ${r.toTransport}`,
                          },
                          {
                            title: "来源",
                            width: 120,
                            render: (_: unknown, r: SwitchHistoryRow) =>
                              (r.operatorId || "").trim().toLowerCase() === "system" ? (
                                <Tag color="purple">盒子自动同步</Tag>
                              ) : (
                                <Tag>{r.operatorId || "-"}</Tag>
                              ),
                          },
                          { title: "原因", dataIndex: "reasonCategory", width: 110 },
                          {
                            title: "结果",
                            dataIndex: "result",
                            width: 90,
                            render: (v: string) => (
                              <Tag
                                color={
                                  v === "verified"
                                    ? "green"
                                    : v === "failed"
                                      ? "red"
                                      : v === "applied"
                                        ? "blue"
                                        : "default"
                                }
                              >
                                {v}
                              </Tag>
                            ),
                          },
                          {
                            title: "下发 / 验证时间",
                            width: 190,
                            render: (_: unknown, r: SwitchHistoryRow) =>
                              `${formatApiTime(r.appliedAt) || "-"} / ${formatApiTime(r.verifiedAt) || "-"}`,
                          },
                          {
                            title: "说明",
                            dataIndex: "reasonText",
                            ellipsis: true,
                            render: (v: string | null) => v || "-",
                          },
                        ]}
                      />
                    ),
                  },
                ]}
              />
            </Space>
          );
        })()}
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

      <TransportSwitchModal
        open={switchModalOpen}
        lineId={line.id}
        currentTransport={line.transport}
        tid={line.tid}
        onCancel={() => setSwitchModalOpen(false)}
        onSwitched={() => {
          setSwitchModalOpen(false);
          void load();
        }}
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
