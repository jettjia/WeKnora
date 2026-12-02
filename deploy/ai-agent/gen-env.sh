#!/usr/bin/env bash
#===============================================================
# 从模板生成可运行的 .env / .env.local / .env.docker（真实密钥）。
# 在部署包目录内执行: bash gen-env.sh
# 已有 .env 时跳过（防覆盖服务器已填密钥）；强制重生成: bash gen-env.sh --force
# 轮换密钥注意: SYSTEM_AES_KEY / ONTOLOGY_SECRET_KEY 一旦有加密数据落库，
#   换密钥 = 旧密文解不开，必须先备份再轮换。
# 模板: .env.ai-agent / .env.local.ai-agent / .env.docker.ai-agent
#===============================================================
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
FORCE="${1:-}"

if [ -f .env ] && [ "$FORCE" != "--force" ]; then
  # Existing deployments keep their secrets, but package upgrades may add new
  # non-secret keys. Append only missing keys; never overwrite existing values.
  ensure_key() {
    local key="$1" value="$2"
    if ! grep -q "^${key}=" .env; then
      printf '%s=%s\n' "$key" "$value" >> .env
      echo "  补充 $key"
    fi
  }
  ensure_key WEKNORA_APP_IMAGE "jettjia/weknora-app:v0.9.1.1"
  ensure_key WEKNORA_UI_IMAGE "jettjia/weknora-ui:v0.9.1.1"
  ensure_key WEKNORA_DOCREADER_IMAGE "wechatopenai/weknora-docreader:v0.9.1.1"
  ensure_key WEKNORA_SANDBOX_IMAGE "wechatopenai/weknora-sandbox:main-zh"
  ensure_key ONTOLOGY_QUESTION_LOG_TTL_HOURS "4320"
  echo ".env 已存在，保留密钥并补充缺失的非密钥配置"
  exit 0
fi

# 纯 hex 生成，避免特殊字符在 env / 命令行 / URL 里转义
GEN16=$(openssl rand -hex 16)   # 32 字符
GEN24=$(openssl rand -hex 24)   # 48 字符
GEN32=$(openssl rand -hex 32)   # 64 字符
DB_PASSWORD="$GEN16"
REDIS_PASSWORD=$(openssl rand -hex 16)
JWT_SECRET="$GEN32"
SYSTEM_AES_KEY="$GEN16"          # 代码要求恰好 32 字节原始字符串（hex 16 = 32 字符）
SYSTEM_SIGNING_KEY="$GEN32"
ONTOLOGY_ENGINE_API_KEY="$GEN24"
ONTOLOGY_SECRET_KEY="$GEN32"
CUBEJS_API_SECRET="$GEN32"       # ONTOLOGY_CUBE_API_SECRET 与 CUBEJS_API_SECRET 必须同值，同名占位一次替换
CUBE_ADMISSION_KEY="$GEN32"      # Cube->app admission service key；与 JWT 验签密钥分开

gen() {
  sed -e "s/CHANGE_ME__DB_PASSWORD/${DB_PASSWORD}/" \
      -e "s/CHANGE_ME__REDIS_PASSWORD/${REDIS_PASSWORD}/" \
      -e "s/CHANGE_ME__JWT_SECRET/${JWT_SECRET}/" \
      -e "s/CHANGE_ME__SYSTEM_AES_KEY/${SYSTEM_AES_KEY}/" \
      -e "s/CHANGE_ME__SYSTEM_SIGNING_KEY/${SYSTEM_SIGNING_KEY}/" \
      -e "s/CHANGE_ME__ONTOLOGY_ENGINE_API_KEY/${ONTOLOGY_ENGINE_API_KEY}/" \
      -e "s/CHANGE_ME__ONTOLOGY_SECRET_KEY/${ONTOLOGY_SECRET_KEY}/" \
      -e "s/CHANGE_ME__CUBEJS_API_SECRET/${CUBEJS_API_SECRET}/" \
      -e "s/CHANGE_ME__CUBE_ADMISSION_KEY/${CUBE_ADMISSION_KEY}/" \
      "$1" > "$2"
  echo "  生成 $2"
}

echo "== 生成生效配置（密钥不回显）=="
gen .env.ai-agent        .env
gen .env.docker.ai-agent .env.docker

# .env.local: 填 SSRF 白名单（MinerU 远程解析地址；老环境若有其他条目自行追加）
sed -e "s/CHANGE_ME__COPY_FROM_OLD_ENV/8.153.99.68/" \
    -e "s/^# SSRF_WHITELIST=/SSRF_WHITELIST=/" \
    .env.local.ai-agent > .env.local
echo "  生成 .env.local"

# 校验：不允许残留占位符；AES 密钥必须恰好 32 字符
if grep -rl "CHANGE_ME__" .env .env.local .env.docker 2>/dev/null; then
  echo "错误: 仍有未替换的占位符" >&2; exit 1
fi
AES_LEN=$(grep '^SYSTEM_AES_KEY=' .env | cut -d= -f2 | tr -d '\n' | wc -c)
if [ "$AES_LEN" -ne 32 ]; then
  echo "错误: SYSTEM_AES_KEY 长度 $AES_LEN != 32" >&2; exit 1
fi
if [ "$(grep -o '^CUBEJS_API_SECRET=.*' .env)" != "$(grep -o '^ONTOLOGY_CUBE_API_SECRET=.*' .env | sed 's/ONTOLOGY_CUBE_API_SECRET/CUBEJS_API_SECRET/')" ]; then
  echo "错误: CUBEJS_API_SECRET 与 ONTOLOGY_CUBE_API_SECRET 不一致" >&2; exit 1
fi
echo "校验通过：占位符已清零、AES=32 字节、Cube 双密钥一致。文件不要提交 git（已被 .gitignore 覆盖）。"
