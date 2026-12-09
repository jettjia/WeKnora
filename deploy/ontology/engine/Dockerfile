# semantica 引擎镜像：知识图谱/本体建模模块的引擎层。
# 本体权威数据仍在 WeKnora；独立发布区持久化 SQLite receipt/generation fence 与投影。
# 构建与运行见 docker-compose.ontology.yml（部署）或 `make dev-engine`（本地开发）。
FROM python:3.11-slim

# curl 仅供容器健康检查（/healthz）
RUN apt-get update \
    && apt-get install -y --no-install-recommends curl \
    && rm -rf /var/lib/apt/lists/*

# 锁定版本：0.8.0 与设计文档 §5.3.3 能力对照表逐一核对过。
# wrapper 保留 semantica.server.app 与原 Explorer 路由；新 RDF worker 不导入共享图。
# python-multipart 是原 ontology/vocabulary 路由挂载的硬依赖。
WORKDIR /opt/weknora-engine
COPY requirements.txt ./requirements.txt
RUN pip install --no-cache-dir "semantica[shacl]==0.8.0" "fastapi==0.115.12" \
    "pydantic==2.13.4" "uvicorn==0.34.2" "python-multipart==0.0.20" -r requirements.txt
COPY published_engine ./published_engine
RUN mkdir -p /data/published

ENV SEMANTICA_HOST=0.0.0.0 \
    SEMANTICA_PORT=8000 \
    PUBLISHED_PROJECTION_DB=/data/published/projections.sqlite

EXPOSE 8000

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD curl -fsS http://localhost:8000/healthz || exit 1

# One Uvicorn worker; bounded spawn subprocesses handle untrusted RDF work.
CMD ["python", "-m", "published_engine"]
