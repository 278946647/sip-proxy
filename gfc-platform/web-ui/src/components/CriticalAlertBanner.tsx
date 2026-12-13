import { LeftOutlined, RightOutlined, WarningFilled } from "@ant-design/icons";
import { Button, Space } from "antd";
import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useActiveAlerts } from "../hooks/useActiveAlerts";
import { formatBannerMessage, isAlertHandled, isTopBannerCritical } from "../utils/alertLevels";

const ROTATE_MS = 4000;

/**
 * 顶部全局高等级告警条：仅展示业务中断级（节点离线 / 关键服务挂掉）。
 * 固定高度 48px，多条轮播；关闭为本次会话静默，刷新页面若告警仍在会重现，避免漏报。
 */
export function CriticalAlertBanner() {
  const { alerts } = useActiveAlerts();
  const nav = useNavigate();
  const [dismissed, setDismissed] = useState<Set<number>>(new Set());
  const [idx, setIdx] = useState(0);

  const list = useMemo(
    () =>
      alerts.filter(
        (a) =>
          a.level === "critical" &&
          isTopBannerCritical(a.type) &&
          !isAlertHandled(a) &&
          !dismissed.has(a.id)
      ),
    [alerts, dismissed]
  );

  // 列表长度变化时把游标收回范围
  useEffect(() => {
    if (idx >= list.length) setIdx(0);
  }, [list.length, idx]);

  // 轮播：游标变化（自动或手动）都会重置 4 秒计时
  useEffect(() => {
    if (list.length <= 1) return;
    const t = setInterval(() => setIdx((i) => (i + 1) % list.length), ROTATE_MS);
    return () => clearInterval(t);
  }, [list.length, idx]);

  if (list.length === 0) return null;
  const current = list[idx] ?? list[0];

  const prev = () => setIdx((i) => (i - 1 + list.length) % list.length);
  const next = () => setIdx((i) => (i + 1) % list.length);
  const dismiss = () => setDismissed((s) => new Set(s).add(current.id));

  return (
    <div
      style={{
        height: 48,
        flex: "0 0 auto",
        background: "#cf1322",
        color: "#fff",
        display: "flex",
        alignItems: "center",
        padding: "0 16px",
        gap: 12,
        boxShadow: "0 2px 8px rgba(207,19,34,0.35)",
      }}
    >
      <WarningFilled style={{ fontSize: 18, flexShrink: 0 }} />
      <div
        style={{
          flex: 1,
          minWidth: 0,
          overflow: "hidden",
          whiteSpace: "nowrap",
          textOverflow: "ellipsis",
          cursor: "pointer",
          fontSize: 14,
        }}
        title={current.message}
        onClick={() => nav("/nodes")}
      >
        {formatBannerMessage(current)}
      </div>

      {list.length > 1 && (
        <Space size={4} style={{ flexShrink: 0 }}>
          {list.map((_, i) => (
            <span
              key={i}
              onClick={() => setIdx(i)}
              style={{
                width: 6,
                height: 6,
                borderRadius: 3,
                background: i === idx ? "#fff" : "rgba(255,255,255,0.45)",
                cursor: "pointer",
                display: "inline-block",
              }}
            />
          ))}
        </Space>
      )}

      {list.length > 1 && (
        <Space size={2} style={{ flexShrink: 0 }}>
          <Button
            type="text"
            size="small"
            icon={<LeftOutlined />}
            onClick={prev}
            style={{ color: "#fff" }}
          />
          <Button
            type="text"
            size="small"
            icon={<RightOutlined />}
            onClick={next}
            style={{ color: "#fff" }}
          />
        </Space>
      )}

      <Space size={8} style={{ flexShrink: 0 }}>
        <Button size="small" onClick={() => nav("/alerts")}>
          处理
        </Button>
        <Button
          size="small"
          type="text"
          onClick={dismiss}
          style={{ color: "rgba(255,255,255,0.85)" }}
        >
          关闭
        </Button>
      </Space>
    </div>
  );
}
