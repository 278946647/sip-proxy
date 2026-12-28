# 06 — Console 口刷机操作手册（x86 硬件盒子）

> 适用：无显示器/无键盘的 x86 硬件盒子（工业机、软路由整机），通过**串口 Console** 全程操作。
> 目标：用 U 盘临时系统把 GFC 固件 `dd` 到内置盘，并保证**断电重启自动引导**。
> 基线版本：**2.3.3-r1**（2026-12-28）。镜像层约束见 `docs/PROJECT_CONSTRAINTS.md` Lessons Learned「镜像构建/EFI」条。

---

## 1. 工具与物料

| # | 工具 | 版本/说明 | 用途 |
|---|------|-----------|------|
| 1 | **MobaXterm** | 任意较新版本 | Console 串口连接（**不要用 SecureCRT**，进 BIOS 阶段会乱码，见 §7.1） |
| 2 | **Rufus** | `rufus-4.4` | 制作 U 盘引导盘 |
| 3 | **OpenWrt 临时系统 U 盘镜像** | `openwrt-24.10.7-x86-64-generic-ext4-combined-efi-autoboot.img.gz` | 专用改造版：引导分区已标 ESP + 注入 `STARTUP.NSH`，用于进临时系统 |
| 4 | **GFC 盒子固件** | `gfc-build-bc2654f-client-2.3.3-r1-x86-64-ext4-combined-efi.img.gz` | 要刷进内置盘的正式固件 |
| 5 | USB 转串口线 | CH340/FT232/PL2303 均可 | 连接盒子 COM 口（多数机器是板载 DB9 或 4pin 排针） |
| 6 | 两个 U 盘 | 8G+ 普通 U 盘（**不要用带 CDROM 只读分区的随机附送盘**） | ① 引导盘 ② 存放固件镜像 |

> 两个 U 盘可合并为一个：把固件镜像放在引导 U 盘的第二个分区里（不推荐，容易写坏）；标准做法是用两个。

---

## 2. 串口连接（MobaXterm）

1. 串口线接盒子，另一端插电脑 → 设备管理器确认是 `COM3`（或实际端口号）。
2. MobaXterm → `Session` → `Serial`：
   - **Serial port**：`COM3`
   - **Speed (bps)**：`115200`
   - **Data bits**：`8` / **Stop bits**：`1` / **Parity**：`None`
   - **Flow control**：`None`
3. 点 OK 建立会话，给盒子上电，应能看到启动输出。

> 关键：**115200 8N1 无流控**。PuTTY / SecureCRT 默认 9600，会表现为"完全没有输出"，这是最常见的误判（会误以为是镜像没编串口）。

---

## 3. 制作 U 盘引导盘（Rufus 4.4）

1. 用 7-Zip 把 `openwrt-24.10.7-x86-64-generic-ext4-combined-efi-autoboot.img.gz` 解压成 `.img`。
   - 本版镜像的 gzip 头已去掉内嵌文件名，解压得到的就是正常 `.img` 名（早期版本会解出 `*.7nhqnV` 这类 mktemp 临时名，那是已知 bug，已修）。
   - 也可直接用 balenaEtcher 选 `.gz` 一步写入。
2. Rufus 打开 → 设备选目标 U 盘 → 选择上面的 `.img`。
3. 分区类型 `GPT`、目标系统 `UEFI (非 CSM)`；文件系统选项会被忽略（raw/DD 模式）。
4. 弹出 "ISOHybrid image detected" 时选 **「以 DD 镜像模式写入」**（不要选 ISO 模式，会破坏分区表）。
5. 写完 U 盘在 Windows 里可能提示"需要格式化"——**正常，绝对不要格式化**。

---

## 4. 从 U 盘进临时系统

1. 只插引导 U 盘，上电，进 BIOS 启动菜单选该 U 盘（`F11`/`F12`/`Del` 视机型）。
2. 预期：屏幕/串口闪过 EFI Shell 提示 `Press ESC in N seconds to skip startup.nsh`，随后**自动进入 OpenWrt 临时系统**（无需按键）。
3. 若掉进 EFI Shell 命令行，手动进入：

   ```
   map -r
   ```

   - 出现新的 `fs1:` 之类 → `fs1:` 回车 → `ls \EFI\BOOT\` 确认有 `BOOTX64.EFI` → 敲 `\EFI\BOOT\BOOTX64.EFI`
   - 始终没有 U 盘对应的 `fsN` → U 盘没写好（换盘重做，见 §7.2）

4. 进入系统后确认网络/串口正常，`root` 首次为空密码直接进（临时系统不做首启初始化）。

---

## 5. 写入 GFC 固件到内置盘

### 5.1 准备镜像到盒子可见位置

把 `gfc-build-...-efi.img.gz` 放到**第二个 U 盘**（格式化为 exFAT/NTFS 均可）并插到盒子。

### 5.2 确认盘符（最关键一步）

```sh
lsblk
```

识别：

| 设备 | 特征 |
|------|------|
| 内置盘（要写入） | 容量大（几十 G），通常是 `/dev/sda` |
| 引导 U 盘（当前系统） | 约 120M 左右，通常是 `/dev/sdb` |
| 镜像 U 盘 | 容量为 U 盘实际大小 |

> **`of=` 写错盘会直接毁掉当前系统或 U 盘，务必二次核对容量。**

### 5.3 挂载并 dd

```sh
mkdir -p /mnt/usb
mount /dev/sdc1 /mnt/usb            # 换成镜像 U 盘的实际分区
ls /mnt/usb                         # 必须能看到 .img.gz
gunzip -c /mnt/usb/gfc-build-bc2654f-client-2.3.3-r1-x86-64-ext4-combined-efi.img.gz \
  | dd of=/dev/sda bs=4M status=progress
