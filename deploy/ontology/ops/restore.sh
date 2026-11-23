#!/usr/bin/env bash
# WeKnora 试点恢复(T1 卫生 #2)。
#
# ⚠ 恢复会覆盖现有数据库内容——先 backup.sh,再演练本脚本;首次使用前先对
#    演练环境跑一遍(试点验收单含恢复演练)。应用容器应先停,恢复后重启。
#
# 用法:
#   ./restore.sh <weknora-db-*.sql.gz> [--volumes <ontology-published.tgz> <redis-data.tgz>] [--yes]
# 环境变量同 backup.sh。
set -euo pipefail

DB_DUMP=""
VOLUME_DUMPS=()
ASSUME_YES=0
while [ $# -gt 0 ]; do
    case "$1" in
        --volumes) shift; VOLUME_DUMPS=("$@"); break ;;
        --yes) ASSUME_YES=1 ;;
        *) DB_DUMP="$1" ;;
    esac
    shift
done
[ -n "$DB_DUMP" ] && [ -f "$DB_DUMP" ] || { echo "用法: $0 <weknora-db-*.sql.gz> [--volumes <tgz>...] [--yes]"; exit 1; }

POSTGRES_CONTAINER="${POSTGRES_CONTAINER:-WeKnora-postgres}"
POSTGRES_DB="${POSTGRES_DB:-WeKnora}"
POSTGRES_USER="${POSTGRES_USER:-postgres}"

echo "== 恢复计划 =="
echo "  库:    $DB_DUMP → $POSTGRES_CONTAINER/$POSTGRES_DB(覆盖现有内容)"
[ ${#VOLUME_DUMPS[@]} -gt 0 ] && echo "  卷:    ${VOLUME_DUMPS[*]}"
if [ "$ASSUME_YES" -ne 1 ]; then
    read -r -p "确认覆盖?输入 yes 继续: " answer
    [ "$answer" = "yes" ] || { echo "已取消"; exit 1; }
fi

echo "[restore] 停止应用容器(保留数据库)..."
docker stop weknora-app 2>/dev/null || docker stop ai-agent-app-1 2>/dev/null || true

echo "[restore] 清空并重建 public schema..."
docker exec "$POSTGRES_CONTAINER" psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
    -c 'DROP SCHEMA public CASCADE; CREATE SCHEMA public;'

echo "[restore] 应用 $DB_DUMP ..."
# 不用 ON_ERROR_STOP:转储里的扩展 schema(paradedb/tiger/topology)在 ParadeDB
# 镜像的模板库里已存在,报 already exists 属噪音;半恢复由下方自检兜底。
gunzip -c "$DB_DUMP" | docker exec -i "$POSTGRES_CONTAINER" psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -q

echo "[restore] 自检:关键表非空才算成功(防静默半恢复)..."
versions=$(docker exec "$POSTGRES_CONTAINER" psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc \
    "SELECT COUNT(*) FROM ontology_versions" 2>/dev/null || echo 0)
objects=$(docker exec "$POSTGRES_CONTAINER" psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc \
    "SELECT COUNT(*) FROM ontology_objects" 2>/dev/null || echo 0)
if [ "${versions:-0}" -eq 0 ]; then
    echo "[restore] ✗ 自检失败:ontology_versions 为 0——转储可能不完整或中途断流(检查管道/磁盘)。"
    exit 1
fi
echo "[restore] 自检通过:versions=$versions objects=$objects"

for tgz in "${VOLUME_DUMPS[@]}"; do
    [ -f "$tgz" ] || { echo "找不到卷备份 $tgz"; exit 1; }
    volume=$(basename "$tgz" | sed -E 's/-[0-9]{8}-[0-9]{6}\.tgz$//')
    echo "[restore] 卷 $volume ← $tgz"
    docker volume create "$volume" >/dev/null
    docker run --rm -v "$volume":/data -v "$(cd "$(dirname "$tgz")" && pwd)":/backup alpine \
        sh -c "rm -rf /data/* && tar xzf /backup/$(basename "$tgz") -C /data"
done

echo "[restore] 完成。请 docker compose up -d app 重启应用,并核对 /health 与登录。"
echo "[restore] 恢复演练三查:登录可用 / 发布版本号与备份时一致 / cube-query 返回与语义测试一致。"
