import { Modal } from "antd";

export function confirmClientLineChange(
  deviceName: string,
  fromLabel: string,
  toLabel: string,
  onConfirm: () => Promise<void>
) {
  Modal.confirm({
    title: "确认更换关联线路？",
    content: `设备「${deviceName}」\n当前：${fromLabel}\n目标：${toLabel}\n\n客户端将在下次拉取配置后切换出口，期间可能短暂中断。`,
    okText: "确认更换",
    cancelText: "取消",
    onOk: onConfirm,
  });
}

export function confirmClientLineUnbind(
  deviceName: string,
  fromLabel: string,
  onConfirm: () => Promise<void>
) {
  Modal.confirm({
    title: "确认解除线路绑定？",
    width: 520,
    content:
      `设备「${deviceName}」将解除与「${fromLabel}」的关联。\n\n` +
      "⚠️ 解绑后设备进入「待分配线路」状态：\n" +
      "  • 隧道与流量分流立即停止，回退直连；\n" +
      "  • 设备仍在线，可远程 SSH/Web 管控；\n" +
      "  • 需重新分配线路后才能恢复代理。\n\n" +
      "此操作仅解除绑定、不删除线路记录。确认继续？",
    okText: "确认解除绑定",
    okButtonProps: { danger: true },
    cancelText: "取消",
    onOk: onConfirm,
  });
}

export function confirmProxyModeChange(
  deviceName: string,
  fromLabel: string,
  toLabel: string,
  onConfirm: () => Promise<void>
) {
  Modal.confirm({
    title: "确认切换路由模式？",
    content: `设备「${deviceName}」\n当前：${fromLabel}\n目标：${toLabel}\n\n客户端将在下次拉取配置后应用新的路由工作模式。`,
    okText: "确认切换",
    cancelText: "取消",
    onOk: onConfirm,
  });
}

export function confirmRoutingSchemeChange(
  deviceName: string,
  fromLabel: string,
  toLabel: string,
  onConfirm: () => Promise<void>
) {
  Modal.confirm({
    title: "确认切换代理模式？",
    content: `设备「${deviceName}」\n当前：${fromLabel}\n目标：${toLabel}\n\n客户端将在下次拉取配置后切换流量分流策略。`,
    okText: "确认切换",
    cancelText: "取消",
    onOk: onConfirm,
  });
}
