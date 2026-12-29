# GFC Network Data Plane — NFT Architecture (Authoritative)

**Status:** Single source of truth for all GFC nftables rules.  
**Scope:** GFC Client (ImmortalWrt / Ubuntu gateway) and GFC Forward Node.  
**Supersedes:** Any conflicting nft descriptions in `GFC_GATEWAY_CORE.md`, `ARCHITECTURE.md`, generator comments, or AI-generated shortcuts.

**Companion:** [`docs/UNBOUND_ARCHITECTURE.md`](UNBOUND_ARCHITECTURE.md) · [`docs/SINGBOX_ARCHITECTURE.md`](SINGBOX_ARCHITECTURE.md) · [`docs/BYPASS_MODE.md`](BYPASS_MODE.md) · [`docs/TRANSPARENT_MODE.md`](TRANSPARENT_MODE.md) (transparent ingress; steal layer `netdev gfc_trans`)

If generated runtime rules differ from this document, **the generator is wrong** — not this document.

---

## 1. Change control

| Action | Required |
|--------|----------|
| Add/remove/reorder a rule | User explicit approval in chat or issue |
| Rename table / chain / set | Architecture review + user approval |
| Change mark values or hook priority | User approval + update this file first |
| Replace `bypass_ip` / `TO_CN` with skuid bypass | **Forbidden** |

See also: `.cursor/rules/nft-no-change-without-approval.mdc`

---

## 2. Data plane principles (fixed — do not alter)

### GFC Client

Packet flow is fixed. Only the **user ingress interface** and **match conditions** change with `proxy_mode`. Tables, chains, marks, and hook priorities do not change.

**Gateway (`proxy_mode=gateway`, default):**

```
LAN (customer + management)
 ↓
PREROUTING (ct mark)        chain: prerouting_mangle_ct
 ↓
PREROUTING (classification) chain: prerouting_mangle_route
 ↓
FORWARD                     chain: gfc_forward
 ↓
WAN / gfctun

Local process:
OUTPUT → policy routing → WAN / gfctun
```

**Bypass (`proxy_mode=bypass`) — ratified Option B:**

```
Customer hosts (GW = GFC WAN IP; saddr ∈ @customer_hosts) → WAN
Management hosts → LAN (independent subnet; never bridged to WAN; mini-gateway retained)
 ↓
PREROUTING (ct mark / classify) — same chains; WAN matches require saddr @customer_hosts
 ↓
FORWARD → WAN (China / non-proxy) or gfctun (international)

Local process:
OUTPUT → policy routing → WAN / gfctun   (identical to gateway)
```

LAN remains an independent management network for the life of the device. In bypass, LAN keeps **mini-gateway** capability (management hosts may use GFC as default gateway for domestic + cross-border).

**Transparent (`proxy_mode=transparent`) — ratified in [`TRANSPARENT_MODE.md`](TRANSPARENT_MODE.md); steal layer §9.4:**

```
isp_port + cpe_port = br-trans (L2 cable; no interconnect IP; management LAN never enslaved)
Default: L2 forward (no customer SNAT, no TTL decrement, no ARP ownership of CE once learned)
netdev gfc_trans steal: recursive DNS :53 (if dns_hijack on, or dest=DNS VIP) and international TCP
     → fwd to gfc-ce-fwd (veth RX on gfc-ce) → existing inet gfc classification / mark 0x2023 → table 2022 → gfctun
GFC originated: hitchhike learned CE IP; return 5-tuple @hitch_reply punt to local
```

IPv4-only classification for stolen traffic matches the rest of this document. Untagged IPv6 / PPPoE / tagged frames: L2 pass unless `TRANSPARENT_MODE.md` says otherwise. `bridge-nf-call-iptables` stays **0**.

### GFC Forward Node

```
Inbound (TPROXY iface)
 ↓
TPROXY → sing-box → SOCKS → Reality → Internet

Local egress:
OUTPUT → policy routing → WAN
```

No implementation may change this packet flow.

**IPv4:** Current validated rules use `ip` / `inet` with IPv4 matches. IPv6 requires architecture review before changes.

---

## 3. Mark lifecycle (Client — mandatory)

```
User packet (gateway: iif LAN; bypass customer: iif WAN + saddr @customer_hosts):
  PREROUTING  ct mark = 0x2023 (only for matched user traffic)
       ↓
  meta mark (sync from ct mark where applicable; TO_CN / RFC1918 leave meta mark 0)
       ↓
  FORWARD
       ↓
  conntrack
       ↓
  OUTPUT (local) / policy route (fwmark 0x2023 → table 2022 → gfctun)
```

- Never replace ct mark with meta mark only.
- Never remove conntrack synchronization.
- Always keep **ct mark** and **meta mark** synchronized per the reference rules below.
- Bypass: never assign user ct mark to `fib daddr type { local, broadcast, multicast }`, `iifname gfctun`, or WAN packets whose `saddr` is outside `@customer_hosts`.

---

## 4. Mark values (defaults)

| Role | Mark | Policy table |
|------|------|----------------|
| Client — proxy traffic | `0x00002023` | `2022` → `gfctun` |
| Forward Node — local egress | `0x00000001` | `1` → default via WAN |
| Forward Node — TPROXY traffic | `0x00000100` | `100` → local default dev `lo` |

Override only via explicit deployment configuration; values must stay consistent within one deployment.

All `fwmark` references in policy routing use hexadecimal notation (`0x` prefix).

---

## 5. Hook priority (mandatory order)

```
DNS Hijack     dstnat   priority -100
       ↓
Connection Mark mangle  priority -150   (client: prerouting_mangle_ct)
       ↓
Classification filter  priority 0      (client: prerouting_mangle_route)
       ↓
Forward        filter
       ↓
Output route   route hook output, priority filter
```

Changing hook priority is prohibited without user approval and an update to this file.

---

## 6. GFC Client — mandatory tables

| Table | Family | Purpose |
|-------|--------|---------|
| `nat` | `inet` | SNAT / masquerade. Gateway: all `oif WAN`. Bypass: **only** `ip saddr <lan_subnet>` (management mini-gateway). Transparent: management `oif isp` `ip saddr <lan_subnet>` SNAT to learned CE; DNS reply `snat to ct original daddr`. |
| `gfc_dns_hijack` | `inet` | DNS redirect to local `:53`. Gateway: `iif LAN`. Bypass: `iif LAN` plus `iif WAN` + `saddr @customer_hosts` (with local-dest skip). Transparent: **no** naked `redirect` on the cable; trampoline `dnat ip to` DNS VIP on `iif gfc-ce` / **`br-trans`** / isp / **cpe** (MAC-punt RX when veth is missing). |
| `gfc` | `inet` | Classification, forward sync, output routing |
| `gfc_trans` | `netdev` | **Transparent only.** Steal + TX MAC on isp/cpe. Not an inet table; do not merge into `gfc`. |

Do not merge tables. Do not rename tables. Do not open `bridge-nf-call-iptables` to pull L2 frames into inet conntrack.

---

## 7. GFC Client — mandatory chains

