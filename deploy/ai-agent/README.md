# WeKnora AI-AGENT 部署手册（qdrant 检索引擎 · TB 级语料）

> **本目录 = 完整自包含部署包**：整目录上传服务器即可部署（服务器不需要拉代码）。
> 包内含官方 docker-compose.yml 及 cube/ontology 编排、compose 挂载的全部配置文件、
> env 三件套模板、镜像清单；开发机改动仓库源后用 `sync-from-repo.sh` 刷新副本再上传。
> 其余步骤全部为手动命令，按本 README 顺序执行。
>
> 服务器: AI-AGENT（无 GPU，64G 内存，系统盘 492G + 数据盘 2–4T）
> 架构: WeKnora 应用+数据节点；模型走 GPUStack 集群（192.168.160.161 网关）

**启动顺序总览（缺一不可，详文见对应章节）：**

| 步 | 动作 | 章节 |
| --- | --- | --- |
| 1 | 服务器初始化：**挂集群 GlusterFS 共享卷到 /nfs**（不格式化不建盘，见 §4）、NTP 对时、装 docker | §4 |
| 2 | 10 个镜像到位（ACR 拉取或离线 tar）——包内无源码，缺镜像无法现场 build | §3 |
| 3 | 上传本目录（**确认 .env 三件随包到达**：`ls -la /opt/weknora/.env*`，scp/面板上传可能漏点文件） | §5 |
| 4 | `docker compose ... up -d`（第 6 节命令）+ `docker compose ps` 全 Up | §6 |
| 5 | UI「模型管理」接入 GPUStack 四个模型；注册首个管理员（后建议关注册） | §6 |

## 0. 本包会启动的服务（9 个）与镜像对照

| 服务 | 镜像 | 说明 |
| --- | --- | --- |
| frontend | jettjia/weknora-ui:v0.9.1.2 | 前端（nginx 反代 app） |
| app | jettjia/weknora-app:v0.9.1.2 | 后端（含数据建模/本体定制） |
| docreader | wechatopenai/weknora-docreader:v0.9.1.2 | 文档解析 |
| postgres | paradedb/paradedb:v0.25.11-pg17 | 元数据+FTS |
| redis | redis:7.0-alpine | 队列/流 |
| qdrant | qdrant/qdrant:v1.16.2 | 向量库（--profile qdrant） |
| cube | cubejs/cube:v1.8.18 | 数据建模语义层 |
| semantica-engine | weknora-ontology/semantica-engine:0.7.0 | 本体引擎 |
| mock-logistics-api | weknora-ontology/mock-logistics-api:latest | 行动演示 mock（本体模块启动） |

可选：沙箱 weknora-sandbox:main-zh（.env 开关）；联网搜索 searxng（--profile searxng，需补 2 个镜像）。
官方 docker-compose.yml 里其余服务（milvus/weaviate/doris/neo4j/minio/langfuse/dex/mcp 等）
都在各自 profile 后面，本部署不启动，**无需拉取镜像**。

```
PDS 云盘 ──同步──→ GlusterFS 共享卷(192.168.161.111:/gv0) ──挂 /nfs──→ WeKnora 容器
                                        ├─ app :8080 ──→ GPUStack /v1/chat|embeddings|rerank
                                        ├─ docreader (CPU 解析)
                                        ├─ qdrant  (向量库，数据在 /nfs/weknora 共享卷)
                                        ├─ postgres(元数据+FTS，数据在 /nfs/weknora 共享卷)
                                        └─ redis
```

---

## 1. 机器要求

| 项     | 要求                                                  |
| ------ | ----------------------------------------------------- |
| 系统   | Ubuntu 22.04/24.04                                    |
| 内存   | 64G（qdrant 16–24G + postgres 8G + docreader + 余量） |
| 系统盘 | 492G（只放系统+镜像）                                 |
| 数据盘 | **无本地盘要求**：挂集群 GlusterFS 共享卷到 `/nfs`（192.168.161.111:/gv0，7T/空闲 5.5T，qdrant/postgres/文件全在这） |
| 网络   | 内网可达 192.168.160.161；时钟必须 NTP 对时           |

