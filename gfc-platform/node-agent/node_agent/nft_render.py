"""Forward-node nftables renderer — must match docs/NFT_ARCHITECTURE.md §13."""
from __future__ import annotations

TPROXY_MARK = "0x00000100"
LOCAL_EGRESS_MARK = "0x00000001"
RFC1918 = "10.0.0.0/8, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/8"
OUTPUT_LOCAL = "10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/8"


def _fmt_bypass(cidrs: list[str]) -> str:
    parts: list[str] = []
    for raw in cidrs:
        c = raw.strip()
        if not c:
            continue
        parts.append(c if "/" in c else f"{c}/32")
    return ", ".join(parts)


def render_forward_nft(
    *,
    wan_iface: str,
    tproxy_iface: str,
    tproxy_port: int,
    bypass_cidrs: list[str] | None = None,
    awg_iface: str | None = None,
    awg_port: int | None = None,
) -> str:
    elems = _fmt_bypass(bypass_cidrs or [])
    bypass_body = "    type ipv4_addr\n    flags interval"
    if elems:
        bypass_body += f"\n    elements = {{ {elems} }}"
    bypass_block = f"""
  set bypass_ip {{
{bypass_body}
  }}"""
    awg_guard = ""
    awg_rules = ""
    if awg_iface:
        if awg_port:
            awg_guard = f'    iifname "{awg_iface}" udp dport {awg_port} return\n'
        if awg_iface != tproxy_iface:
            awg_rules = (
                f'    iifname "{awg_iface}" meta l4proto tcp meta mark set {TPROXY_MARK} '
                f"tproxy ip to :{tproxy_port} accept\n"
                f'    iifname "{awg_iface}" meta l4proto udp meta mark set {TPROXY_MARK} '
                f"tproxy ip to :{tproxy_port} accept\n"
            )
    wan = (wan_iface or "").strip()
    wan_loop_guard = ""
    if wan:
        wan_loop_guard = (
            f'    iifname "{wan}" tcp dport {tproxy_port} counter drop\n'
            f'    iifname "{wan}" udp dport {tproxy_port} counter drop\n'
        )
    return f"""#!/usr/sbin/nft -f
# GFC forward node — see docs/NFT_ARCHITECTURE.md
table inet gfc {{{bypass_block}
  chain prerouting {{
    type filter hook prerouting priority mangle; policy accept;
    meta mark {TPROXY_MARK} return
    # Loop guard: a plain (non-TPROXY) connection to the tproxy port carries no
    # original destination, so sing-box retargets it at its own listener and
    # self-loops (8k TIME-WAIT, CPU 200%). The self-dial always returns on
    # "lo"; an external direct hit comes from the WAN. Drop only those two, so
    # every tunnel iface (awg0 / awg1 / tun0 ..., any count) stays untouched.
    iifname "lo" tcp dport {tproxy_port} counter drop
    iifname "lo" udp dport {tproxy_port} counter drop
{wan_loop_guard}    ip daddr {{ {RFC1918} }} return
    # Loop guard (ingress): any client reaching the node's own IP on the tproxy
    # port would be re-injected into sing-box and loop. Drop + count instead.
    ip daddr @bypass_ip tcp dport {tproxy_port} counter drop
    ip daddr @bypass_ip udp dport {tproxy_port} counter drop
    ip daddr @bypass_ip return
    iifname "{wan_iface}" return
{awg_guard}    iifname "{tproxy_iface}" meta l4proto tcp meta mark set {TPROXY_MARK} tproxy ip to :{tproxy_port} accept
    iifname "{tproxy_iface}" meta l4proto udp meta mark set {TPROXY_MARK} tproxy ip to :{tproxy_port} accept
{awg_rules}  }}

  chain output {{
    type route hook output priority mangle; policy accept;
    meta mark != 0x00000000 return
    tcp dport 212 return
    # SSH 保护：本机 SSH 服务发出的回程包（sport=22/212）绝不打标进代理路径。
    # 只豁免 dport 212 护不住回程包（其 dport 是客户端随机端口），曾导致
    # 回程被 fwmark 0x1 导进无网关的 table 1 而 SSH 断联。
    tcp sport 22 return
    tcp sport 212 return
    ip daddr {{ {OUTPUT_LOCAL} }} return
    # Loop guard: never dial the node's own public IP / upstream SOCKS hosts on the
    # local tproxy port. sing-box "direct" hairpinning to it caused an endless
    # self-loop (16k TIME-WAIT, CPU 200%, 670MB/day log).
    ip daddr @bypass_ip tcp dport {tproxy_port} counter drop
    ip daddr @bypass_ip udp dport {tproxy_port} counter drop
    ip daddr @bypass_ip return
    meta mark set {LOCAL_EGRESS_MARK}
    ct mark set meta mark
    oifname "{wan_iface}" return
  }}
}}
"""
