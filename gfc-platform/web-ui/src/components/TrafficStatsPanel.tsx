import { Typography } from "antd";
import { LineChartOutlined } from "@ant-design/icons";
import type { FlowStat } from "../types";
import { TrafficChart, flowRateMBps, formatBytes, formatRateMBps } from "./TrafficChart";

type Props = {
  stats: FlowStat[];
  updatedAt: string;
  iface?: string | null;
  transport?: string;
};

function egressMeta(iface: string | null | undefined, transport: string | undefined) {
  if (iface === "mixed") return { proto: "出口切换", iface: "awg0 / gfctun" };
  if (iface && iface.startsWith("awg")) return { proto: "AWG", iface };
  if (iface === "gfctun") return { proto: "VLESS", iface };
  // 老数据没有 iface 字段，按线路传输方式回退显示。
  return transport === "awg"
    ? { proto: "AWG", iface: "awg0" }
    : { proto: "VLESS", iface: "gfctun" };
}

function formatTrafficTotal(stats: FlowStat[]) {
  const total = stats.reduce((sum, s) => sum + s.bytesIn + s.bytesOut, 0);
  return formatBytes(total);
}

function peakRateMBps(stats: FlowStat[]) {
  if (stats.length === 0) return 0;
  return Math.max(...stats.map((s) => flowRateMBps(s.bytesIn, s.bytesOut, s.windowSeconds)));
}

function lastRateMBps(stats: FlowStat[]) {
  if (stats.length === 0) return 0;
  const last = stats[stats.length - 1];
  return flowRateMBps(last.bytesIn, last.bytesOut, last.windowSeconds);
}

export function TrafficStatsPanel({ stats, updatedAt, iface, transport }: Props) {
  const egress = egressMeta(iface, transport);
  return (
    <div className="traffic-stats-panel">
      <div className="traffic-stats-summary">
        <div className="traffic-stats-title">
          <LineChartOutlined />
          <span>
            代理流量（{egress.proto} · {egress.iface}，最近 24 小时）
          </span>
        </div>
        <div className="traffic-stats-metrics">
          <span>
            <strong>24h 总量:</strong> {formatTrafficTotal(stats)}
          </span>
          <span>
            <strong>当前速率:</strong> {formatRateMBps(lastRateMBps(stats))}
          </span>
          <span>
            <strong>峰值速率:</strong> {formatRateMBps(peakRateMBps(stats))}
          </span>
          <Typography.Text type="secondary">更新于 {updatedAt}</Typography.Text>
        </div>
      </div>
      <TrafficChart stats={stats} height={140} />
    </div>
  );
}
