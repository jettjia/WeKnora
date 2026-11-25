#!/usr/bin/env bash
# 独立测试栈一键启动:基础设施(dev compose) + Cube + 宿主机 app + Vite 前端。
# 用法: scripts/start-test-stack.sh [--minimal] [--no-frontend]
#   --minimal: 只起 postgres/redis + cube + mysql(本体验收够用,免去 1GB+ 镜像下载)
# 停止: scripts/start-test-stack.sh --stop
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT="$PWD"
LOG_DIR=/tmp/weknora-test-stack
mkdir -p "$LOG_DIR"

if [ "${1:-}" = "--stop" ]; then
  pkill -f 'weknora-test-app' 2>/dev/null || true
  pkill -f 'vite' 2>/dev/null || true
  docker compose -f docker-compose.yml -f docker-compose.cube.yml stop cube 2>/dev/null || true
  docker compose -f docker-compose.dev.yml stop 2>/dev/null || true
  echo "已停止。"
  exit 0
fi

if [ "${1:-}" = "--minimal" ] || [ "${2:-}" = "--minimal" ]; then
  echo "== [1/5] 基础设施(精简: 仅 postgres/redis,跳过 docreader/searxng/milvus 等) =="
  docker compose -f docker-compose.dev.yml up -d postgres redis
else
  echo "== [1/5] 基础设施 (postgres/redis/searxng/minio/qdrant/docreader...) =="
  docker compose -f docker-compose.dev.yml up -d
fi

echo "== [2/5] Cube 语义层 =="
docker compose -f docker-compose.yml -f docker-compose.cube.yml up -d cube

echo "== [3/5] 演示 MySQL fixture (验证器/部分数据集) =="
if ! docker ps --format '{{.Names}}' | grep -qx 'cube-erp-test-mysql'; then
  docker run -d --name cube-erp-test-mysql -p 3306:3306 \
    -e MYSQL_ROOT_PASSWORD=cube123 -e MYSQL_DATABASE=odoo_demo mysql:8.0 \
    > /dev/null 2>&1 || echo "  (跳过: 端口占用或镜像缺失)"
else
  echo "  已在运行"
fi

echo "== [4/5] 等待基础设施健康 =="
for i in $(seq 1 30); do
  if docker exec WeKnora-postgres-dev pg_isready -U postgres >/dev/null 2>&1 \
     && docker exec WeKnora-redis-dev redis-cli -a "$(grep '^REDIS_PASSWORD=' .env | cut -d= -f2-)" ping 2>/dev/null | grep -q PONG; then
    echo "  postgres/redis 就绪 (${i}s)"; break
  fi
  [ "$i" = 30 ] && { echo "FATAL: 基础设施 30s 未就绪"; docker compose -f docker-compose.dev.yml ps; exit 1; }
  sleep 1
done
for i in $(seq 1 60); do
  if curl -sf -m 2 http://127.0.0.1:4000 >/dev/null 2>&1; then echo "  cube 就绪"; break; fi
  [ "$i" = 60 ] && { echo "WARN: cube 60s 未就绪(继续,查询类用例会失败)"; docker logs WeKnora-cube --tail 20; }
  sleep 1
done

echo "== [5/5] 宿主机 app + 前端 =="
pkill -f 'weknora-test-app' 2>/dev/null || true
echo "  编译 app..."
GOCACHE=/tmp/weknora-ontology-gocache go build -o "$LOG_DIR/weknora-test-app" ./cmd/server
# 宿主机运行覆盖容器主机名;进程环境变量优先于 .env 文件。
export REDIS_ADDR=127.0.0.1:6379
export DOCREADER_ADDR=127.0.0.1:50051
export OLLAMA_BASE_URL=http://127.0.0.1:11434
export ONTOLOGY_SEM_GATE=true ONTOLOGY_SEM_NO_SILENT_ZERO=true ONTOLOGY_SEM_BASELINE=true ONTOLOGY_SEM_PROFILE=true
# 独立测试栈与 make dev 保持同一配置语义：.env 基础，.env.local 本机覆盖。
set -a
[ -f .env ] && . ./.env
[ -f .env.local ] && . ./.env.local
set +a
unset ENV_FILE
nohup "$LOG_DIR/weknora-test-app" > "$LOG_DIR/app.log" 2>&1 &
echo "  app PID=$! 日志=$LOG_DIR/app.log"

if [ "${1:-}" != "--no-frontend" ]; then
  pkill -f 'vite' 2>/dev/null || true
  ( cd frontend && nohup npm run dev > "$LOG_DIR/frontend.log" 2>&1 & )
  echo "  前端日志=$LOG_DIR/frontend.log"
fi

echo "== 健康检查 =="
for i in $(seq 1 45); do
  if curl -sf -m 2 http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
    echo "✅ app: http://127.0.0.1:8080 (healthz OK)"
    break
  fi
  [ "$i" = 45 ] && { echo "FATAL: app 45s 未就绪,日志尾部:"; tail -30 "$LOG_DIR/app.log"; exit 1; }
  sleep 1
done
echo "完成。验收凭据: export WEKNORA_USER=... WEKNORA_PASSWORD=... 后运行"
echo "  cd deploy/ontology/demo-datasets && python3 run_acceptance.py odoo-erp --spec core-questions.json --no-import"