| Chain | Hook | Priority | Type |
|-------|------|----------|------|
| `postrouting` | postrouting | srcnat | in table `inet nat` |
| `prerouting` | prerouting | dstnat (-100) | in table `inet gfc_dns_hijack` |
| `prerouting_mangle_ct` | prerouting | mangle (-150) | in table `inet gfc` |
| `prerouting_mangle_route` | prerouting | filter (0) | in table `inet gfc` |
| `gfc_forward` | forward | filter | in table `inet gfc` |
| `output_mangle_route` | output | route / filter | in table `inet gfc` |
| `in_isp` | ingress | filter | in table `netdev gfc_trans` (device `<isp_port>`) |
| `in_cpe` | ingress | filter | in table `netdev gfc_trans` (device `<cpe_port>`) |
| `eg_isp` | egress | filter | in table `netdev gfc_trans` (device `<isp_port>`) |
| `eg_cpe` | egress | filter | in table `netdev gfc_trans` (device `<cpe_port>`) |
| `eg_trans` | egress | filter | in table `netdev gfc_trans` (device `br-trans`). Local hitch TX; dummy fallback oif is the bridge, not the isp NIC. |

Chain names are API. Never rename. inet names stay as in gateway/bypass. netdev names are the only steal-layer API (2026-09-09). `eg_trans` is the dummy/bridge local-TX companion; do not use it to steal bridged customer frames (those never `xmit` on `br-trans`).

---

## 8. GFC Client — mandatory sets

| Set | Properties | Purpose |
|-----|------------|---------|
| `TO_CN` | `ipv4_addr`, interval | China IP — always direct WAN |
| `TO_RFC1918` | `ipv4_addr`, interval | Private / LAN — never proxy |
| `bypass_ip` | `ipv4_addr`, interval | Highest-priority whitelist — never proxy |
| `ext` | `ipv4_addr`, **timeout**, dynamic add/delete | International / proxy destinations |
| `ext_const` | `ipv4_addr` | Fixed international DNS upstream IPs |
| `customer_hosts` | `ipv4_addr`, interval | **Bypass only.** Sources allowed to be marked / DNS-hijacked on WAN. Populated from **device Web UI** (not control plane). |
| `hitch_reply` | `inet_proto . ipv4_addr . inet_service . ipv4_addr . inet_service`, timeout, dynamic | **Transparent only** (`netdev gfc_trans`). Reverse 5-tuple of box-originated hitchhike. Never a source-port range. |
| `host_mac` | **map** `ipv4_addr : ether_addr`, timeout, dynamic | **Transparent only** (`netdev gfc_trans`). Cable host IP→MAC for stolen DNS/TCP **return**. Refreshed on `in_cpe`. Not a hitch 5-tuple. Not written into inet `TO_CN` / `bypass_ip` / `ext`. |
| `no_steal_dst` | `ipv4_addr`, interval | **Transparent only** (`netdev gfc_trans`). Destinations that stay L2 (RFC1918, learned **public** cable hosts/GW, `bypass_ip`, and `TO_CN` in split). RFC1918 hosts are not listed as hosts (overlap with `10/8` `172.16/12` `192.168/16` is a load error). OpenWrt nft on this SKU has no `auto-merge`. Not written into inet `TO_CN` / `bypass_ip` / `ext`. |
| `dns_exclude` | `ipv4_addr`, interval | **Transparent / shared hijack.** Dest IPs whose :53 is never stolen (`dns_hijack_exclude`). |

`ext` must support runtime updates and survive reloads. Never replace with static-only rules.

**Population:** `TO_CN` from deployment China IP list; `bypass_ip` from control-plane bundle (forward node, controller, China DNS, health check, Reality handshake target, etc.). Do not hardcode deployment IPs in generators — use runtime configuration. `@customer_hosts` is local authoritative config written only via the device Web when entering bypass.

---

## 9. GFC Client — reference rules

Interfaces and CIDRs below use **example names** (`eth0`, `br-lan`, `192.168.1.0/24`). Generators must discover WAN/LAN at runtime (UCI / netlink / env). Never hardcode `eth0` / `192.168.1.0/24` as the only supported layout.

Placeholders:

| Token | Gateway | Bypass | Transparent (§9.4) |
|-------|---------|--------|-------------------|
| `<wan_iface>` | WAN device | Same; holds customer-assigned IP | Not the customer interconnect; management/uplink naming stays runtime-discovered |
| `<lan_iface>` | Customer LAN / `br-lan` | **Management-only** LAN; never bridged to WAN | **Management-only** LAN; never bridged to isp/cpe / `br-trans` |
| `<lan_subnet>` | Customer LAN CIDR | Management CIDR (mini-gateway SNAT source) | Same as bypass (management mini-gateway) |
| `@customer_hosts` | unused | Device-Web CIDR/host set (sources that use GFC as GW) | unused (learning replaces hosts; do not copy learned IPs here) |
| `<tun_iface>` | `gfctun` | `gfctun` | `gfctun` |
| `<isp_port>` / `<cpe_port>` | unused | unused | Device-Web port roles; enslaved to `br-trans` |
| `<dns_vip>` | unused (DNS = LAN IP) | unused (DNS = WAN IP) | Default `172.31.253.53/32` on dummy `gfc-dns` |
| `<hitch_ip>` / `<hitch_src_mac>` | unused | unused | **Internet hitch identity** (`TRANSPARENT_MODE.md` §4.2/§4.3). Plan A: learned CE / CPE MAC. Plan B: spare management IP / box hardware MAC. Not a new table. |
| `<box_macs>` | unused | unused | **Transparent `eg_isp` local-TX match only.** Runtime hardware MACs of `<isp_port>`, `br-trans`, and `gfc-ce` (deduped). Never the customer hitch CPE MAC. |

`split` vs `global` applies to **gateway, bypass, and transparent**: `global` omits `@TO_CN return` in prerouting/output classify. Transparent only classifies **stolen** packets (`iif gfc-ce`); L2-passed frames never hit these chains.

### 9.1 Gateway vs bypass — delta

| Item | Gateway (§9.2) | Bypass (§9.3, Option B) |
|------|----------------|-------------------------|
| User ingress | `iifname <lan_iface>` | Customer: `iif WAN` + `saddr @customer_hosts`. Management: keep `iif LAN` (mini-gateway). |
| WAN mark strategy | N/A | **Option B** — never mark all WAN new connections |
| `output_mangle_route` | As listed | **Identical** |
| Sets / marks / hooks / chain names | As listed | Same + set `customer_hosts` |
| Policy routing `0x2023` → `2022` → `gfctun` | On | **On** (disabling is a bug) |
| `inet nat` masquerade | `oifname <wan_iface>` | `oifname <wan_iface> ip saddr <lan_subnet>` only |
| DNS hijack | `iif LAN` | `iif LAN` + `iif WAN` + `@customer_hosts` (+ local return) |
| `gfc_forward` new-conn sync | `ip saddr <lan_subnet>` | `<lan_subnet>` **and** `@customer_hosts` |
| Customer WAN SNAT | Yes (via full masq) | **Forbidden** |
| WAN+LAN bridge | Optional | **Forbidden** |
| `rp_filter` on WAN | Strict OK | Loose (`2`) required for China hairpin |
| Mode switch write path | Device Web | Device Web **only**; control plane read-only |
| Switch safety | — | Confirm-within-timeout or rollback |

