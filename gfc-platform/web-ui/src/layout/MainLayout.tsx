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
} from "@ant-design/icons";
import { Layout, Menu, Tag, Button, Space, theme, Modal, Form, Input, message, Dropdown, FloatButton } from "antd";
import { Outlet, useLocation, useNavigate } from "react-router-dom";
import { useEffect, useState } from "react";
import { clearAuth, getUser } from "../api/auth";
import { apiPost } from "../api/client";
import { canMenu, roleLabel } from "../utils/permissions";

const { Header, Sider, Content } = Layout;

const allMenuItems = [
  { key: "/", icon: <DashboardOutlined />, label: "仪表盘", perm: "dashboard" },
  { key: "/alerts", icon: <BellOutlined />, label: "告警中心", perm: "alerts" },
  { key: "/nodes", icon: <ClusterOutlined />, label: "转发节点", perm: "nodes" },
  { key: "/lines", icon: <GlobalOutlined />, label: "代理线路", perm: "lines" },
  { key: "/client-devices", icon: <MobileOutlined />, label: "客户端管理", perm: "client-devices" },
  { key: "/device-groups", icon: <GroupOutlined />, label: "设备分组", perm: "device-groups" },
  { key: "/traffic", icon: <LineChartOutlined />, label: "节点流量", perm: "traffic" },
  { key: "/proxies", icon: <CloudServerOutlined />, label: "代理配置", perm: "proxies" },
  { key: "/object-groups", icon: <DatabaseOutlined />, label: "对象目录", perm: "object-groups" },
  { key: "/settings", icon: <SettingOutlined />, label: "系统设置", perm: "settings" },
  { key: "/users", icon: <UserOutlined />, label: "用户管理", perm: "users" },
  { key: "/logs", icon: <FileTextOutlined />, label: "操作日志", perm: "logs" },
];

export function MainLayout() {
  const nav = useNavigate();
  const loc = useLocation();
  const { token } = theme.useToken();
  const user = getUser();
  const menuItems = allMenuItems
    .filter((m) => canMenu(user, m.perm))
    .map(({ perm: _perm, ...item }) => item);

  const selected = menuItems.find((m) =>
    m.key === "/" ? loc.pathname === "/" : loc.pathname.startsWith(m.key)
  )?.key ?? menuItems[0]?.key ?? "/";

  // 切换菜单时重置内容区滚动位置，避免新页面停留在上一页的滚动深度
  useEffect(() => {
    document.getElementById("gfc-content")?.scrollTo({ top: 0 });
  }, [loc.pathname]);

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