## 2. 镜像清单（images.txt）

| 镜像                                    | 用途                        | 来源                    |
| --------------------------------------- | --------------------------- | ----------------------- |
| jettjia/weknora-app:v0.9.1.2            | 后端（含 PDS/数据建模定制） | 开发机构建              |
| jettjia/weknora-ui:v0.9.1.2             | 前端                        | 开发机构建              |
| wechatopenai/weknora-docreader:v0.9.1.2   | 文档解析（知识库硬依赖）    | 随本次源码构建并固定版本 |
| paradedb/paradedb:v0.25.11-pg17         | postgres（向量/FTS）        | 官方                    |
| redis:7.0-alpine                        | 队列/流                     | 官方                    |
| qdrant/qdrant:v1.16.2                   | 向量库（本方案新增）        | 官方                    |
| wechatopenai/weknora-sandbox:main-zh    | 沙箱（可选）                | 国内源定制版            |
| cubejs/cube:v1.8.18                     | 数据建模（可选）            | 官方（cube.yml pin 版本）|
| weknora-ontology/semantica-engine:0.7.0 | 本体引擎（可选）            | 开发机构建              |
| weknora-ontology/mock-logistics-api:latest | 行动演示 mock（本体模块会启动） | 开发机构建       |

docreader 也固定为 `v0.9.1.2`；如要沿用老环境已验证镜像，改 `.env.ai-agent` 的 `WEKNORA_DOCREADER_IMAGE`，并同步 `images.txt`。

## 3. 镜像制作与分发（手动）

### 3.1 开发机上：构建（仅定制镜像需要）

```bash
cd /home/jett/ai/bkn/WeKnora
make build-images-app WITH_ANYDOC=1     # 后端（构建脚本同时打 v0.9.1.2 + jettjia tag）
make build-images-docreader             # 解析器
make build-images-frontend              # 前端（构建脚本同时打 v0.9.1.2 + jettjia tag)
# 本体模块附带的服务（docker-compose.ontology.yml 会启动，build-only 镜像必须预构建，
# 否则服务器上 compose 现场构建还要拉 python:3.12-slim 基础镜像，无外网会挂）
docker build -t weknora-ontology/mock-logistics-api:latest deploy/ontology/mock-logistics-api
```

### 3.2 路线 A：经 ACR 分发（推荐）

```bash
# ===== 开发机/有网机器 =====
REGISTRY=rafay-acr-registry.cn-shanghai.cr.aliyuncs.com
NAMESPACE=centurylt
docker login $REGISTRY

# 官方镜像先从 Docker Hub 拉齐（开发机缺哪个拉哪个）
docker pull paradedb/paradedb:v0.25.11-pg17
docker pull redis:7.0-alpine
docker pull qdrant/qdrant:v1.16.2
docker pull wechatopenai/weknora-docreader:v0.9.1.2
docker pull wechatopenai/weknora-sandbox:main
docker tag  wechatopenai/weknora-sandbox:main wechatopenai/weknora-sandbox:main-zh   # 国内源定制版命名,漏了这行 tag 会报 no such image
docker pull cubejs/cube:v1.8.18   # docker-compose.cube.yml pin 的是 v1.8.18，拉 latest 会 tag 对不上

# 逐个打 tag + 推送（10 个镜像）
docker tag jettjia/weknora-app:v0.9.1.2            $REGISTRY/$NAMESPACE/jettjia/weknora-app:v0.9.1.2
docker tag jettjia/weknora-ui:v0.9.1.2             $REGISTRY/$NAMESPACE/jettjia/weknora-ui:v0.9.1.2
docker tag wechatopenai/weknora-docreader:v0.9.1.2   $REGISTRY/$NAMESPACE/wechatopenai/weknora-docreader:v0.9.1.2
docker tag paradedb/paradedb:v0.25.11-pg17         $REGISTRY/$NAMESPACE/paradedb/paradedb:v0.25.11-pg17
docker tag redis:7.0-alpine                        $REGISTRY/$NAMESPACE/redis:7.0-alpine
docker tag qdrant/qdrant:v1.16.2                   $REGISTRY/$NAMESPACE/qdrant/qdrant:v1.16.2
docker tag wechatopenai/weknora-sandbox:main-zh    $REGISTRY/$NAMESPACE/wechatopenai/weknora-sandbox:main-zh
docker tag cubejs/cube:v1.8.18                     $REGISTRY/$NAMESPACE/cubejs/cube:v1.8.18
docker tag weknora-ontology/semantica-engine:0.7.0 $REGISTRY/$NAMESPACE/weknora-ontology/semantica-engine:0.7.0
docker tag weknora-ontology/mock-logistics-api:latest $REGISTRY/$NAMESPACE/weknora-ontology/mock-logistics-api:latest

docker push $REGISTRY/$NAMESPACE/jettjia/weknora-app:v0.9.1.2
docker push $REGISTRY/$NAMESPACE/jettjia/weknora-ui:v0.9.1.2
docker push $REGISTRY/$NAMESPACE/wechatopenai/weknora-docreader:v0.9.1.2
docker push $REGISTRY/$NAMESPACE/paradedb/paradedb:v0.25.11-pg17
docker push $REGISTRY/$NAMESPACE/redis:7.0-alpine
docker push $REGISTRY/$NAMESPACE/qdrant/qdrant:v1.16.2
docker push $REGISTRY/$NAMESPACE/wechatopenai/weknora-sandbox:main-zh
docker push $REGISTRY/$NAMESPACE/cubejs/cube:v1.8.18
docker push $REGISTRY/$NAMESPACE/weknora-ontology/semantica-engine:0.7.0
docker push $REGISTRY/$NAMESPACE/weknora-ontology/mock-logistics-api:latest
```