Transparent row-level delta is §9.4 (`netdev gfc_trans`). inet table/chain/hook/default mark names do not change.

### 9.2 Gateway mode — reference rules

```nft
# 1. NAT — SNAT / masquerade
add table inet nat
add chain inet nat postrouting { type nat hook postrouting priority srcnat; policy accept; }
add rule inet nat postrouting oifname "<wan_iface>" masquerade

# 2. DNS hijack (LAN → local :53)
add table inet gfc_dns_hijack
add chain inet gfc_dns_hijack prerouting { type nat hook prerouting priority dstnat; policy accept; }
add rule inet gfc_dns_hijack prerouting iifname "<lan_iface>" udp dport 53 redirect to :53
add rule inet gfc_dns_hijack prerouting iifname "<lan_iface>" tcp dport 53 redirect to :53

# 3. Main classification table
add table inet gfc

# 4. TO_CN
add set inet gfc TO_CN { type ipv4_addr; flags interval; }
# elements loaded at runtime from China IP list

# 5. TO_RFC1918
add set inet gfc TO_RFC1918 { type ipv4_addr; flags interval; }
add element inet gfc TO_RFC1918 { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 }

# 6. bypass_ip
add set inet gfc bypass_ip { type ipv4_addr; flags interval; }
# elements loaded at runtime from deployment config

# 7. ext (dynamic, timeout)
add set inet gfc ext { type ipv4_addr; size 262144; timeout 2h; }

# 8. ext_const
add set inet gfc ext_const { type ipv4_addr; }
add element inet gfc ext_const { 1.0.0.1, 1.1.1.1, 8.8.4.4, 8.8.8.8 }

# 9. prerouting_mangle_ct
add chain inet gfc prerouting_mangle_ct { type filter hook prerouting priority mangle; policy accept; }
add rule inet gfc prerouting_mangle_ct iifname "<lan_iface>" ct mark set 0x00002023 accept

# 10. prerouting_mangle_route
add chain inet gfc prerouting_mangle_route { type filter hook prerouting priority filter; policy accept; }
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr { 10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } return
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr <lan_subnet> return
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" udp dport { 53, 67, 68, 123 } return
# UDP tunnel-direct ports (ADR-0009 D4); when transport=reality all remaining
# UDP returns to the main table, because a TCP-only proxy cannot carry UDP and
# marking it would blackhole the flow. transport=awg omits both rules.
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" udp dport { 500, 1701, 4500, 51820 } return
# QUIC reject, only when transport cannot carry UDP (ADR-0009 D2). `counter`
# is mandatory: without it hits are unobservable after the fact.
# Global routing mode omits the @TO_CN condition.
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr != @TO_CN udp dport 443 counter reject
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr @bypass_ip return
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr @ext_const ct mark 0x00002023 meta mark set ct mark return
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr @TO_CN return
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ct mark 0x00002023 meta mark set ct mark

# 11. gfc_forward
add chain inet gfc gfc_forward { type filter hook forward priority filter; policy accept; }
add rule inet gfc gfc_forward ct state established,related accept
add rule inet gfc gfc_forward ct state new ip saddr <lan_subnet> ct mark set meta mark
add rule inet gfc gfc_forward accept

# 12. output_mangle_route
# Never-proxy dests MUST clear mark *before* "already marked" skip.
# Transparent VLESS omits bind_interface; tun-inbound may copy 0x2023 onto the
# node dial. Leaving that mark sends :8443 into table 2022 → gfctun (timeout).
# Gateway bind_interface still works; unmark is the nft contract for bypass_ip.
add chain inet gfc output_mangle_route { type route hook output priority filter; policy accept; }
add rule inet gfc output_mangle_route tcp dport 212 meta mark set 0x00000000 ct mark set 0x00000000 return
add rule inet gfc output_mangle_route ip daddr @TO_RFC1918 meta mark set 0x00000000 ct mark set 0x00000000 return
add rule inet gfc output_mangle_route ip daddr 127.0.0.0/8 meta mark set 0x00000000 ct mark set 0x00000000 return
add rule inet gfc output_mangle_route ip daddr @TO_CN meta mark set 0x00000000 ct mark set 0x00000000 return
add rule inet gfc output_mangle_route ip daddr @bypass_ip counter meta mark set 0x00000000 ct mark set 0x00000000 return
add rule inet gfc output_mangle_route meta mark != 0x00000000 return
add rule inet gfc output_mangle_route meta mark set 0x00002023
add rule inet gfc output_mangle_route ct mark set meta mark
```

### 9.3 Bypass mode — reference rules (Option B, ratified 2026-08-20)

Same tables, chains, and mark `0x00002023` as §9.2. Differences are **match conditions**, set `customer_hosts`, and **one extra** `output_mangle_route` return for `@customer_hosts` (customer sources may be public WAN IPs; do not assume RFC1918). Remaining OUTPUT rules match §9.2.

Non-nft companions (mandatory with these rules):

- `net.ipv4.ip_forward=1`
- `net.ipv4.conf.<wan_iface>.rp_filter=2` (and `all.rp_filter=2` if it would override)
- Default route via customer-provided gateway on WAN
- Do not run a DHCP **server** toward the customer WAN L2
- Device Web must collect: bypass IP/mask/gateway + `@customer_hosts` before apply; empty set → refuse switch
- Confirm-within-timeout rollback after mode apply (especially WAN static)

