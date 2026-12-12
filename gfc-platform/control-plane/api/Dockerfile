FROM python:3.12-slim
WORKDIR /app
# curl: SOCKS probe; openssh-client + sshpass: WebSSH to reverse tunnels
# docker CLI（官方静态二进制）：触发备份 / 旁车还原（需挂载 docker.sock）
# Debian trixie 的 docker.io 包仅含 daemon，不含 docker 客户端，故直接下载静态二进制。
RUN apt-get update \
    && apt-get install -y --no-install-recommends curl openssh-client sshpass ca-certificates \
    && curl -fsSL https://download.docker.com/linux/static/stable/x86_64/docker-29.10.2.tgz -o /tmp/docker.tgz \
    && tar -xzf /tmp/docker.tgz -C /usr/local/bin --strip-components=1 docker/docker \
    && chmod +x /usr/local/bin/docker \
    && rm -rf /tmp/docker.tgz /var/lib/apt/lists/*
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt
COPY app ./app
ENV GFC_DATABASE_URL=sqlite+aiosqlite:////data/gfc.db
VOLUME /data
EXPOSE 8181
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8181"]
