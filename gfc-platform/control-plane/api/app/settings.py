from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    model_config = SettingsConfigDict(env_prefix="GFC_", env_file=".env", extra="ignore")

    # API
    api_title: str = "Global Forwarding Control Plane API"
    api_version: str = "0.1.0"

    # Storage
    database_url: str = "sqlite+aiosqlite:///./gfc.db"

    # Node bootstrap / auth
    bootstrap_tokens: str = "demo-bootstrap"
    node_token_ttl_seconds: int = 365 * 24 * 3600
    admin_default_password: str = "admin123"
    auth_secret: str = "dev-auth-secret-change-me"

    # OpenVPN PKI storage (CA + issued client certs)
    pki_dir: str = "./data/pki"

    # Background monitor
    monitor_interval_seconds: int = 60
    node_offline_threshold_seconds: int = 120
    alert_dedup_minutes: int = 30

    # SOCKS health probe (curl -x socks5://… probe_url)
    socks_probe_url: str = "https://api.ipify.org"
    socks_probe_timeout_seconds: int = 12

    # Public API URL embedded in client line codes (domain or IP)
    public_url: str = "http://127.0.0.1:8181"
    public_url_fallback: str = ""
    public_ip: str = ""
    public_port: int = 8181

    # Client device offline threshold
    client_offline_threshold_seconds: int = 120

    # Reverse SSH: control platform sshd port (clients autossh inbound)
    reverse_ssh_sshd_port: int = 212
    reverse_ssh_user: str = "gfc-reverse"
    reverse_ssh_session_ttl_seconds: int = 1800
    reverse_ssh_connect_timeout_seconds: int = 90
    reverse_ssh_authorized_keys_path: str = "/data/reverse-ssh/authorized_keys"
    reverse_ssh_client_shell_user: str = "root"
    reverse_ssh_client_shell_password: str = ""
    # Optional ed25519 private key path on API host for passwordless WebSSH.
    reverse_ssh_client_shell_identity_path: str = ""

    # Reverse tunnel local port pool on control platform (127.0.0.1)
    client_ssh_port_base: int = 6001
    client_ssh_port_max: int = 7999
    client_ports_per_device: int = 2
    reverse_ssh_port_release_cooldown_seconds: int = 3600

    # Runtime OTA artifacts (uploaded tar.gz for client upgrades)
    artifacts_dir: str = "/data/artifacts"

    # Backup archive directory (host path, bind-mounted into the API container)
    backup_dir: str = "/var/lib/gfc/backups"
    # Path to backup.sh / restore.sh / restore-runner.py (bind-mounted host deploy dir)
    backup_script_dir: str = "/opt/sip-proxy/gfc-platform/deploy/control"


settings = Settings()

