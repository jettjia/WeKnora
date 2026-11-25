#!/usr/bin/env bash
cd /home/jett/ai/bkn/WeKnora
pkill -x WeKnora 2>/dev/null; pkill -f "weknora-test-bin$" 2>/dev/null; sleep 1
export ONTOLOGY_COMMUNITY_RETRIEVAL=${ONTOLOGY_COMMUNITY_RETRIEVAL:-on}
export REDIS_ADDR=127.0.0.1:6379 DOCREADER_ADDR=127.0.0.1:50051 LOCAL_STORAGE_BASE_DIR=/tmp/weknora-files
# 宿主机直跑保持官方/本机覆盖双层配置：.env 是基础，.env.local 是本机覆盖。
set -a
[ -f .env ] && . ./.env
[ -f .env.local ] && . ./.env.local
set +a
unset ENV_FILE
setsid nohup ./weknora-test-bin > /tmp/weknora-app.log 2>&1 < /dev/null &
disown 2>/dev/null
sleep 3
echo "进程: $(pgrep -fc weknora-test-bin)  日志: $(wc -c < /tmp/weknora-app.log) bytes"
