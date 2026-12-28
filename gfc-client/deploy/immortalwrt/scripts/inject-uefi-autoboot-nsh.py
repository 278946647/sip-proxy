#!/usr/bin/env python3
"""向 x86 磁盘镜像的 FAT 引导分区注入 EFI Shell 自动引导脚本 startup.nsh。

背景（2026-12 真实硬件排查结论）：
  很多整机厂商的 UEFI 固件只在【可移动介质】上回退扫描 \\EFI\\BOOT\\BOOTX64.EFI；
  对【固定盘（内置 SATA）】严格按 NVRAM 里的 Boot#### 启动项引导。全新镜像没有
  这类启动项，于是上电直接掉进内置 EFI Shell。而该 Shell 会自动执行当前卷根目录的
  startup.nsh（屏幕提示 "Press ESC in 1 seconds to skip startup.nsh"），因此把
  startup.nsh 打进镜像即可实现「上电无人值守进系统」，且不依赖固件是否支持固定盘回退。

约束：
  - 只改镜像里 FAT 分区根目录的目录项与数据簇，不动 GPT（分区表字节不变）。
  - 纯 Python 实现，无需 root / loop mount / mtools。
  - startup.nsh 必须为 LF 换行：EFI Shell 会把 \\r 当成文件名一部分导致 "not recognized"。
  - 写法刻意保守：不用 for 循环、不用 else，只用展开的 if exist + endif，
    因为部分厂商的 EFI Shell 是精简编译版。

用法：
  inject-uefi-autoboot-nsh.py <raw_image>

退出码：
  0  注入成功，或镜像已自带（幂等）
  2  布局不支持（非 GPT / 找不到 FAT 引导分区 / FAT 布局异常）→ 调用方可仅告警
  1  硬错误
"""

import struct
import sys
import uuid

SECTOR = 512
ESP_TYPE = uuid.UUID("C12A7328-F81F-11D2-BA4B-00A0C93EC93B").bytes_le
DIR_NAME = b"STARTUP NSH"  # 8.3
EXIT_UNSUPPORTED = 2


class Unsupported(Exception):
    pass


def build_payload():
    """生成 startup.nsh 内容（LF 换行，仅保守语法）。"""
    lines = ["@echo -off"]
    for i in range(6):
        lines.append("if exist fs%d:\\EFI\\BOOT\\BOOTX64.EFI then" % i)
        lines.append("  fs%d:\\EFI\\BOOT\\BOOTX64.EFI" % i)
        lines.append("endif")
    lines.append("echo GFC_BOOT_FAILED - no BOOTX64.EFI found")
    lines.append("pause")
    return ("\n".join(lines) + "\n").encode()


