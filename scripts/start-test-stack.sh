#!/usr/bin/env bash
# 独立测试栈一键启动:基础设施(dev compose) + 外部 Odoo 演示源库 + Cube + 演示 API + 宿主机 app + Vite 前端。
# 用法: scripts/start-test-stack.sh [--minimal] [--no-frontend]
#   --minimal: 只起 postgres/redis + cube + mysql(本体验收够用,免去 1GB+ 镜像下载)
# 停止: scripts/start-test-stack.sh --stop
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT="$PWD"
LOG_DIR=/tmp/weknora-test-stack
mkdir -p "$LOG_DIR"

# Compose only reads .env automatically. Export local overrides too so Cube
# and other containers get the same deployment semantics as the host app.
set -a
[ -f .env ] && . ./.env
[ -f .env.local ] && . ./.env.local
set +a

if [ "${1:-}" = "--stop" ]; then
  pkill -f 'weknora-test-app' 2>/dev/null || true
  pkill -f 'vite' 2>/dev/null || true
  if [ -f "$LOG_DIR/mock-sensor-api.pid" ]; then kill "$(cat "$LOG_DIR/mock-sensor-api.pid")" 2>/dev/null || true; rm -f "$LOG_DIR/mock-sensor-api.pid"; fi
  pkill -f 'mock-sensor-api/main.py' 2>/dev/null || true
  docker compose -f docker-compose.yml -f docker-compose.cube.yml stop cube 2>/dev/null || true
  docker compose -f docker-compose.dev.yml stop 2>/dev/null || true
  echo "已停止。"
  exit 0
fi

if [ "${1:-}" = "--minimal" ] || [ "${2:-}" = "--minimal" ]; then
  if docker ps --format '{{.Names}}' | grep -qx 'WeKnora-postgres'      && docker ps --format '{{.Names}}' | grep -qx 'WeKnora-redis'; then
    echo "== [1/6] 基础设施(精简): 复用运行中的 WeKnora-postgres / WeKnora-redis =="
  else
    echo "== [1/6] 基础设施(精简: 仅 postgres/redis,跳过 docreader/searxng/milvus 等) =="
    docker compose -f docker-compose.dev.yml up -d postgres redis
  fi
else
  echo "== [1/6] 基础设施 (postgres/redis/searxng/minio/qdrant/docreader...) =="
  docker compose -f docker-compose.dev.yml up -d
fi

# The local Odoo demo fixture is intentionally outside this repository. When
# its compose project exists, bring it back up before Cube is recreated: a
# previous WeKnora stack rebuild must not leave the governed source DB dead.
ODOO_DEMO_DIR="${WEKNORA_TEST_ODOO_DEMO_DIR:-$ROOT/../odoo-erp}"
if [ -f "$ODOO_DEMO_DIR/docker-compose.yml" ]; then
  echo "== 外部演示源库自愈 =="
  docker compose --project-directory "$ODOO_DEMO_DIR" up -d
  for i in $(seq 1 60); do
    status="$(docker inspect --format '{{.State.Health.Status}}' odoo-erp-db 2>/dev/null || true)"
    if [ "$status" = "healthy" ]; then
      echo "  odoo-erp 源库就绪 (${i}s)"
      break
    fi
    [ "$i" = 60 ] && { echo "FATAL: odoo-erp 源库 60s 未变 healthy"; docker logs odoo-erp-db --tail 30; exit 1; }
    sleep 1
  done
  echo "  odoo-erp 已恢复/保持运行"
else
  echo "** 跳过外部演示源库: 未找到 $ODOO_DEMO_DIR/docker-compose.yml **"
fi

# Odoo fixture lives on its own compose network; Cube must join it to execute
# governed queries against 172.31.50.10. Recreating Cube loses ad-hoc network
# connects, so this is made explicit here.
docker network inspect odoo-erp_default >/dev/null 2>&1 || docker network create odoo-erp_default >/dev/null
echo "== [2/6] Cube 语义层 =="
docker compose -f docker-compose.yml -f docker-compose.cube.yml up -d --force-recreate cube
# Only the local Odoo fixture uses this test network; production deployments
# do not create it. Connect after recreation because ad-hoc networks do not
# survive a container recreate.
if docker network inspect odoo-erp_default >/dev/null 2>&1; then
  docker network connect odoo-erp_default WeKnora-cube >/dev/null 2>&1 || true
fi

echo "== [3/6] 演示 MySQL fixture (验证器/部分数据集) =="
if ! docker ps --format '{{.Names}}' | grep -qx 'cube-erp-test-mysql'; then
  docker run -d --name cube-erp-test-mysql -p 3306:3306 \
    -e MYSQL_ROOT_PASSWORD=cube123 -e MYSQL_DATABASE=odoo_demo mysql:8.0 \
    > /dev/null 2>&1 || echo "  (跳过: 端口占用或镜像缺失)"
else
  echo "  已在运行"
fi