```bash
# ===== AI-AGENT 上：从 ACR 拉取并 retag 回原始名 =====
REGISTRY=rafay-acr-registry.cn-shanghai.cr.aliyuncs.com
NAMESPACE=centurylt
docker login $REGISTRY

docker pull $REGISTRY/$NAMESPACE/jettjia/weknora-app:v0.9.1.2
docker tag  $REGISTRY/$NAMESPACE/jettjia/weknora-app:v0.9.1.2 jettjia/weknora-app:v0.9.1.2
docker pull $REGISTRY/$NAMESPACE/jettjia/weknora-ui:v0.9.1.2
docker tag  $REGISTRY/$NAMESPACE/jettjia/weknora-ui:v0.9.1.2 jettjia/weknora-ui:v0.9.1.2
docker pull $REGISTRY/$NAMESPACE/wechatopenai/weknora-docreader:v0.9.1.2
docker tag  $REGISTRY/$NAMESPACE/wechatopenai/weknora-docreader:v0.9.1.2 wechatopenai/weknora-docreader:v0.9.1.2
docker pull $REGISTRY/$NAMESPACE/paradedb/paradedb:v0.25.11-pg17
docker tag  $REGISTRY/$NAMESPACE/paradedb/paradedb:v0.25.11-pg17 paradedb/paradedb:v0.25.11-pg17
docker pull $REGISTRY/$NAMESPACE/redis:7.0-alpine
docker tag  $REGISTRY/$NAMESPACE/redis:7.0-alpine redis:7.0-alpine
docker pull $REGISTRY/$NAMESPACE/qdrant/qdrant:v1.16.2
docker tag  $REGISTRY/$NAMESPACE/qdrant/qdrant:v1.16.2 qdrant/qdrant:v1.16.2
docker pull $REGISTRY/$NAMESPACE/wechatopenai/weknora-sandbox:main-zh
docker tag  $REGISTRY/$NAMESPACE/wechatopenai/weknora-sandbox:main-zh wechatopenai/weknora-sandbox:main-zh
docker pull $REGISTRY/$NAMESPACE/cubejs/cube:v1.8.18
docker tag  $REGISTRY/$NAMESPACE/cubejs/cube:v1.8.18 cubejs/cube:v1.8.18
docker pull $REGISTRY/$NAMESPACE/weknora-ontology/semantica-engine:0.7.0
docker tag  $REGISTRY/$NAMESPACE/weknora-ontology/semantica-engine:0.7.0 weknora-ontology/semantica-engine:0.7.0
docker pull $REGISTRY/$NAMESPACE/weknora-ontology/mock-logistics-api:latest
docker tag  $REGISTRY/$NAMESPACE/weknora-ontology/mock-logistics-api:latest weknora-ontology/mock-logistics-api:latest

# 核对：docker images 应看到 10 个原始名镜像（3.3 节末尾有核对清单）
```

