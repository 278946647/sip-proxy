import { useSyncExternalStore } from "react";
import { apiGet } from "../api/client";
import type { AlertEvent } from "../types";

/** API 返回的原始告警（snake_case），仅在本模块内做映射。 */
type AlertRaw = {
  id: number;
  node_id: number | null;
  line_id: number | null;
  device_id: number | null;
  level: string;
  type: string;
  message: string;
  created_at: string;
  dedup_key?: string | null;
  handling?: {
    status: "ack" | "snoozed" | "deferred";
    handled_by: string;
    handled_at: string;
    expires_at: string | null;
  } | null;
};

function mapAlert(r: AlertRaw): AlertEvent {
  return {
    id: r.id,
    nodeId: r.node_id,
    lineId: r.line_id,
    deviceId: r.device_id,
    level: r.level,
    type: r.type,
    message: r.message,
    createdAt: r.created_at,
    dedupKey: r.dedup_key ?? null,
    handling: r.handling
      ? {
          status: r.handling.status,
          handledBy: r.handling.handled_by,
          handledAt: r.handling.handled_at,
          expiresAt: r.handling.expires_at,
        }
      : null,
  };
}

const POLL_MS = 30000;

let cache: AlertEvent[] = [];
let loading = false;
let timer: ReturnType<typeof setInterval> | null = null;
let inflight: Promise<void> | null = null;
const listeners = new Set<() => void>();

function emit() {
  listeners.forEach((l) => l());
}

/** 一次性拉取告警（不写入共享缓存），供告警中心「查看历史」使用。 */
export async function fetchAlertsOnce(activeOnly: boolean): Promise<AlertEvent[]> {
  const params = new URLSearchParams({ limit: "500" });
  if (activeOnly) params.set("active_only", "true");
  const rows = await apiGet<AlertRaw[]>(`/admin/alerts?${params.toString()}`);
  return rows.map(mapAlert);
}

async function fetchAlerts(): Promise<void> {
  if (inflight) return inflight;
  inflight = (async () => {
    loading = true;
    emit();
    try {
      cache = await fetchAlertsOnce(true);
    } catch {
      /* 轮询静默失败，保留上一份缓存 */
    } finally {
      loading = false;
      inflight = null;
      emit();
    }
  })();
  return inflight;
}

function ensurePolling() {
  if (timer) return;
  void fetchAlerts();
  timer = setInterval(() => void fetchAlerts(), POLL_MS);
}

function subscribe(cb: () => void): () => void {
  listeners.add(cb);
  ensurePolling();
  return () => {
    listeners.delete(cb);
    if (listeners.size === 0 && timer) {
      clearInterval(timer);
      timer = null;
    }
  };
}

/**
 * 共享的「当前活跃告警」数据源。
 * 全局只维护一个定时器与一份缓存，MainLayout（顶部条/菜单点/铃铛）
 * 与 AlertsPage 都订阅同一份数据，避免重复请求。
 */
export function useActiveAlerts(): {
  alerts: AlertEvent[];
  loading: boolean;
  refresh: () => Promise<void>;
} {
  const alerts = useSyncExternalStore(subscribe, () => cache, () => cache);
  const isLoading = useSyncExternalStore(subscribe, () => loading, () => loading);
  return { alerts, loading: isLoading, refresh: fetchAlerts };
}
