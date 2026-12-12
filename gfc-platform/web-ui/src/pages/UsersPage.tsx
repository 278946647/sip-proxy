import {
  Alert,
  Button,
  Card,
  Checkbox,
  Descriptions,
  Dropdown,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Statistic,
  Table,
  Tag,
  Tooltip,
  Typography,
  message,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import {
  CopyOutlined,
  DownOutlined,
  PlusOutlined,
  SafetyOutlined,
} from "@ant-design/icons";
import { useEffect, useMemo, useState } from "react";
import { formatApiTime } from "../utils/datetime";
import { getUser } from "../api/auth";
import { apiDelete, apiGet, apiPatch, apiPost } from "../api/client";
import { confirmDeleteUser, confirmResetUserPassword } from "../utils/dangerousConfirm";
import { roleLabel } from "../utils/permissions";
import { ColumnSettings } from "../components/ColumnSettings";

interface UserRow {
  id: number;
  username: string;
  role: string;
  isActive: boolean;
  mustChangePassword: boolean;
  lastLoginAt: string | null;
  lastLoginIp: string | null;
  createdBy: string | null;
  createdAt: string;
}

const ROLE_OPTIONS = [
  { label: "超级管理员", value: "admin" },
  { label: "运维", value: "operator" },
  { label: "审计", value: "auditor" },
];

const COLUMN_STORAGE_KEY = "gfc_users_visible_columns";
const COLUMN_OPTIONS = [
  { key: "username", label: "用户名" },
  { key: "role", label: "角色" },
  { key: "status", label: "状态" },
  { key: "mustChange", label: "需改密" },
  { key: "lastLogin", label: "最后登录" },
  { key: "lastLoginIp", label: "登录 IP" },
  { key: "createdBy", label: "创建人" },
  { key: "createdAt", label: "创建时间" },
  { key: "ops", label: "操作" },
];
const ALL_COLUMN_KEYS = COLUMN_OPTIONS.map((c) => c.key);

const ROLE_MATRIX = [
  {
    role: "超级管理员",
    actions: "全部：读写、删除、敏感信息、用户与系统设置",
    menus: "全部菜单",
    remote: "可远程访问",
  },
  {
    role: "运维",
    actions: "只读 + 安全写（线路/节点备注、客户端启停等）",
    menus: "不含用户管理与系统设置",
    remote: "可远程访问",
  },
  {
    role: "审计",
    actions: "仅只读，不可执行任何写操作",
    menus: "与运维相同但不含写操作",
    remote: "不可远程访问",
  },
];

function randomPassword(len = 14): string {
  const chars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789!@#$%";
  const arr = new Uint32Array(len);
  crypto.getRandomValues(arr);
  return Array.from(arr, (n) => chars[n % chars.length]).join("");
}

export function UsersPage() {
  const [users, setUsers] = useState<UserRow[]>([]);
  const [loading, setLoading] = useState(false);
  const [q, setQ] = useState("");
  const [roleFilter, setRoleFilter] = useState<string | null>(null);
  const [statusFilter, setStatusFilter] = useState<"all" | "active" | "disabled">("all");
  const [selectedKeys, setSelectedKeys] = useState<number[]>([]);
  const [batchRunning, setBatchRunning] = useState(false);

  const [open, setOpen] = useState(false);
  const [resetOpen, setResetOpen] = useState(false);
  const [roleOpen, setRoleOpen] = useState(false);
  const [matrixOpen, setMatrixOpen] = useState(false);
  const [current, setCurrent] = useState<UserRow | null>(null);
  const [forceChange, setForceChange] = useState(true);
  const [generatedPwd, setGeneratedPwd] = useState("");

  const [form] = Form.useForm();
  const [resetForm] = Form.useForm();
  const [roleForm] = Form.useForm();
  const me = getUser();
  const isAdmin = me?.role === "admin";

  const [visibleCols, setVisibleCols] = useState<string[]>(() => {
    try {
      const raw = localStorage.getItem(COLUMN_STORAGE_KEY);
      if (raw) {
        const saved = (JSON.parse(raw) as string[]).filter((k) => ALL_COLUMN_KEYS.includes(k));
        if (saved.length > 0) return saved;
      }
    } catch {
      /* use defaults */
    }
    return ALL_COLUMN_KEYS;
  });

  useEffect(() => {
    localStorage.setItem(COLUMN_STORAGE_KEY, JSON.stringify(visibleCols));
  }, [visibleCols]);

  const load = async () => {
    setLoading(true);
    try {
      const u = await apiGet<Record<string, unknown>[]>("/admin/users");
      setUsers(
        u.map((x) => ({
          id: x.id as number,
          username: x.username as string,
          role: x.role as string,
          isActive: x.is_active as boolean,
          mustChangePassword: Boolean(x.must_change_password),
          lastLoginAt: (x.last_login_at as string | null) ?? null,
          lastLoginIp: (x.last_login_ip as string | null) ?? null,
          createdBy: (x.created_by as string | null) ?? null,
          createdAt: x.created_at as string,
        }))
      );
    } catch (e) {
      message.error(String(e));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const stats = useMemo(() => {
    const active = users.filter((u) => u.isActive).length;
    return {
      total: users.length,
      active,
      disabled: users.length - active,
      admins: users.filter((u) => u.role === "admin").length,
    };
  }, [users]);

  const filtered = useMemo(() => {
    const kw = q.trim().toLowerCase();
    return users.filter((u) => {
      if (roleFilter && u.role !== roleFilter) return false;
      if (statusFilter === "active" && !u.isActive) return false;
      if (statusFilter === "disabled" && u.isActive) return false;
      if (!kw) return true;
      return (
        u.username.toLowerCase().includes(kw) ||
        (u.lastLoginIp ?? "").includes(kw) ||
        (u.createdBy ?? "").toLowerCase().includes(kw)
      );
    });
  }, [users, q, roleFilter, statusFilter]);

  const toggleActive = async (row: UserRow) => {
    if (row.id === me?.id) {
      message.warning("不能禁用当前登录账号");
      return;
    }
    try {
      await apiPatch(`/admin/users/${row.id}`, { is_active: !row.isActive });
      message.success(row.isActive ? "已禁用" : "已启用");
      await load();
    } catch (e) {
      message.error(String(e));
    }
  };

  const removeUser = (row: UserRow) => {
    if (row.username.toLowerCase() === "admin") {
      message.warning("内置账号 admin 不能删除，只能禁用");
      return;
    }
    confirmDeleteUser(row.username, async () => {
      await apiDelete(`/admin/users/${row.id}`);
      message.success("已删除");
      await load();
    });
  };

  const batch = async (action: "enable" | "disable") => {
    setBatchRunning(true);
    try {
      const res = await apiPost<{ done: number; skipped: { id: number; message: string }[] }>(
        "/admin/users/batch",
        { action, ids: selectedKeys }
      );
      if (res.skipped.length > 0) {
        message.warning(`完成 ${res.done} 项，跳过 ${res.skipped.length} 项（${res.skipped[0]?.message ?? ""}）`);
      } else {
        message.success(`已完成 ${res.done} 项`);
      }
      setSelectedKeys([]);
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setBatchRunning(false);
    }
  };

  const openReset = (row: UserRow) => {
    setCurrent(row);
    setForceChange(true);
    setGeneratedPwd("");
    resetForm.resetFields();
    setResetOpen(true);
  };

  const columns: ColumnsType<UserRow> = [
    {
      title: "用户名",
      dataIndex: "username",
      width: 160,
      render: (v: string) => (
        <Space>
          <span>{v}</span>
          {v.toLowerCase() === "admin" ? <Tag>内置</Tag> : null}
        </Space>
      ),
    },
    {
      title: "角色",
      dataIndex: "role",
      width: 110,
      render: (r: string) => (
        <Tag color={r === "admin" ? "blue" : r === "auditor" ? "gold" : "green"}>
          {roleLabel(r)}
        </Tag>
      ),
    },
    {
      title: "状态",
      dataIndex: "isActive",
      width: 90,
      render: (v: boolean) => (v ? <Tag color="green">启用</Tag> : <Tag>禁用</Tag>),
    },
    {
      title: "需改密",
      dataIndex: "mustChangePassword",
      width: 90,
      render: (v: boolean) => (v ? <Tag color="orange">需改密</Tag> : <Tag>正常</Tag>),
    },
    {
      title: "最后登录",
      dataIndex: "lastLoginAt",
      width: 170,
      sorter: (a, b) =>
        (a.lastLoginAt ? Date.parse(a.lastLoginAt) : 0) -
        (b.lastLoginAt ? Date.parse(b.lastLoginAt) : 0),
      render: (v: string | null) => (v ? formatApiTime(v) : "-"),
    },
    { title: "登录 IP", dataIndex: "lastLoginIp", width: 140, render: (v) => v || "-" },
    { title: "创建人", dataIndex: "createdBy", width: 110, render: (v) => v || "-" },
    {
      title: "创建时间",
      dataIndex: "createdAt",
      width: 160,
      render: (v) => formatApiTime(v, "YYYY-MM-DD HH:mm"),
    },
    {
      title: "操作",
      width: 110,
      render: (_, r) => (
        <Dropdown
          trigger={["click"]}
          menu={{
            items: [
              { key: "role", label: "编辑角色", disabled: r.id === me?.id },
              { key: "password", label: "重置密码" },
              { key: "toggle", label: r.isActive ? "禁用账号" : "启用账号", disabled: r.id === me?.id },
              { type: "divider" as const },
              {
                key: "delete",
                label: "删除用户",
                danger: true,
                disabled: r.username.toLowerCase() === "admin",
              },
            ],
            onClick: ({ key }) => {
              if (key === "role") {
                setCurrent(r);
                roleForm.setFieldsValue({ role: r.role });
                setRoleOpen(true);
              } else if (key === "password") {
                openReset(r);
              } else if (key === "toggle") {
                void toggleActive(r);
              } else if (key === "delete") {
                removeUser(r);
              }
            },
          }}
        >
          <Button size="small">
            更多 <DownOutlined />
          </Button>
        </Dropdown>
      ),
    },
  ];
  const columnByKey: Record<string, ColumnsType<UserRow>[number]> = {
    username: columns[0],
    role: columns[1],
    status: columns[2],
    mustChange: columns[3],
    lastLogin: columns[4],
    lastLoginIp: columns[5],
    createdBy: columns[6],
    createdAt: columns[7],
    ops: columns[8],
  };
  const visibleColumns = ALL_COLUMN_KEYS.filter(
    (k) => visibleCols.includes(k) || k === "username" || k === "ops"
  ).map((k) => columnByKey[k]);

  return (
    <div>
      <div style={{ display: "flex", justifyContent: "space-between", marginBottom: 16 }}>
        <div>
          <Typography.Title level={4} style={{ margin: 0 }}>
            用户管理
          </Typography.Title>
          <Typography.Text type="secondary">
            管理平台账号与角色权限；所有账号变更都会写入操作日志
          </Typography.Text>
        </div>
        {isAdmin && (
          <Space>
            <Button icon={<SafetyOutlined />} onClick={() => setMatrixOpen(true)}>
              角色权限
            </Button>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                form.resetFields();
                setOpen(true);
              }}
            >
              添加用户
            </Button>
          </Space>
        )}
      </div>

      <Space size={16} style={{ marginBottom: 16 }} wrap>
        <Card size="small" style={{ minWidth: 140 }}>
          <Statistic title="账号总数" value={stats.total} />
        </Card>
        <Card size="small" style={{ minWidth: 140 }}>
          <Statistic title="启用" value={stats.active} valueStyle={{ color: "#3f8600" }} />
        </Card>
        <Card size="small" style={{ minWidth: 140 }}>
          <Statistic title="禁用" value={stats.disabled} />
        </Card>
        <Card size="small" style={{ minWidth: 140 }}>
          <Statistic title="超级管理员" value={stats.admins} />
        </Card>
      </Space>

      <Card>
        <Space wrap style={{ marginBottom: 12 }}>
          <ColumnSettings
            columns={COLUMN_OPTIONS}
            value={visibleCols}
            onChange={setVisibleCols}
            onReset={() => setVisibleCols(ALL_COLUMN_KEYS)}
          />
          <Input.Search
            allowClear
            placeholder="搜索用户名 / 登录 IP / 创建人"
            style={{ width: 260 }}
            onChange={(e) => setQ(e.target.value)}
          />
          <Select
            allowClear
            placeholder="角色"
            style={{ width: 140 }}
            value={roleFilter}
            onChange={(v) => setRoleFilter(v ?? null)}
            options={ROLE_OPTIONS}
          />
          <Select
            style={{ width: 120 }}
            value={statusFilter}
            onChange={(v) => setStatusFilter(v)}
            options={[
              { value: "all", label: "全部状态" },
              { value: "active", label: "仅启用" },
              { value: "disabled", label: "仅禁用" },
            ]}
          />
          <Typography.Text type="secondary">
            匹配 {filtered.length} / {users.length}
          </Typography.Text>
        </Space>
        {selectedKeys.length > 0 && isAdmin ? (
          <Space style={{ marginBottom: 12 }}>
            <Typography.Text strong>已选 {selectedKeys.length} 项</Typography.Text>
            <Button size="small" loading={batchRunning} onClick={() => void batch("enable")}>
              批量启用
            </Button>
            <Button size="small" loading={batchRunning} onClick={() => void batch("disable")}>
              批量禁用
            </Button>
            <Button size="small" type="link" onClick={() => setSelectedKeys([])}>
              取消选择
            </Button>
          </Space>
        ) : null}
        <Table
          rowKey="id"
          loading={loading}
          dataSource={filtered}
          columns={visibleColumns}
          scroll={{ x: "max-content" }}
          rowSelection={
            isAdmin
              ? {
                  selectedRowKeys: selectedKeys,
                  onChange: (keys) => setSelectedKeys(keys as number[]),
                  getCheckboxProps: (r) => ({ disabled: r.id === me?.id }),
                }
              : undefined
          }
          pagination={{
            defaultPageSize: 10,
            showSizeChanger: true,
            showTotal: (t) => `共 ${t} 个账号`,
          }}
        />
      </Card>

      <Modal
        title="添加用户"
        open={open}
        onOk={async () => {
          try {
            const v = await form.validateFields();
            await apiPost("/admin/users", {
              username: v.username,
              password: v.password,
              role: v.role,
            });
            message.success("已创建");
            setOpen(false);
            form.resetFields();
            await load();
          } catch (e) {
            if (e && typeof e === "object" && "errorFields" in e) throw e;
            message.error(String(e));
            throw e;
          }
        }}
        onCancel={() => setOpen(false)}
        destroyOnClose
      >
        <Form form={form} layout="vertical">
          <Form.Item name="username" label="用户名" rules={[{ required: true }]}>
            <Input />
          </Form.Item>
          <Form.Item
            name="password"
            label="密码"
            rules={[{ required: true, min: 6, message: "至少 6 位" }]}
            extra="创建后可通过「重置密码」重新生成强密码"
          >
            <Input.Password />
          </Form.Item>
          <Form.Item
            name="confirmPassword"
            label="确认密码"
            dependencies={["password"]}
            rules={[
              { required: true, message: "请再次输入密码" },
              ({ getFieldValue }) => ({
                validator(_, value) {
                  if (!value || getFieldValue("password") === value) {
                    return Promise.resolve();
                  }
                  return Promise.reject(new Error("两次输入的密码不一致"));
                },
              }),
            ]}
          >
            <Input.Password />
          </Form.Item>
          <Form.Item name="role" label="角色" initialValue="operator">
            <Select options={ROLE_OPTIONS} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={`编辑角色 — ${current?.username}`}
        open={roleOpen}
        onCancel={() => setRoleOpen(false)}
        onOk={async () => {
          const v = await roleForm.validateFields();
          try {
            await apiPatch(`/admin/users/${current!.id}`, { role: v.role });
            message.success("角色已更新");
            setRoleOpen(false);
            await load();
          } catch (e) {
            message.error(String(e));
          }
        }}
      >
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 12 }}
          message="角色变更立即生效，不能降级最后一个超级管理员。"
        />
        <Form form={roleForm} layout="vertical">
          <Form.Item name="role" label="角色" rules={[{ required: true }]}>
            <Select options={ROLE_OPTIONS} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={`重置密码 — ${current?.username}`}
        open={resetOpen}
        onOk={() =>
          new Promise<void>((resolve, reject) => {
            resetForm
              .validateFields()
              .then((v) => {
                confirmResetUserPassword(
                  current!.username,
                  async () => {
                    await apiPatch(`/admin/users/${current!.id}`, {
                      password: v.password,
                      must_change_password: forceChange,
                    });
                    message.success("密码已重置");
                    setResetOpen(false);
                    resetForm.resetFields();
                    resolve();
                  },
                  () => reject(new Error("cancelled"))
                );
              })
              .catch(reject);
          })
        }
        onCancel={() => setResetOpen(false)}
        destroyOnClose
      >
        <Space style={{ marginBottom: 12 }}>
          <Button
            size="small"
            onClick={() => {
              const pwd = randomPassword();
              setGeneratedPwd(pwd);
              resetForm.setFieldsValue({ password: pwd, confirmPassword: pwd });
            }}
          >
            生成随机强密码
          </Button>
          {generatedPwd ? (
            <Tooltip title="复制密码">
              <Button
                size="small"
                icon={<CopyOutlined />}
                onClick={() => {
                  void navigator.clipboard?.writeText(generatedPwd);
                  message.success("已复制");
                }}
              >
                复制
              </Button>
            </Tooltip>
          ) : null}
        </Space>
        <Form form={resetForm} layout="vertical">
          <Form.Item
            name="password"
            label="新密码"
            rules={[{ required: true, min: 6, message: "至少 6 位" }]}
          >
            <Input.Password />
          </Form.Item>
          <Form.Item
            name="confirmPassword"
            label="确认密码"
            dependencies={["password"]}
            rules={[
              { required: true, message: "请再次输入密码" },
              ({ getFieldValue }) => ({
                validator(_, value) {
                  if (!value || getFieldValue("password") === value) {
                    return Promise.resolve();
                  }
                  return Promise.reject(new Error("两次输入的密码不一致"));
                },
              }),
            ]}
          >
            <Input.Password />
          </Form.Item>
          <Form.Item>
            <Checkbox checked={forceChange} onChange={(e) => setForceChange(e.target.checked)}>
              下次登录强制修改密码
            </Checkbox>
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title="角色权限说明"
        open={matrixOpen}
        onCancel={() => setMatrixOpen(false)}
        footer={null}
        width={720}
      >
        <Table
          rowKey="role"
          dataSource={ROLE_MATRIX}
          pagination={false}
          columns={[
            { title: "角色", dataIndex: "role", width: 110 },
            { title: "可执行操作", dataIndex: "actions" },
            { title: "可见菜单", dataIndex: "menus", width: 220 },
            { title: "远程访问", dataIndex: "remote", width: 100 },
          ]}
        />
        <Descriptions size="small" column={1} style={{ marginTop: 12 }}>
          <Descriptions.Item label="保护规则">
            不能禁用/删除当前登录账号；不能降级或删除最后一个启用的超级管理员；内置 admin 只能禁用不能删除。
          </Descriptions.Item>
        </Descriptions>
      </Modal>
    </div>
  );
}