echo "== [4/6] 设备维保演示 IoT API =="
SENSOR_API_SCRIPT="$ROOT/deploy/ontology/demo-datasets/equipment-maintenance/mock-sensor-api/main.py"
if curl -sf -m 2 http://127.0.0.1:18778/api/sensors/summary >/dev/null 2>&1; then
  echo "  已在运行"
else
  pkill -f 'mock-sensor-api/main.py' 2>/dev/null || true
  setsid nohup python3 "$SENSOR_API_SCRIPT" > "$LOG_DIR/mock-sensor-api.log" 2>&1 < /dev/null &
  echo $! > "$LOG_DIR/mock-sensor-api.pid"
  echo "  IoT API PID=$(cat "$LOG_DIR/mock-sensor-api.pid") 日志=$LOG_DIR/mock-sensor-api.log"
fi

echo "== [5/6] 等待基础设施健康 =="
PG_CONTAINER=WeKnora-postgres-dev
REDIS_CONTAINER=WeKnora-redis-dev
if docker ps --format '{{.Names}}' | grep -qx 'WeKnora-postgres'; then PG_CONTAINER=WeKnora-postgres; fi
if docker ps --format '{{.Names}}' | grep -qx 'WeKnora-redis'; then REDIS_CONTAINER=WeKnora-redis; fi
for i in $(seq 1 30); do
  if docker exec "$PG_CONTAINER" pg_isready -U postgres >/dev/null 2>&1 \
     && docker exec "$REDIS_CONTAINER" redis-cli -a "$(grep '^REDIS_PASSWORD=' .env | cut -d= -f2-)" ping 2>/dev/null | grep -q PONG; then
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

echo "== [6/6] app + 前端 =="
if docker ps --format '{{.Names}}' | grep -qx 'weknora-test-app'; then
  echo "  复用 daemon 托管 app 容器: weknora-test-app"
else
  pkill -f 'weknora-test-app' 2>/dev/null || true
  echo "  编译 app..."
  GO_BIN="$(command -v go || true)"
  if [ -z "$GO_BIN" ] && [ -x /usr/local/go/bin/go ]; then GO_BIN=/usr/local/go/bin/go; fi
  if [ -z "$GO_BIN" ]; then echo "FATAL: go not found"; exit 1; fi
  GOCACHE=/tmp/weknora-ontology-gocache "$GO_BIN" build -o "$LOG_DIR/weknora-test-app" ./cmd/server
  # .env / .env.local first, then host-runtime overrides win for the host app.
  set -a
  [ -f .env ] && . ./.env
  [ -f .env.local ] && . ./.env.local
  set +a
  unset ENV_FILE
  export REDIS_ADDR=127.0.0.1:6379
  export DOCREADER_ADDR=127.0.0.1:50051
  export OLLAMA_BASE_URL=http://127.0.0.1:11434
  export ONTOLOGY_SEM_GATE=true ONTOLOGY_SEM_NO_SILENT_ZERO=true ONTOLOGY_SEM_BASELINE=true ONTOLOGY_SEM_PROFILE=true
  nohup "$LOG_DIR/weknora-test-app" > "$LOG_DIR/app.log" 2>&1 &
  echo "  app PID=$! 日志=$LOG_DIR/app.log"
fi

if [ "${1:-}" != "--no-frontend" ]; then
  pkill -f 'vite' 2>/dev/null || true
  ( cd frontend && nohup npm run dev > "$LOG_DIR/frontend.log" 2>&1 & )
  echo "  前端日志=$LOG_DIR/frontend.log"
fi

echo "== 健康检查 =="
for i in $(seq 1 30); do
  if curl -sf -m 2 http://127.0.0.1:18778/api/sensors/summary >/dev/null 2>&1; then
    echo "✅ IoT API: http://127.0.0.1:18778"
    break
  fi
  [ "$i" = 30 ] && { echo "FATAL: IoT API 30s 未就绪,日志尾部:"; tail -30 "$LOG_DIR/mock-sensor-api.log"; exit 1; }
  sleep 1
done
for i in $(seq 1 45); do
  if curl -sf -m 2 http://127.0.0.1:8080/health >/dev/null 2>&1; then
    echo "✅ app: http://127.0.0.1:8080 (healthz OK)"
    break
  fi
  [ "$i" = 45 ] && { echo "FATAL: app 45s 未就绪,日志尾部:"; tail -30 "$LOG_DIR/app.log"; exit 1; }
  sleep 1
done
echo "完成。验收凭据: export WEKNORA_USER=... WEKNORA_PASSWORD=... 后运行"
echo "  cd deploy/ontology/demo-datasets && python3 run_acceptance.py odoo-erp --spec core-questions.json --no-import"
echo "非 Odoo 设备维保 UI 验收:"
echo "  cd frontend && WEKNORA_USER=... WEKNORA_PASSWORD=... npm run test:equipment-maintenance-browser -- --phase=all"
