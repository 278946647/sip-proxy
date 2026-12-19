import { Checkbox, Form, Input, Modal, Select, message } from "antd";
import { useEffect, useState } from "react";
import { apiPost } from "../api/client";
import type { TransportSwitchOut } from "../types";
import { transportLabel } from "../utils/transport";

type Props = {
  open: boolean;
  lineId: number | null;
  currentTransport: "reality" | "awg";
  tid: string;
  onCancel: () => void;
  /** 切换成功或发生 409 冲突（需刷新）后调用；其它错误不调用。 */
  onSwitched: () => void;
};

const REASON_OPTIONS = [
  { label: "UDP 被封锁", value: "udp_blocked" },
  { label: "丢包严重", value: "packet_loss" },
  { label: "延迟过高", value: "latency" },
  { label: "维护操作", value: "maintenance" },
  { label: "其他", value: "other" },
];

/**
 * 传输协议切换二次确认弹窗（ADR-0005 AC-1/AC-2/AC-7）。
 * - awg→reality 调 switch-transport（带 expected_from_transport，服务端 409 防覆盖）；
 * - reality→awg 调 transport/reapply-awg；
 * - 盒子发起的「回退到平台选择」也复用本组件（方向相反即可）。
 */
export function TransportSwitchModal({
  open,
  lineId,
  currentTransport,
  tid,
  onCancel,
  onSwitched,
}: Props) {
  const [form] = Form.useForm();
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (open) form.resetFields();
  }, [open, form, lineId]);

  const targetIsReality = currentTransport === "awg";
  const targetTransport = targetIsReality ? "reality" : "awg";

  const handleOk = async () => {
    try {
      const v = await form.validateFields();
      if (!v.confirmImpact) {
        message.error("请勾选「确认影响」");
        return;
      }
      if (lineId == null) return;
      setSubmitting(true);
      const reasonText = String(v.reasonText || "").trim();
      if (targetIsReality) {
        await apiPost<TransportSwitchOut>(`/admin/lines/${lineId}/switch-transport`, {
          target: "reality",
          reason_category: v.reasonCategory,
          reason_text: reasonText,
          confirm_impact: true,
          expected_from_transport: "awg",
        });
      } else {
        await apiPost<TransportSwitchOut>(`/admin/lines/${lineId}/transport/reapply-awg`, {
          reason_text: reasonText,
          confirm_impact: true,
          expected_from_transport: currentTransport,
        });
      }
      message.success(`已下发切换到 ${transportLabel(targetTransport)}，盒子将在下次心跳执行`);
      onSwitched();
    } catch (e) {
      const msg = String(e);
      // AC-2：服务端 409 表示协议已变化，刷新后让用户重新确认，不静默覆盖。
      if (msg.includes("transport 已变化")) {
        message.warning("协议已变化，列表已刷新，请重新确认");
        onSwitched();
      } else {
        message.error(msg);
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      title={`切换线路 ${tid} 的传输协议`}
      open={open}
      onOk={() => void handleOk()}
      onCancel={onCancel}
      confirmLoading={submitting}
      okText="确认切换"
      cancelText="取消"
      destroyOnClose
      width={520}
    >
      <Form form={form} layout="vertical" preserve={false}>
        <Form.Item label="切换方向">
          <Input
            value={`${transportLabel(currentTransport)}  →  ${transportLabel(targetTransport)}`}
            readOnly
          />
        </Form.Item>
        {targetIsReality ? (
          <Form.Item
            name="reasonCategory"
            label="切换原因分类"
            rules={[{ required: true, message: "请选择原因分类" }]}
          >
            <Select placeholder="选择原因" options={REASON_OPTIONS} />
          </Form.Item>
        ) : null}
        <Form.Item
          name="reasonText"
          label="切换说明"
          rules={[{ required: true, message: "请填写切换说明" }]}
        >
          <Input.TextArea
            rows={3}
            maxLength={2000}
            showCount
            placeholder="例如：现场 awg 被运营商 UDP 封锁，临时切到 vless/reality"
          />
        </Form.Item>
        <Form.Item
          name="confirmImpact"
          valuePropName="checked"
          rules={[
            {
              validator: (_, val) =>
                val
                  ? Promise.resolve()
                  : Promise.reject(new Error("请勾选确认影响")),
            },
          ]}
        >
          <Checkbox>
            我确认切换会使盒子重新渲染出口与 DNS（reality 走 TCP/53），并在切换期间出现短暂中断
          </Checkbox>
        </Form.Item>
      </Form>
    </Modal>
  );
}
