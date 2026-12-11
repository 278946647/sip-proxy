import {
  Button,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
  message,
} from "antd";
import { ImportOutlined, PlusOutlined } from "@ant-design/icons";
import { useEffect, useMemo, useState } from "react";
import { apiDelete, apiGet, apiPost, apiPut } from "../api/client";
import { getUser } from "../api/auth";
import { canWrite } from "../utils/permissions";
import { formatApiTime } from "../utils/datetime";

const GROUP_TYPES: { value: string; label: string; color: string; hint: string }[] = [
  { value: "ip", label: "IP/网段", color: "blue", hint: "每行一条 CIDR 或 IP，如 192.168.0.0/16" },
  { value: "domain", label: "域名", color: "cyan", hint: "每行一条域名，如 www.google.com 或 *.github.com" },
  { value: "app", label: "应用条目", color: "purple", hint: "每行 JSON 对象: {\"type\":\"domain\",\"value\":\"...\"} 或 {\"type\":\"ip\",\"value\":\"...\"}" },
  { value: "geosite", label: "GeoSite", color: "orange", hint: "盒子本地解析，items 留空或写 geosite 标签名" },
  { value: "geoip", label: "GeoIP", color: "gold", hint: "盒子本地解析，items 留空或写国家代码如 CN, US" },
];

interface ObjectGroup {
  id: number;
  name: string;
  group_type: string;
  description: string | null;
  items: unknown[];
  version: number;
  is_enabled: boolean;
  created_at: string | null;
  updated_at: string | null;
}

function groupTypeMeta(t: string) {
  return GROUP_TYPES.find((g) => g.value === t) ?? { value: t, label: t, color: "default", hint: "" };
}

function parseItemsInput(text: string, groupType: string): unknown[] {
  const lines = text
    .split("\n")
    .map((s) => s.trim())
    .filter((s) => s.length > 0);
  if (groupType === "app") {
    const out: unknown[] = [];
    for (const line of lines) {
      // 优先尝试 JSON 对象
      if (line.startsWith("{") || line.startsWith("[")) {
        try {
          out.push(JSON.parse(line));
          continue;
        } catch {
          /* fallback */
        }
      }
      // 简化格式: "domain:xxx" 或 "ip:xxx"
      const colon = line.indexOf(":");
      if (colon > 0) {
        const t = line.slice(0, colon).trim();
        const v = line.slice(colon + 1).trim();
        if ((t === "domain" || t === "ip") && v) {
          out.push({ type: t, value: v });
          continue;
        }
      }
      // 默认按 domain 处理
      out.push({ type: "domain", value: line });
    }
    return out;
  }
  // ip / domain / geosite / geoip → 纯字符串数组
  return lines;
}

function formatItemsPreview(items: unknown[], groupType: string): string {
  if (!items || items.length === 0) return "(空)";
  const head = items.slice(0, 3);
  const tail = items.length > 3 ? ` ... (+${items.length - 3})` : "";
  const render = (x: unknown) => {
    if (typeof x === "string") return x;
    try {
      return JSON.stringify(x);
    } catch {
      return String(x);
    }
  };
  return head.map(render).join(", ") + tail + `  (共 ${items.length} 条)`;
}