sync
poweroff
```

`dd` 正常结束后：**拔掉所有 U 盘**，再上电。

---

## 6. 首启与验收

### 6.1 首启现象（正常）

1. 固件 → EFI Shell（闪一下）→ grub 菜单（3 秒）→ 内核
2. 自动扩容 rootfs（512M → 整盘），**自动重启 2 次**，全程不用干预
3. 结束后进入正常系统

### 6.2 验收清单

| # | 检查项 | 预期 |
|---|--------|------|
| 1 | 断电冷启动（不插任何 U 盘） | 自动进系统，**不落在 EFI Shell 命令行** |
| 2 | 串口 Console | 出现 `Please press Enter to activate this console` → 回车 → `login:` |
| 3 | 串口登录 | `root` + 首启写入的 OEM 密码可用 |
| 4 | VGA（若接显示器） | `login:` 常驻，不需要按回车 |
| 5 | 串口日志 | 不再每 10 秒刷 `EDID block 0 is all zeroes` |
| 6 | 系统内核对 | `cat /proc/cmdline` 含 `console=ttyS0,115200n8`、`console=tty1`（在最后）、`drm_kms_helper.poll=0` |
| 7 | 分区 | `sgdisk -p /dev/sda` → p1 类型为 `EF00 EFI System Partition` |
| 8 | LAN 访问 | 浏览器进盒子 Web 控制台正常 |

### 6.3 可选的"零等待"优化

固件 EFI Shell 自身有约 5 秒的 `startup.nsh` 倒计时（由主板固件决定，**镜像改不了**）。想彻底消除 Shell 阶段：

- **首选**：BIOS → Boot → `Add Boot Option` → 选内置盘 `\EFI\BOOT\BOOTX64.EFI` → 命名 `gfc-os` → 移到第一顺位 → F10 保存
- 或进系统后：`opkg update && opkg install efibootmgr`，再
  `efibootmgr -c -d /dev/sda -p 1 -L gfc-os -l '\EFI\BOOT\BOOTX64.EFI'`
- 精简 EFI Shell 可能没有 `bcfg`，不要依赖它

---

## 7. 故障排查

### 7.1 BIOS 界面乱码

- 原因：SecureCRT 的终端仿真/字符集与 BIOS 的文本模式输出不兼容。
- 处理：**改用 MobaXterm**（同参数 115200 8N1），BIOS 与 Shell 均显示正常。

### 7.2 U 盘启动盘"看不到"

| 现象 | 判断 | 处理 |
|------|------|------|
| `map -r` 后 U 盘仍是 `blk*`、没有对应 `fsN` | 引导分区文件系统不可读，U 盘写入失败 | 换普通 U 盘重做，务必 DD 模式 |
| 有 `fs1:` 但 `ls \EFI\BOOT\` 为空 | 镜像选错（非 efi 版）或写入被截断 | 用 `*-combined-efi.img.gz` 重做 |
| 选了 U 盘仍进 Shell 且无 U 盘 fsN | 固件没认出该 U 盘 | 换 U 盘/换 USB 口（优先 USB2.0 口） |

### 7.3 装完仍掉 EFI Shell

- 确认镜像 p1 是 ESP：`sgdisk -p /dev/sda` 应显示 `EF00`
- 若 p1 不是 ESP（用旧镜像刷的）：手动引导进系统后
  `sgdisk -t 1:C12A7328-F81F-11D2-BA4B-00A0C93EC93B /dev/sda`，重启即永久修好（不碰数据）
- 若 p1 是 ESP 但仍掉 Shell：说明该固件对**固定盘不做回退扫描**，见 §6.3 加 NVRAM 启动项

### 7.4 串口无任何输出

按顺序排查：

1. 终端波特率是否 `115200 8N1 无流控`
2. 盒子物理串口是 COM1 还是 COM2（COM2 对应系统内 `ttyS1`，当前镜像只配 `ttyS0`）
3. BIOS 里 `Serial Port` / `Super IO Configuration` 是否被禁用
4. 线序：TX↔RX 交叉、GND 必接
5. 进系统后核对：`cat /proc/cmdline`、`dmesg | grep -i ttyS`（应有 `console [ttyS0] enabled`）

### 7.5 串口只有日志、回车无反应

- 说明该固件的镜像配置为"只输出不登录"（inittab 里 `ttyS0` getty 被注释）。
- 当前 2.3.3-r1 镜像已恢复 `ttyS0::askfirst`，正常应有 `login:`。
- 若手上是旧镜像：需要重刷新镜像，或临时在 VGA 上操作。

### 7.6 解压出怪文件名（`*.7nhqnV` 等）

- 早期镜像 bug：gzip 头里写进了构建临时文件名。内容完全正常，**改名为 `.img` 即可使用**。
- 2.3.3-r1 起构建已用 `gzip -9n`，不会再出现。

---

## 8. 相关文档

- 构建侧约束与踩坑：[../PROJECT_CONSTRAINTS.md](../PROJECT_CONSTRAINTS.md)（Lessons Learned「镜像构建/EFI」「控制台/串口」）
- 构建操作：[04-部署与构建手册](04-部署与构建手册.md)、[../../gfc-client/deploy/immortalwrt/BUILD-FIRMWARE.md](../../gfc-client/deploy/immortalwrt/BUILD-FIRMWARE.md)
- 刷完连不上网的现场排查：[05-节点刷码故障排查](05-节点刷码故障排查.md)