```nft
# 1. NAT — masquerade management LAN only (mini-gateway).
#    Forbidden: bare oifname wan masquerade (customer hairpin SNAT → mark loops).
add table inet nat
add chain inet nat postrouting { type nat hook postrouting priority srcnat; policy accept; }
add rule inet nat postrouting oifname "<wan_iface>" ip saddr <lan_subnet> masquerade

# 2. DNS hijack — LAN unchanged; WAN only for @customer_hosts
#    Already-local dest must not redirect. inet `fib daddr type local` can miss
#    IPv4 in prerouting (UDP conntrack sport=0 / ICMP port unreachable).
#    Skip runtime WAN IPv4 first; fib uses nfproto + iif. <wan_ipv4s> is not hardcoded.
add table inet gfc_dns_hijack
add chain inet gfc_dns_hijack prerouting { type nat hook prerouting priority dstnat; policy accept; }
add rule inet gfc_dns_hijack prerouting iifname "<lan_iface>" udp dport 53 redirect to :53
add rule inet gfc_dns_hijack prerouting iifname "<lan_iface>" tcp dport 53 redirect to :53
add rule inet gfc_dns_hijack prerouting iifname "<wan_iface>" ip saddr @customer_hosts udp dport 53 ip daddr { <wan_ipv4s> } return
add rule inet gfc_dns_hijack prerouting iifname "<wan_iface>" ip saddr @customer_hosts tcp dport 53 ip daddr { <wan_ipv4s> } return
add rule inet gfc_dns_hijack prerouting iifname "<wan_iface>" ip saddr @customer_hosts udp dport 53 meta nfproto ipv4 fib daddr . iif type local return
add rule inet gfc_dns_hijack prerouting iifname "<wan_iface>" ip saddr @customer_hosts tcp dport 53 meta nfproto ipv4 fib daddr . iif type local return
add rule inet gfc_dns_hijack prerouting iifname "<wan_iface>" ip saddr @customer_hosts udp dport 53 redirect to :53
add rule inet gfc_dns_hijack prerouting iifname "<wan_iface>" ip saddr @customer_hosts tcp dport 53 redirect to :53

# 3. Main classification table
add table inet gfc

# 4–8. Sets — identical to gateway, plus customer_hosts
add set inet gfc TO_CN { type ipv4_addr; flags interval; }
add set inet gfc TO_RFC1918 { type ipv4_addr; flags interval; }
add element inet gfc TO_RFC1918 { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 }
add set inet gfc bypass_ip { type ipv4_addr; flags interval; }
add set inet gfc ext { type ipv4_addr; size 262144; timeout 2h; }
add set inet gfc ext_const { type ipv4_addr; }
add element inet gfc ext_const { 1.0.0.1, 1.1.1.1, 8.8.4.4, 8.8.8.8 }
add set inet gfc customer_hosts { type ipv4_addr; flags interval; }
# elements from device Web (CIDRs/hosts that use GFC as default gateway)

# 9. prerouting_mangle_ct — Option B (not mark-all-WAN-new)
add chain inet gfc prerouting_mangle_ct { type filter hook prerouting priority mangle; policy accept; }
add rule inet gfc prerouting_mangle_ct iifname "<tun_iface>" return
add rule inet gfc prerouting_mangle_ct fib daddr type { local, broadcast, multicast } return
add rule inet gfc prerouting_mangle_ct iifname "<lan_iface>" ct mark set 0x00002023 accept
add rule inet gfc prerouting_mangle_ct iifname "<wan_iface>" ip saddr @customer_hosts ct state { established, related } return
add rule inet gfc prerouting_mangle_ct iifname "<wan_iface>" ip saddr @customer_hosts ct mark set 0x00002023 accept

# 10. prerouting_mangle_route
add chain inet gfc prerouting_mangle_route { type filter hook prerouting priority filter; policy accept; }
add rule inet gfc prerouting_mangle_route iifname "<tun_iface>" return
add rule inet gfc prerouting_mangle_route fib daddr type { local, broadcast, multicast } return
# management LAN mini-gateway — identical matches to §9.2
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr { 10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } return
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr <lan_subnet> return
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" udp dport { 53, 67, 68, 123 } return
# UDP tunnel-direct ports (ADR-0009 D4); when transport=reality all remaining
# UDP returns to the main table, because a TCP-only proxy cannot carry UDP and
# marking it would blackhole the flow. transport=awg omits both rules.
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" udp dport { 500, 1701, 4500, 51820 } return
# QUIC reject, only when transport cannot carry UDP (ADR-0009 D2). `counter`
# is mandatory: without it hits are unobservable after the fact.
# Global routing mode omits the @TO_CN condition.
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr != @TO_CN udp dport 443 counter reject
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr @bypass_ip return
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr @ext_const ct mark 0x00002023 meta mark set ct mark return
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ip daddr @TO_CN return
add rule inet gfc prerouting_mangle_route iifname "<lan_iface>" ct mark 0x00002023 meta mark set ct mark
# customer WAN — same classify order; require saddr @customer_hosts
add rule inet gfc prerouting_mangle_route iifname "<wan_iface>" ip saddr @customer_hosts ip daddr { 10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } return
add rule inet gfc prerouting_mangle_route iifname "<wan_iface>" ip saddr @customer_hosts ip daddr @customer_hosts return
add rule inet gfc prerouting_mangle_route iifname "<wan_iface>" ip saddr @customer_hosts udp dport { 53, 67, 68, 123 } return
add rule inet gfc prerouting_mangle_route iifname "<wan_iface>" ip saddr @customer_hosts ip daddr @bypass_ip return
add rule inet gfc prerouting_mangle_route iifname "<wan_iface>" ip saddr @customer_hosts ip daddr @ext_const ct mark 0x00002023 meta mark set ct mark return
add rule inet gfc prerouting_mangle_route iifname "<wan_iface>" ip saddr @customer_hosts ip daddr @TO_CN return
add rule inet gfc prerouting_mangle_route iifname "<wan_iface>" ip saddr @customer_hosts ct mark 0x00002023 meta mark set ct mark

# 11. gfc_forward
add chain inet gfc gfc_forward { type filter hook forward priority filter; policy accept; }
add rule inet gfc gfc_forward ct state established,related accept
add rule inet gfc gfc_forward ct state new ip saddr <lan_subnet> ct mark set meta mark
add rule inet gfc gfc_forward ct state new ip saddr @customer_hosts ct mark set meta mark
add rule inet gfc gfc_forward accept

# 12. output_mangle_route — §9.2 plus bypass customer return (before catch-all mark)
add chain inet gfc output_mangle_route { type route hook output priority filter; policy accept; }
add rule inet gfc output_mangle_route tcp dport 212 meta mark set 0x00000000 ct mark set 0x00000000 return
add rule inet gfc output_mangle_route ip daddr @TO_RFC1918 meta mark set 0x00000000 ct mark set 0x00000000 return
add rule inet gfc output_mangle_route ip daddr 127.0.0.0/8 meta mark set 0x00000000 ct mark set 0x00000000 return
add rule inet gfc output_mangle_route ip daddr @customer_hosts meta mark set 0x00000000 ct mark set 0x00000000 return
add rule inet gfc output_mangle_route ip daddr @TO_CN meta mark set 0x00000000 ct mark set 0x00000000 return
add rule inet gfc output_mangle_route ip daddr @bypass_ip counter meta mark set 0x00000000 ct mark set 0x00000000 return
add rule inet gfc output_mangle_route meta mark != 0x00000000 return
add rule inet gfc output_mangle_route meta mark set 0x00002023
add rule inet gfc output_mangle_route ct mark set meta mark
```

**Bypass Option B — why these guards exist:**

| Guard | Stops |
|-------|--------|
| `saddr @customer_hosts` on WAN | Marking/hijacking unrelated WAN neighbors, ISP gateway, non-GFC clients |
| OUTPUT `ip daddr @customer_hosts return` | Local unbound/ICMP replies to **public** customer IPs policy-routed into `gfctun` |
| `iifname <tun_iface> return` | TUN replies re-classified into TUN |
| `fib daddr type { local, broadcast, multicast } return` | VLESS/SSH/LuCI/unbound replies marked `0x2023` |
| WAN `established,related` return (customer only) | Re-marking existing customer flows |
| No customer WAN masquerade | China replies forced through GFC |
| LAN mini-gateway + restricted masq | Ops laptop on LAN can test domestic + cross-border |

**Proxy mode switch contract (product):**

| Rule | Value |
|------|-------|
| Write path for `proxy_mode` | **Device Web only** |
| Control plane | Read / report only; must not force bypass at commissioning |
| Apply model | Single orchestrated apply (not ad-hoc script pile); validate then generate nft/WAN/sysctl |
| Safety net | Confirm within timeout or automatic rollback to previous mode/WAN |

### 9.4 Transparent mode — `netdev gfc_trans` (ratified 2026-09-09)

Same inet tables `nat` / `gfc_dns_hijack` / `gfc`, same chain names, same mark `0x00002023`, same `0x2023 → 2022 → gfctun`. Steal happens **before** the bridge, in **family `netdev`**, so L2-passed frames never enter inet conntrack.

