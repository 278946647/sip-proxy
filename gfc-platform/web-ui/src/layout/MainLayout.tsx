import {
  BellOutlined,
  DashboardOutlined,
  LineChartOutlined,
  CloudServerOutlined,
  ClusterOutlined,
  UserOutlined,
  FileTextOutlined,
  QuestionCircleOutlined,
  LogoutOutlined,
  GlobalOutlined,
  MobileOutlined,
  GroupOutlined,
  SettingOutlined,
  KeyOutlined,
  DatabaseOutlined,
  ToolOutlined,
} from "@ant-design/icons";
import { Badge, Layout, Menu, Tag, Button, Space, theme, Modal, Form, Input, message, Dropdown, FloatButton, Typography } from "antd";
import type { MenuProps } from "antd";
import { Outlet, useLocation, useNavigate } from "react-router-dom";
import { useEffect, useMemo, useState } from "react";
import { clearAuth, getUser, refreshCurrentUser } from "../api/auth";
import { apiPost } from "../api/client";
import { canMenu, roleLabel } from "../utils/permissions";
import { useActiveAlerts } from "../hooks/useActiveAlerts";
import { isAlertHandled, menuAlertCounts } from "../utils/alertLevels";
import { CriticalAlertBanner } from "../components/CriticalAlertBanner";
import type { AlertEvent } from "../types";
import { APP_VERSION } from "../version";

const { Header, Sider, Content } = Layout;

type MenuNode = {
  key: string;
  label: string;
  icon?: React.ReactNode;
  perm: string;
  children?: MenuNode[];
};

/** 菜单树：顶级业务保持扁平，低频管理类收进手风琴分组。 */
const menuTree: MenuNode[] = [
  { key: "/", label: "仪表盘", icon: <DashboardOutlined />, perm: "dashboard" },
  {
    key: "client",
    label: "客户端",
    icon: <MobileOutlined />,
    perm: "",
    children: [
      { key: "/client-devices", label: "客户端管理", icon: <MobileOutlined />, perm: "client-devices" },
      { key: "/device-groups", label: "设备分组", icon: <GroupOutlined />, perm: "device-groups" },
    ],
  },
  { key: "/nodes", label: "转发节点", icon: <ClusterOutlined />, perm: "nodes" },
  { key: "/lines", label: "代理线路", icon: <GlobalOutlined />, perm: "lines" },
  { key: "/traffic", label: "节点流量", icon: <LineChartOutlined />, perm: "traffic" },
  { key: "/proxies", label: "代理配置", icon: <CloudServerOutlined />, perm: "proxies" },
  { key: "/object-groups", label: "对象目录", icon: <DatabaseOutlined />, perm: "object-groups" },
  {
    key: "ops",
    label: "运维",
    icon: <ToolOutlined />,
    perm: "",
    children: [
      { key: "/alerts", label: "告警中心", icon: <BellOutlined />, perm: "alerts" },
      { key: "/users", label: "用户管理", icon: <UserOutlined />, perm: "users" },
      { key: "/logs", label: "操作日志", icon: <FileTextOutlined />, perm: "logs" },
    ],
  },
  {
    key: "settings",
    label: "系统设置",
    icon: <SettingOutlined />,
    perm: "",
    children: [
      { key: "/settings", label: "系统设置", icon: <SettingOutlined />, perm: "settings" },
      { key: "/settings/backup", label: "备份与还原", icon: <DatabaseOutlined />, perm: "backup" },
    ],
  },
];

/** 叶子菜单 → 所属分组 key，用于自动展开父分组。 */
const leafParent: Record<string, string> = {};
for (const n of menuTree) {
  if (n.children) for (const c of n.children) leafParent[c.key] = n.key;
}
const allLeaves = menuTree.flatMap((n) => (n.children ? n.children : [n]));

/** 菜单文字后的红/黄告警点：critical 红色数字，warn 黄色圆点。 */
function MenuAlertDot({ menuKey, alerts }: { menuKey: string; alerts: AlertEvent[] }) {
  const { critical, warn } = menuAlertCounts(menuKey, alerts);
  if (critical === 0 && warn === 0) return null;
  if (critical > 0) {
    return <Badge count={critical} size="small" style={{ marginLeft: 6 }} />;
  }
  return <Badge dot color="#faad14" style={{ marginLeft: 6 }} />;
}

function buildMenuItems(
  user: ReturnType<typeof getUser>,
  alerts: AlertEvent[]
): MenuProps["items"] {
  const items: NonNullable<MenuProps["items"]> = [];
  for (const node of menuTree) {
    if (node.children) {
      const visible = node.children.filter((c) => canMenu(user, c.perm));
      if (visible.length === 0) continue;
      items.push({
        key: node.key,
        icon: node.icon,
        label: node.label,
        children: visible.map((c) => ({
          key: c.key,
          icon: c.icon,
          label: (
            <Space size={6}>
              <span>{c.label}</span>
              <MenuAlertDot menuKey={c.perm} alerts={alerts} />
            </Space>
          ),
        })),
      });
    } else {
      if (!canMenu(user, node.perm)) continue;
      items.push({
        key: node.key,
        icon: node.icon,
        label: (
          <Space size={6}>
            <span>{node.label}</span>
            <MenuAlertDot menuKey={node.perm} alerts={alerts} />
          </Space>
        ),
      });
    }
  }
  return items;
}

