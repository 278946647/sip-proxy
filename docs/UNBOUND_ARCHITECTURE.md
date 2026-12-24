# GFC DNS Data Plane — Unbound Architecture (Authoritative)

**Status:** Single source of truth for all GFC Client local DNS / unbound configuration.  
**Scope:** GFC Client (ImmortalWrt / Ubuntu gateway) local DNS resolver.  
**Supersedes:** MosDNS / easymosdns descriptions in `GATEWAY_CORE.md`, `ARCHITECTURE.md`, and legacy `gfc-mosdns` init.

If generated runtime config differs from this document, **the generator is wrong** — not this document.

**Companion:** [`docs/NFT_ARCHITECTURE.md`](NFT_ARCHITECTURE.md) (DNS hijack, `ext_const`), [`docs/SINGBOX_ARCHITECTURE.md`](SINGBOX_ARCHITECTURE.md) (TUN 内国际 DNS IP 出站), [`docs/BYPASS_MODE.md`](BYPASS_MODE.md) (旁路 ACL / 设备 Web), [`docs/TRANSPARENT_MODE.md`](TRANSPARENT_MODE.md) (透明 DNS VIP / 跨模式劫持开关), [`docs/CLIENT_STATE.md`](CLIENT_STATE.md) (OpenWrt 状态落盘；与 DNS 生成器无关).

---

## 1. Change control

| Action | Required |
|--------|----------|
| Change listen port / interface ACL | User approval + update this file |
| Change domestic / intl upstream protocol or defaults | User approval + update this file |
| Move `forward-zone` inside `server:` block | **Forbidden** |
| Replace unbound with MosDNS / dnsmasq DNS / DoH in sing-box for LAN | **Forbidden** without architecture review |
| Hardcode deployment LAN CIDR in unbound | **Forbidden** |

---

## 2. DNS data plane principles (fixed)

### GFC Client — validated path (`v0.3.0`)

```
LAN client
  → DHCP option 6 = LAN gateway IP          (dnsmasq, port=0)
  → DNS query to gateway :53
  → nft gfc_dns_hijack (LAN → redirect :53)  [see NFT_ARCHITECTURE]
  → unbound (gfc-unbound) :53
       ├─ CN domain list → domestic upstream (UDP 53)
       └─ default "."   → international upstream (DoT 853)
  → returned A/AAAA to client

International DNS upstream IP (1.1.1.1, 8.8.8.8, …)
  → classified by nft ext_const → mark → gfctun → sing-box
  → NOT resolved by bypassing unbound
```

### Responsibility boundary

| Component | Responsibility | Must NOT |
|-----------|----------------|----------|
| **dnsmasq** | DHCP; advertise DNS = LAN gateway (`dhcp_option 6`) | Listen on :53; forward to 1053; cache DNS |
| **nft** | Hijack LAN :53 to local resolver; mark intl DNS IPs | Replace unbound split logic |
| **unbound** | Domain split; forward to upstream; cache | Policy routing; proxy; TUN |
| **sing-box** | Egress for TUN traffic (incl. intl DNS IP if marked) | LAN :53; DHCP |

Hijack (`gfc_dns_hijack`) is the **enforcement** path so recursive queries reach unbound. Device-wide `dns_hijack` on/off and transparent DNS VIP are specified in [`TRANSPARENT_MODE.md`](TRANSPARENT_MODE.md) §6. Turning hijack off must **not** stop unbound. Gateway clients may still query the LAN IP; bypass customers the WAN IP; transparent customers the DNS VIP (`gfc-dns`, default `172.31.253.53/32`).

### 2.1 DNS hijack switch (all `proxy_mode`)

