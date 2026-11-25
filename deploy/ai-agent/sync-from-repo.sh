#!/usr/bin/env bash
#===============================================================
# 从仓库源刷新 AI-AGENT 自包含部署包内的副本文件。
# 在仓库根目录执行: bash deploy/ai-agent/sync-from-repo.sh
# 每次上传服务器前跑一遍，保证包内 compose/config 与仓库源一致。
# 注意: 不会触碰 .env* 模板、images.txt、README.md（手工维护），
#       也不会覆盖服务器侧生成的 workspace/datasources.yaml（本包内是空骨架）。
#===============================================================
set -euo pipefail
PKG="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$PKG/../.."

copy() { mkdir -p "$(dirname "$PKG/$2")"; cp "$ROOT/$1" "$PKG/$2"; echo "  $1 -> $2"; }

echo "== compose 编排文件 =="
copy docker-compose.yml            docker-compose.yml
copy docker-compose.cube.yml       docker-compose.cube.yml
copy docker-compose.ontology.yml   docker-compose.ontology.yml

echo "== app / searxng 挂载配置 =="
copy config/config.yaml            config/config.yaml
copy docker/searxng/settings.yml   docker/searxng/settings.yml

echo "== cube 容器脚本 =="
copy deploy/cube/cube.js             deploy/cube/cube.js
copy deploy/cube/runtime.js          deploy/cube/runtime.js
copy deploy/cube/runtime-ontology.js deploy/cube/runtime-ontology.js
copy deploy/cube/runtime-hybrid.js   deploy/cube/runtime-hybrid.js

echo "== 运维脚本（备份/恢复/巡检） =="
copy deploy/ontology/ops/backup.sh  deploy/ontology/ops/backup.sh
copy deploy/ontology/ops/restore.sh deploy/ontology/ops/restore.sh
copy deploy/ontology/ops/check.sh   deploy/ontology/ops/check.sh
copy deploy/ontology/ops/canary.py  deploy/ontology/ops/canary.py
copy deploy/ontology/ops/runbook.md deploy/ontology/ops/runbook.md
chmod 755 "$PKG/deploy/ontology/ops/backup.sh" \
          "$PKG/deploy/ontology/ops/restore.sh" \
          "$PKG/deploy/ontology/ops/check.sh"

echo "完成。上传服务器前请确认 images.txt 的镜像已在 ACR/tar 中。"
