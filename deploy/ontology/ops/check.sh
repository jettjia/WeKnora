#!/usr/bin/env bash
# WeKnora 试点监控检查(T1 卫生 #3):依赖健康 + 磁盘水位,可 cron。
#
# 判定:任意依赖 fail、/ontology/health 不可达、磁盘使用率 ≥ 阈值 → 非零退出
# (日志即告警通道;接 webhook/邮件由部署方在 cron 包装)。
#
# 用法:./check.sh
# 环境变量:BASE_URL(默认 http://localhost:8080)、DISK_THRESHOLD(默认 90)、
#           DISK_PATH(默认 /)——docker 根分区紧张时平台先死。
set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:8080}"
DISK_THRESHOLD="${DISK_THRESHOLD:-90}"
DISK_PATH="${DISK_PATH:-/}"
FAILED=0

note() { echo "[check $(date '+%F %T')] $*"; }

# 1) 聚合健康 healthz:读 status 字段(端点恒 200)。
payload=$(curl -s --max-time 5 "$BASE_URL/api/v1/ontology/healthz" || true)
if [ -z "$payload" ]; then
    note "FAIL ontology/health 不可达($BASE_URL)"
    FAILED=1
else
    status=$(echo "$payload" | grep -o '"status":"[a-z]*"' | head -1 | cut -d'"' -f4 || true)
    case "$status" in
        ok) note "OK dependencies ok" ;;
        degraded)
            note "WARN degraded: $(echo "$payload" | tr ',' '\n' | grep -E '"(name|status)"' | tr '\n' ' ')"
            FAILED=1
            ;;
        *)
            note "FAIL unexpected status='$status'"
            FAILED=1
            ;;
    esac
fi

# 2) 平台自身 /health(全站可达性,含 license 门禁之前的探针)。
code=$(curl -s -o /dev/null -w "%{http_code}" --max-time 5 "$BASE_URL/health" || echo 000)
if [ "$code" != "200" ]; then
    note "FAIL platform /health http=$code"
    FAILED=1
else
    note "OK platform /health 200"
fi

# 3) 磁盘水位:postgres 数据与上传文件都吃本地盘,盘满是试点最常见的慢性死因。
usage=$(df -P "$DISK_PATH" | awk 'NR==2 {gsub("%","",$5); print $5}')
if [ "${usage:-100}" -ge "$DISK_THRESHOLD" ]; then
    note "FAIL disk $DISK_PATH usage ${usage}% ≥ ${DISK_THRESHOLD}%"
    FAILED=1
else
    note "OK disk $DISK_PATH usage ${usage}%"
fi

if [ "$FAILED" -ne 0 ]; then
    note "RESULT: FAIL"
    exit 1
fi
note "RESULT: OK"