| Item | Rule |
|------|------|
| Default | on |
| Write path | Device Web only; control plane read-only |
| File | `/etc/gfc-client/dns-hijack.json` (`enabled`, `exclude`, `vip`) |
| Off | Stop stealing port 53 destined to **non-GFC DNS listeners**; unbound stays on `:53` |
| Gateway off | Omit LAN `redirect` in `inet gfc_dns_hijack` |
| Bypass off | Omit WAN `@customer_hosts` `redirect` (LAN mini-gateway hijack kept) |
| Transparent off | Omit cable `:53` steal in `netdev gfc_trans in_cpe` except `daddr=DNS VIP` |
| Transparent on | Cable steal + inet trampoline `dnat to VIP` on `iif gfc-ce` (no naked `redirect`) |
| Exclude list | Optional dest IPs whose :53 is never stolen (internal authoritative DNS) |
| Transparent ACL | Learned CE `/32` in `gfc-bypass-acl.conf` include (same file as bypass hosts) |
| Transparent hitch source | `outgoing-interface: 172.31.253.1` (dummy bind; **not** a listen/forward-zone change) |
| Forbidden | `access-control: 0.0.0.0/0 allow`; treating RFC1918 dest :53 as auto-bypass of hijack |

### 2.2 AAAA filter invariant (IPv6 resolution must be filtered by default)

The proxy dataplane (nft `gfc` table / sing-box TPROXY) is **IPv4-only**. Returning AAAA records makes clients prefer native WAN IPv6, bypass the proxy, and get blackholed — symptom: `awg0` up, `ping 10.66.0.1` works, but clients cannot open international sites.

| Item | Rule |
|------|------|
| Default | `filter_aaaa=1` (dnsmasq) **always on**, regardless of whether WAN has an IPv6 default route or global address |
| Renderer | `gfc-routing.sh apply_aaaa_policy()` must **not** turn filtering off when WAN obtains IPv6 |
| Relax condition | Only relax when `GFC_IPV6_PROXY=1` (future IPv6 egress support lands) **AND** WAN IPv6 upstream is actually up |
| Regression check | On box: `nslookup -type=AAAA google.com 127.0.0.1` returns empty; `uci -q get dhcp.@dnsmasq[0].filter_aaaa` is `1` |
| Forbidden | Turning AAAA filtering off based on WAN IPv6 presence alone; assuming unbound `do-ip6: no` alone protects clients (dnsmasq is the LAN-facing resolver) |

> Pitfall origin (2026-12, commit `5043e67`): `apply_aaaa_policy()` turned `filter_aaaa` OFF whenever the WAN had an IPv6 default route or global address. Verified on box: simulating `filter_aaaa=0` then restarting gfc-routing forces it back to `1` and AAAA queries return empty. See `docs/manual/05-节点刷码故障排查.md` §3.4 for field troubleshooting.

---

## 3. Mandatory paths and service

| Item | Default | Notes |
|------|---------|-------|
| Main config | `/etc/unbound/unbound.conf` | Rendered from bundle template |
| CN forward include | `/etc/unbound/conf.d/cn.unbound.conf` | Copied from `share/unbound/conf.d/` |
| Domain insecure list | `/etc/unbound/domains-insecure.conf` | Copied from bundle |
| Init (OpenWrt) | `/etc/init.d/gfc-unbound` | **Not** stock `/etc/init.d/unbound` (UCI recursive) |
| Bundle template | `gfc-client/share/unbound/unbound.conf.template` | Single source for `server:` + default forward |
| Renderer | `gfc-client/internal/render/unbound/unbound.go` | Only approved mutation path |

Stock OpenWrt `unbound` (UCI, recursive from root) must remain **disabled**.

---

## 4. Mandatory `server:` block

```yaml
server:
    interface: 0.0.0.0
    port: 53
    do-ip4: yes
    do-ip6: no
    prefer-ip4: yes

    access-control: 127.0.0.0/8 allow
    access-control: 10.0.0.0/8 allow
    access-control: 172.16.0.0/12 allow
    access-control: 192.168.0.0/16 allow
    include: "/etc/unbound/conf.d/gfc-bypass-acl.conf"

    qname-minimisation: no
    forward-first: no          # implicit via forward-zone; never fall back to root recursion

    include: "/etc/unbound/domains-insecure.conf"
```

