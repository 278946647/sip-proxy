"""节点出口可达性探针。

背景（2026-12 现场）：节点出口被中间设备按 SNI 注入 RST 时，
ICMP 通、TCP 三次握手也通，只有 TLS ClientHello 之后被重置。
只看 ping/握手会把这种链路误判成"健康"，客户侧表现为"能解析、请求被重置"。

所以这里探的是**真实 HTTPS 204（带 SNI）**与**国内 HTTP 204**：
返回 ok/耗时/失败类型（reset/timeout/dns/tls/http），供平台标记节点 degraded。
仅用标准库；结果按间隔缓存，心跳频繁上报也不会每次探测。
"""
from __future__ import annotations

import logging
import os
import socket
import ssl
import threading
import time
import urllib.error
import urllib.request
from typing import Any

logger = logging.getLogger(__name__)

_DEFAULT_OVERSEAS = "https://www.gstatic.com/generate_204"
_DEFAULT_CN = "http://connect.rom.miui.com/generate_204"
_TIMEOUT = float(os.environ.get("GFC_EGRESS_TIMEOUT") or 6.0)
_INTERVAL = float(os.environ.get("GFC_EGRESS_INTERVAL") or 60.0)

_cache: dict[str, Any] = {"at": 0.0, "value": None}


def _env_url_list(key: str, default: str) -> list[str]:
    raw = (os.environ.get(key) or "").strip()
    if not raw:
        return [default]
    urls = [part.strip() for part in raw.split(",") if part.strip()]
    return urls or [default]


def _classify_error(exc: BaseException) -> tuple[str, str]:
    """把异常归类成稳定的 kind，便于平台判断"被阻断"还是"节点不通"。"""
    reason = getattr(exc, "reason", exc)
    text = str(reason or exc)
    if isinstance(reason, (ConnectionResetError, ConnectionAbortedError)):
        return "reset", text
    if isinstance(reason, socket.timeout) or "timed out" in text.lower():
        return "timeout", text
    if isinstance(reason, socket.gaierror):
        return "dns", text
    if isinstance(reason, ssl.SSLError):
        return "tls", text
    if "reset" in text.lower() or "econnreset" in text.lower():
        return "reset", text
    return "other", text


def _probe_one(url: str) -> dict[str, Any]:
    started = time.monotonic()
    req = urllib.request.Request(
        url,
        method="GET",
        headers={"User-Agent": "gfc-node-agent/egress-probe"},
    )
    try:
        with urllib.request.urlopen(req, timeout=_TIMEOUT) as resp:
            code = int(resp.getcode() or 0)
            resp.read(64)
    except urllib.error.HTTPError as exc:
        code = int(exc.code or 0)
    except Exception as exc:  # noqa: BLE001 — 探针绝不能让 agent 循环崩掉
        kind, detail = _classify_error(exc)
        return {
            "ok": False,
            "url": url,
            "ms": int((time.monotonic() - started) * 1000),
            "error_kind": kind,
            "error": detail[:200],
        }
    ms = int((time.monotonic() - started) * 1000)
    return {
        "ok": 200 <= code < 400,
        "url": url,
        "ms": ms,
        "http_code": code,
    }


def _probe_group(urls: list[str]) -> dict[str, Any]:
    last: dict[str, Any] = {
        "ok": False,
        "url": urls[0] if urls else "",
        "ms": 0,
        "error_kind": "no_url",
        "error": "no probe url configured",
    }
    for url in urls:
        result = _probe_one(url)
        if result.get("ok"):
            return result
        last = result
    return last


def probe_egress(force: bool = False) -> dict[str, Any]:
    """返回 {overseas, cn, ok, degraded_reason, checked_at}；按 _INTERVAL 缓存。"""
    now = time.monotonic()
    cached = _cache.get("value")
    if not force and cached and (now - float(_cache.get("at") or 0.0)) < _INTERVAL:
        return cached

    overseas = _probe_group(_env_url_list("GFC_EGRESS_OVERSEAS", _DEFAULT_OVERSEAS))
    cn = _probe_group(_env_url_list("GFC_EGRESS_CN", _DEFAULT_CN))
    ok = bool(overseas.get("ok")) and bool(cn.get("ok"))

    reason = ""
    if not overseas.get("ok"):
        reason = "overseas_" + str(overseas.get("error_kind") or "failed")
    elif not cn.get("ok"):
        reason = "cn_" + str(cn.get("error_kind") or "failed")

    value = {
        "ok": ok,
        "overseas": overseas,
        "cn": cn,
        "degraded_reason": reason,
        "checked_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    }
    _cache["at"] = now
    _cache["value"] = value
    if not ok:
        logger.warning("egress probe degraded: %s", reason)
    return value


def reset_cache() -> None:
    """测试用：清掉缓存，让下一次 probe_egress 真正探测。"""
    _cache["at"] = 0.0
    _cache["value"] = None


_thread_lock = threading.Lock()
_thread_started = False


def _refresh_loop() -> None:
    while True:
        try:
            probe_egress(force=True)
        except Exception:  # noqa: BLE001 — 后台探针不允许影响主循环
            logger.debug("egress probe loop failed", exc_info=True)
        time.sleep(max(15.0, _INTERVAL))


def latest_egress() -> dict[str, Any] | None:
    """非阻塞取最近一次探针结果。

    探针本身可能各占数秒（超时），不能让心跳等它：
    首次调用时起一个后台线程周期探测，之后只读缓存。
    """
    global _thread_started
    if not _thread_started:
        with _thread_lock:
            if not _thread_started:
                threading.Thread(target=_refresh_loop, name="egress-probe", daemon=True).start()
                _thread_started = True
    value = _cache.get("value")
    return value if isinstance(value, dict) else None