### 3.3 路线 B：离线 tar（AI-AGENT 完全无外网时）

```bash
# ===== 开发机（确认本地已集齐全部镜像）=====
docker save \
  jettjia/weknora-app:v0.9.1.2 \
  jettjia/weknora-ui:v0.9.1.2 \
  wechatopenai/weknora-docreader:v0.9.1.2 \
  paradedb/paradedb:v0.25.11-pg17 \
  redis:7.0-alpine \
  qdrant/qdrant:v1.16.2 \
  wechatopenai/weknora-sandbox:main-zh \
  cubejs/cube:v1.8.18 \
  weknora-ontology/semantica-engine:0.7.0 \
  weknora-ontology/mock-logistics-api:latest \
  | gzip > weknora-images.tar.gz

scp weknora-images.tar.gz user@AI-AGENT:/data/backup/

# ===== AI-AGENT =====
gunzip -c /data/backup/weknora-images.tar.gz | docker load
docker images    # 核对 10 个镜像齐全
```

## 4. 服务器初始化（手动命令）

```bash
# ---- 时区与 NTP（源指向 LLM-MGMT，其自身同步公网 NTP）----
sudo timedatectl set-timezone Asia/Shanghai
sudo apt install -y chrony
echo 'server 192.168.160.161 iburst' | sudo tee /etc/chrony/sources
sudo systemctl restart chrony && chronyc tracking

# ---- 共享存储：直接复用集群已有的 GlusterFS 共享卷（不格式化、不建新盘）----
# GPUStack 集群那套共享盘：192.168.161.111:/gv0（7T/空闲 5.5T，LLM-MGMT 挂在 /nfs）。
# AI-AGENT 只做客户端挂载，挂到同名的 /nfs（与集群惯例一致，排查时各机器路径相同）；
# WeKnora 专属目录规划在 /nfs/weknora/，qdrant-override 里所有 bind 都指向这里。
sudo apt install -y glusterfs-client          # 离线机器：装 LLM-MGMT 上现成的 glusterfs-client_10.1 deb
sudo mkdir -p /nfs
echo '192.168.161.111:/gv0 /nfs glusterfs defaults,_netdev 0 0' | sudo tee -a /etc/fstab
sudo mount -a
df -h /nfs                                    # 应显示 192.168.161.111:/gv0  7.0T
# 网络前提：AI-AGENT 必须可达 192.168.161.111（24007 等 gluster 端口），不通先打通网络
sudo mkdir -p /nfs/weknora/{qdrant,postgres,files,tmp,logs,backup,pds-inbox}

# ---- bind 目录属主（保险项，非门槛）----
# app 入口脚本（scripts/docker-entrypoint.sh）每次启动会自 chown /data/files 再降权，
# postgres 官方入口同理，qdrant 以 root 跑——下面两行是提前修好、省得依赖入口行为：
sudo chown -R 1000:1000 /nfs/weknora/files
sudo chmod 777 /nfs/weknora/tmp

# ---- swap 32G ----
sudo fallocate -l 32G /swapfile && sudo chmod 600 /swapfile
sudo mkswap /swapfile && sudo swapon /swapfile
echo '/swapfile none swap sw 0 0' | sudo tee -a /etc/fstab

# ---- 内核参数（qdrant/ES 必需）----
sudo tee /etc/sysctl.d/99-weknora.conf <<'EOF'
vm.max_map_count=262144
vm.overcommit_memory=1
vm.swappiness=10
net.core.somaxconn=1024
EOF
sudo sysctl --system

# ---- Docker ----
sudo apt install -y docker.io docker-compose-v2   # 离线则用预下载 deb
sudo systemctl enable --now docker
```