### Forbidden in `server:`

- `do-ip6: yes` without architecture review
- `interface: 127.0.0.1` only (must serve LAN via gateway :53)
- Any `forward-zone` / `stub-zone` **inside** `server:` (unbound ignores them → silent root recursion bug)
- `access-control: 0.0.0.0/0 allow`

### 4.1 Bypass ACL (`gfc-bypass-acl.conf`)

RFC1918 ACLs cover the management LAN mini-gateway only. Bypass customer sources are **`@customer_hosts` from device Web** and may be **public WAN IPs**. They are not assumed private and are not derived from the WAN mask.

| Item | Rule |
|------|------|
| Path | `/etc/unbound/conf.d/gfc-bypass-acl.conf` |
| Include | Inside `server:` (ACL clauses only — never `forward-zone`) |
| Bypass | One `access-control: <host-or-cidr> allow` per `customer-hosts.json` entry (`a.b.c.d` → `/32`) |
| Transparent | Learned **public** cable hosts `/32` (RFC1918 sources already allowed in `server:`). Never `0.0.0.0/0`. Private switch+PCs need no extra lines. |
| Gateway / no extra sources | File exists but contains **no** `allow` lines (comments only) |
| Forbidden | Auto-inserting the entire bypass WAN prefix; `0.0.0.0/0 allow` |

Generators: `internal/render/unbound` on Render/ReloadDNS; `gfc-routing.sh` on routing apply (same file). Reload `gfc-unbound` when the file content changes.

---

## 5. Mandatory forward architecture

Structure **below** `server:` block, in order:

```
1. include: "/etc/unbound/conf.d/cn.unbound.conf"   # per-zone domestic forward
2. forward-zone: name "."                           # default international
```

### 5.1 Domestic (CN domains)

- Source: `share/unbound/conf.d/cn.unbound.conf`（生成域名列表，约 6MB）。
- Upstream: **UDP 53** 明文主备：默认 `223.5.5.5` / `119.29.29.29`。
- 覆盖来源（盒子本地，不随平台下发）：
  - bundle `dns.domesticServer` / `dns.domesticServerSecondary`；
  - 盒子设置 `dns_domestic` / `dns_domestic_secondary`（本地修改后写回 bundle 的 `dns` 块）。
- **Render 每次从 bundle 覆盖 `cn.unbound.conf`**，因此渲染器会在覆盖后再次改写该文件内
  的 `forward-addr` 占位符（`patchDomesticInclude`），保证本地主备生效。

### 5.2 International (default zone)

```yaml
# AWG / GRE（隧道承载 UDP）
forward-zone:
    name: "."
    forward-tls-upstream: no
    forward-first: no
    forward-addr: 1.1.1.1        # dns.intlServer
    forward-addr: 1.0.0.1        # dns.intlServerSecondary，未配置且主为 1.1.1.1 时用 1.0.0.1

# VLESS/Reality（VLESS 不承载 UDP）
forward-zone:
    name: "."
    forward-tls-upstream: no
    forward-tcp-upstream: yes   # 渲染时按 payload.transport=reality 自动追加
    forward-first: no
    forward-addr: 1.1.1.1
    forward-addr: 9.9.9.9        # 配置了备 DNS 时输出两条，不再补 1.0.0.1
```

- 协议：**明文 53**。AWG/GRE 用 UDP，VLESS/Reality 自动切换为 **TCP 53**
  （`internal/render/unbound` 按 `payload.transport` 重写默认 forward-zone）。
- 不再使用 DoT 853：加密段由节点 sing-box `hijack-dns` 换 DoH 承担，DoT 无法复用隧道且部分网络阻断 853。
- `forward-first: no` — failure must **not** fall back to recursive root walk.
- 盒子侧 `forward-addr` 只是占位：节点 `hijack-dns` 会丢弃目标地址，真正的上游选择在节点，
  按 `SOCKS 主 → WAN 主 → WAN 备 → local` 探测切换（见 `SINGBOX_ARCHITECTURE.md` §9）。
