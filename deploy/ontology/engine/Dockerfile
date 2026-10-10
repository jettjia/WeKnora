# semantica 引擎镜像：知识图谱/本体建模模块的引擎层。
# 引擎无状态——本体权威数据存 WeKnora PG，发布时由 BFF 投影进引擎，容器可随时重建。
# 构建与运行见 docker-compose.ontology.yml（部署）或 `make dev-engine`（本地开发）。
FROM python:3.11-slim

# curl 仅供容器健康检查（/healthz）
RUN apt-get update \
    && apt-get install -y --no-install-recommends curl \
    && rm -rf /var/lib/apt/lists/*

# 锁定版本：0.7.0 与设计文档 §5.3.3 能力对照表逐一核对过。
# semantica 轻量核心不含 server 依赖：fastapi/uvicorn 供 `python -m semantica.server`，
# python-multipart 是 explorer 路由（ontology/vocabulary 等）挂载的硬依赖，缺了整个
# /api/ontology/* 路由组都会挂载失败（容器启动日志报 "Failed to mount explorer routes"）。
RUN pip install --no-cache-dir "semantica[shacl]==0.7.0" "fastapi" "uvicorn" "python-multipart"

ENV SEMANTICA_HOST=0.0.0.0 \
    SEMANTICA_PORT=8000

EXPOSE 8000

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD curl -fsS http://localhost:8000/healthz || exit 1

CMD ["python", "-m", "semantica.server"]