class Fat:
    """极简 FAT12/16/32 读写器（仅根目录 + 单簇文件）。"""

    def __init__(self, data, part_off):
        self.d = data
        self.off = part_off
        bpb = data[part_off:part_off + SECTOR]
        if bpb[510:512] != b"\x55\xaa":
            raise Unsupported("FAT 引导扇区签名缺失")
        self.bps = struct.unpack_from("<H", bpb, 11)[0]
        if self.bps not in (512, 1024, 2048, 4096):
            raise Unsupported("异常 bytes_per_sector=%d" % self.bps)
        self.spc = bpb[13]
        if self.spc == 0:
            raise Unsupported("异常 sectors_per_cluster=0")
        self.rsvd = struct.unpack_from("<H", bpb, 14)[0]
        self.nfats = bpb[16]
        self.rootcnt = struct.unpack_from("<H", bpb, 17)[0]
        total = struct.unpack_from("<H", bpb, 19)[0] or struct.unpack_from("<I", bpb, 32)[0]
        fatsz = struct.unpack_from("<H", bpb, 22)[0] or struct.unpack_from("<I", bpb, 36)[0]
        root_clus = struct.unpack_from("<I", bpb, 44)[0]
        if self.nfats == 0 or fatsz == 0 or total == 0:
            raise Unsupported("FAT BPB 字段异常")

        self.fat_start = part_off + self.rsvd * self.bps
        self.fat_bytes = fatsz * self.bps
        root_secs = (self.rootcnt * 32 + self.bps - 1) // self.bps
        self.root_start = self.fat_start + self.nfats * self.fat_bytes
        self.data_start = self.root_start + root_secs * self.bps
        self.cluster_bytes = self.spc * self.bps
        data_secs = total - self.rsvd - self.nfats * fatsz - root_secs
        self.nclusters = data_secs // self.spc

        if self.rootcnt == 0:
            if root_clus < 2:
                raise Unsupported("FAT32 根目录簇号异常")
            self.bits = 32
            self.root_clus = root_clus
        elif self.nclusters < 4085:
            self.bits = 12
            self.root_clus = 0
        else:
            self.bits = 16
            self.root_clus = 0

    # ---- FAT 表项 ----
    def _entry_off(self, idx):
        base = self.fat_start
        if self.bits == 32:
            return base + idx * 4, 4
        if self.bits == 16:
            return base + idx * 2, 2
        return base + idx + idx // 2, 2  # FAT12

    def get(self, idx):
        off, size = self._entry_off(idx)
        if size == 4:
            return struct.unpack_from("<I", self.d, off)[0] & 0x0FFFFFFF
        val = struct.unpack_from("<H", self.d, off)[0]
        if self.bits == 16:
            return val
        return (val >> 4) if (idx & 1) else (val & 0x0FFF)

    def set(self, idx, value, fat_index=0):
        start = self.fat_start + fat_index * self.fat_bytes
        if self.bits == 32:
            struct.pack_into("<I", self.d, start + idx * 4, value & 0x0FFFFFFF)
            return
        if self.bits == 16:
            struct.pack_into("<H", self.d, start + idx * 2, value & 0xFFFF)
            return
        off = start + idx + idx // 2
        cur = struct.unpack_from("<H", self.d, off)[0]
        if idx & 1:
            cur = (cur & 0x000F) | ((value & 0x0FFF) << 4)
        else:
            cur = (cur & 0xF000) | (value & 0x0FFF)
        struct.pack_into("<H", self.d, off, cur)

    def set_all_fats(self, idx, value):
        for fi in range(self.nfats):
            self.set(idx, value, fi)

    def cluster_off(self, cl):
        return self.data_start + (cl - 2) * self.cluster_bytes

    # ---- 根目录 ----
    def root_regions(self):
        """返回 [(byte_offset, byte_length), ...]，覆盖整个根目录。"""
        if self.root_clus == 0:
            return [(self.root_start, self.rootcnt * 32)]
        eoc = {12: 0xFF8, 16: 0xFFF8, 32: 0x0FFFFFF8}[self.bits]
        regions, cl, guard = [], self.root_clus, 0
        while cl >= 2 and guard < 4096:
            regions.append((self.cluster_off(cl), self.cluster_bytes))
            nxt = self.get(cl)
            if nxt >= eoc:
                break
            cl, guard = nxt, guard + 1
        return regions

    def root_entries(self):
        """产出 (entry_offset, 11字节名, attr)。"""
        for region_off, region_len in self.root_regions():
            for i in range(0, region_len, 32):
                eoff = region_off + i
                name = bytes(self.d[eoff:eoff + 11])
                attr = self.d[eoff + 11]
                yield eoff, name, attr

    def find_free_slots(self, need=1):
        slots = []
        for region_off, region_len in self.root_regions():
            for i in range(0, region_len, 32):
                eoff = region_off + i
                first = self.d[eoff]
                if first in (0x00, 0xE5):
                    slots.append(eoff)
                    if len(slots) >= need:
                        return slots
        return slots