- 本地与平台双向同步：盒子改国际 DNS → `PATCH /clients/me/runtime` → 平台写 `Line` +
  `dns_updated_at/by` → 双向下发；失败标记 `dns_pending_sync`（last-write-wins，不上锁）。
- 读取侧一致性：`GET /settings` 在 `dns_pending_sync=false` 时用 bundle 的 `dns` 覆盖国际
  DNS 字段（`dns_source=platform`），保证平台改完盒子 UI 立即显示真实值。
- 国内 DNS 本机权威：修改后写 `/etc/unbound/dns_local.json`，渲染器在 bundle 之上叠加，
  平台刷新 bundle 也不会回退国内上游；国内修改不上报平台。
- 部署形态拆分：`proxy_mode` 未变化时后端直接剔除该字段，DNS/日志保存不再触发
  网络确认与 120 秒回滚倒计时。

### 5.3 Alignment with nft `ext_const`

International resolver IPs used for **routing classification** (not unbound config) default:

`1.0.0.1`, `1.1.1.1`, `8.8.4.4`, `8.8.8.8` — env `GFC_EXT_CONST_IPS`.

These IPs are marked in **nft**, not bypassed in unbound. Unbound still forwards queries to them via DoT/default path as applicable.

---

## 6. OpenWrt / ImmortalWrt — dnsmasq contract

Unbound does **not** configure dnsmasq. Separate script: `configure-dnsmasq-dhcp.sh`.

| UCI key | Required value |
|---------|----------------|
| `dhcp.@dnsmasq[0].port` | `0` |
| `dhcp.@dnsmasq[0].dns_redirect` | **`0`** |
| `dhcp.@dnsmasq[0].noresolv` | `1` |
| `dhcp.@dnsmasq[0].server` | **deleted** (no `127.0.0.1#1053`) |
| `dhcp.@dnsmasq[0].cachesize` | `0` |
| `dhcp.lan.dhcp_option` | `6,<network.lan.ipaddr>` |

**Rationale:** `port=0` disables dnsmasq DNS service; without explicit option 6, LAN clients receive **no DNS**.

**Stock `dns_redirect`:** ImmortalWrt dnsmasq with `dns_redirect=1` installs `table inet dnsmasq` (prerouting **priority -95**, after GFC `gfc_dns_hijack` dstnat -100). Combined with `port=0` this becomes **`redirect to :0`**, which blackholes **UDP/53** (ICMP unreachable; conntrack `sport=0`). TCP DNS (`dig +tcp` / `nslookup -vc`) may still work. Local `dig @127.0.0.1` skips prerouting and is not a valid LAN-client test.

| Item | Required |
|------|----------|
| `table inet dnsmasq` / comment `DNSMASQ HIJACK` | **must not exist** at runtime |
| `redirect to :0` | **forbidden**; `verify-dataplane-dns.sh` must fail |

`configure-dnsmasq-dhcp.sh` sets `dns_redirect=0`. `gfc-routing.sh` deletes `inet dnsmasq` on apply (stock table, **not** a GFC table; do not merge into `inet gfc`). Restarting dnsmasq must not recreate the hijack while `dns_redirect=0`.

---

## 7. Platform path patches (OpenWrt only)

Renderer may patch paths if files exist:

| Key | Ubuntu default | OpenWrt candidates |
|-----|----------------|-------------------|
| `tls-cert-bundle` | `/etc/ssl/certs/ca-certificates.crt` | `/etc/ssl/cert.pem`, `/etc/ssl/cacert.pem` |
| `chroot` | (unset) | `""` (disable ImmortalWrt default chroot for checkconf) |
| `auto-trust-anchor-file` | `/var/lib/unbound/root.key` | **same** — never `/etc/unbound/root.key` under chroot |