## 5. 部署包准备（开发机 → 服务器）

```bash
# ===== 开发机：刷新包内副本 =====
# 注意：不要直接 rsync 开发目录里的 backups/ 和本地生成的 .env*；
# 那会把开发密钥和数据库备份带到客户环境。
cd /home/jett/ai/bkn/WeKnora
bash deploy/ai-agent/sync-from-repo.sh    # compose/config/cube 脚本/ops 脚本与仓库源对齐
rsync -av --exclude '.env' --exclude '.env.*' --exclude 'backups/' \
  deploy/ai-agent/ user@AI-AGENT:/opt/weknora/

# ===== AI-AGENT：生成本机密钥 =====
cd /opt/weknora
bash gen-env.sh                            # 从模板生成 .env/.env.local/.env.docker（已存在则跳过）
# 上传前也可在开发机先生成三件，再只上传这三件；服务器侧重复执行会自动跳过。
# 校验包完整性/配置插值：
bash bundle-check.sh
```

> app 容器的 env_file 按字面路径读本目录 `.env`。生效三件由 `gen-env.sh` 从模板生成
> （纯 hex 密钥、含一致性校验）；模板 `.env*.ai-agent` 留作轮换参照——注意
> `SYSTEM_AES_KEY` 必须是**恰好 32 字节原始字符串**（openssl rand -hex 16），
> 按 hex 32 生成会让 AES 加密被静默禁用（runtime/startup.go 启动时警告）。
> **沿用老环境三件套时**：老配置可以继续用，但新增的 `CUBE_* / ONTOLOGY_* / ONTOLOGY_CUBE_*`
> 和 `CUBE_ONTOLOGY_HYBRID / CUBE_ONTOLOGY_ADMISSION_URL / CUBE_ONTOLOGY_ADMISSION_KEY / CUBE_ONTOLOGY_JWT_SECRET`
> 以及 `ONTOLOGY_QUESTION_LOG_TTL_HOURS`（提问遥测含用户原话，必须显式确认保留期）
> 段必须合并进 **`.env`**（app 容器的 env_file 只加载 `.env`；放 .env.docker 进不了容器，模块会静默失效）。
> `CUBE_ONTOLOGY_JWT_SECRET` 必须等于 `ONTOLOGY_CUBE_API_SECRET` / `CUBEJS_API_SECRET`；
> `CUBE_ONTOLOGY_ADMISSION_KEY` 是独立的 service key。模板和 `gen-env.sh` 已生成并校验。
> `.env.docker` 只留引擎开关类有 compose 插值位的键（见模板注释）。
> 老环境升级时，`gen-env.sh` 只追加缺失配置、不覆盖已有值；请将 `WEKNORA_APP_IMAGE` / `WEKNORA_UI_IMAGE` / `WEKNORA_DOCREADER_IMAGE` 更新到 `v0.9.1.2`，`bundle-check.sh` 会拦截版本和清单不一致。

**镜像版本事实源**：`.env.ai-agent` 里的 `WEKNORA_APP_IMAGE` / `WEKNORA_UI_IMAGE` /
`WEKNORA_DOCREADER_IMAGE` 是唯一事实源；`docker-compose.yml`、`docker-compose.qdrant-override.yml`、
`images.txt` 和 README 必须一致。当前版本为 `v0.9.1.2`，在 `v0.9.1.1` 已交付基线上补齐
Ontology 进化#2 提问遥测回流：原问/搜索词分表落库、admin 月度 harvest、180 天保留策略。`bundle-check.sh` 会校验三者一致。

包内 compose 挂载关系（已全部落在包目录内，`sync-from-repo.sh` 维护）：
`config/config.yaml`→app、`deploy/cube/*.js`+`deploy/cube/workspace/`→cube/app、
`docker/searxng/settings.yml`→searxng（可选）。
`docker-compose.qdrant-override.yml` 把四类数据全部指到 /nfs 共享卷
（qdrant→`/nfs/weknora/qdrant`、postgres→`/nfs/weknora/postgres`、文件→`/nfs/weknora/files`、解析临时→`/nfs/weknora/tmp`），
主 compose 与 overlay 都从统一镜像变量解析 app/frontend/docreader/sandbox 版本（与 images.txt 一致，服务器只 pull 不 build）。

