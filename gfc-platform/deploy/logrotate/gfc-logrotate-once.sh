#!/usr/bin/env bash
# Hourly log rotation for GFC file logs (7-day retention, 10M per file cap).
# Invoked by gfc-logrotate.timer; safe to run when a config is absent.
set -uo pipefail

status=0
for cfg in /etc/logrotate.d/gfc-forward-node /etc/logrotate.d/gfc-control-plane; do
  [[ -f "$cfg" ]] || continue
  /usr/sbin/logrotate "$cfg" || status=$?
done
exit "$status"
