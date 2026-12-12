import { useEffect, useRef, useState } from "react";
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Input,
  Modal,
  Space,
  Table,
  Tag,
  Typography,
  message,
} from "antd";
import { apiDownload, apiGet, apiPost } from "../api/client";
import { formatApiTime } from "../utils/datetime";
import { formatBytes } from "../components/TrafficChart";

type Archive = {
  filename: string;
  size: number;
  modified_at: string;
  has_sha256: boolean;
};

type BackupList = {
  archives: Archive[];
  last: { time?: string; file?: string; size?: string; artifacts?: number } | null;
  running: { id: string; type: string; archive?: string }[];
};

type Task = {
  id: string;
  type: string;
  status: string;
  archive?: string;
  started_at?: string;
  finished_at?: string;
  returncode?: number;
  error?: string;
  log_tail?: string;
};

const taskTypeLabel = (t: string) => (t === "restore" ? "还原" : "备份");

export function SettingsBackupPage() {
  const [list, setList] = useState<BackupList | null>(null);
  const [loading, setLoading] = useState(false);
  const [fullBackup, setFullBackup] = useState(false);
  const [task, setTask] = useState<Task | null>(null);
  const [reconnecting, setReconnecting] = useState(false);
  const [restoreTarget, setRestoreTarget] = useState<Archive | null>(null);
  const [restoreConfirm, setRestoreConfirm] = useState("");
  const pollTimer = useRef<number | null>(null);

  const load = async () => {
    setLoading(true);
    try {
      const data = await apiGet<BackupList>("/admin/backups");
      setList(data);
      // 页面打开时若已有进行中的任务，自动接续轮询
      if (!task && data.running.length > 0) {
        void pollTask(data.running[0].id, data.running[0].type === "restore");
      }
    } catch (e) {
      message.error(String(e));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
    return () => {
      if (pollTimer.current) window.clearTimeout(pollTimer.current);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const pollTask = async (id: string, isRestore: boolean) => {
    try {
      const t = await apiGet<Task>(`/admin/backups/tasks/${id}`);
      setTask(t);
      setReconnecting(false);
      if (t.status === "running") {
        pollTimer.current = window.setTimeout(() => void pollTask(id, isRestore), 3000);
      } else {
        if (t.status === "success") {
          message.success(`${taskTypeLabel(t.type)}完成`);
        } else {
          message.error(`${taskTypeLabel(t.type)}失败${t.error ? `：${t.error}` : ""}`);
        }
        void load();
      }
    } catch {
      // 还原会停止 API 容器，连接失败属预期，持续重试直到服务恢复
      setReconnecting(true);
      setTask((prev) => prev ?? { id, type: isRestore ? "restore" : "backup", status: "running" });
      pollTimer.current = window.setTimeout(() => void pollTask(id, isRestore), 5000);
    }
  };

  const startBackup = async () => {
    try {
      const res = await apiPost<{ task_id: string }>("/admin/backups", { full: fullBackup });
      message.info("备份任务已提交");
      void pollTask(res.task_id, false);
    } catch (e) {
      message.error(String(e));
    }
  };

  const doRestore = async (filename: string) => {
    setRestoreTarget(null);
    setRestoreConfirm("");
    Modal.confirm({
      title: "服务即将中断",
      type: "warning",
      content: "还原将停止并重建 API 容器，页面会短暂失联。完成后将自动恢复，请勿关闭页面。",
      okText: "知道了，开始还原",
      cancelText: "取消",
      onOk: async () => {
        try {
          const res = await apiPost<{ task_id: string }>(
            `/admin/backups/${encodeURIComponent(filename)}/restore`,
            {}
          );
          message.info("还原任务已提交");
          void pollTask(res.task_id, true);
        } catch (e) {
          message.error(String(e));
        }
      },
    });
  };

  return (
    <div>
      <Typography.Title level={4} style={{ marginBottom: 8 }}>
        备份与还原
      </Typography.Title>
      <Typography.Paragraph type="secondary" style={{ marginBottom: 16 }}>
        归档数据库与配置，可随时下载或还原。还原为高危操作，会覆盖当前数据并短暂中断服务。
      </Typography.Paragraph>

      <Card size="small" style={{ marginBottom: 16 }}>
        <Space wrap>
          <Checkbox checked={fullBackup} onChange={(e) => setFullBackup(e.target.checked)}>
            包含制品（全量备份，体积较大）
          </Checkbox>
          <Button type="primary" onClick={() => void startBackup()}>
            立即备份
          </Button>
          {list?.last?.time ? (
            <Typography.Text type="secondary">
              最近备份：{formatApiTime(list.last.time)}
              {list.last.size ? `（${list.last.size}）` : ""}
            </Typography.Text>
          ) : null}
        </Space>
      </Card>

      {task && task.status === "running" ? (
        <Card
          size="small"
          style={{ marginBottom: 16 }}
          title={`进行中：${taskTypeLabel(task.type)}${task.archive ? ` · ${task.archive}` : ""}`}
          extra={reconnecting ? <Tag color="orange">服务重启中，重连…</Tag> : <Tag color="processing">运行中</Tag>}
        >
          {task.log_tail ? (
            <pre
              style={{
                background: "#f6f8fa",
                padding: 12,
                borderRadius: 6,
                fontSize: 12,
                maxHeight: 240,
                overflow: "auto",
                margin: 0,
              }}
            >
              {task.log_tail}
            </pre>
          ) : (
            <Typography.Text type="secondary">任务执行中…</Typography.Text>
          )}
        </Card>
      ) : null}

      <Table
        rowKey="filename"
        loading={loading}
        dataSource={list?.archives ?? []}
        pagination={{ pageSize: 10, showSizeChanger: false }}
        columns={[
          {
            title: "归档文件",
            dataIndex: "filename",
            render: (v: string, r) => (
              <Space>
                <Typography.Text copyable style={{ fontFamily: "monospace" }}>
                  {v}
                </Typography.Text>
                {list?.last?.file === v ? <Tag color="blue">最新</Tag> : null}
                {r.has_sha256 ? <Tag color="green">sha256</Tag> : null}
              </Space>
            ),
          },
          { title: "大小", dataIndex: "size", render: (v: number) => formatBytes(v), width: 110 },
          {
            title: "备份时间",
            dataIndex: "modified_at",
            render: (v: string) => formatApiTime(v),
            width: 180,
          },
          {
            title: "操作",
            width: 180,
            render: (_, r: Archive) => (
              <Space>
                <Button
                  type="link"
                  onClick={() => void apiDownload(`/admin/backups/${r.filename}`, r.filename)}
                >
                  下载
                </Button>
                <Button
                  type="link"
                  danger
                  onClick={() => {
                    setRestoreTarget(r);
                    setRestoreConfirm("");
                  }}
                >
                  还原
                </Button>
              </Space>
            ),
          },
        ]}
      />

      <Modal
        open={restoreTarget != null}
        title="确认还原备份"
        onCancel={() => {
          setRestoreTarget(null);
          setRestoreConfirm("");
        }}
        onOk={() => {
          if (restoreTarget && restoreConfirm === restoreTarget.filename) {
            void doRestore(restoreTarget.filename);
          }
        }}
        okButtonProps={{
          danger: true,
          disabled: restoreTarget ? restoreConfirm !== restoreTarget.filename : true,
        }}
        okText="开始还原"
      >
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 16 }}
          message="还原将用该归档覆盖当前数据库，API 服务会短暂中断。"
          description="还原前系统会自动把当前库备份到 pre-restore-*.db，出现问题可回滚。请确认归档来源可信。"
        />
        <Typography.Paragraph>
          请输入归档文件名以确认操作：
          <Typography.Text code copyable>
            {restoreTarget?.filename}
          </Typography.Text>
        </Typography.Paragraph>
        <Input
          value={restoreConfirm}
          onChange={(e) => setRestoreConfirm(e.target.value)}
          placeholder="输入上方文件名"
        />
      </Modal>
    </div>
  );
}