Non-nft companions (mandatory with these rules):

- `br-trans`: slaves `<isp_port>` + `<cpe_port>` only; **never** enslave `<lan_iface>` / `br-lan`; **no** customer prefix. Plan B may mount the spare management `/32` on `br-trans` **only so the box can answer ARP for that address** — never a customer `/24`.
- Veth pair `gfc-ce` / `gfc-ce-fwd` when `kmod-veth` loads: `fwd to gfc-ce-fwd` appears as RX on `gfc-ce`. Learned CE `/32` on `gfc-ce` (`noprefixroute`; dest-CE on-link via br-trans so tun replies are not swallowed by `local`)
- If veth cannot be created: keep dummy `gfc-ce` for hitch-bind. **CPE steal** and **hitch replies** use `ether daddr set <br-trans MAC> accept`. That rewrite does **not** clear `PACKET_OTHERHOST` (set in `eth_type_trans` before netdev); `ip_rcv` drops and `br-trans` `rx_otherhost` climbs. Companion: `tc qdisc ingress` on `<cpe_port>` with `u32 dport 53` → `skbedit ptype host` (tc runs **before** nft netdev). **Do not** `nft fwd` onto ifb: `nft_fwd_netdev` does not set `skb->redirected` / `skb_iif`, and `ifb_xmit` then `kfree_skb`. Do **not** rewrite dest to a macvlan MAC: this SKU has no `bridge` applet, so that address is not a local FDB entry.
- Dummy `gfc-dns`: DNS VIP `/32` (default `172.31.253.53`)
- Hitch bind address on `gfc-ce`: `172.31.253.1/32` (reserved pool; not fake-ip `198.18.0.0/15`)
- `net.bridge.bridge-nf-call-iptables=0` (and ip6/arp if the module is loaded)
- `net.ipv4.conf.<isp|cpe|br-trans|gfc-ce|gfc-ce-fwd|gfc-dns>.rp_filter=2`
- `arp_ignore=2` on isp/cpe/`br-trans` so the box never answers **CE** ARP once a real customer has been learned. **Spare management IP (Plan B) must be answered** (that `/32` is local). CE `/32` stays out of table `local`.
- Device Web: isp/cpe roles, `dns_hijack`, exclude list, VIP, **spare management IP/mask/gateway**; confirm-within-timeout rollback (same as bypass)
- Hitch identity (`<hitch_ip>` / `<hitch_src_mac>`): Plan A = CE + CPE MAC; Plan B (`cpe_port` down or never learned) = spare IP + box hardware MAC. Same `netdev gfc_trans` chains; **do not** add tables. Internet SNAT and `eg_isp`/`eg_trans` internet rewrite use hitch identity. Stolen DNS/TCP **return to a cable host** still uses `<ce_ip>` / `host_mac` / CPE MAC.
- Fail-open: if `netdev gfc_trans` apply fails, keep `br-trans` forwarding (pure L2)
- DNS steal fail-open when `gfctun` is down (do not blackhole 53 during install)
- OEM image **must** ship `kmod-veth` (`veth.ko` in ORIG). Product steal RX is veth `fwd to gfc-ce-fwd`. MAC-punt + `tc skbedit ptype host` is the **no-module fallback**, not the preferred path.
- Learned CE `/32` on `br-trans` (and hitch L3) **must** use `src <dns_vip>` so unbound replies match DNAT reverse. Kernel picking management LAN creates a new conntrack (`original daddr` = CE) and trampoline then emits `src=CE dst=CE`.
- Trampoline SNAT (`sport 53` → `ct original ip daddr`) **must skip** when `ct original ip daddr` is already the learned CE.
- Client sing-box (not nft): transparent `route.default_interface` is `br-trans` **only** for MAC-punt (no `gfc-ce`/`gfc-ce-fwd`); **veth present → omit**. Gateway/bypass stay WAN. See [`TRANSPARENT_MODE.md`](TRANSPARENT_MODE.md). Never bind `gfctun` / isp slave / `gfc-ce`.