export function ObjectGroupsPage() {
  const [rows, setRows] = useState<ObjectGroup[]>([]);
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<ObjectGroup | null>(null);
  const [form] = Form.useForm();
  const [itemsText, setItemsText] = useState("");
  const [importLoading, setImportLoading] = useState(false);
  const writable = canWrite(getUser());

  const load = async () => {
    const data = await apiGet<ObjectGroup[]>("/admin/objects/groups?include_disabled=true");
    setRows(data);
  };

  useEffect(() => {
    void load().catch((e) => message.error(String(e)));
  }, []);

  const importLiveCatalog = () => {
    Modal.confirm({
      title: "从直播源导入对象组？",
      content:
        "将直播源中 active / draft 状态的 FQDN / 域名后缀 / IP 段转换为「应用条目」对象组，名称前缀为「直播源 · 」。同名对象组会跳过，不覆盖手工修改；新对象组不会自动下发给盒子，需在设备详情里手工订阅。",
      okText: "开始导入",
      cancelText: "取消",
      onOk: async () => {
        setImportLoading(true);
        try {
          const res = await apiPost<{
            created: { id: number; name: string; items: number }[];
            skipped: { id: number; name: string }[];
            sourceEndpoints: number;
          }>("/admin/objects/groups/import-live-catalog", {});
          message.success(
            `导入完成：新建 ${res.created.length} 个、跳过 ${res.skipped.length} 个（来源端点 ${res.sourceEndpoints} 条）`
          );
          await load();
        } catch (e) {
          message.error(String(e));
        } finally {
          setImportLoading(false);
        }
      },
    });
  };

  const stats = useMemo(() => {
    const enabled = rows.filter((r) => r.is_enabled).length;
    return { total: rows.length, enabled, disabled: rows.length - enabled };
  }, [rows]);

  const submit = async () => {
    try {
      const v = await form.validateFields();
      const items = parseItemsInput(itemsText, v.group_type);
      const body = {
        name: v.name as string,
        group_type: v.group_type as string,
        description: (v.description as string) || null,
        items,
        is_enabled: v.is_enabled !== false,
      };
      if (editing) {
        await apiPut(`/admin/objects/groups/${editing.id}`, body);
        message.success("已更新");
      } else {
        await apiPost("/admin/objects/groups", body);
        message.success("已创建");
      }
      setOpen(false);
      setEditing(null);
      form.resetFields();
      setItemsText("");
      await load();
    } catch (e) {
      message.error(String(e));
    }
  };

  return (
    <div>
      <div style={{ display: "flex", justifyContent: "space-between", marginBottom: 16 }}>
        <Typography.Title level={4} style={{ margin: 0 }}>
          对象目录中心
        </Typography.Title>
        {writable && (
          <Space>
            <Button icon={<ImportOutlined />} loading={importLoading} onClick={importLiveCatalog}>
              从直播源导入
            </Button>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing(null);
                form.resetFields();
                setItemsText("");
                setOpen(true);
              }}
            >
              添加对象组
            </Button>
          </Space>
        )}
      </div>

      <Space size="large" style={{ marginBottom: 16 }}>
        <Typography.Text>
          总计 <Typography.Text strong>{stats.total}</Typography.Text>
        </Typography.Text>
        <Typography.Text type="success">
          启用 <Typography.Text strong>{stats.enabled}</Typography.Text>
        </Typography.Text>
        <Typography.Text type="secondary">
          禁用 <Typography.Text strong>{stats.disabled}</Typography.Text>
        </Typography.Text>
      </Space>

      <Table
        rowKey="id"
        dataSource={rows}
        columns={[
          { title: "#", dataIndex: "id", width: 56 },
          { title: "名称", dataIndex: "name", width: 180 },
          {
            title: "类型",
            dataIndex: "group_type",
            width: 110,
            render: (v: string) => {
              const m = groupTypeMeta(v);
              return <Tag color={m.color}>{m.label}</Tag>;
            },
          },
          {
            title: "条目数",
            dataIndex: "items",
            width: 90,
            render: (v: unknown[]) => (v ? v.length : 0),
          },
          {
            title: "内容预览",
            dataIndex: "items",
            ellipsis: true,
            render: (v: unknown[], r: ObjectGroup) => formatItemsPreview(v, r.group_type),
          },
          {
            title: "版本",
            dataIndex: "version",
            width: 70,
            render: (v: number) => <Tag>{v}</Tag>,
          },
          {
            title: "启用",
            dataIndex: "is_enabled",
            width: 80,
            render: (v: boolean) =>
              v ? <Tag color="green">启用</Tag> : <Tag color="default">禁用</Tag>,
          },
          { title: "描述", dataIndex: "description", ellipsis: true, render: (v) => v || "-" },
          {
            title: "更新时间",
            dataIndex: "updated_at",
            width: 170,
            render: (v) => (v ? formatApiTime(v) : "-"),
          },
          {
            title: "操作",
            width: 180,
            render: (_, r) => (
              <>
                {writable && (
                  <Button
                    type="link"
                    onClick={() => {
                      setEditing(r);
                      const meta = groupTypeMeta(r.group_type);
                      form.setFieldsValue({
                        name: r.name,
                        group_type: r.group_type,
                        description: r.description,
                        is_enabled: r.is_enabled,
                      });
                      // items → 文本
                      const arr = (r.items ?? []) as unknown[];
                      setItemsText(
                        arr
                          .map((x) =>
                            typeof x === "string" ? x : JSON.stringify(x),
                          )
                          .join("\n"),
                      );
                      setOpen(true);
                      // 触发一次类型 hint 更新
                      setTimeout(() => form.setFieldsValue({ group_type: r.group_type }), 0);
                      void meta;
                    }}
                  >
                    编辑
                  </Button>
                )}
                {writable && (
                  <Button
                    type="link"
                    danger
                    onClick={async () => {
                      Modal.confirm({
                        title: `删除对象组 "${r.name}"?`,
                        content: "删除后盒子下次同步会自动丢弃这条对象组数据",
                        okText: "删除",
                        okButtonProps: { danger: true },
                        cancelText: "取消",
                        onOk: async () => {
                          await apiDelete(`/admin/objects/groups/${r.id}`);
                          message.success("已删除");
                          await load();
                        },
                      });
                    }}
                  >
                    删除
                  </Button>
                )}
              </>
            ),
          },
        ]}
      />

      <Modal
        title={editing ? `编辑对象组 #${editing.id}` : "新建对象组"}
        open={open}
        onOk={() => void submit()}
        onCancel={() => {
          setOpen(false);
          setEditing(null);
          form.resetFields();
          setItemsText("");
        }}
        destroyOnClose
        width={640}
      >
        <Form form={form} layout="vertical">
          <Form.Item
            name="name"
            label="名称"
            rules={[{ required: true, message: "请输入名称" }, { max: 128 }]}
          >
            <Input placeholder="如 GitHub 域名组 / OneDrive IP 段" />
          </Form.Item>
          <Form.Item
            name="group_type"
            label="类型"
            rules={[{ required: true }]}
          >
            <Select
              options={GROUP_TYPES.map((t) => ({
                value: t.value,
                label: `${t.label}  (${t.value})`,
              }))}
              onChange={(v) => {
                const hint = GROUP_TYPES.find((t) => t.value === v)?.hint ?? "";
                form.setFields([
                  { name: "group_type", value: v },
                ]);
                void hint;
              }}
            />
          </Form.Item>
          <Form.Item noStyle shouldUpdate={(prev, cur) => prev.group_type !== cur.group_type}>
            {({ getFieldValue }) => {
              const gt = getFieldValue("group_type") as string;
              const hint = groupTypeMeta(gt).hint;
              return (
                <Form.Item label="条目列表" extra={hint}>
                  <Input.TextArea
                    value={itemsText}
                    onChange={(e) => setItemsText(e.target.value)}
                    rows={8}
                    placeholder={
                      gt === "app"
                        ? "{\"type\":\"domain\",\"value\":\"github.com\"}\n{\"type\":\"ip\",\"value\":\"140.82.114.4/32\"}"
                        : "每行一条"
                    }
                  />
                </Form.Item>
              );
            }}
          </Form.Item>
          <Form.Item name="description" label="描述">
            <Input.TextArea rows={2} placeholder="可选" />
          </Form.Item>
          <Form.Item name="is_enabled" label="启用" valuePropName="checked" initialValue={true}>
            <Switch />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
