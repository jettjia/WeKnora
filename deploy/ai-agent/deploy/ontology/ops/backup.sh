#!/usr/bin/env bash
# WeKnora 试点备份(T1 卫生 #2):主库 + .env + 命名卷。
#
# 备份范围哲学:本体建模是"纯链接"——源业务数据留在客户系统里,平台不搬数据,
# 因此平台备份只需覆盖 WeKnora 自身状态:主库(模型/发布/审计/运行记录)、
# .env(配置与授权码)、两个命名卷(发布投影 / redis)。
#
# 卷发现(P2-1 修复):compose 卷实际名带项目前缀(如 WeKnora_redis-data),
# 现场还可能有显式命名且无 label 的卷(如 weknora-ontology-published-dev),
# 硬编码卷名会静默漏备。解析链:环境变量覆盖 > 精确名 > compose label
# (com.docker.compose.volume=逻辑名,本项目优先)> 名字模式兜底(优先同族前缀,
# 即 POSTGRES_CONTAINER 去掉 -postgres 后缀的前缀)。任何未命中必须 WARN。
#   环境变量覆盖:ONTOLOGY_PUBLISHED_VOLUME / REDIS_VOLUME(填实际卷名)。
#
# 用法:
#   ./backup.sh [备份目录]              # 缺省 ./backups(相对 deploy/ai-agent)
# 环境变量:
#   POSTGRES_CONTAINER(默认 WeKnora-postgres) / POSTGRES_DB(默认 WeKnora)
#   POSTGRES_USER(默认 postgres) / KEEP_BACKUPS(默认 14)
#   ONTOLOGY_PUBLISHED_VOLUME / REDIS_VOLUME
# 定时示例(试点 RPO ≤ 24h):
#   0 2 * * * cd /opt/weknora/deploy/ai-agent && ./backup.sh >> /var/log/weknora-backup.log 2>&1
#
# 安全(P2-3/P2-4):备份含 .env 副本(密钥/授权码),umask 077,目录 700、文件 600,
# 属主 = 执行脚本的用户(否则宿主侧 rsync/scp 离机备份、完整性校验都读不了)。
set -euo pipefail
umask 077

STAMP=$(date +%Y%m%d-%H%M%S)
BACKUP_DIR="${1:-${WEKNORA_BACKUP_DIR:-./backups}}"
POSTGRES_CONTAINER="${POSTGRES_CONTAINER:-WeKnora-postgres}"
POSTGRES_DB="${POSTGRES_DB:-WeKnora}"
POSTGRES_USER="${POSTGRES_USER:-postgres}"
KEEP_BACKUPS="${KEEP_BACKUPS:-14}"
BACKUP_UID=$(id -u)
BACKUP_GID=$(id -g)

mkdir -p "$BACKUP_DIR"
chmod 700 "$BACKUP_DIR"
# 修复旧版本脚本以 644 落盘的历史备份
find "$BACKUP_DIR" -maxdepth 1 -type f -exec chmod 600 {} + 2>/dev/null || true
log() { echo "[backup $(date '+%F %T')] $*"; }
MISSED_VOLUMES=""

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
# 同族前缀取自容器名(WeKnora-postgres → weknora):候选命中多个部署的卷时,
# 优先选与 postgres 容器同前缀的那个;仍无法唯一则 WARN 并可用环境变量显式指定。
FAMILY_PREFIX=$(printf '%s' "$POSTGRES_CONTAINER" | sed -E 's/[-_]postgres.*$//')
if [ "$(printf '%s' "$FAMILY_PREFIX" | tr '[:upper:]' '[:lower:]')" = \
     "$(printf '%s' "$POSTGRES_CONTAINER" | tr '[:upper:]' '[:lower:]')" ]; then
    FAMILY_PREFIX=""   # 容器名没有可剥离的前缀(如就叫 postgres)
else
    FAMILY_PREFIX=$(printf '%s' "$FAMILY_PREFIX" | tr '[:upper:]' '[:lower:]')
fi

