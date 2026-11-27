#!/usr/bin/env bash
cd /home/jett/ai/bkn/WeKnora
pkill -x WeKnora 2>/dev/null; pkill -f "weknora-test-bin$" 2>/dev/null; sleep 1
export ONTOLOGY_COMMUNITY_RETRIEVAL=${ONTOLOGY_COMMUNITY_RETRIEVAL:-on}
export REDIS_ADDR=127.0.0.1:6379 DOCREADER_ADDR=127.0.0.1:50051 LOCAL_STORAGE_BASE_DIR=/tmp/weknora-files
# 宿主机直跑保持官方/本机覆盖双层配置：.env 是基础，.env.local 是本机覆盖。
# 2026-11-27 修复:宿主覆盖必须在 source 之后重放,否则 .env 的容器名地址
# (REDIS_ADDR=redis:6379 等)会冲掉上面的宿主值,宿主进程启动即 panic。
set -a
[ -f .env ] && . ./.env
[ -f .env.local ] && . ./.env.local
set +a
# source 后重放宿主覆盖(容器名在宿主机不可解析)
export REDIS_ADDR=127.0.0.1:6379 DOCREADER_ADDR=127.0.0.1:50051
unset ENV_FILE
setsid nohup ./weknora-test-bin > /tmp/weknora-app.log 2>&1 < /dev/null &
disown 2>/dev/null
sleep 3
echo "进程: $(pgrep -fc weknora-test-bin)  日志: $(wc -c < /tmp/weknora-app.log) bytes"
