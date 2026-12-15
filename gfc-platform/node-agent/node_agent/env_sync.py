from __future__ import annotations

import os
import re
from pathlib import Path

GFC_ENV = Path(os.environ.get("GFC_ETC", "/etc/gfc-node")) / "gfc.env"
_BOOTSTRAP_RE = re.compile(r"^BOOTSTRAP_TOKEN=.*$", re.MULTILINE)
_SERVER_URL_RE = re.compile(r"^SERVER_URL=.*$", re.MULTILINE)
_SERVER_URL_FB_RE = re.compile(r"^SERVER_URL_FALLBACK=.*$", re.MULTILINE)


def read_bootstrap_token() -> str | None:
    if not GFC_ENV.is_file():
        return None
    for line in GFC_ENV.read_text(encoding="utf-8").splitlines():
        if line.startswith("BOOTSTRAP_TOKEN="):
            return line.split("=", 1)[1].strip()
    return None


def _read_env_key(key: str) -> str | None:
    if not GFC_ENV.is_file():
        return None
    for line in GFC_ENV.read_text(encoding="utf-8").splitlines():
        if line.startswith(f"{key}="):
            return line.split("=", 1)[1].strip()
    return None


def sync_server_urls(remote_urls: list[str]) -> str | None:
    """对比平台下发的 server_urls 与本地 env，不同就覆盖 gfc.env。

    返回 None 表示无需变更；返回字符串表示已更新。不抛异常。
    """
    if not remote_urls:
        return None
    local_primary = _read_env_key("SERVER_URL") or ""
    local_fb = _read_env_key("SERVER_URL_FALLBACK") or ""
    remote_primary = remote_urls[0].rstrip("/")
    remote_fb = remote_urls[1].rstrip("/") if len(remote_urls) > 1 else ""
    if (
        local_primary.rstrip("/") == remote_primary
        and local_fb.rstrip("/") == remote_fb
    ):
        return None
    if not GFC_ENV.is_file():
        return None
    text = GFC_ENV.read_text(encoding="utf-8")
    if _SERVER_URL_RE.search(text):
        text = _SERVER_URL_RE.sub(f"SERVER_URL={remote_primary}", text, count=1)
    else:
        text = text.rstrip() + f"\nSERVER_URL={remote_primary}\n"
    if remote_fb:
        if _SERVER_URL_FB_RE.search(text):
            text = _SERVER_URL_FB_RE.sub(
                f"SERVER_URL_FALLBACK={remote_fb}", text, count=1
            )
        else:
            text = text.rstrip() + f"\nSERVER_URL_FALLBACK={remote_fb}\n"
    else:
        text = _SERVER_URL_FB_RE.sub("", text)
    # env 里同步 os.environ，让 ControlPlaneClient 下一次心跳直接走新地址
    os.environ["SERVER_URL"] = remote_primary
    if remote_fb:
        os.environ["SERVER_URL_FALLBACK"] = remote_fb
    else:
        os.environ.pop("SERVER_URL_FALLBACK", None)
    os.environ["SERVER_URLS"] = ",".join(remote_urls)
    GFC_ENV.write_text(text.rstrip() + "\n", encoding="utf-8")
    return f"SERVER_URL {local_primary} -> {remote_primary}{' (fb ' + remote_fb + ')' if remote_fb else ''}"


def sync_bootstrap_token(token: str | None) -> str | None:
    """Align /etc/gfc-node/gfc.env with control-plane bootstrap (for reinstall/repair)."""
    token = (token or "").strip()
    if not token or not GFC_ENV.is_file():
        return None
    current = read_bootstrap_token()
    if current == token:
        return None
    text = GFC_ENV.read_text(encoding="utf-8")
    if _BOOTSTRAP_RE.search(text):
        text = _BOOTSTRAP_RE.sub(f"BOOTSTRAP_TOKEN={token}", text, count=1)
    else:
        text = text.rstrip() + f"\nBOOTSTRAP_TOKEN={token}\n"
    GFC_ENV.write_text(text, encoding="utf-8")
    return f"bootstrap token synced -> {token[:8]}..."