```nft
# netdev steal + TX MAC. Devices are runtime isp/cpe names (never hardcoded eth0).
add table netdev gfc_trans

add set netdev gfc_trans hitch_reply { type inet_proto . ipv4_addr . inet_service . ipv4_addr . inet_service; timeout 2m; size 65536; flags dynamic,timeout; }
add map netdev gfc_trans host_mac { type ipv4_addr : ether_addr; timeout 2m; size 65536; flags dynamic,timeout; }
add set netdev gfc_trans no_steal_dst { type ipv4_addr; flags interval; }
# populated: RFC1918, learned public cable hosts/GW (omit hosts already inside RFC1918), bypass_ip copy, and TO_CN copy when routing_mode=split
# Do not set auto-merge: current ImmortalWrt nft rejects that flag.
add set netdev gfc_trans dns_exclude { type ipv4_addr; flags interval; }

# in_isp: hitch 5-tuple → ether daddr = gfc-ce MAC → fwd gfc-ce-fwd (veth RX).
# Fallback without veth: ether daddr set <br-trans MAC> accept (bridge MAC is
# local FDB; br-trans PROMISC). Do not nft-fwd ifb (ifb_xmit drops).
# Dest IP stays CE; inet DNAT on iif gfc-ce / br-trans updates L4 csum.
# CE /32 is not in table local (tun replies must reach the real CPE).
add chain netdev gfc_trans in_isp { type filter hook ingress device "<isp_port>" priority -500; policy accept; }
add rule netdev gfc_trans in_isp meta l4proto { tcp, udp } meta l4proto . ip saddr . th sport . ip daddr . th dport @hitch_reply ether daddr set <gfc-ce_mac> fwd to "gfc-ce-fwd"

# in_cpe: order is mandatory (first match wins). Default verdict accept = L2.
add chain netdev gfc_trans in_cpe { type filter hook ingress device "<cpe_port>" priority -500; policy accept; }
add rule netdev gfc_trans in_cpe ether type 8021q accept
add rule netdev gfc_trans in_cpe ether type ip6 accept
add rule netdev gfc_trans in_cpe ether type 0x8863 accept
add rule netdev gfc_trans in_cpe ether type 0x8864 accept
add rule netdev gfc_trans in_cpe ether type != ip accept
add rule netdev gfc_trans in_cpe ip protocol { 4, 47, 50, 51, 115 } accept
add rule netdev gfc_trans in_cpe udp dport { 500, 4500, 1701 } accept
# Learn cable host MAC before steal so DNS/TCP return can address the initiator (switch+PCs).
add rule netdev gfc_trans in_cpe update @host_mac { ip saddr : ether saddr timeout 2m }
# DNS VIP always punted (even when dns_hijack=off)
add rule netdev gfc_trans in_cpe udp dport 53 ip daddr <dns_vip> ether daddr set <gfc-ce_mac> fwd to "gfc-ce-fwd"
add rule netdev gfc_trans in_cpe tcp dport 53 ip daddr <dns_vip> ether daddr set <gfc-ce_mac> fwd to "gfc-ce-fwd"
# dns_hijack=on and tun up: steal remaining :53 except exclude (including dest=private GW)
add rule netdev gfc_trans in_cpe udp dport 53 ip daddr @dns_exclude accept
add rule netdev gfc_trans in_cpe tcp dport 53 ip daddr @dns_exclude accept
add rule netdev gfc_trans in_cpe udp dport 53 ether daddr set <gfc-ce_mac> fwd to "gfc-ce-fwd"
add rule netdev gfc_trans in_cpe tcp dport 53 ether daddr set <gfc-ce_mac> fwd to "gfc-ce-fwd"
# data: never steal dest RFC1918 / CE / GW / bypass / split TO_CN
add rule netdev gfc_trans in_cpe ip daddr @no_steal_dst accept
# UDP tunnel-direct ports (GFC_UDP_DIRECT_PORTS, default 500/1701/4500/51820):
# L2/L3 UDP VPN endpoints must never enter the tunnel (ADR-0009 D4).
add rule netdev gfc_trans in_cpe udp dport { 500, 1701, 4500, 51820 } accept
# QUIC: only when transport cannot carry UDP (GFC_BLOCK_QUIC resolves from
# transport; ADR-0009 D2). Reject = browser falls back to TCP immediately;
# netdev ingress has no route context, so `reject` is unavailable → `drop`
# and the client relies on its own QUIC timeout (~300ms on Chrome).
add rule netdev gfc_trans in_cpe udp dport 443 counter drop
# Data punt. transport=reality (TCP-only proxy) → TCP only, so UDP keeps
# L2 bridging (ADR-0009 D1). transport=awg (L3 UDP tunnel) → { tcp, udp }.
add rule netdev gfc_trans in_cpe meta l4proto tcp ether daddr set <gfc-ce_mac> fwd to "gfc-ce-fwd"

# eg_isp: locally originated frames on the isp slave (src MAC in <box_macs>).
# Bridged customer frames (second PC DHCP/ARP/China UDP) keep L2 intact.
# `saddr != hitch` is forbidden: hitch is the customer CPE MAC, so that match
# rewrites every other host on the cpe switch into the hitch identity.
# Plan A hitch_src_mac = CPE MAC; Plan B = box hardware MAC (SET, not MATCH).
add chain netdev gfc_trans eg_isp { type filter hook egress device "<isp_port>" priority 0; policy accept; }
# First concat field must be `meta l4proto`. `{ tcp . ip daddr ...}` is a syntax error
# on current ImmortalWrt nft (`tcp` inside braces is parsed as TCP header, not inet_proto).
add rule netdev gfc_trans eg_isp ether saddr { <box_macs> } ip protocol tcp update @hitch_reply { meta l4proto . ip daddr . tcp dport . ip saddr . tcp sport timeout 2m }
add rule netdev gfc_trans eg_isp ether saddr { <box_macs> } ip protocol udp update @hitch_reply { meta l4proto . ip daddr . udp dport . ip saddr . udp sport timeout 2m }
add rule netdev gfc_trans eg_isp ether saddr { <box_macs> } ether saddr set <hitch_src_mac> ether daddr set <pe_mac>

# eg_trans: local stack xmit on br-trans (dummy fallback / hitch default oif).
# Bridged CPE↔PE never ndo_start_xmit on the bridge, so this is local-only.
# Hitch first, then rewrite CPE+PE so FDB sends the frame out the isp slave.
add chain netdev gfc_trans eg_trans { type filter hook egress device "br-trans" priority 0; policy accept; }
# Stolen return to a cable host: dest MAC from host_mac, not the global hitch CPE MAC.
# `accept` so dest!=primary-CE is not treated as internet hitch (would rewrite dest=PE).
add rule netdev gfc_trans eg_trans ip daddr @host_mac ether saddr set <pe_mac> ether daddr set ip daddr map @host_mac accept
add rule netdev gfc_trans eg_trans ip daddr != <hitch_ip> meta l4proto { tcp, udp } update @hitch_reply { meta l4proto . ip daddr . th dport . ip saddr . th sport timeout 2m }
add rule netdev gfc_trans eg_trans ip daddr != <hitch_ip> ether saddr set <hitch_src_mac> ether daddr set <pe_mac>
add rule netdev gfc_trans eg_trans ip daddr <ce_ip> ether saddr set <pe_mac> ether daddr set <cpe_mac>

# eg_cpe: DNS / proxy return originated by the box (src MAC = CPE NIC hardware)
add chain netdev gfc_trans eg_cpe { type filter hook egress device "<cpe_port>" priority 0; policy accept; }
add rule netdev gfc_trans eg_cpe ether saddr <cpe_hw_mac> ether saddr set <pe_mac>
```

inet delta (existing chains; extra **match** rows only):

