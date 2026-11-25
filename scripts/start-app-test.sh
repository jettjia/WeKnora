#!/usr/bin/env bash
cd /home/jett/ai/bkn/WeKnora
pkill -x WeKnora 2>/dev/null; pkill -f "weknora-test-bin$" 2>/dev/null; sleep 1
export ONTOLOGY_COMMUNITY_RETRIEVAL=${ONTOLOGY_COMMUNITY_RETRIEVAL:-on}
export ENV_FILE=.env REDIS_ADDR=127.0.0.1:6379 DOCREADER_ADDR=127.0.0.1:50051 LOCAL_STORAGE_BASE_DIR=/tmp/weknora-files
setsid nohup ./weknora-test-bin > /tmp/weknora-app.log 2>&1 < /dev/null &
disown 2>/dev/null
sleep 3
echo "进程: $(pgrep -fc weknora-test-bin)  日志: $(wc -c < /tmp/weknora-app.log) bytes"
