"""把 AWG peer 的真实 endpoint 同步进 nft 的 bypass_ip 集合。

节点封装包的出口就是 peer endpoint（客户端盒子的真实 WAN 出口）。它必须在
bypass_ip 里，否则一旦被 mark/策略路由牵回隧道就会自环空转（CPU 200%）。

endpoint 由 amneziawg 内核自己维护，比任何"自报公网 IP"都可靠——盒子在隧道
连通时用 ip.gs 之类接口测到的是国际出口（103.x），不是国内 WAN（36.x），
所以这里只以 `awg show <iface> dump` 为事实来源。

只做增量新增，不删除：peer 消失后残留的 endpoint 只是少走一次代理，无害；
而平台下发的静态条目（节点公网 IP、SOCKS 上游）必须原样保留。
"""
from __future__ import annotations

import ipaddress
import re
import subprocess
from pathlib import Path
from typing import Iterable

SET_TABLE = "inet gfc"
SET_NAME = "bypass_ip"


def parse_awg_dump(text: str) -> list[str]:
    """`awg show <iface> dump` → peer endpoint 的 IPv4 列表（去重、保序）。

    dump 首行是接口信息（private/public key、listen port、fwmark），peer 行
    第 3 列才是 endpoint（ip:port 或 [v6]:port），因此按 IP 可解析性过滤，
    不依赖行号。
    """
    out: list[str] = []
    seen: set[str] = set()
    for line in text.splitlines():
        cols = line.split("\t")
        if len(cols) < 3:
            continue
        endpoint = cols[2].strip()
        if not endpoint or endpoint in ("(none)", "none"):
            continue
        host = endpoint.rsplit(":", 1)[0].strip("[]")
        try:
            addr = ipaddress.ip_address(host)
        except ValueError:
            continue
        if addr.version != 4 or addr.is_unspecified:
            continue
        ip = str(addr)
        if ip not in seen:
            seen.add(ip)
            out.append(ip)
    return out


def _run(args: list[str]) -> tuple[bool, str]:
    try:
        r = subprocess.run(args, capture_output=True, text=True, timeout=10, check=False)
    except (OSError, subprocess.SubprocessError) as exc:  # noqa: BLE001
        return False, str(exc)
    return r.returncode == 0, (r.stdout or r.stderr or "").strip()


def collect_endpoints(ifaces: Iterable[str]) -> list[str]:
    out: list[str] = []
    for iface in ifaces:
        name = (iface or "").strip()
        if not name:
            continue
        ok, text = _run(["awg", "show", name, "dump"])
        if not ok:
            continue
        for ip in parse_awg_dump(text):
            if ip not in out:
                out.append(ip)
    return out


def _current_elements() -> set[str] | None:
    ok, text = _run(["nft", "list", "set", SET_TABLE, SET_NAME])
    if not ok:
        return None  # 表/集合还不存在（尚未 apply 过配置）
    m = re.search(r"elements = \{(.*?)\}", text, re.S)
    if not m:
        return set()
    return {x.strip() for x in m.group(1).split(",") if x.strip()}


def sync_bypass_endpoints(
    ifaces: Iterable[str], state_dir: Path | str | None = None
) -> list[str]:
    """把 awg 的 peer endpoint 增量并入 bypass_ip，返回需要落日志的消息。

    state_dir 参数保留兼容旧调用点，本实现不再使用状态文件：成员判断直接读
    集合本身，重复执行是幂等的。
    """
    want = collect_endpoints(ifaces)
    if not want:
        return []
    present = _current_elements()
    if present is None:
        return []
    normalised = {item.split("/")[0] for item in present}
    messages: list[str] = []
    for ip in want:
        if ip in normalised:
            continue
        ok, out = _run(["nft", "add", "element", SET_TABLE, SET_NAME, "{", ip, "}"])
        if ok:
            messages.append(f"bypass += {ip} (awg endpoint)")
        else:
            messages.append(f"bypass add {ip} failed: {out}")
    return messages
