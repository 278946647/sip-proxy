// 传输协议展示与一致性判定的小工具（ADR-0005 D5 映射：盒子 vless ↔ 平台 reality）。

/** 盒子上报的主出口 actual（awg/vless/...）→ 平台 Line.transport 取值（awg/reality）。 */
export function boxEgressToPlatform(
  v: string | null | undefined
): "reality" | "awg" | null {
  const t = String(v || "").trim().toLowerCase();
  if (["vless", "reality", "singbox", "sing-box", "tun"].includes(t)) return "reality";
  if (["awg", "awg0", "amneziawg", "wireguard"].includes(t)) return "awg";
  return null;
}

export function transportLabel(t: string | null | undefined): string {
  return t === "awg" ? "AWG" : "Reality / VLESS";
}

export function transportShortLabel(t: string | null | undefined): string {
  return t === "awg" ? "AWG" : "Reality";
}

/** 最近一次 transport 变更是否由盒子自动同步触发（operator_id=system）。 */
export function isBoxInitiated(line: {
  transportUpdatedBy: string | null;
}): boolean {
  return (line.transportUpdatedBy || "").trim().toLowerCase() === "system";
}

/** 平台选择与盒子上报是否一致（盒子未上报时返回 null 表示无法判定）。 */
export function transportAgreement(
  platform: string,
  boxActual: string | null | undefined
): boolean | null {
  const box = boxEgressToPlatform(boxActual);
  if (box == null) return null;
  return box === platform;
}