`ensure-unbound-dirs.sh` / `EnsureTrustAnchorLayout()` create `/var/lib/unbound/root.key` and chroot mirror before `unbound-checkconf`.

No other silent rewrites.

---

## 8. Performance defaults (embedded)

| Key | Default | Change requires |
|-----|---------|-----------------|
| `num-threads` | `4` | Approval if > device CPU count |
| `msg-cache-size` | `128m` | Approval on <256MB RAM devices |
| `rrset-cache-size` | `256m` | Approval on <256MB RAM devices |
| `verbosity` | `1` | — |

---

## 9. Forbidden changes

AI / generators must **never** (without approval):

- Re-enable MosDNS / `gfc-mosdns` / `127.0.0.1#1053` dnsmasq forward
- Point LAN DNS to sing-box / fake-ip / DoH inbound
- Use `systemd-resolved` or `dnsmasq` as authoritative DNS on :53 alongside unbound
- Leave `dhcp.@dnsmasq[0].dns_redirect=1` while `port=0` (creates `inet dnsmasq` `redirect to :0`)
- Keep `table inet dnsmasq` / `DNSMASQ HIJACK` alongside GFC `gfc_dns_hijack`
- Collapse CN list into single `local-zone` without forward-zone
- Enable QNAME minimisation without CDN regression test
- Replace DoT international forward with plain UDP 8.8.8.8 as default zone default

---

## 10. Code generation requirements

Generated / rendered unbound config must:

- Keep `forward-zone` blocks **outside** `server:`
- Preserve include paths as absolute under `/etc/unbound/`
- Be idempotent (`copyIfChanged` for static includes; full render for main conf)
- Pass `unbound-checkconf` when binary present (`GFC_SKIP_UNBOUND_CHECK=1` only on OpenWrt pre-install)
- Support bundle override of `dns.domesticServer` / `dns.intlServer` only — not ad-hoc template forks

---

## 11. Implementation alignment

| Component | Generator | Status |
|-----------|-----------|--------|
| Main template | `share/unbound/unbound.conf.template` | Aligned (`gfc-bypass-acl.conf` include in `server:`) |
| Renderer | `internal/render/unbound/unbound.go` | Aligned (writes bypass ACL) |
| Bypass ACL | `/etc/unbound/conf.d/gfc-bypass-acl.conf` | From `customer-hosts.json`; `gfc-routing.sh` + renderer |
| Snippet includes | `share/unbound/local.d/*.conf`, `conf.d/gfc-domestic-forward.conf` | Required at bootstrap |
| Init | `deploy/immortalwrt/package/files/etc/init.d/gfc-unbound` | Aligned |
| dnsmasq DHCP DNS | `deploy/immortalwrt/configure-dnsmasq-dhcp.sh` | Aligned (`port=0`, `dns_redirect=0`) |
| Post-install verify | `deploy/immortalwrt/verify-dataplane-dns.sh` | Aligned |
| NFT DNS hijack | `gfc-routing.sh` / `lib-unbound-nft.sh` | Aligned (redirect :53) |
| Legacy MosDNS docs | `GATEWAY_CORE.md` | Aligned (references unbound) |
| Legacy share | `share/easymosdns/` | **Legacy** — not used in production path |

---

## 12. Verification commands

```sh
# Service
/etc/init.d/gfc-unbound status
/etc/init.d/dnsmasq status

# Port ownership — only unbound on :53
ss -ulnp | grep ':53 '

# Config structure
grep -E '^(server:|forward-zone:|include:)' /etc/unbound/unbound.conf
unbound-checkconf /etc/unbound/unbound.conf

# dnsmasq DHCP DNS
uci get dhcp.lan.dhcp_option
uci get dhcp.@dnsmasq[0].port    # expect 0

# Resolution
drill @127.0.0.1 taobao.com A
drill @127.0.0.1 google.com A

# nft DNS hijack still active
nft list table inet gfc_dns_hijack
```
