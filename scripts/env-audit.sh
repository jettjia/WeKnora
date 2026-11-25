#!/usr/bin/env bash
# 开关三方一致性审计(发布检查单 A2 项,2026-11-24 测试方发现 #1 固化):
#   代码读到的环境变量  vs  .env.example 记载  vs  (可选)实际部署 .env
# 代码里存在但模板零记载的开关,会让"照文档部署"的生产环境静默失去配置能力
# (实例:ONTOLOGY_CUBE_ENABLE 与 CUBE_ENABLE 是两个开关,漏配前者=本体问数整体不注册)。
#
# 用法: scripts/env-audit.sh [--require-sem] [deployed.env ...]
#   --require-sem: 部署验收(A3)额外断言给定 .env 中四个 SEM 闸门显式配置
#   且 SEM_GATE/NO_SILENT_ZERO/BASELINE=true(PROFILE 按需)。缺任一 → FAIL。
# 退出码: 0=一致; 1=存在未记载开关或 SEM 断言未过(发布阻塞)
# 白名单: 脚本内 ALLOWLIST 追加确意不入模板的变量(测试专用等)。
set -euo pipefail
REPO="$(cd "$(dirname "$0")/.." && pwd)"
ENV_EXAMPLE="$REPO/.env.example"

# 确意不入 .env.example 的变量(完整 glob,支持 * 中缀;逐条注明理由):
ALLOWLIST=(
  "ONTOLOGY_TEST_*"                # 测试基建专用
  "CUBE_PROXY_URL"                 # disposablecube 测试容器
  "CUBE_TEMPLATE_ID"               # disposablecube 测试容器
  "CUBEJS_DEV_MODE"                # disposablecube 测试容器
  "CUBEJS_SCHEDULED_REFRESH_DEFAULT"
  "CUBE_ONTOLOGY_ADMISSION_URL"    # disposablecube 注入
  "WEKNORA_E2E_*"                  # E2E runner 凭据(不入部署模板)
  "WEKNORA_MEMORY_*"               # 记忆评估 harness
  "WEKNORA_*_TEST_*"               # 集成测试外部依赖(DSN/fixture/URL)
  "WEKNORA_TEST_*"                 # 同上
  "WEKNORA_REQUIRE_INTEGRATION"    # 测试开关
  "WEKNORA_UPDATE_MODEL_BASELINE"  # 黄金文件刷新开关
  "WEKNORA_INTERNAL_CANARY_*"      # 看门狗自检变量
  "WEKNORA_HOST"                   # 测试监听地址
  "WEKNORA_STDIN_EOF"              # 沙箱 IPC 注入
  "WEKNORA_TERMINAL_ID"            # 沙箱终端注入
  "WEKNORA_DESKTOP_UNSUPPORTED"    # 沙箱探测注入
  "WEKNORA_NO_FREE_SCREEN"         # 沙箱探测注入
  "WEKNORA_BSK_NATIVE"             # 沙箱浏览器注入
  "WEKNORA_BSK_START_GATE"         # 沙箱浏览器注入
  "WEKNORA_BROWSER_ROOT"           # 技能运行时注入(tenant_skill_env_declare)
  "WEKNORA_SESSION_ID"             # 技能运行时注入
  "WEKNORA_SESSION_INPUT_DIR"      # 技能运行时注入
  "WEKNORA_SKILL_*"                # 技能运行时注入(含动态前缀拼接)
  "WEKNORA_USER"                   # CLI/验收脚本约定(demo README),非 app 进程变量
  "WEKNORA_PASSWORD"               # 同上
  "WEKNORA_TOKEN"                  # 同上
  "WEKNORA_BASE_URL"               # 技能运行时保留名(env_declare 校验引用),非 app 进程变量
  "WEKNORA_CI"                     # CI 上下文探测(测试凭据缺失时改 Fail),非 app 进程变量
  "WEKNORA_TENANT_ID"              # 验收脚本跨空间约定(X-Tenant-ID),非 app 进程变量
)

# case + 未引用 $pat = 完整 glob 匹配(支持 * 中缀)。
allowlisted() {
  local v="$1" pat
  for pat in "${ALLOWLIST[@]}"; do
    case "$v" in
      $pat) return 0 ;;
    esac
  done
  return 1
}

# 1) 代码侧:internal/ 非 _test.go 中,以字面量形式读取的环境变量名。
#    覆盖 os.Getenv("X") / envBool("X", ..) / envInt("X", ..) / t.Setenv 等首参形态。
code_vars() {
  grep -rhoE '"(ONTOLOGY|CUBE|WEKNORA)_[A-Z0-9_]+"' \
    "$REPO/internal" --include="*.go" 2>/dev/null \
    | tr -d '"' | sort -u
}