```nft
# nat — hitch SNAT + DNS trampoline SNAT (never bare oif isp masquerade)
# Hitch egress is tracked before SNAT to CE. in_isp only punts a reply whose
# reverse five-tuple is in hitch_reply; conntrack then automatically reverses
# the SNAT and restores its original local destination (for example
# 172.31.253.1). Do not add a manual prerouting DNAT for daddr CE: it competes
# with reverse-SNAT and can rewrite a legitimate customer packet or corrupt the
# established mapping. CE /32 remains absent from table local so unmatched
# upstream traffic continues to the real CPE.
# DNS server replies (sport 53) must return BEFORE hitch SNAT. Otherwise
# oif isp/br-trans snat-to-CE overwrites conntrack un-DNAT / trampoline and
# emits src=CE dst=CE (client drops; looks like DNS timeout).
add rule inet nat postrouting udp sport 53 return
add rule inet nat postrouting tcp sport 53 return
add rule inet nat postrouting oifname "<isp_port>" snat ip to <hitch_ip>
add rule inet nat postrouting oifname "br-trans" ip saddr != <hitch_ip> snat ip to <hitch_ip>
# Optional trampoline at head: restore the resolver the client asked.
add rule inet nat postrouting oifname "<cpe_port>" udp sport 53 ct original ip daddr != <ce_ip> snat to ct original ip daddr
add rule inet nat postrouting oifname "<cpe_port>" tcp sport 53 ct original ip daddr != <ce_ip> snat to ct original ip daddr
add rule inet nat postrouting oifname "br-trans" udp sport 53 ct original ip daddr != <ce_ip> snat to ct original ip daddr
add rule inet nat postrouting oifname "br-trans" tcp sport 53 ct original ip daddr != <ce_ip> snat to ct original ip daddr
add rule inet nat postrouting oifname "<isp_port>" udp sport 53 ct original ip daddr != <ce_ip> snat to ct original ip daddr
add rule inet nat postrouting oifname "<isp_port>" tcp sport 53 ct original ip daddr != <ce_ip> snat to ct original ip daddr
# Non-nft: ip route replace <ce>/32 dev br-trans src <dns_vip>

# gfc_dns_hijack — LAN mini-gateway redirect kept when dns_hijack=on (same as gateway LAN).
# Cable DNS: dnat to VIP (source stays CE). Forbidden: redirect that exposes the box address.
add rule inet gfc_dns_hijack prerouting iifname "gfc-ce" udp dport 53 ip daddr <dns_vip> return
add rule inet gfc_dns_hijack prerouting iifname "gfc-ce" tcp dport 53 ip daddr <dns_vip> return
add rule inet gfc_dns_hijack prerouting iifname "gfc-ce" udp dport 53 ip daddr @dns_exclude return
add rule inet gfc_dns_hijack prerouting iifname "gfc-ce" tcp dport 53 ip daddr @dns_exclude return
add rule inet gfc_dns_hijack prerouting iifname "gfc-ce" udp dport 53 dnat ip to <dns_vip>
add rule inet gfc_dns_hijack prerouting iifname "gfc-ce" tcp dport 53 dnat ip to <dns_vip>
add rule inet gfc_dns_hijack prerouting iifname "br-trans" udp dport 53 ip daddr <dns_vip> return
add rule inet gfc_dns_hijack prerouting iifname "br-trans" tcp dport 53 ip daddr <dns_vip> return
add rule inet gfc_dns_hijack prerouting iifname "br-trans" udp dport 53 ip daddr @dns_exclude return
add rule inet gfc_dns_hijack prerouting iifname "br-trans" tcp dport 53 ip daddr @dns_exclude return
add rule inet gfc_dns_hijack prerouting iifname "br-trans" udp dport 53 dnat ip to <dns_vip>
add rule inet gfc_dns_hijack prerouting iifname "br-trans" tcp dport 53 dnat ip to <dns_vip>
add rule inet gfc_dns_hijack prerouting iifname "<isp_port>" udp dport 53 dnat ip to <dns_vip>
add rule inet gfc_dns_hijack prerouting iifname "<isp_port>" tcp dport 53 dnat ip to <dns_vip>
add rule inet gfc_dns_hijack prerouting iifname "<cpe_port>" udp dport 53 ip daddr <dns_vip> return
add rule inet gfc_dns_hijack prerouting iifname "<cpe_port>" tcp dport 53 ip daddr <dns_vip> return
add rule inet gfc_dns_hijack prerouting iifname "<cpe_port>" udp dport 53 dnat ip to <dns_vip>
add rule inet gfc_dns_hijack prerouting iifname "<cpe_port>" tcp dport 53 dnat ip to <dns_vip>

# inet gfc — stolen packets look like LAN mini-gateway (iif gfc-ce / br-trans)
add rule inet gfc prerouting_mangle_ct iifname "gfctun" return
add rule inet gfc prerouting_mangle_ct fib daddr type { local, broadcast, multicast } return
add rule inet gfc prerouting_mangle_ct iifname "<lan_iface>" ct mark set 0x00002023 accept
add rule inet gfc prerouting_mangle_ct iifname "gfc-ce" ct mark set 0x00002023 accept
add rule inet gfc prerouting_mangle_ct iifname "br-trans" ct mark set 0x00002023 accept
add rule inet gfc prerouting_mangle_ct iifname "<isp_port>" ct mark set 0x00002023 accept
# prerouting_mangle_route / gfc_forward: same classify order as §9.2 LAN, with iifname "gfc-ce" and "br-trans"
# output_mangle_route: identical to §9.2, including bypass_ip/TO_CN/RFC1918/SSH unmark
# before "already marked" skip (plus ip daddr <ce_ip> unmark return so hitch replies
# are not marked into gfctun). Transparent VLESS has no bind_interface; dest @bypass_ip
# must leave with mark 0 or the node dial follows 0x2023 → 2022 → gfctun.
```

`dns_hijack=off`: omit LAN `redirect` (gateway) or WAN customer `redirect` (bypass); on transparent omit the non-VIP `:53 fwd` rules in `in_cpe`. Unbound stays on `:53`. Do not write learned CE/GW into `TO_CN` / `bypass_ip` / `ext` / `ext_const`.

---

### Client business rules (never proxy)

Controller, forward node, China DNS, SSH (port **212**), LAN local, RFC1918, China IP (`TO_CN`), health check, Reality handshake — enforced at nft layer via `bypass_ip` and `TO_CN`.

**OUTPUT:** those destinations (and bypass `@customer_hosts` / transparent learned CE) must `meta mark set 0` / `ct mark set 0` **before** `meta mark != 0 return`. A leftover `0x2023` on the socket (typical: tun-inbound copied onto a transparent VLESS dial with no `bind_interface`) would otherwise skip the whitelist and follow table `2022` → `gfctun`.

**Forbidden:** skuid-based bypass for sing-box or DNS daemons as a substitute for `bypass_ip` or `TO_CN`.

### Routing mode (`split` vs `global`)

Traffic mode is configured per device as `routingScheme` in the control-plane config bundle (`split` | `global`). The client writes `/etc/gfc-client/routing-mode.json` (`{"mode":"split"|"global"}`) and regenerates nft rules.

| Mode | `@TO_CN return` in `prerouting_mangle_route` / `output_mangle_route` | IP traffic |
|------|------------------------------------------------------------------------|------------|
| `split` (default) | **Present** — China IP stays on WAN | CN direct; international → mark → gfctun |
| `global` | **Omitted** — China IP gets mark `0x2023` | All public IP (except bypass) → gfctun → VLESS |

**Unchanged in both routing modes:** `bypass_ip`, RFC1918, LAN CIDR (and bypass `@customer_hosts`), DNS/DHCP/NTP port returns, `ext_const`, fwmark → table `2022` → `gfctun`, DNS hijack → unbound `:53`. LAN DNS resolution (domestic/international upstream split in unbound) is **not** tied to routing mode. `split`/`global` is orthogonal to `proxy_mode` gateway/bypass/transparent.

**Global mode requirements:** `bypass_ip` must include forward-node and control-plane IPs (bundle `node.address` + `controlPlaneServers`) so VLESS can establish on WAN.

---

## 10. GFC Forward Node — mandatory tables

| Table | Family | Purpose |
|-------|--------|---------|
| `gfc-nat` | `ip` | WAN SNAT / masquerade |
| `gfc` | `inet` | TPROXY prerouting + output routing |

Do not merge tables. Do not rename tables.

---

## 11. GFC Forward Node — mandatory chains

| Chain | Hook | Notes |
|-------|------|-------|
| `postrouting` | postrouting | in table `ip gfc-nat` |
| `prerouting` | prerouting | rule order: **bypass → WAN return → TPROXY** |
| `output` | output | local egress mark + ct sync |

---

## 12. GFC Forward Node — mandatory sets

| Set | Purpose |
|-----|---------|
| `bypass_ip` | Whitelist — never TPROXY |

---

## 13. GFC Forward Node — reference rules

```nft
# 1. NAT
add table ip gfc-nat
add chain ip gfc-nat postrouting { type nat hook postrouting priority srcnat; policy accept; }
add rule ip gfc-nat postrouting oifname "<wan_iface>" masquerade

# 2. Main table
add table inet gfc

# 3. bypass_ip
add set inet gfc bypass_ip { type ipv4_addr; flags interval; }
# elements loaded at runtime

# 4. prerouting — order is mandatory
add chain inet gfc prerouting { type filter hook prerouting priority mangle; policy accept; }
add rule inet gfc prerouting meta mark 0x00000100 return
add rule inet gfc prerouting ip daddr { 10.0.0.0/8, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/8 } return
add rule inet gfc prerouting ip daddr @bypass_ip return
add rule inet gfc prerouting iifname "<wan_iface>" return
add rule inet gfc prerouting iifname "<tproxy_iface>" meta l4proto tcp meta mark set 0x00000100 tproxy ip to :12345 accept
add rule inet gfc prerouting iifname "<tproxy_iface>" meta l4proto udp meta mark set 0x00000100 tproxy ip to :12345 accept

# 5. output
add chain inet gfc output { type route hook output priority mangle; policy accept; }
add rule inet gfc output meta mark != 0x00000000 return
add rule inet gfc output tcp dport 212 return
add rule inet gfc output ip daddr { 10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/8 } return
add rule inet gfc output ip daddr @bypass_ip return
add rule inet gfc output meta mark set 0x00000001
add rule inet gfc output ct mark set meta mark
add rule inet gfc output oifname "<wan_iface>" return
```