export function MainLayout() {
  const nav = useNavigate();
  const loc = useLocation();
  const { token } = theme.useToken();
  const user = getUser();
  const { alerts } = useActiveAlerts();
  const [, forceUpdate] = useState(0);
  // 应用加载时刷新权限，覆盖 localStorage 中登录时缓存的旧菜单/动作权限
  useEffect(() => {
    void refreshCurrentUser().then((u) => {
      if (u) forceUpdate((n) => n + 1);
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const menuItems = useMemo(() => buildMenuItems(user, alerts), [user, alerts]);

  const selected =
    allLeaves.find((m) =>
      m.key === "/" ? loc.pathname === "/" : loc.pathname.startsWith(m.key)
    )?.key ?? allLeaves[0]?.key ?? "/";

  const [openKeys, setOpenKeys] = useState<string[]>(() => {
    const p = leafParent[selected];
    return p ? [p] : [];
  });
  // 路由变化时自动展开选中项所在的分组
  useEffect(() => {
    const p = leafParent[selected];
    if (p && !openKeys.includes(p)) setOpenKeys((k) => [...k, p]);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected]);

  // 切换菜单时重置内容区滚动位置
  useEffect(() => {
    document.getElementById("gfc-content")?.scrollTo({ top: 0 });
  }, [loc.pathname]);

  const criticalCount = alerts.filter(
    (a) => a.level === "critical" && !isAlertHandled(a)
  ).length;

  const [pwdOpen, setPwdOpen] = useState(false);
  const [pwdForm] = Form.useForm();

  const logout = () => {
    clearAuth();
    void apiPost("/auth/logout", {}).catch(() => undefined);
    nav("/login", { replace: true });
  };

  return (
    <Layout style={{ height: "100vh", overflow: "hidden" }}>
      <Sider width={220} theme="dark" style={{ height: "100vh", overflowY: "auto" }}>
        <div className="gfc-logo">
          <GlobalOutlined style={{ marginRight: 8 }} />
          GFC管理平台
        </div>
        <Menu
          theme="dark"
          mode="inline"
          selectedKeys={[selected]}
          openKeys={openKeys}
          onOpenChange={setOpenKeys}
          items={menuItems}
          onClick={({ key }) => nav(key)}
        />
      </Sider>
      <Layout
        style={{
          height: "100vh",
          display: "flex",
          flexDirection: "column",
          minWidth: 0,
        }}
      >
        <Header
          style={{
            background: token.colorBgContainer,
            padding: "0 24px",
            display: "flex",
            alignItems: "center",
            justifyContent: "flex-end",
            borderBottom: `1px solid ${token.colorBorderSecondary}`,
            flex: "0 0 auto",
          }}
        >
          <Typography.Text type="secondary" style={{ fontSize: 12, marginRight: "auto" }}>
            控制平台 v{APP_VERSION}
          </Typography.Text>
          <Badge count={criticalCount} size="small" offset={[-4, 4]}>
            <Button
              type="text"
              icon={<BellOutlined />}
              onClick={() => nav("/alerts")}
              style={{ marginRight: 16 }}
              title="告警中心"
            />
          </Badge>
          <Button
            type="text"
            icon={<QuestionCircleOutlined />}
            onClick={() => nav("/help")}
            style={{ marginRight: 16 }}
          >
            使用说明
          </Button>
          <Dropdown
            menu={{
              items: [
                {
                  key: "password",
                  icon: <KeyOutlined />,
                  label: "修改密码",
                  onClick: () => setPwdOpen(true),
                },
                {
                  key: "logout",
                  icon: <LogoutOutlined />,
                  label: "退出登录",
                  onClick: logout,
                },
              ],
            }}
          >
            <Space style={{ cursor: "pointer" }}>
              <span>{user?.username || "用户"}</span>
              <Tag>{roleLabel(user?.role || "-")}</Tag>
            </Space>
          </Dropdown>
        </Header>

        <CriticalAlertBanner />

        <Content id="gfc-content" style={{ flex: 1, minHeight: 0, overflowY: "auto", padding: 24 }}>
          <Outlet />
        </Content>
      </Layout>

      <FloatButton.BackTop
        target={() => document.getElementById("gfc-content") ?? document.body}
        visibilityHeight={240}
        tooltip="回到顶部"
        style={{ right: 32, bottom: 32 }}
      />

      <Modal
        title="修改密码"
        open={pwdOpen}
        onCancel={() => setPwdOpen(false)}
        onOk={async () => {
          const v = await pwdForm.validateFields();
          try {
            await apiPost("/auth/change-password", {
              old_password: v.oldPassword,
              new_password: v.newPassword,
            });
            message.success("密码已修改，请重新登录");
            setPwdOpen(false);
            logout();
          } catch (e) {
            message.error(String(e));
          }
        }}
      >
        <Form form={pwdForm} layout="vertical">
          <Form.Item name="oldPassword" label="当前密码" rules={[{ required: true }]}>
            <Input.Password />
          </Form.Item>
          <Form.Item
            name="newPassword"
            label="新密码"
            rules={[{ required: true, min: 6, message: "至少 6 位" }]}
          >
            <Input.Password />
          </Form.Item>
          <Form.Item
            name="confirm"
            label="确认新密码"
            dependencies={["newPassword"]}
            rules={[
              { required: true },
              ({ getFieldValue }) => ({
                validator(_, value) {
                  if (!value || getFieldValue("newPassword") === value) return Promise.resolve();
                  return Promise.reject(new Error("两次密码不一致"));
                },
              }),
            ]}
          >
            <Input.Password />
          </Form.Item>
        </Form>
      </Modal>
    </Layout>
  );
}