老环境的 `docker-compose.override.yml` 从老服务器拷到本目录（第 6 节 -f 链最后一位）：

| 老环境 override 内容 | 新机器处置 |
| --- | --- |
| app/ui 镜像 pin | 可删（qdrant-override 已 pin，两边一致即无害） |
| `config/builtin_models.yaml` 挂载 | **必须保留**（老环境的内置模型声明），并把 config/builtin_models.yaml 一并拷到本目录 config/ 下 |
| `/var/run/docker.sock` 挂载 | 仅开启沙箱时需要，先注释 |
| searxng 相关 | 若老环境启用了联网搜索：第 6 节命令加 `--profile searxng`，并补拉 `searxng/searxng:latest`、`busybox:1.36` 两个镜像 |

数据建模模块目录属主——**必须执行**（app 入口脚本只自修 /data/files，不管这个目录；
而 app 以 uid 1000 往里写数据源配置，root 属主会让数据连接配置失败）：

```bash
sudo chown -R 1000:1000 deploy/cube/workspace
```

## 6. 部署与验证

```bash
cd /opt/weknora   # 部署包目录（本 README 所在目录）

# 完整项目 = 核心栈 + qdrant + 数据建模(Cube) + 本体引擎；--env-file 链顺序不能变
docker compose \
  -f docker-compose.yml \
  -f docker-compose.cube.yml \
  -f docker-compose.ontology.yml \
  -f docker-compose.qdrant-override.yml \
  --profile qdrant \
  --env-file .env --env-file .env.local --env-file .env.docker \
  up -d
# 只要核心栈（不要数据建模/本体）时，去掉两个模块 -f 即可
# 有老环境 docker-compose.override.yml 时，追加 -f docker-compose.override.yml（见第 5 节处置表）
# 老环境启用了联网搜索时，再加 --profile searxng

docker compose ps      # qdrant/postgres/redis/docreader/app/frontend/cube/semantica-engine 全部 Up
```

```bash
# 停止 / 状态 / 日志
docker compose <同上的 -f/--env-file 参数> down
docker compose <同上参数> ps
docker compose <同上参数> logs -f --tail=100 app
```

验证清单：

```bash
curl -s http://localhost:6333/collections/weknora_embeddings | jq '.result.status'   # qdrant
curl -s -o /dev/null -w '%{http_code}\n' http://localhost:8080/                      # app
# UI 登录 → 上传 PDF → 解析完成后 points_count 应增长：
curl -s http://localhost:6333/collections/weknora_embeddings | jq '.result.points_count'
```

模型接入（UI「模型管理」，全部指向 GPUStack 网关，用**单独新建的推理权限 API Key**）：
`glm-5.3-flash`（对话）/ `deepseek-v4.1-flash-1017`（重活）/ `qwen3-embedding-0.6b`（向量）/ `qwen3-vl-reranker-2b`（重排）。

**超管引导与注册策略（私有化必做，顺序不能反）**——机制见 `cmd/server/bootstrap.go`：
指定邮箱的第一个注册者会在重启时自动升为系统超管（仅当实例尚无超管时生效，之后变量失效防撤销）；
`DISABLE_REGISTRATION=true` 把注册转为邀请制（登录页"创建账户"消失，新用户走管理员邀请链接）。
若先关注册会死锁（没人能注册、超管又只能从已注册用户提升）：

```bash
# ① .env 里取消注释并填写：WEKNORA_BOOTSTRAP_SYSTEM_ADMIN_EMAIL=管理员邮箱（暂不动 DISABLE_REGISTRATION）
docker compose up -d app        # 重启（注册此时仍开放）
# ② 浏览器用该邮箱注册账号、设密码
# ③ .env 里取消注释：DISABLE_REGISTRATION=true
docker compose up -d app        # 再次重启：该账号自动升超管 + 注册关闭
# 验证：该账号登录后可见系统管理；登录页不再有"创建账户"按钮
```