WAN masquerade must remain enabled.

---

## 14. Policy routing (mandatory)

### Client (gateway, bypass, and transparent)

```
pref 90  to <each bypass_ip>/32  lookup main
pref 100 fwmark 0x2023          lookup 2022
table 2022: <each bypass_ip>/32 via main-default-nexthop
            default dev gfctun
```

`pref 90` and the `/32` in table `2022` are mandatory. `output_mangle_route` clearing `0x2023` for dest `@bypass_ip` is not enough: a socket with `SO_MARK=0x2023` (transparent VLESS dial copies tun-inbound mark; no `bind_interface`) does FIB **before** nft. Without these rules, `connect()` to the node uses `2022 → gfctun` and hitch never sees `:8443`.

Bypass and transparent must **enable** the fwmark rule. Disabling policy routing in `proxy_mode=bypass` or `transparent` is a bug. Do not add new table numbers.

### Forward Node — local egress

```
fwmark 0x1 → table 1 → default dev <wan_iface>
```

### Forward Node — TPROXY reply path

```
fwmark 0x100 → table 100 → local default dev lo
```

Never modify table numbers or auto-create random tables without approval.

---

## 15. Code generation requirements

Generated nft code must:

- Keep chain order and rule order within each chain
- Preserve comments where present in reference templates
- Be idempotent (safe to re-apply)
- Rebuild path must `nft flush table` (keep table objects present), never `delete table` then recreate — a visible "table missing" window makes concurrent observers (agent platform-objects Apply, policyrouting) retry and can feed a positive-feedback reload storm. Only genuine teardown (`ACTION=stop`) may delete tables.
- Support dynamic interfaces and LAN subnet
- Support bypass `@customer_hosts` from device Web config (never hardcode; never reuse management `<lan_subnet>` as a substitute for customer hosts)
- Support transparent `netdev gfc_trans` + `br-trans` / `gfc-ce` / `gfc-dns` from device Web port roles and learned state (never write learned IPs into `TO_CN` / `bypass_ip` / `ext` / `ext_const`)
- Support runtime-generated sets (especially `ext`, `bypass_ip`, bypass `customer_hosts`, transparent `hitch_reply`, and transparent map `host_mac`)

Generated code must **never** simplify or replace this architecture with alternate schemes (e.g. `gfc_client_mangle`, `classify`-only chains, skuid bypass, or mark `0x1` for TPROXY on forward nodes).

---

## 16. Implementation alignment

| Component | Generator | Status |
|-----------|-----------|--------|
| GFC Client (kernel-split) | `gfc-client/deploy/gen-nft-policy.py` | Gateway + bypass §9.3 + transparent §9.4 (`iif gfc-ce`) |
| GFC Client (ImmortalWrt) | `gfc-client/deploy/immortalwrt/gfc-routing.sh` | Gateway + bypass §9.3 + transparent §9.4 (`netdev gfc_trans`) |
| GFC Client DNS hijack | `gfc-client/deploy/lib-unbound-nft.sh` | Gateway LAN; bypass WAN+customer; transparent trampoline on `gfc-ce` |
| GFC Client NAT | `gfc-client/deploy/apply-network.sh` | Gateway full WAN masq; bypass/transparent management-only SNAT |
| GFC Client `proxy_mode` | generators + device Web | gateway / bypass / transparent; confirm-timeout rollback |
| Forward Node | `gfc-platform/node-agent/node_agent/nft_render.py` | Aligned |
| Forward Node policy routes | `gfc-platform/node-agent/node_agent/routes.py` | Aligned (`0x100` / `0x1`) |

**ImmortalWrt `gfc-routing.sh` dataplane apply (2026-12):** rebuild uses `flush_rules_for_rebuild` (flush, not delete) to avoid a missing-table window; `maybe_coalesce_start` short-circuits redundant starts within `GFC_ROUTING_COALESCE_WINDOW` (default 10s, requires `inet gfc` present) using the epoch-content marker `/var/run/gfc-routing.applied` (read via `cat` — busybox has no `stat`); agent `retryRoutingStart` debounces with `gfcRoutingAppliedRecently` (8s). `apply_trans_bridge` skips port re-enslave when isp/cpe are already on `br-trans` (no bridge-port flap).

**Not aligned (legacy — requires separate approval to change or remove):**

- `GFC_ROUTING_SCHEME=tun-all` / `byst-redirect` in `gen-nft-policy.py` (scheme A/C)
- `inet gfc_client_filter` in `apply-network.sh` (INPUT/FORWARD firewall — out of nft data-plane scope)
- Current `proxy_mode=bypass` path that **disables** mangle/policy routing (`lib-policy-routing.sh` / `GATEWAY_CORE.md`) — contradicts §9.3 / §14

---

## 17. Verification commands

```sh
# Client — expect tables: nat, gfc_dns_hijack, gfc
nft list tables
nft list table inet gfc
nft list chain inet gfc prerouting_mangle_ct
nft list chain inet gfc prerouting_mangle_route
nft list chain inet gfc gfc_forward
nft list chain inet gfc output_mangle_route

# Bypass — also expect customer_hosts set and WAN DNS rules
nft list set inet gfc customer_hosts
nft list table inet gfc_dns_hijack

# Transparent — steal layer + dummies; management LAN not in br-trans
nft list table netdev gfc_trans
nft list chain netdev gfc_trans in_isp
nft list chain netdev gfc_trans in_cpe
nft list chain netdev gfc_trans eg_trans
nft list set netdev gfc_trans hitch_reply
bridge link
ip -4 addr show dev gfc-ce
ip -4 addr show dev gfc-dns
nft list chain inet nat postrouting   # sport 53 return before hitch snat to CE
nft list chain inet nat prerouting    # no manual hitch daddr-CE DNAT
sysctl net.bridge.bridge-nf-call-iptables   # expect 0
ip rule | grep 0x2023

# Apply idempotency / no reload-storm (client, all modes)
cat /var/run/gfc-routing.applied         # epoch of last full apply
sh gfc-routing.sh start; sh gfc-routing.sh start   # 2nd must print "coalesce skip" and NOT flap br-trans
nft list tables | grep inet.gfc          # never empty during a refresh (flush, not delete)

# Forward node — expect: ip gfc-nat, inet gfc with full prerouting order
nft list table inet gfc
nft list table ip gfc-nat
ip rule list
ip route show table 100
```

---

*Document version: 2026-09-17. Maintained by project owner. AI agents must read this file before any nft-related code change. 2026-09-17: `eg_isp` matches `<box_macs>` only (local hitch TX); bridged L2 is unchanged.*
