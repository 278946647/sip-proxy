FROM python:3.12-slim
WORKDIR /app
# curl: SOCKS probe; openssh-client + sshpass: WebSSH to reverse tunnels
# docker.io + docker-compose-v2: 触发备份 / 旁车还原（需挂载 docker.sock）
RUN apt-get update \
    && apt-get install -y --no-install-recommends curl openssh-client sshpass docker.io docker-compose-v2 \
    && rm -rf /var/lib/apt/lists/*
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt
COPY app ./app
ENV GFC_DATABASE_URL=sqlite+aiosqlite:////data/gfc.db
VOLUME /data
EXPOSE 8181
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8181"]