**授权码（License Gate，私有化必做）**——没有有效授权码时系统整体锁死
（登录、全部 API、后台任务全被拦截；数据完整保留，导入授权后原样恢复）。
授权码绑定客户机器的 machine-id，授权时间包含在签名码内（客户改不了）：

```bash
# ① 客户机上取机器指纹
cat /etc/machine-id
# ② 交付方在自己机器上签发（私钥离线保管；时间写进签名码）
LICENSE_SIGNING_PRIVATE_KEY=<签发私钥> go run ./cmd/licensetool issue \
  --customer 客户A --machine-id <①的值> --days 365
# ③ 客户 .env 里取消注释并贴入授权码：WEKNORA_LICENSE=<授权码>
docker compose up -d app        # 重启后系统解锁
# 续期：交付方签发新码 → 未锁死时在「系统设置→授权管理」直接导入（即时生效）；
#       已锁死时重复 ③（改 .env 重启，永远走得通）
# 授权状态：浏览器 http://<AI-AGENT>/license-locked；管理页「系统设置→授权管理」
```

## 7. TB 级语料导入

1. **先 100GB 试点**，实测：解析速率（页/分·副本）、索引膨胀比、embedding 吞吐，
   以及 **GlusterFS 上的 qdrant/postgres 表现**（DB 类负载对共享 FS 敏感；试点不达标就把
   qdrant/postgres 两行 bind 改回本地盘目录、files/tmp 留在共享卷——改 qdrant-override.yml 即可）。
   **容量边界**：共享盘没开通、只用系统盘（449G 可用，还要扣 OS/docker/swap ~75G）时，
   舒适规模 ≈ **100GB 原始文档**（全链路 ≈250G），极限 ~150GB（占盘 85% 告警线）；
   扫描件占比越高上限越低（页图随原件落 files）。**2TB 全量必须等共享盘或加挂本地数据盘**
2. 外推 2TB 总窗口；PDF 密集时在「数据源编辑页」把解析地址切到远程 MinerU（8.153.99.68:40040，SSRF 白名单已含；解析地址是数据源级配置，无全局环境变量）
3. 全量：清单驱动（PDS 文件 diff 去重 → API 入库 → 失败重试）；并发参考老环境
   `CONCURRENCY_POOL_SIZE=20 / WEKNORA_ASYNQ_ENRICHMENT_CONCURRENCY=32 / WEKNORA_MODEL_MAX_CONCURRENCY=64`
4. qdrant 量化（建库后执行一次，内存减半以上）：

```bash
curl -X PATCH http://localhost:6333/collections/weknora_embeddings \
  -H 'Content-Type: application/json' -d '{
    "vectors": {"on_disk": true},
    "quantization_config": {"scalar": {"type": "int8", "quantile": 0.99, "always_ram": true}},
    "hnsw_config": {"m": 16, "ef_construct": 200, "on_disk": true}
  }'
```

量级参考：qdrant 单节点 on-disk + int8 量化可扛 **1–5 亿向量**（≈2TB 文档）。

## 8. 运维 cron（root，手动 crontab -e 添加）

```bash
# 每日 postgres 备份
0 2 * * * docker exec WeKnora-postgres pg_dump -U postgres WeKnora | gzip > /nfs/weknora/backup/pg-$(date +\%F).sql.gz
# qdrant 每周快照
0 3 * * 0 curl -X POST http://localhost:6333/collections/weknora_embeddings/snapshots
# PDS 同步的 Office 锁文件清理（clean_lock_files.sh 从老环境带来）
0 4 * * * /opt/weknora-ops/clean_lock_files.sh --all --delete >> /var/log/wk-clean.log 2>&1
```

## 8.1 试点备份与恢复（deploy/ontology/ops/，T1 卫生）

纯链接哲学:源业务数据留在客户系统,平台备份只覆盖自身状态——主库(模型/发布/审计/运行)、
`.env`(含授权码)、两个命名卷(发布投影/redis)。脚本:`deploy/ontology/ops/backup.sh` /
`restore.sh`;**现场运维手册(巡检/故障处置/恢复/发布/升级)见 `deploy/ontology/ops/runbook.md`**。

