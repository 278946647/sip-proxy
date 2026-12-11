import {
  Alert,
  Button,
  Drawer,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Typography,
  message,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import {
  DeleteOutlined,
  EditOutlined,
  PlusOutlined,
  ReloadOutlined,
  UserAddOutlined,
} from "@ant-design/icons";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { apiDelete, apiGet, apiPatch, apiPost } from "../api/client";
import { getUser } from "../api/auth";
import { canWrite, permissionsFromUser } from "../utils/permissions";
import { formatApiTime, formatApiTimeFromNow } from "../utils/datetime";
import {
  mapClientDevice,
  mapDeviceGroup,
  mapDeviceGroupDetail,
  type ClientDeviceListItem,
  type DeviceGroup,
  type DeviceGroupDetail,
} from "../types";

const ROUTING_SCHEME_LABEL: Record<string, string> = {
  split: "规则分流",
  global: "全局代理",
  direct: "直连",
};

const ROUTING_SCHEME_COLOR: Record<string, string> = {
  split: "blue",
  global: "purple",
  direct: "default",
};

const SERVICE_STATE_LABEL: Record<string, string> = {
  active: "业务正常",
  suspended: "业务关停",
  unbound: "未绑线",
  degraded: "业务异常",
  unknown: "—",
};

const COLOR_OPTIONS = [
  { value: "#1677ff", label: "蓝色" },
  { value: "#52c41a", label: "绿色" },
  { value: "#faad14", label: "橙色" },
  { value: "#eb2f96", label: "品红" },
  { value: "#722ed1", label: "紫色" },
  { value: "#13c2c2", label: "青色" },
  { value: "#8c8c8c", label: "灰色" },
];

type ObjectGroupOption = {
  id: number;
  name: string;
  groupType: string;
  enabled: boolean;
};

type BatchResult = {
  ok: boolean;
  updated: number;
  unchanged: number;
  missing: number[];
  message: string;
};

function groupDot(color: string | null) {
  return (
    <span
      style={{
        display: "inline-block",
        width: 10,
        height: 10,
        borderRadius: "50%",
        background: color || "#d9d9d9",
        marginRight: 8,
      }}
    />
  );
}

function routingTags(counts: Record<string, number>) {
  return (
    <Space wrap size={4}>
      {(["split", "global", "direct"] as const).map((key) =>
        counts[key] ? (
          <Tag key={key} color={ROUTING_SCHEME_COLOR[key]}>
            {ROUTING_SCHEME_LABEL[key]} {counts[key]}
          </Tag>
        ) : null
      )}
    </Space>
  );
}

export function DeviceGroupsPage() {
  const user = getUser();
  const writable = canWrite(user);
  const perms = permissionsFromUser(user);

  const [groups, setGroups] = useState<DeviceGroup[]>([]);
  const [loading, setLoading] = useState(false);

  const [editorOpen, setEditorOpen] = useState(false);
  const [editingGroup, setEditingGroup] = useState<DeviceGroup | null>(null);
  const [saving, setSaving] = useState(false);
  const [form] = Form.useForm();

  const [drawerOpen, setDrawerOpen] = useState(false);
  const [detail, setDetail] = useState<DeviceGroupDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [selectedKeys, setSelectedKeys] = useState<number[]>([]);

  const [addOpen, setAddOpen] = useState(false);
  const [allDevices, setAllDevices] = useState<ClientDeviceListItem[]>([]);
  const [addSelected, setAddSelected] = useState<number[]>([]);
  const [deviceSearch, setDeviceSearch] = useState("");

  const [routingOpen, setRoutingOpen] = useState(false);
  const [routingValue, setRoutingValue] = useState<"split" | "global" | "direct">("split");

  const [objectOpen, setObjectOpen] = useState(false);
  const [objectMode, setObjectMode] = useState<"append" | "remove" | "replace">("append");
  const [objectIds, setObjectIds] = useState<number[]>([]);
  const [objectOptions, setObjectOptions] = useState<ObjectGroupOption[]>([]);

  const loadGroups = useCallback(async () => {
    setLoading(true);
    try {
      const rows = await apiGet<Record<string, unknown>[]>("/admin/device-groups");
      setGroups(rows.map(mapDeviceGroup));
    } catch (e) {
      message.error(String(e));
    } finally {
      setLoading(false);
    }
  }, []);

  const loadDetail = useCallback(async (groupId: number) => {
    setDetailLoading(true);
    try {
      const raw = await apiGet<Record<string, unknown>>(`/admin/device-groups/${groupId}`);
      setDetail(mapDeviceGroupDetail(raw));
    } catch (e) {
      message.error(String(e));
    } finally {
      setDetailLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadGroups();
  }, [loadGroups]);

  const refreshDetail = async () => {
    if (!detail) return;
    await loadDetail(detail.id);
    await loadGroups();
  };

  const openDetail = (group: DeviceGroup) => {
    setDrawerOpen(true);
    setDetail(null);
    setSelectedKeys([]);
    void loadDetail(group.id);
  };

  const openEditor = (group: DeviceGroup | null) => {
    setEditingGroup(group);
    form.setFieldsValue({
      name: group?.name ?? "",
      description: group?.description ?? "",
      color: group?.color ?? undefined,
    });
    setEditorOpen(true);
  };

  const submitEditor = async () => {
    let values: { name: string; description?: string; color?: string };
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    const body = {
      name: values.name.trim(),
      description: values.description?.trim() || null,
      color: values.color || null,
    };
    setSaving(true);
    try {
      if (editingGroup) {
        await apiPatch(`/admin/device-groups/${editingGroup.id}`, body);
        message.success("分组已更新");
      } else {
        await apiPost("/admin/device-groups", body);
        message.success("分组已创建");
      }
      setEditorOpen(false);
      await loadGroups();
      if (editingGroup && detail?.id === editingGroup.id) {
        await loadDetail(editingGroup.id);
      }
    } catch (e) {
      message.error(String(e));
    } finally {
      setSaving(false);
    }
  };

  const deleteGroup = async (group: DeviceGroup) => {
    try {
      const res = await apiDelete<{ message?: string }>(`/admin/device-groups/${group.id}`);
      message.success(res.message || "分组已删除");
      if (detail?.id === group.id) {
        setDrawerOpen(false);
        setDetail(null);
      }
      await loadGroups();
    } catch (e) {
      message.error(String(e));
    }
  };

  const openAddMembers = async () => {
    if (!detail) return;
    setAddOpen(true);
    setAddSelected([]);
    setDeviceSearch("");
    try {
      const res = await apiGet<{ total: number; items: Record<string, unknown>[] }>(
        "/admin/client-devices?page_size=200"
      );
      setAllDevices(res.items.map(mapClientDevice));
    } catch (e) {
      message.error(String(e));
    }
  };

  const submitAddMembers = async () => {
    if (!detail || !addSelected.length) return;
    try {
      const res = await apiPost<{ added: number; message?: string }>(
        `/admin/device-groups/${detail.id}/members`,
        { device_ids: addSelected }
      );
      message.success(res.message || `已加入 ${res.added} 台设备`);
      setAddOpen(false);
      await refreshDetail();
    } catch (e) {
      message.error(String(e));
    }
  };

  const removeMembers = async (deviceIds: number[]) => {
    if (!detail || !deviceIds.length) return;
    try {
      const res = await apiPost<{ removed: number; message?: string }>(
        `/admin/device-groups/${detail.id}/members/remove`,
        { device_ids: deviceIds }
      );
      message.success(res.message || `已移除 ${res.removed} 台设备`);
      setSelectedKeys([]);
      await refreshDetail();
    } catch (e) {
      message.error(String(e));
    }
  };

  const openObjectModal = async () => {
    setObjectOpen(true);
    setObjectIds([]);
    setObjectMode("append");
    if (objectOptions.length) return;
    try {
      const rows = await apiGet<Record<string, unknown>[]>(
        "/admin/objects/groups?include_disabled=true"
      );
      setObjectOptions(
        rows.map((r) => ({
          id: r.id as number,
          name: r.name as string,
          groupType: String(r.group_type || ""),
          enabled: Boolean(r.is_enabled),
        }))
      );
    } catch (e) {
      message.error(String(e));
    }
  };

  const submitRouting = async () => {
    try {
      const res = await apiPost<BatchResult>("/admin/client-devices/batch", {
        device_ids: selectedKeys,
        routing_scheme: routingValue,
      });
      message.success(res.message);
      setRoutingOpen(false);
      setSelectedKeys([]);
      await refreshDetail();
    } catch (e) {
      message.error(String(e));
    }
  };

  const submitObjects = async () => {
    try {
      const res = await apiPost<BatchResult>("/admin/client-devices/batch", {
        device_ids: selectedKeys,
        object_group_ids: objectIds,
        object_group_mode: objectMode,
      });
      message.success(res.message);
      setObjectOpen(false);
      setSelectedKeys([]);
      await refreshDetail();
    } catch (e) {
      message.error(String(e));
    }
  };

  const memberIds = useMemo(
    () => new Set<number>((detail?.items ?? []).map((i) => i.id)),
    [detail]
  );

  const addCandidates = useMemo(() => {
    const kw = deviceSearch.trim().toLowerCase();
    return allDevices.filter((d) => {
      if (memberIds.has(d.id)) return false;
      if (!kw) return true;
      return (
        d.name.toLowerCase().includes(kw) || d.deviceKey.toLowerCase().includes(kw)
      );
    });
  }, [allDevices, memberIds, deviceSearch]);

  const groupColumns: ColumnsType<DeviceGroup> = [
    {
      title: "分组",
      key: "name",
      render: (_, group) => (
        <Space>
          {groupDot(group.color)}
          <Button type="link" style={{ padding: 0 }} onClick={() => openDetail(group)}>
            {group.name}
          </Button>
        </Space>
      ),
    },
    {
      title: "成员",
      key: "members",
      render: (_, group) => (
        <Space wrap size={4}>
          <Tag>{group.memberCount} 台</Tag>
          <Tag color="green">在线 {group.onlineCount}</Tag>
          <Tag color="default">离线 {group.offlineCount}</Tag>
          {group.degradedCount ? <Tag color="volcano">异常 {group.degradedCount}</Tag> : null}
          {group.suspendedCount ? <Tag color="orange">关停 {group.suspendedCount}</Tag> : null}
        </Space>
      ),
    },
    {
      title: "代理模式分布",
      key: "routing",
      render: (_, group) => routingTags(group.routingCounts),
    },
    {
      title: "备注",
      dataIndex: "description",
      render: (value: string | null) => value || "—",
    },
    {
      title: "更新时间",
      key: "updatedAt",
      render: (_, group) => (
        <Space direction="vertical" size={0}>
          <span>{formatApiTime(group.updatedAt, "MM-DD HH:mm")}</span>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {formatApiTimeFromNow(group.updatedAt)}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: "操作",
      key: "actions",
      render: (_, group) => (
        <Space wrap>
          <Button size="small" onClick={() => openDetail(group)}>
            查看成员
          </Button>
          {writable ? (
            <Button size="small" icon={<EditOutlined />} onClick={() => openEditor(group)}>
              编辑
            </Button>
          ) : null}
          {perms.canDeleteStructural ? (
            <Popconfirm
              title="删除分组"
              description="仅删除分组与成员关系，设备本身和线路绑定不受影响。"
              okText="确认删除"
              okButtonProps={{ danger: true }}
              onConfirm={() => void deleteGroup(group)}
            >
              <Button size="small" danger icon={<DeleteOutlined />}>
                删除
              </Button>
            </Popconfirm>
          ) : null}
        </Space>
      ),
    },
  ];

  const memberColumns: ColumnsType<ClientDeviceListItem> = [
    {
      title: "设备名称",
      key: "name",
      render: (_, row) => (
        <Space>
          <Link to={`/client-devices/${row.id}`}>
            <Typography.Text strong>{row.name}</Typography.Text>
          </Link>
          {row.codeCleared ? <Tag color="orange">已软恢复</Tag> : null}
        </Space>
      ),
    },
    {
      title: "管控状态",
      key: "online",
      render: (_, row) =>
        row.online ? <Tag color="green">在线</Tag> : <Tag color="red">离线</Tag>,
    },
    {
      title: "业务状态",
      key: "service",
      render: (_, row) => (
        <Tag color={row.serviceState === "active" ? "green" : "orange"}>
          {SERVICE_STATE_LABEL[row.serviceState] ?? row.serviceState}
        </Tag>
      ),
    },
    {
      title: "代理模式",
      key: "routing",
      render: (_, row) => (
        <Tag color={ROUTING_SCHEME_COLOR[row.routingScheme]}>
          {ROUTING_SCHEME_LABEL[row.routingScheme] ?? row.routingScheme}
        </Tag>
      ),
    },
    {
      title: "Agent 版本",
      key: "agentVersion",
      render: (_, row) => row.agentVersion || "—",
    },
    {
      title: "最后在线",
      key: "lastSeen",
      render: (_, row) => (
        <Space direction="vertical" size={0}>
          <span>{formatApiTime(row.lastSeenAt, "MM-DD HH:mm:ss")}</span>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {formatApiTimeFromNow(row.lastSeenAt)}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: "操作",
      key: "actions",
      render: (_, row) => (
        <Space>
          <Link to={`/client-devices/${row.id}`}>详情</Link>
          {writable ? (
            <Popconfirm
              title="移出分组"
              description="只解除分组归属，不改设备配置。"
              okText="确认移出"
              onConfirm={() => void removeMembers([row.id])}
            >
              <Button type="link" danger style={{ padding: 0 }}>
                移出
              </Button>
            </Popconfirm>
          ) : null}
        </Space>
      ),
    },
  ];

  return (
    <div>
      <div
        className="gfc-content-header"
        style={{ display: "flex", justifyContent: "space-between" }}
      >
        <Typography.Title level={4} style={{ margin: 0 }}>
          设备分组
        </Typography.Title>
        <Space>
          <Button icon={<ReloadOutlined />} onClick={() => void loadGroups()}>
            刷新
          </Button>
          {writable ? (
            <Button type="primary" icon={<PlusOutlined />} onClick={() => openEditor(null)}>
              新建分组
            </Button>
          ) : null}
        </Space>
      </div>

      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        message="分组是平台侧的管理单元，可把设备编成多个组；批量改代理模式与对象组订阅只改平台字段，盒子约 3 秒内自动拉取生效。"
      />

      <Table
        rowKey="id"
        loading={loading}
        dataSource={groups}
        pagination={false}
        columns={groupColumns}
        locale={{ emptyText: "暂无分组，点击右上角「新建分组」开始。" }}
      />

      <Drawer
        title={detail ? `分组：${detail.name}` : "分组详情"}
        open={drawerOpen}
        width={1100}
        onClose={() => {
          setDrawerOpen(false);
          setDetail(null);
          setSelectedKeys([]);
        }}
        extra={
          <Button
            size="small"
            icon={<ReloadOutlined />}
            onClick={() => (detail ? void loadDetail(detail.id) : undefined)}
          >
            刷新
          </Button>
        }
      >
        {detail ? (
          <Space direction="vertical" size={12} style={{ width: "100%" }}>
            <Space wrap>
              {groupDot(detail.color)}
              <Tag>{detail.memberCount} 台成员</Tag>
              <Tag color="green">在线 {detail.onlineCount}</Tag>
              <Tag>离线 {detail.offlineCount}</Tag>
              <Tag color="volcano">业务异常 {detail.degradedCount}</Tag>
              <Tag color="orange">业务关停 {detail.suspendedCount}</Tag>
              {detail.description ? (
                <Typography.Text type="secondary">{detail.description}</Typography.Text>
              ) : null}
            </Space>

            <Space wrap>
              {writable ? (
                <>
                  <Button icon={<UserAddOutlined />} onClick={() => void openAddMembers()}>
                    添加成员
                  </Button>
                  <Button
                    disabled={!selectedKeys.length}
                    onClick={() => {
                      setRoutingValue("split");
                      setRoutingOpen(true);
                    }}
                  >
                    批量设代理模式
                  </Button>
                  <Button
                    disabled={!selectedKeys.length}
                    onClick={() => void openObjectModal()}
                  >
                    批量对象组订阅
                  </Button>
                  <Popconfirm
                    title={`移出 ${selectedKeys.length} 台设备`}
                    description="只解除分组归属，不改设备配置。"
                    okText="确认移出"
                    disabled={!selectedKeys.length}
                    onConfirm={() => void removeMembers(selectedKeys)}
                  >
                    <Button danger disabled={!selectedKeys.length}>
                      移出所选
                    </Button>
                  </Popconfirm>
                </>
              ) : null}
              <Typography.Text type="secondary">
                已选 {selectedKeys.length} / {detail.items.length} 台
              </Typography.Text>
            </Space>

            <Table
              rowKey="id"
              size="small"
              loading={detailLoading}
              dataSource={detail.items}
              pagination={{ pageSize: 20, showSizeChanger: false }}
              columns={memberColumns}
              rowSelection={
                writable
                  ? {
                      selectedRowKeys: selectedKeys,
                      onChange: (keys) => setSelectedKeys(keys as number[]),
                    }
                  : undefined
              }
              locale={{ emptyText: "该分组暂无成员，点击「添加成员」加入设备。" }}
            />
          </Space>
        ) : (
          <Typography.Text type="secondary">加载中…</Typography.Text>
        )}
      </Drawer>

      <Modal
        title={editingGroup ? "编辑分组" : "新建分组"}
        open={editorOpen}
        onCancel={() => setEditorOpen(false)}
        onOk={() => void submitEditor()}
        confirmLoading={saving}
        okText="保存"
      >
        <Form form={form} layout="vertical">
          <Form.Item
            name="name"
            label="分组名称"
            rules={[{ required: true, message: "请输入分组名称" }]}
          >
            <Input maxLength={64} placeholder="如：华南节点 / 待升级 v2.1.1" />
          </Form.Item>
          <Form.Item name="description" label="备注">
            <Input.TextArea rows={3} maxLength={512} placeholder="可选，说明分组用途" />
          </Form.Item>
          <Form.Item name="color" label="标识颜色">
            <Select
              allowClear
              placeholder="可选"
              options={COLOR_OPTIONS.map((c) => ({
                value: c.value,
                label: (
                  <Space size={6}>
                    <span
                      style={{
                        display: "inline-block",
                        width: 10,
                        height: 10,
                        borderRadius: "50%",
                        background: c.value,
                      }}
                    />
                    {c.label}
                  </Space>
                ),
              }))}
            />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title="添加成员"
        open={addOpen}
        onCancel={() => setAddOpen(false)}
        onOk={() => void submitAddMembers()}
        okText={`加入 ${addSelected.length} 台`}
        okButtonProps={{ disabled: !addSelected.length }}
        width={820}
      >
        <Space direction="vertical" size={10} style={{ width: "100%" }}>
          <Input.Search
            allowClear
            placeholder="搜索设备名称 / Device Key"
            value={deviceSearch}
            onChange={(e) => setDeviceSearch(e.target.value)}
          />
          <Table
            rowKey="id"
            size="small"
            dataSource={addCandidates}
            pagination={{ pageSize: 10, showSizeChanger: false }}
            rowSelection={{
              selectedRowKeys: addSelected,
              onChange: (keys) => setAddSelected(keys as number[]),
            }}
            locale={{ emptyText: "没有可加入的设备（可能都已在组内）" }}
            columns={[
              { title: "设备名称", dataIndex: "name" },
              {
                title: "管控",
                key: "online",
                render: (_, row: ClientDeviceListItem) =>
                  row.online ? <Tag color="green">在线</Tag> : <Tag color="red">离线</Tag>,
              },
              { title: "Agent 版本", dataIndex: "agentVersion", render: (v: string | null) => v || "—" },
              { title: "Device Key", dataIndex: "deviceKey", render: (v: string) => <Typography.Text code>{v}</Typography.Text> },
            ]}
          />
        </Space>
      </Modal>

      <Modal
        title={`批量设置代理模式（${selectedKeys.length} 台）`}
        open={routingOpen}
        onCancel={() => setRoutingOpen(false)}
        onOk={() => void submitRouting()}
        okText="下发"
      >
        <Space direction="vertical" size={12} style={{ width: "100%" }}>
          <Alert
            type="info"
            showIcon
            message="平台是唯一事实源；下发后盒子在下一次轮询（约 3 秒）拉取并生效。"
          />
          <Select
            style={{ width: "100%" }}
            value={routingValue}
            onChange={(v) => setRoutingValue(v)}
            options={[
              { value: "split", label: "规则分流（按对象组规则）" },
              { value: "global", label: "全局代理（全部走线路）" },
              { value: "direct", label: "直连（不走代理）" },
            ]}
          />
        </Space>
      </Modal>

      <Modal
        title={`批量对象组订阅（${selectedKeys.length} 台）`}
        open={objectOpen}
        onCancel={() => setObjectOpen(false)}
        onOk={() => void submitObjects()}
        okText="下发"
        okButtonProps={{
          disabled: objectMode !== "replace" && !objectIds.length,
        }}
      >
        <Space direction="vertical" size={12} style={{ width: "100%" }}>
          <Alert
            type="info"
            showIcon
            message="追加/移除只影响所选对象组；覆盖会直接用所选列表替换现有订阅。盒子约 15 秒内感知订阅指纹变化。"
          />
          <Select
            style={{ width: "100%" }}
            value={objectMode}
            onChange={(v) => setObjectMode(v)}
            options={[
              { value: "append", label: "追加订阅" },
              { value: "remove", label: "取消订阅" },
              { value: "replace", label: "覆盖为所选列表" },
            ]}
          />
          <Select
            mode="multiple"
            allowClear
            style={{ width: "100%" }}
            placeholder="选择对象组"
            value={objectIds}
            onChange={(v) => setObjectIds(v as number[])}
            optionFilterProp="label"
            options={objectOptions.map((g) => ({
              value: g.id,
              label: `${g.name}${g.enabled ? "" : "（已禁用）"}`,
            }))}
          />
          {objectMode === "replace" && !objectIds.length ? (
            <Typography.Text type="warning">
              覆盖模式且未选择对象组，将清空所选设备的全部对象组订阅。
            </Typography.Text>
          ) : null}
        </Space>
      </Modal>
    </div>
  );
}
