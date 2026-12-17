import {
  BranchesOutlined,
  DashboardOutlined,
  DatabaseOutlined,
  GlobalOutlined,
  MailOutlined,
  RightOutlined,
  SafetyOutlined,
  WarningOutlined,
} from "@ant-design/icons";
import { Card, Col, Row, Space, Tag, Typography } from "antd";
import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { apiGet } from "../api/client";
import { getUser } from "../api/auth";
import { formatApiTime } from "../utils/datetime";

type Summary = {
  security: { initial_password_changed: boolean } | null;
  email: { configured: boolean; recipients: number };
  artifacts: { count: number; enabled: number; total_bytes: number };
  releases: { count: number; recommended: string | null; missing_artifacts: number };
  node_health: { enabled: boolean; warn_nodes: number; total_nodes: number };
};

type BackupSummary = {
  archives: { filename: string; size: number; modified_at: string; has_sha256: boolean }[];
  last: { time?: string; file?: string; size?: string } | null;
  running: unknown[];
};

type HubItem = {
  key: string;
  title: string;
  desc: string;
  path: string;
  icon: React.ReactNode;
  adminOnly?: boolean;
  status?: (s: Summary | null, b: BackupSummary | null) => React.ReactNode;
};

function formatBytes(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 ** 3) return `${(n / 1024 / 1024).toFixed(1)} MB`;
  return `${(n / 1024 ** 3).toFixed(2)} GB`;
}

const ITEMS: HubItem[] = [
  {
    key: "security",
    title: "平台安全",
    desc: "Bootstrap Token、Auth Secret、管理员密码。敏感项默认锁定，详情内解锁后配置。",
    path: "/settings/security",
    icon: <SafetyOutlined style={{ fontSize: 22 }} />,
    adminOnly: true,
    status: (s) => {
      if (!s) return null;
      return s.security?.initial_password_changed ? (
        <Tag color="green">初始密码已修改</Tag>
      ) : (
        <Tag color="red">初始密码未修改</Tag>
      );
    },
  },
  {
    key: "email",
    title: "邮件告警",
    desc: "SMTP 与告警收件人。节点离线、服务异常与资源超阈通知。",
    path: "/settings/email",
    icon: <MailOutlined style={{ fontSize: 22 }} />,
    status: (s) => {
      if (!s) return null;
      return s.email.configured ? (
        <Tag color="green">已配置 · {s.email.recipients} 个收件人</Tag>
      ) : (
        <Tag color="orange">未配置 SMTP</Tag>
      );
    },
  },
  {
    key: "platform-urls",
    title: "控制平台对外地址",
    desc: "按角色配置（客户端盒子走国内 NAT、节点走国际 NAT），已激活设备心跳后自动切换到新地址。",
    path: "/settings/platform-urls",
    icon: <GlobalOutlined style={{ fontSize: 22 }} />,
    status: () => <Tag color="blue">需在公网 NAT 变更时维护</Tag>,
  },
  {
    key: "tombstone",
    title: "已退库设备策略",
    desc: "已退库设备的删除约束：默认仅在线设备可删除，防止误删仍在客户现场、运维无法接触的设备；可配置离线超时强制删除。",
    path: "/settings/tombstone",
    icon: <WarningOutlined style={{ fontSize: 22 }} />,
    adminOnly: true,
    status: () => <Tag color="green">防误删保护</Tag>,
  },
  {
    key: "node-health",
    title: "节点健康",
    desc: "CPU、内存、磁盘与 inode 告警阈值，连续超阈判定与恢复策略。",
    path: "/settings/node-health",
    icon: <DashboardOutlined style={{ fontSize: 22 }} />,
    status: (s) => {
      if (!s) return null;
      return s.node_health.warn_nodes > 0 ? (
        <Tag color="red">
          {s.node_health.warn_nodes} 个节点超阈 / 共 {s.node_health.total_nodes}
        </Tag>
      ) : (
        <Tag color="green">节点资源正常 · 共 {s.node_health.total_nodes}</Tag>
      );
    },
  },
  {
    key: "upgrade",
    title: "升级与固件",
    desc: "版本矩阵、升级路径推演与制品库统一维护：判断设备能否直接 OTA，缺失制品一键补齐。",
    path: "/settings/upgrade",
    icon: <BranchesOutlined style={{ fontSize: 22 }} />,
    status: (s) => {
      if (!s) return null;
      return (
        <Space size={4} wrap>
          <Tag>{s.artifacts.count} 个制品 · {formatBytes(s.artifacts.total_bytes)}</Tag>
          {s.releases.recommended ? <Tag color="green">推荐 {s.releases.recommended}</Tag> : null}
          {s.releases.missing_artifacts > 0 ? (
            <Tag color="red">缺制品 {s.releases.missing_artifacts}</Tag>
          ) : null}
        </Space>
      );
    },
  },
  {
    key: "backup",
    title: "备份与还原",
    desc: "数据库与配置归档：立即备份、下载归档、一键还原。还原会短暂中断服务，操作前请确认。",
    path: "/settings/backup",
    icon: <DatabaseOutlined style={{ fontSize: 22 }} />,
    adminOnly: true,
    status: (_s, b) => {
      if (!b) return null;
      if (b.running.length > 0) return <Tag color="processing">备份进行中…</Tag>;
      if (b.last?.time) return <Tag color="green">最近备份 {formatApiTime(b.last.time)}</Tag>;
      return <Tag>暂无备份</Tag>;
    },
  },
];

export function SettingsPage() {
  const nav = useNavigate();
  const isAdmin = getUser()?.role === "admin";
  const visible = ITEMS.filter((i) => !i.adminOnly || isAdmin);
  const [summary, setSummary] = useState<Summary | null>(null);
  const [backupInfo, setBackupInfo] = useState<BackupSummary | null>(null);

  useEffect(() => {
    void apiGet<Summary>("/admin/settings/summary")
      .then(setSummary)
      .catch(() => undefined);
    if (isAdmin) {
      void apiGet<BackupSummary>("/admin/backups")
        .then(setBackupInfo)
        .catch(() => undefined);
    }
  }, [isAdmin]);

  return (
    <div>
      <Typography.Title level={4} style={{ marginBottom: 8 }}>
        系统设置
      </Typography.Title>
      <Typography.Paragraph type="secondary" style={{ marginBottom: 24 }}>
        汇总平台运维入口，卡片上的状态标签会实时反映当前配置与风险。
      </Typography.Paragraph>
      <Row gutter={[16, 16]}>
        {visible.map((item) => (
          <Col xs={24} md={12} key={item.key}>
            <Card
              hoverable
              onClick={() => nav(item.path)}
              styles={{ body: { height: 168, display: "flex", flexDirection: "column" } }}
            >
              <div style={{ display: "flex", justifyContent: "space-between", gap: 12, flex: 1 }}>
                <div style={{ minWidth: 0 }}>
                  <div style={{ marginBottom: 8, color: "#1677ff" }}>{item.icon}</div>
                  <Typography.Title level={5} style={{ margin: 0 }}>
                    {item.title}
                  </Typography.Title>
                  <Typography.Paragraph
                    type="secondary"
                    style={{ marginTop: 8, marginBottom: 0 }}
                    ellipsis={{ rows: 3 }}
                  >
                    {item.desc}
                  </Typography.Paragraph>
                </div>
                <RightOutlined style={{ color: "#bfbfbf", alignSelf: "center" }} />
              </div>
              <div style={{ marginTop: 12, minHeight: 24 }}>
                {item.status ? item.status(summary, backupInfo) : null}
              </div>
            </Card>
          </Col>
        ))}
      </Row>
    </div>
  );
}
