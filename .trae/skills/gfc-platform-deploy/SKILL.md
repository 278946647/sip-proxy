---
name: gfc-platform-deploy
description: Deploy GFC control-plane api and web to the test server and smoke-verify. Use when deploying, publishing, rebuilding, or verifying changes on 103.78.41.16. Do not use for local-only edits or other environments.
---

# GFC Platform Deploy

Builds and ships the control plane to the test server, then verifies health. Working branch `feature/box-admin-phase3`.

## Target
- Server `ubuntu@103.78.41.16:212`, key `~/.ssh/gfc_test`, sudo password `@WSXcde3`
- Deploy dir `/opt/sip-proxy/gfc-platform`; containers `gfc-platform_api_1` / `gfc-platform_web_1`
- `gfc-compose` lives at `/usr/local/bin/gfc-compose` — must `cd /opt/sip-proxy/gfc-platform` before invoking
- API listens on 8181 inside; web nginx on 5173 proxies `/api` → api and **strips the `/api` prefix**, so API routes are `/admin/...` (never `/api/admin/...`)

## Deploy flow
1. Commit + push the change locally.
2. Package the changed files (or full set) into a tar.gz that already carries the `gfc-platform/` prefix:
   `git archive --format=tar.gz -o $env:TEMP/gfc-deploy.tgz feature/box-admin-phase3 -- gfc-platform/...`
3. `scp` to `/tmp/gfc-deploy.tgz`.
4. Write a deploy script locally, `scp` it to `/tmp/gfc-deploy.sh`, then run it under sudo (see `scripts/deploy-template.sh`). Extract with `tar -xzf /tmp/gfc-deploy.tgz -C /opt/sip-proxy` — **no `--strip-components`**.
5. Build: `gfc-compose build api` (add `web` when `web-ui` changed), then `gfc-compose up -d`.
6. Wait for health: `curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8181/healthz` → expect `200`.

## Critical gotchas (learned the hard way)
- **askpass must persist** until sudo finishes. Create `/tmp/.gfc_ap` (`chmod 700`) that echoes the password; do **not** `rm` it right after launching sudo. Invoke as `SUDO_ASKPASS=/tmp/.gfc_ap sudo -A <cmd>`.
- **tar extraction**: never `--strip-components=1`. The archive already includes the `gfc-platform/` prefix; extract to `/opt/sip-proxy`.
- **docker CLI inside the api container**: Debian trixie's `docker.io` package ships only the daemon, not the client binary. The Dockerfile downloads the official static `docker-<ver>.tgz` instead. After deploy verify `sudo docker exec gfc-platform_api_1 docker version` prints both cli and server versions.
- **docker.sock is mounted** into the api container so backup.sh / the restore sidecar can drive the host docker. This is a security downgrade; acceptable for a self-hosted management plane, note it in OPS docs.
- **PowerShell has no heredoc**: `<<'EOF'` fails. Use a here-string `@'...'@` for commit messages and inline data. For multi-line remote commands, write a local file and `scp` it instead of nesting quotes over ssh.
- **Remote `echo` containing `(` or `)`** must be quoted or bash throws `syntax error near unexpected token '('`.
- **Server `.git` is root-owned**; `ubuntu` cannot `git fetch`. Use sudo for any git ops on the server.
- **Test server admin login**: password `@WSXcde3!@#`; the login response field is `token` (not `access_token`).

## Verify after deploy
- Routes registered: `curl -s http://127.0.0.1:8181/openapi.json | tr ',' '\n' | grep '/admin/'`
- Frontend生效: tail api logs, expect `GET /admin/alerts ... 200` after the web container rebuilds.
- End-to-end backup (pattern): `POST /admin/backups` → poll `GET /admin/backups/tasks/{id}` until `status` is `success`/`failed` → confirm new archive appears in `/var/lib/gfc/backups` and `last.json` updated.

## Restore testing
Requires explicit user confirmation (brief API outage while the sidecar stops the api container). `restore.sh` takes a pre-restore backup for rollback and supports non-interactive mode via `GFC_RESTORE_CONFIRM=1`.