# 2) 模板侧:.env.example 与 .env.lite.example 中出现过的 KEY。
template_vars() {
  { grep -hoE '^\s*#?\s*(export )?[A-Z][A-Z0-9_]+=' "$ENV_EXAMPLE" 2>/dev/null || true
    grep -hoE '^\s*#?\s*(export )?[A-Z][A-Z0-9_]+=' "$REPO/.env.lite.example" 2>/dev/null || true
  } | sed -E 's/^\s*#?\s*(export )?//; s/=$//' | sort -u
}

MISSING=0
# 一次性缓冲模板键集:循环内若 `template_vars | grep -qx` 直连,pipefail + grep -q
# 的提前退出会给上游 sort 喂 SIGPIPE(141),匹配成功也被误判 MISSING(竞态)。
TEMPLATE_KEYS="$(template_vars)"
echo "== env-audit: 代码读取但 .env.example/.env.lite.example 未记载的开关 =="
while IFS= read -r v; do
  if [ -z "$v" ]; then continue; fi
  if allowlisted "$v"; then continue; fi
  if ! grep -qx "$v" <<<"$TEMPLATE_KEYS"; then
    # set -e + pipefail:TEST-ONLY 变量在非测试代码里查不到文件,管道按失败退出,
    # 必须显式吞掉(grep -v 无匹配=1)。见 2026-11-24 首跑自杀教训。
    where=$(grep -rl "\"$v\"" "$REPO/internal" --include="*.go" 2>/dev/null | grep -v "_test.go" | head -1 || true)
    echo "  MISSING  $v  (${where:-仅测试代码引用})"
    MISSING=$((MISSING + 1))
  fi
done < <(code_vars)

# 参数解析:--require-sem 是旗标,其余全是 deployed.env 路径。
REQUIRE_SEM=0
ENV_FILES=()
for a in "$@"; do
  if [ "$a" = "--require-sem" ]; then REQUIRE_SEM=1; else ENV_FILES+=("$a"); fi
done

# 2.5) A3 部署验收:SEM 闸门必须显式入档(2026-11-24 教训:运行实例无 SEM
# 开关时"验收通过"会掩盖闸门全关——见 release-test-matrix.md #9)。
if [ "$REQUIRE_SEM" -eq 1 ]; then
  if [ "${#ENV_FILES[@]}" -eq 0 ]; then
    echo "RESULT: FAIL — --require-sem 需要至少一个 deployed.env 参数"
    exit 1
  fi
  echo "== A3: SEM 闸门显式配置断言 =="
  SEM_FAIL=0
  for f in "${ENV_FILES[@]}"; do
    [ -f "$f" ] || continue
    for key in ONTOLOGY_SEM_GATE ONTOLOGY_SEM_NO_SILENT_ZERO ONTOLOGY_SEM_BASELINE; do
      # 匹配 KEY=value 或 export KEY=value(忽略注释行),取最后一个赋值。
      val=$(grep -E "^[[:space:]]*(export[[:space:]]+)?${key}=" "$f" | tail -1 \
            | sed -E "s/^[^=]*=//" | tr -d '"' | tr "[:upper:]" "[:lower:]")
      if [ "$val" != "true" ]; then
        echo "  SEM-FAIL  $f: ${key} 未显式配置为 true(实际: ${val:-未配置})"
        SEM_FAIL=$((SEM_FAIL + 1))
      fi
    done
  done
  if [ "$SEM_FAIL" -gt 0 ]; then
    echo "RESULT: FAIL — $SEM_FAIL 项 SEM 闸门未开(可证伪性闸门是生产验收底线)"
    exit 1
  fi
  echo "  SEM OK — GATE/NO_SILENT_ZERO/BASELINE 均显式为 true"
fi

# 3) 可选:部署侧 .env 里配了但代码不读的键(拼错/过期提醒,仅 WARN)。
if [ "${#ENV_FILES[@]}" -gt 0 ]; then
  echo "== 部署侧配置了但代码不读取的键(仅提醒) =="
  while IFS= read -r k; do
    [ -z "$k" ] && continue
    if ! code_vars | grep -qx "$k"; then
      echo "  UNKNOWN  $k  (in ${ENV_FILES[0]})"
    fi
  done < <(sed -E 's/^\s*export\s+//; s/=.*//' "${ENV_FILES[0]}" | grep -E '^[A-Z][A-Z0-9_]+$' | sort -u)
fi

if [ "$MISSING" -gt 0 ]; then
  echo "RESULT: FAIL — $MISSING 个开关未入部署模板(补 .env.example 或加入本脚本 ALLOWLIST)"
  exit 1
fi
echo "RESULT: OK — 代码读取的开关全部有模板记载"
