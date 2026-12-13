from __future__ import annotations

import logging
import smtplib
from email.message import EmailMessage

from .email_settings import SmtpConfig, alert_email_allowed, get_smtp_config

logger = logging.getLogger(__name__)


def send_email(subject: str, body: str, *, cfg: SmtpConfig | None = None) -> None:
    smtp_cfg = cfg or get_smtp_config()
    if not smtp_cfg:
        return

    msg = EmailMessage()
    msg["From"] = smtp_cfg.mail_from
    msg["To"] = smtp_cfg.mail_to
    msg["Subject"] = subject
    msg.set_content(body)

    with smtplib.SMTP(host=smtp_cfg.host, port=smtp_cfg.port, timeout=15) as smtp:
        if smtp_cfg.starttls:
            smtp.starttls()
        if smtp_cfg.username and smtp_cfg.password:
            smtp.login(smtp_cfg.username, smtp_cfg.password)
        smtp.send_message(msg)


def send_test_email(cfg: SmtpConfig) -> None:
    send_email(
        subject="[GFC] SMTP test",
        body="This is a test message from Global Forwarding Control Plane.",
        cfg=cfg,
    )


def send_feishu(text: str, *, webhook_url: str | None = None) -> None:
    """Reserved for Feishu/Lark webhook notifications (phase 2)."""
    _ = (text, webhook_url)


def notify_alert(
    subject: str,
    body: str,
    *,
    level: str = "info",
    alert_type: str = "",
) -> None:
    """Deliver operational alert via configured channels, honouring the alert filter."""
    if not alert_email_allowed(alert_type=alert_type, level=level):
        logger.info("alert notification suppressed (type=%s level=%s)", alert_type, level)
        return
    send_email(subject=subject, body=body)
    send_feishu(f"{subject}\n{body}")
