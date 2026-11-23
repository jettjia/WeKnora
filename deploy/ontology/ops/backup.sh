#!/usr/bin/env bash
# WeKnora 试点备份(T1 卫生 #2):主库 + .env + 命名卷。
#
# 备份范围哲学:本体建模是"纯链接"——源业务数据留在客户系统里,平台不搬数据,
# 因此平台备份只需覆盖 WeKnora 自身状态:主库(模型/发布/审计/运行记录)、
# .env(配置与授权码)、两个命名卷(发布投影 / redis)。
#
# 用法:
#   ./backup.sh [备份目录]              # 缺省 ./backups(相对 deploy/ai-agent)
# 环境变量:
#   POSTGRES_CONTAINER(默认 WeKnora-postgres) / POSTGRES_DB(默认 WeKnora)
#   POSTGRES_USER(默认 postgres) / KEEP_BACKUPS(默认 14)
# 定时示例(试点 RPO ≤ 24h):
#   0 2 * * * cd /opt/weknora/deploy/ai-agent && ./backup.sh >> /var/log/weknora-backup.log 2>&1
set -euo pipefail

STAMP=$(date +%Y%m%d-%H%M%S)
BACKUP_DIR="${1:-${WEKNORA_BACKUP_DIR:-./backups}}"
POSTGRES_CONTAINER="${POSTGRES_CONTAINER:-WeKnora-postgres}"
POSTGRES_DB="${POSTGRES_DB:-WeKnora}"
POSTGRES_USER="${POSTGRES_USER:-postgres}"
KEEP_BACKUPS="${KEEP_BACKUPS:-14}"

mkdir -p "$BACKUP_DIR"
log() { echo "[backup $(date '+%F %T')] $*"; }

# 1) 主库(本体定义、发布版本、审计、行动运行——全部平台状态)。
log "pg_dump $POSTGRES_DB → weknora-db-$STAMP.sql.gz"
docker exec "$POSTGRES_CONTAINER" pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
    | gzip > "$BACKUP_DIR/weknora-db-$STAMP.sql.gz"

# 2) .env(配置 + 授权码;不在 git 里,丢了要重签)。
for envfile in .env .env.ai-agent; do
    if [ -f "$envfile" ]; then
        cp "$envfile" "$BACKUP_DIR/$(basename "$envfile").$STAMP.bak"
        log "env → $(basename "$envfile").$STAMP.bak"
    fi
done

# 3) 命名卷(发布投影 / redis)。
for volume in ontology-published-data redis-data; do
    if docker volume inspect "$volume" >/dev/null 2>&1; then
        docker run --rm -v "$volume":/data -v "$(cd "$BACKUP_DIR" && pwd)":/backup alpine \
            tar czf "/backup/$volume-$STAMP.tgz" -C /data .
        log "volume $volume → $volume-$STAMP.tgz"
    fi
done

# 4) 保留窗口:每类只留最近 KEEP_BACKUPS 份。
ls -1t "$BACKUP_DIR"/weknora-db-*.sql.gz 2>/dev/null | tail -n +$((KEEP_BACKUPS + 1)) | xargs -r rm -f
ls -1t "$BACKUP_DIR"/ontology-published-*.tgz 2>/dev/null | tail -n +$((KEEP_BACKUPS + 1)) | xargs -r rm -f
ls -1t "$BACKUP_DIR"/redis-data-*.tgz 2>/dev/null | tail -n +$((KEEP_BACKUPS + 1)) | xargs -r rm -f

log "完成:$(du -sh "$BACKUP_DIR" | cut -f1) @ $BACKUP_DIR(保留最近 $KEEP_BACKUPS 份)"
log "恢复:./restore.sh <weknora-db-*.sql.gz>——先读该脚本头部说明"