def gpt_boot_partition(data):
    """返回 (分区起始字节偏移, 分区类型 GUID bytes_le)。"""
    hdr = data[SECTOR:SECTOR + 92]
    if hdr[0:8] != b"EFI PART":
        raise Unsupported("不是 GPT 磁盘（LBA1 无 EFI PART）")
    ent_lba = struct.unpack_from("<Q", hdr, 72)[0]
    nent = struct.unpack_from("<I", hdr, 80)[0]
    esz = struct.unpack_from("<I", hdr, 84)[0]
    if esz < 128 or nent == 0:
        raise Unsupported("GPT 分区项参数异常")
    base = ent_lba * SECTOR
    esp_off = None
    first_off = None
    for i in range(nent):
        e = base + i * esz
        ptype = bytes(data[e:e + 16])
        if ptype == b"\x00" * 16:
            continue
        first_lba = struct.unpack_from("<Q", data, e + 32)[0]
        last_lba = struct.unpack_from("<Q", data, e + 40)[0]
        if first_lba == 0 or last_lba < first_lba:
            continue
        if first_off is None:
            first_off = first_lba * SECTOR
        if ptype == ESP_TYPE:
            esp_off = first_lba * SECTOR
            break
    chosen = esp_off if esp_off is not None else first_off
    if chosen is None:
        raise Unsupported("GPT 里没有可用分区")
    return chosen, (esp_off is not None)


def main(argv):
    if len(argv) != 2:
        print("usage: %s <raw_image>" % argv[0], file=sys.stderr)
        return 1
    path = argv[1]
    data = bytearray(open(path, "rb").read())

    try:
        part_off, is_esp = gpt_boot_partition(data)
        fat = Fat(data, part_off)
    except Unsupported as exc:
        print("SKIP: %s" % exc)
        return EXIT_UNSUPPORTED

    print("boot partition: off=%d (esp=%s) fat%d rootcnt=%d nclusters=%d"
          % (part_off, is_esp, fat.bits, fat.rootcnt, fat.nclusters))

    # 幂等：已注入则直接返回
    for _, name, _ in fat.root_entries():
        if name == DIR_NAME:
            print("OK: startup.nsh already present — nothing to do")
            return 0

    slots = fat.find_free_slots(1)
    if not slots:
        print("SKIP: 根目录没有空闲目录项")
        return EXIT_UNSUPPORTED

    cl = None
    for c in range(2, fat.nclusters + 2):
        if fat.get(c) == 0:
            cl = c
            break
    if cl is None:
        print("SKIP: 没有空闲簇")
        return EXIT_UNSUPPORTED

    payload = build_payload()
    if len(payload) > fat.cluster_bytes:
        print("SKIP: startup.nsh(%d) 超过单簇(%d)" % (len(payload), fat.cluster_bytes))
        return EXIT_UNSUPPORTED

    d = fat.d
    co = fat.cluster_off(cl)
    d[co:co + len(payload)] = payload
    eoc = 0x0FFFFFFF if fat.bits == 32 else 0xFFFF
    fat.set_all_fats(cl, eoc)

    eoff = slots[0]
    ent = bytearray(32)
    ent[0:11] = DIR_NAME
    ent[11] = 0x20  # archive
    struct.pack_into("<H", ent, 26, cl & 0xFFFF)
    struct.pack_into("<I", ent, 28, len(payload))
    d[eoff:eoff + 32] = ent

    open(path, "wb").write(d)

    # 回读校验
    back = open(path, "rb").read()
    ok_entry = False
    for off, name, _ in Fat(bytearray(back), part_off).root_entries():
        if name == DIR_NAME:
            ok_entry = True
            break
    if not ok_entry:
        print("ERROR: 回读未找到 STARTUP.NSH")
        return 1
    content = back[co:co + len(payload)]
    if content != payload:
        print("ERROR: startup.nsh 内容回读不一致")
        return 1
    if b"\r" in content:
        print("ERROR: startup.nsh 含 CR 换行")
        return 1
    print("OK: injected STARTUP.NSH (cluster=%d size=%d)" % (cl, len(payload)))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