```bash
# 每小时全量备份,保留 48 份(RPO ≤ 1h;单次实测 4s/14MB,日增约 700MB;
# cron 替换 §8 里裸 pg_dump 一行)
0 * * * * cd /opt/weknora && KEEP_BACKUPS=48 ./deploy/ontology/ops/backup.sh ./backups >> /var/log/weknora-backup.log 2>&1

# 恢复演练(试点验收必做一次,对演练环境):脚本自动停应用 → 恢复 → 三查
./deploy/ontology/ops/restore.sh backups/weknora-db-XXXX.sql.gz --yes
# 应用已由运维手动停止/容器名非常规时,显式确认后才继续:
./deploy/ontology/ops/restore.sh backups/weknora-db-XXXX.sql.gz --yes --skip-app-stop
# 三查:登录可用 / 发布版本号与备份时一致 / cube-query 返回与语义测试一致
```

注意:
- **卷名自动发现**:compose 卷实际名带项目前缀,脚本按"环境变量覆盖(ONTOLOGY_PUBLISHED_VOLUME /
  REDIS_VOLUME)> 精确名 > compose label > 名字模式(同族前缀优选)"解析;任何未命中都会 WARN
  并在结尾汇总"未备份"清单——看到 WARN 必须处理,否则该卷恢复时只能靠重投影重建。
- **权限**:备份目录 700、文件 600(含 `.env` 副本,内有密钥/授权码;属主 = 执行脚本的用户,
  宿主侧可直接读取/校验/离机传输);卷 tar 写盘后自带全量 `tar tzf` 自检,失败删档报错。
- restore 按 compose label(service=app)停运行中的应用;没有运行容器时区分"存在但已停止"
  (放行)与"完全找不到"(拒绝,需 --skip-app-stop 显式确认)。restore 用 psql 默认容错(扩展
  schema 报 already exists 是 ParadeDB 模板库噪音),内置自检——`ontology_versions` 为 0 显式失败。

## 8.2 试点监控（deploy/ontology/ops/check.sh,可 cron）

```bash
# 每 5 分钟检查一次;失败写日志并置非零退出(接现有告警通道或直接看日志)
*/5 * * * * /opt/weknora/deploy/ontology/ops/check.sh >> /var/log/weknora-check.log 2>&1
```

判定线:`/api/v1/ontology/healthz`(public 聚合探针:postgres/cube/引擎;redis 属平台层
由容器健康检查覆盖)返回 degraded、平台 /health 非 200、磁盘使用率 ≥ 90%。

## 9. 已知坑（实战沉淀）

| 坑                         | 症状                                   | 预防                                           |
| -------------------------- | -------------------------------------- | ---------------------------------------------- |
| 节点时钟漂移               | mtime 落在未来、同步管线文件"永远过新" | NTP 全节点对时（第 4 节已做）                  |
| PDS 锁文件 `~$xxx.docx`    | 解析必失败                             | 定期跑 clean_lock_files.sh                     |
| docreader/app 临时目录分叉 | 解析图片互不可见                       | override 已把两处 /tmp/docreader 指向同一 bind |
| 半成品文件被同步           | 上游写一半被抓走                       | 同步过滤 mtime < 2min 的文件                   |
| bind 目录属主是 root       | app(uid 1000)/postgres 写不进，上传失败 | 第 4 节 chown 1000:1000 /nfs/weknora/files    |
| 沙箱镜像名不匹配           | 开沙箱后容器创建报 no such image       | 代码默认找 `:main`，本清单是 `:main-zh`——在「系统设置→沙箱」把镜像名改为 main-zh（或服务器 retag） |

## 10. 回滚

- 容器层：`down` 后改 image tag 再 `up -d`
- 数据层：qdrant snapshot + pg_dump 恢复；**命名卷→bind 切换不可逆**，切换前先备份
- 引擎层：`.env.docker` 改回 `RETRIEVE_DRIVER=postgres` 可回老引擎（之后入库的数据在 qdrant，不会自动迁回）
