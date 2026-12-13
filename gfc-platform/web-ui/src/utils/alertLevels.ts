import type { AlertEvent } from "../types";
import { formatApiTime } from "./datetime";

/** 进入顶部轮播条的「业务中断级」告警：节点离线 / 节点关键服务挂掉。 */
export function isTopBannerCritical(type: string): boolean {
  return type === "node_offline" || type.startsWith("service_down_");
}

const NODE_RESOURCE_CRITICAL = /^node_(cpu|mem|disk|inode)_critical$/;
const NODE_RESOURCE_WARN = /^node_(cpu|mem|disk|inode)_warn$/;

/** 已确认/挂起/延后的告警不再计入顶部条与菜单/铃铛提示。 */
export function isAlertHandled(a: AlertEvent): boolean {
  return a.handling != null;
}

/** 某个菜单下的 critical / warn 告警数量（用于菜单红/黄点提示）。 */
export function menuAlertCounts(
  menuKey: string,
  alerts: AlertEvent[]
): { critical: number; warn: number } {
  let critical = 0;
  let warn = 0;
  for (const a of alerts) {
    if (isAlertHandled(a)) continue;
    const hit = matchesMenu(menuKey, a.type);
    if (!hit) continue;
    if (a.level === "critical") critical++;
    else if (a.level === "warn") warn++;
  }
  return { critical, warn };
}

function matchesMenu(menuKey: string, type: string): boolean {
  switch (menuKey) {
    case "nodes":
      return (
        type === "node_offline" ||
        type.startsWith("service_down_") ||
        type === "control_plane_unreachable" ||
        NODE_RESOURCE_CRITICAL.test(type) ||
        NODE_RESOURCE_WARN.test(type) ||
        type === "traffic_quota_critical_95" ||
        type === "traffic_quota_warn_85"
      );
    case "client-devices":
      return (
        type === "client_egress_drift" ||
        type === "client_offline" ||
        type === "tunnel_down" ||
        type === "tunnel_degraded" ||
        type === "egress_down" ||
        type === "egress_orphan"
      );
    case "proxies":
      return type.startsWith("socks_down_");
    default:
      return false;
  }
}

/** 把后端英文 message 转成顶部条展示的中文短句。 */
export function formatBannerMessage(a: AlertEvent): string {
  if (a.type === "node_offline") {
    const m = /Node (.+?)\(#(\d+)\) offline.*last heartbeat (.+)$/.exec(a.message);
    if (m) {
      return `节点离线告警：${m[1]}，最后在线：${formatApiTime(m[3].trim())}`;
    }
  }
  if (a.type.startsWith("service_down_")) {
    const m = /Node (.+?): service (\S+) (.+)$/.exec(a.message);
    if (m) {
      return `节点服务告警：${m[1]} 服务 ${m[2]} ${m[3]}`;
    }
  }
  return a.message;
}
