#!/usr/bin/env bash
# WeKnora 试点恢复(T1 卫生 #2)。
#
# ⚠ 恢复会覆盖现有数据库内容——先 backup.sh,再演练本脚本;首次使用前先对
#    演练环境跑一遍(试点验收单含恢复演练)。
#
# 应用容器(P2-2 修复):脚本必须先停应用再动库。compose 里 app 无固定容器名
# (<project>-app-1),硬编码名字会静默停不掉、带着活连接 drop schema。
# 现按 compose label(com.docker.compose.service=app)找运行容器并 stop;
# 没有运行中的应用时,还要确认容器"存在但已停止"(可证明安全)——连容器都
# 找不到时拒绝执行,用 --skip-app-stop 显式确认应用未运行后才放行。
#
# 用法:
#   ./restore.sh <weknora-db-*.sql.gz> [--volumes <tgz>...] [--yes] [--skip-app-stop]
# 环境变量同 backup.sh。
set -euo pipefail

DB_DUMP=""
VOLUME_DUMPS=()
ASSUME_YES=0
SKIP_APP_STOP=0
while [ $# -gt 0 ]; do
    case "$1" in
        --volumes)
            shift
            # 只收集路径参数,遇下一个 -- 开头的旗标即止;本分支已自行消费到下一
            # 旗标处,不能再落到统一 shift(否则 --yes 会被重复 shift 吞掉,
            # 实测:bash -x 定位,--yes 静默丢失导致交互分支)
            while [ $# -gt 0 ] && [ "${1#--}" = "$1" ]; do
                VOLUME_DUMPS+=("$1")
                shift
            done
            ;;
        --yes) ASSUME_YES=1; shift ;;
        --skip-app-stop) SKIP_APP_STOP=1; shift ;;
        *) DB_DUMP="$1"; shift ;;
    esac
done
[ -n "$DB_DUMP" ] && [ -f "$DB_DUMP" ] || { echo "用法: $0 <weknora-db-*.sql.gz> [--volumes <tgz>...] [--yes] [--skip-app-stop]"; exit 1; }

POSTGRES_CONTAINER="${POSTGRES_CONTAINER:-WeKnora-postgres}"
POSTGRES_DB="${POSTGRES_DB:-WeKnora}"
POSTGRES_USER="${POSTGRES_USER:-postgres}"

echo "== 恢复计划 =="
echo "  库:    $DB_DUMP → $POSTGRES_CONTAINER/$POSTGRES_DB(覆盖现有内容)"
if [ ${#VOLUME_DUMPS[@]} -gt 0 ]; then echo "  卷:    ${VOLUME_DUMPS[*]}"; fi
if [ "$ASSUME_YES" -ne 1 ]; then
    read -r -p "确认覆盖?输入 yes 继续: " answer
    [ "$answer" = "yes" ] || { echo "已取消"; exit 1; }
fi

stop_app_or_die() {
    local running="" exists=""
    if [ "$SKIP_APP_STOP" -eq 1 ]; then
        echo "[restore] --skip-app-stop:假定应用已停止(请自行确保,否则恢复期间可能有写入冲突)"
        return
    fi
    # 运行中的应用:compose label 优先,再退常见命名(docker name 过滤区分大小写,两种拼写都试)。
    running=$(docker ps -q --filter label=com.docker.compose.service=app 2>/dev/null || true)
    if [ -z "$running" ]; then running=$(docker ps -q --filter name=weknora-app 2>/dev/null || true); fi
    if [ -z "$running" ]; then running=$(docker ps -q --filter name=WeKnora-app 2>/dev/null || true); fi
    if [ -z "$running" ]; then running=$(docker ps -q --filter name=ai-agent-app-1 2>/dev/null || true); fi
    if [ -n "$running" ]; then
        # shellcheck disable=SC2086
        docker stop $running
        return
    fi
    # 没有运行中的应用:区分"容器存在但已停止"(可证明安全)与"根本找不到"(无法证明)。
    exists=$(docker ps -aq --filter label=com.docker.compose.service=app 2>/dev/null || true)
    if [ -z "$exists" ]; then exists=$(docker ps -aq --filter name=weknora-app 2>/dev/null || true); fi
    if [ -z "$exists" ]; then exists=$(docker ps -aq --filter name=WeKnora-app 2>/dev/null || true); fi
    if [ -z "$exists" ]; then exists=$(docker ps -aq --filter name=ai-agent-app-1 2>/dev/null || true); fi
    if [ -n "$exists" ]; then
        echo "[restore] 应用容器存在但未在运行,视为已停止,继续"
    else
        echo "[restore] ✗ 未找到任何应用容器(compose service=app / 常见命名),无法确认应用已停止。"
        echo "           若应用确实未运行,加 --skip-app-stop 显式确认后继续;否则先排查容器命名。"
        exit 1
    fi
}
stop_app_or_die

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
