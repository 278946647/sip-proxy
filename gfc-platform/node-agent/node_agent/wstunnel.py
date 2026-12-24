"""ADR-0007: node-side wstunnel server lifecycle + restrict.yaml rendering.

The control plane renders a ``wstunnel`` block into the node config bundle
(see ``node_config.build_node_payload``)::

    {
      "enabled": true,
      "listenPort": 443,
      "restrictions": [
        {"name": "line-12", "pathPrefix": "line-12-<hex>", "awgPort": 51820},
        ...
      ]
    }

This module:
  * renders ``/etc/wstunnel/restrict.yaml`` (PoC-verified YAML-tag format),
  * ensures ``wstunnel-server.service`` is started when any restriction exists
    and stopped otherwise,
  * relies on wstunnel's hot-reload of ``--restrict-config`` — the file is
    rewritten in place and the running server picks up changes without a
    restart (so toggling one line never flaps the WSS sessions of others).

All operations are best-effort: a wstunnel failure must never break the
existing reality/AWG dataplane (PROJECT_CONSTRAINTS L14). The function always
returns ``(True, msg)``; failures are reported in the message string.
"""
from __future__ import annotations

import re
import subprocess
from pathlib import Path
from typing import Any

WSTUNNEL_BIN = "/usr/local/bin/wstunnel"
WSTUNNEL_ETC = Path("/etc/wstunnel")
RESTRICT_YAML = WSTUNNEL_ETC / "restrict.yaml"
SERVICE = "wstunnel-server.service"


def render_restrict_yaml(restrictions: list[dict[str, Any]]) -> str:
    """Render the PoC-verified restrict.yaml content.

    Format (wstunnel v11, externally YAML-tagged enums)::

        restrictions:
          - name: line-12
            match:
              - !PathPrefix '^line-12-<hex>$'
            allow:
              - !Tunnel
                  cidr: ["127.0.0.1/32"]
                  port: ["51820"]

    The PathPrefix value is single-quoted YAML (not double-quoted): re.escape
    emits backslash escapes (e.g. ``\-``), which are INVALID inside a YAML
    double-quoted scalar (serde_yaml rejects ``unknown escape character``).
    Single-quoted YAML treats backslashes literally, so the escaped regex is
    passed through to wstunnel's regex engine unchanged.
    """
    out: list[str] = ["restrictions:"]
    for r in restrictions or []:
        name = str(r.get("name") or "line").strip() or "line"
        prefix = str(r.get("pathPrefix") or "").strip()
        if not prefix:
            continue
        port = int(r.get("awgPort") or 51820)
        # re.escape -> regex metachars backslash-escaped; then double any single
        # quote because YAML single-quoted scalars escape ' as ''.
        pattern = re.escape(prefix).replace("'", "''")
        out.append(f"  - name: {name}")
        out.append("    match:")
        out.append(f"      - !PathPrefix '^{pattern}$'")
        out.append("    allow:")
        out.append("      - !Tunnel")
        out.append('          cidr: ["127.0.0.1/32"]')
        out.append(f'          port: ["{port}"]')
    return "\n".join(out) + "\n"


def _sc(args: list[str]) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        ["systemctl"] + args, capture_output=True, text=True, check=False
    )


def apply_wstunnel(cfg: dict[str, Any] | None) -> tuple[bool, str]:
    """Render restrict.yaml and reconcile wstunnel-server.service.

    Returns (ok, message) — ok is always True; the message describes what
    happened (including best-effort warnings).
    """
    cfg = cfg or {}
    enabled = bool(cfg.get("enabled"))
    restrictions = cfg.get("restrictions") or []
    if not isinstance(restrictions, list):
        restrictions = []

    messages: list[str] = []

    # Always write the file (even when empty) so a disable clears old entries
    # and the running server hot-reloads them away.
    WSTUNNEL_ETC.mkdir(parents=True, exist_ok=True)
    content = render_restrict_yaml(restrictions)
    changed = True
    if RESTRICT_YAML.exists():
        try:
            changed = RESTRICT_YAML.read_text(encoding="utf-8") != content
        except OSError:
            changed = True
    if changed:
        RESTRICT_YAML.write_text(content, encoding="utf-8")
        messages.append(
            "restrict.yaml updated" if content.strip() else "restrict.yaml cleared"
        )

    if not Path("/bin/systemctl").exists():
        messages.append("wstunnel: no systemd — config written only")
        return True, ", ".join(messages)

    active = _sc(["is-active", "--quiet", SERVICE]).returncode == 0

    if not enabled:
        if active:
            s = _sc(["stop", SERVICE])
            messages.append(
                "wstunnel-server stopped"
                if s.returncode == 0
                else f"wstunnel stop failed: {s.stderr or s.stdout}"
            )
        else:
            messages.append("wstunnel-server inactive (no WSS lines)")
        return True, ", ".join(messages)

    # enabled
    if not Path(WSTUNNEL_BIN).exists():
        messages.append(
            f"wstunnel binary missing at {WSTUNNEL_BIN} — "
            "WSS transport unavailable (raw AWG unaffected)"
        )
        return True, ", ".join(messages)

    if not active:
        s = _sc(["start", SERVICE])
        if s.returncode == 0:
            messages.append("wstunnel-server started")
        else:
            messages.append(
                f"wstunnel-server start failed: {s.stderr or s.stdout} "
                "(raw AWG unaffected)"
            )
        return True, ", ".join(messages)

    messages.append("wstunnel-server running (restrict.yaml hot-reloaded)")
    return True, ", ".join(messages)