# 解析链:环境覆盖 > 精确逻辑名 > 候选集(compose label 命中 ∪ 名字模式命中,
# 同族前缀优选)。为什么不串行"先 label 后模式":本机实测卷可能完全没有
# compose label,而别的部署的同名逻辑卷有 label——串行会拿错别家的卷。
resolve_volume() { # $1=逻辑名候选(空格分隔) $2=模式兜底子串 $3=环境覆盖;结果 → RESOLVED_VOLUME
    RESOLVED_VOLUME=""
    local logical lab cands="" pick=""
    if [ -n "${3:-}" ]; then
        if docker volume inspect "$3" >/dev/null 2>&1; then
            RESOLVED_VOLUME="$3"
        else
            log "WARN 环境变量指定的卷 $3 不存在——请核对 ONTOLOGY_PUBLISHED_VOLUME/REDIS_VOLUME"
        fi
        return
    fi
    for logical in $1; do
        if docker volume inspect "$logical" >/dev/null 2>&1; then
            RESOLVED_VOLUME="$logical"
            return
        fi
    done
    for logical in $1; do
        lab=$(docker volume ls --filter "label=com.docker.compose.volume=$logical" --format '{{.Name}}' || true)
        if [ -n "$lab" ]; then
            cands="${cands}${lab}"$'\n'
        fi
    done
    if [ -n "$2" ]; then
        lab=$(docker volume ls --format '{{.Name}}' | grep -F -- "$2" || true)
        if [ -n "$lab" ]; then
            cands="${cands}${lab}"$'\n'
        fi
    fi
    cands=$(printf '%s' "$cands" | sort -u | grep -v '^$' || true)
    if [ -z "$cands" ]; then return; fi
    if [ -n "$FAMILY_PREFIX" ]; then
        pick=$(printf '%s\n' "$cands" | grep -i "^${FAMILY_PREFIX}" | head -1 || true)
    fi
    if [ -z "$pick" ]; then
        pick=$(printf '%s\n' "$cands" | head -1)
    fi
    if [ "$(printf '%s\n' "$cands" | wc -l)" -gt 1 ]; then
        log "WARN 卷 $1 候选多个:$(printf '%s' "$cands" | tr '\n' ' ')——取 $pick(如不对请用环境变量显式指定)"
    fi
    RESOLVED_VOLUME="$pick"
}

backup_volume() { # $1=实际卷名(可空) $2=日志别名
    local vol="$1" alias="$2"
    if [ -z "$vol" ]; then
        log "WARN 卷 $alias 未找到(精确名/compose label/名字模式均未命中)——本次【未备份】该卷"
        MISSED_VOLUMES="$MISSED_VOLUMES $alias"
        return
    fi
    log "volume $alias($vol) → ${vol}-$STAMP.tgz"
    # tar 以容器内 root 执行(卷内文件属主多样,root 才读得全);落盘后立刻在容器内
    # chown 给执行脚本的用户 + chmod 600——root 属主的 600 文件会阻塞宿主侧离机备份
    # (rsync/scp)与完整性校验(P2-4 实测教训)。写后做全量 tar tzf 自检,失败删档报错。
    docker run --rm -v "$vol":/data -v "$(cd "$BACKUP_DIR" && pwd)":/backup alpine \
        sh -c "tar czf '/backup/${vol}-$STAMP.tgz' -C /data . \
            && chown '$BACKUP_UID:$BACKUP_GID' '/backup/${vol}-$STAMP.tgz' \
            && chmod 600 '/backup/${vol}-$STAMP.tgz' \
            && tar tzf '/backup/${vol}-$STAMP.tgz' > /dev/null \
            || { rm -f '/backup/${vol}-$STAMP.tgz'; exit 1; }"
    ls -1t "$BACKUP_DIR/${vol}-"*.tgz 2>/dev/null | tail -n +$((KEEP_BACKUPS + 1)) | xargs -r rm -f || true
}

resolve_volume "ontology-published-data ontology-published-dev" "ontology-published" "${ONTOLOGY_PUBLISHED_VOLUME:-}"
backup_volume "$RESOLVED_VOLUME" "ontology-published"
resolve_volume "redis-data" "redis-data" "${REDIS_VOLUME:-}"
backup_volume "$RESOLVED_VOLUME" "redis-data"

# 4) 保留窗口:数据库与 .env 各留最近 KEEP_BACKUPS 份(卷在上面逐个清理)。
#    注意 glob 未匹配时 ls 报错,必须 || true,否则 set -euo pipefail 会杀掉脚本收尾。
ls -1t "$BACKUP_DIR"/weknora-db-*.sql.gz 2>/dev/null | tail -n +$((KEEP_BACKUPS + 1)) | xargs -r rm -f || true
ls -1t "$BACKUP_DIR"/.env.*.bak 2>/dev/null | tail -n +$((KEEP_BACKUPS + 1)) | xargs -r rm -f || true

log "完成:$(du -sh "$BACKUP_DIR" | cut -f1) @ $BACKUP_DIR(保留最近 $KEEP_BACKUPS 份)"
if [ -n "$MISSED_VOLUMES" ]; then
    log "注意:以下卷本次未备份:$MISSED_VOLUMES——恢复后需重建发布投影/会话数据"
fi
log "恢复:./restore.sh <weknora-db-*.sql.gz>——先读该脚本头部说明"
