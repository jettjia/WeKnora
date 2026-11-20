#!/usr/bin/env bash
# 一键准备 Odoo 演示源库:起容器 → 建只读账号 → XML-RPC 数据补强
# 用法: bash deploy/ontology/demo-datasets/odoo-erp/prepare_odoo.sh
# 环境变量: ODOO_DIR(compose 目录,默认 ~/ai/bkn/odoo-erp) 及 enrich_odoo.py 支持的 ODOO_* 变量
set -euo pipefail
SCENARIO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ODOO_DIR="${ODOO_DIR:-$HOME/ai/bkn/odoo-erp}"

echo "== 1/3 启动 Odoo (compose 项目 odoo-erp) =="
(cd "$ODOO_DIR" && docker compose up -d)
for i in $(seq 1 30); do
  curl -sf -o /dev/null --max-time 3 http://localhost:8069/web/login && break
  [ "$i" = 30 ] && { echo "❌ Odoo 8069 未就绪"; exit 1; }
  sleep 2
done
echo "   Odoo Web 就绪: http://localhost:8069"

echo "== 2/3 建只读账号 weknora_ro (源账号最小权限) =="
docker exec -i odoo-erp-db psql -U odoo -d postgres -v ON_ERROR_STOP=1 <<'SQL'
DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'weknora_ro') THEN
    CREATE ROLE weknora_ro LOGIN PASSWORD 'weknora_ro_demo';
  END IF;
END$$;
SQL
docker exec -i odoo-erp-db psql -U odoo -d odoo -v ON_ERROR_STOP=1 <<'SQL'
GRANT USAGE ON SCHEMA public TO weknora_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO weknora_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO weknora_ro;
SQL
echo "   weknora_ro 就绪(仅 SELECT;密码 weknora_ro_demo,演示库专用)"

echo "== 3/3 XML-RPC 数据补强(幂等) =="
python3 "$SCENARIO_DIR/enrich_odoo.py"
