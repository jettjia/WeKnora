# WeKnora AI-AGENT 部署手册（qdrant 检索引擎 · TB 级语料）

> 交付物只有两个配置文件：`docker-compose.qdrant-override.yml`（存储/引擎切换 overlay）和 `images.txt`（镜像清单）。
> 其余全部为手动命令，按本 README 顺序执行。
>
> 服务器: AI-AGENT（无 GPU，64G 内存，系统盘 492G + 数据盘 2–4T）
> 架构: WeKnora 应用+数据节点；模型走 GPUStack 集群（192.168.160.161 网关）

```
PDS 云盘 ──同步──→ /nfs 共享卷 ──挂载──→ WeKnora 容器
                                        ├─ app :8080 ──→ GPUStack /v1/chat|embeddings|rerank
                                        ├─ docreader (CPU 解析)
                                        ├─ qdrant  (向量库，数据在 /data)
                                        ├─ postgres(元数据+FTS，数据在 /data)
                                        └─ redis
```

---

## 1. 机器要求

| 项 | 要求 |
|---|---|
| 系统 | Ubuntu 22.04/24.04 |
| 内存 | 64G（qdrant 16–24G + postgres 8G + docreader + 余量） |
| 系统盘 | 492G（只放系统+镜像） |
| 数据盘 | 2–4T 独立盘挂 `/data`（qdrant/postgres/文件全在这） |
| 网络 | 内网可达 192.168.160.161；时钟必须 NTP 对时 |

## 2. 镜像清单（images.txt）

| 镜像 | 用途 | 来源 |
|---|---|---|
| jettjia/weknora-app:v0.9.0.1 | 后端（含 PDS/数据建模定制） | 开发机构建 |
| jettjia/weknora-ui:v0.9.0.1 | 前端 | 开发机构建 |
| wechatopenai/weknora-docreader:latest | 文档解析（知识库硬依赖） | 官方，tag 与老环境对齐* |
| paradedb/paradedb:v0.25.11-pg17 | postgres（向量/FTS） | 官方 |
| redis:7.0-alpine | 队列/流 | 官方 |
| qdrant/qdrant:v1.16.2 | 向量库（本方案新增） | 官方 |
| wechatopenai/weknora-sandbox:main-zh | 沙箱（可选） | 国内源定制版 |
| cubejs/cube:latest | 数据建模（可选） | 官方 |
| weknora-ontology/semantica-engine:0.7.0 | 本体引擎（可选） | 开发机构建 |

\* docreader 实际 tag 在老服务器确认：`docker inspect WeKnora-docreader --format '{{.Config.Image}}'`

## 3. 镜像制作与分发（手动）

### 3.1 开发机上：构建（仅定制镜像需要）

```bash
cd /home/jett/ai/bkn/WeKnora
make build-images-app WITH_ANYDOC=1     # 后端
make build-images-docreader             # 解析器
make build-images-frontend              # 前端
docker tag wechatopenai/weknora-app:latest jettjia/weknora-app:v0.9.0.1
docker tag wechatopenai/weknora-ui:latest  jettjia/weknora-ui:v0.9.0.1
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
docker pull wechatopenai/weknora-docreader:latest
docker pull wechatopenai/weknora-sandbox:main
docker tag  wechatopenai/weknora-sandbox:main wechatopenai/weknora-sandbox:main-zh   # 国内源定制版命名,漏了这行 tag 会报 no such image
docker pull cubejs/cube:latest

# 逐个打 tag + 推送（9 个镜像）
docker tag jettjia/weknora-app:v0.9.0.1            $REGISTRY/$NAMESPACE/jettjia/weknora-app:v0.9.0.1
docker tag jettjia/weknora-ui:v0.9.0.1             $REGISTRY/$NAMESPACE/jettjia/weknora-ui:v0.9.0.1
docker tag wechatopenai/weknora-docreader:latest   $REGISTRY/$NAMESPACE/wechatopenai/weknora-docreader:latest
docker tag paradedb/paradedb:v0.25.11-pg17         $REGISTRY/$NAMESPACE/paradedb/paradedb:v0.25.11-pg17
docker tag redis:7.0-alpine                        $REGISTRY/$NAMESPACE/redis:7.0-alpine
docker tag qdrant/qdrant:v1.16.2                   $REGISTRY/$NAMESPACE/qdrant/qdrant:v1.16.2
docker tag wechatopenai/weknora-sandbox:main-zh    $REGISTRY/$NAMESPACE/wechatopenai/weknora-sandbox:main-zh
docker tag cubejs/cube:latest                      $REGISTRY/$NAMESPACE/cubejs/cube:latest
docker tag weknora-ontology/semantica-engine:0.7.0 $REGISTRY/$NAMESPACE/weknora-ontology/semantica-engine:0.7.0

docker push $REGISTRY/$NAMESPACE/jettjia/weknora-app:v0.9.0.1
docker push $REGISTRY/$NAMESPACE/jettjia/weknora-ui:v0.9.0.1
docker push $REGISTRY/$NAMESPACE/wechatopenai/weknora-docreader:latest
docker push $REGISTRY/$NAMESPACE/paradedb/paradedb:v0.25.11-pg17
docker push $REGISTRY/$NAMESPACE/redis:7.0-alpine
docker push $REGISTRY/$NAMESPACE/qdrant/qdrant:v1.16.2
docker push $REGISTRY/$NAMESPACE/wechatopenai/weknora-sandbox:main-zh
docker push $REGISTRY/$NAMESPACE/cubejs/cube:latest
docker push $REGISTRY/$NAMESPACE/weknora-ontology/semantica-engine:0.7.0
```

```bash
# ===== AI-AGENT 上：从 ACR 拉取并 retag 回原始名 =====
REGISTRY=rafay-acr-registry.cn-shanghai.cr.aliyuncs.com
NAMESPACE=centurylt
docker login $REGISTRY

docker pull $REGISTRY/$NAMESPACE/jettjia/weknora-app:v0.9.0.1
docker tag  $REGISTRY/$NAMESPACE/jettjia/weknora-app:v0.9.0.1 jettjia/weknora-app:v0.9.0.1
docker pull $REGISTRY/$NAMESPACE/jettjia/weknora-ui:v0.9.0.1
docker tag  $REGISTRY/$NAMESPACE/jettjia/weknora-ui:v0.9.0.1 jettjia/weknora-ui:v0.9.0.1
docker pull $REGISTRY/$NAMESPACE/wechatopenai/weknora-docreader:latest
docker tag  $REGISTRY/$NAMESPACE/wechatopenai/weknora-docreader:latest wechatopenai/weknora-docreader:latest
docker pull $REGISTRY/$NAMESPACE/paradedb/paradedb:v0.25.11-pg17
docker tag  $REGISTRY/$NAMESPACE/paradedb/paradedb:v0.25.11-pg17 paradedb/paradedb:v0.25.11-pg17
docker pull $REGISTRY/$NAMESPACE/redis:7.0-alpine
docker tag  $REGISTRY/$NAMESPACE/redis:7.0-alpine redis:7.0-alpine
docker pull $REGISTRY/$NAMESPACE/qdrant/qdrant:v1.16.2
docker tag  $REGISTRY/$NAMESPACE/qdrant/qdrant:v1.16.2 qdrant/qdrant:v1.16.2
docker pull $REGISTRY/$NAMESPACE/wechatopenai/weknora-sandbox:main-zh
docker tag  $REGISTRY/$NAMESPACE/wechatopenai/weknora-sandbox:main-zh wechatopenai/weknora-sandbox:main-zh
docker pull $REGISTRY/$NAMESPACE/cubejs/cube:latest
docker tag  $REGISTRY/$NAMESPACE/cubejs/cube:latest cubejs/cube:latest
docker pull $REGISTRY/$NAMESPACE/weknora-ontology/semantica-engine:0.7.0
docker tag  $REGISTRY/$NAMESPACE/weknora-ontology/semantica-engine:0.7.0 weknora-ontology/semantica-engine:0.7.0

# 核对：docker images 应看到 9 个原始名镜像（3.3 节末尾有核对清单）
```

### 3.3 路线 B：离线 tar（AI-AGENT 完全无外网时）

```bash
# ===== 开发机（确认本地已集齐全部镜像）=====
docker save \
  jettjia/weknora-app:v0.9.0.1 \
  jettjia/weknora-ui:v0.9.0.1 \
  wechatopenai/weknora-docreader:latest \
  paradedb/paradedb:v0.25.11-pg17 \
  redis:7.0-alpine \
  qdrant/qdrant:v1.16.2 \
  wechatopenai/weknora-sandbox:main-zh \
  cubejs/cube:latest \
  weknora-ontology/semantica-engine:0.7.0 \
  | gzip > weknora-images.tar.gz

scp weknora-images.tar.gz user@AI-AGENT:/data/backup/

# ===== AI-AGENT =====
gunzip -c /data/backup/weknora-images.tar.gz | docker load
docker images    # 核对 9 个镜像齐全
```

## 4. 服务器初始化（手动命令）

```bash
# ---- 时区与 NTP（源指向 LLM-MGMT，其自身同步公网 NTP）----
sudo timedatectl set-timezone Asia/Shanghai
sudo apt install -y chrony
echo 'server 192.168.160.161 iburst' | sudo tee /etc/chrony/sources
sudo systemctl restart chrony && chronyc tracking

# ---- 数据盘挂 /data（设备名先 lsblk 确认）----
sudo mkfs.ext4 -F /dev/vdb
sudo mkdir -p /data/weknora/{qdrant,postgres,files,tmp,logs,backup}
echo '/dev/vdb /data ext4 defaults,noatime 0 2' | sudo tee -a /etc/fstab
sudo mount -a && df -h /data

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

## 5. 配置文件准备

```bash
# 代码：从开发机 /home/jett/ai/bkn/WeKnora 打 tar 同步（排除 .git）
# 配置三件套从老环境拷贝后修改：
# 推荐直接用本目录的预填模板（已含本体/Qdrant/数据建模新配置，密钥留 CHANGE_ME 占位）:
cp deploy/ai-agent/.env.ai-agent        .env          # 改: 全部 CHANGE_ME__*（生成命令见注释）
cp deploy/ai-agent/.env.local.ai-agent  .env.local    # 改: SSRF_WHITELIST 从老环境原样拷贝
cp deploy/ai-agent/.env.docker.ai-agent .env.docker   # 改: 三个 CHANGE_ME__*（openssl 生成）
# 或沿用老环境三件套后手动合并新增段（本体/Cube/Qdrant 变量见 .env.docker.ai-agent）。
```

`.env.docker` 追加（它在 env 链最后加载，覆盖 .env 的 postgres）：

```bash
cat >> .env.docker <<'EOF'

# ==== 检索引擎切换: postgres -> qdrant（TB 级方案）====
RETRIEVE_DRIVER=qdrant
QDRANT_HOST=qdrant
QDRANT_PORT=6334
QDRANT_COLLECTION=weknora_embeddings
EOF
```

overlay 文件 `deploy/ai-agent/docker-compose.qdrant-override.yml` 把四类数据全部指到 /data 大盘
（qdrant→`/data/weknora/qdrant`、postgres→`/data/weknora/postgres`、文件→`/data/weknora/files`、解析临时→`/data/weknora/tmp`）。

> 老环境的 `docker-compose.override.yml`（app/ui 镜像 pin + builtin_models.yaml 挂载）照搬到新机器仓库根目录；
> 其中 `/var/run/docker.sock` 挂载仅开启沙箱时需要，可先注释。

## 6. 部署与验证

```bash
cd /path/to/WeKnora

docker compose \
  -f docker-compose.yml \
  -f deploy/ai-agent/docker-compose.qdrant-override.yml \
  -f docker-compose.override.yml \
  --profile qdrant \
  --env-file .env --env-file .env.local --env-file .env.docker \
  up -d
# 需要数据建模/本体模块时，追加: -f docker-compose.cube.yml -f docker-compose.ontology.yml

docker compose ps      # qdrant/postgres/redis/docreader/app/frontend 全部 Up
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

## 7. TB 级语料导入

1. **先 100GB 试点**，实测：解析速率（页/分·副本）、索引膨胀比、embedding 吞吐
2. 外推 2TB 总窗口；PDF 密集时解析切远程 MinerU（8.153.99.68:40040，SSRF 白名单已含）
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
0 2 * * * docker exec WeKnora-postgres pg_dump -U postgres WeKnora | gzip > /data/weknora/backup/pg-$(date +\%F).sql.gz
# qdrant 每周快照
0 3 * * 0 curl -X POST http://localhost:6333/collections/weknora_embeddings/snapshots
# PDS 同步的 Office 锁文件清理（clean_lock_files.sh 从老环境带来）
0 4 * * * /opt/weknora-ops/clean_lock_files.sh --all --delete >> /var/log/wk-clean.log 2>&1
```

## 9. 已知坑（实战沉淀）

| 坑 | 症状 | 预防 |
|---|---|---|
| 节点时钟漂移 | mtime 落在未来、同步管线文件"永远过新" | NTP 全节点对时（第 4 节已做） |
| PDS 锁文件 `~$xxx.docx` | 解析必失败 | 定期跑 clean_lock_files.sh |
| docreader/app 临时目录分叉 | 解析图片互不可见 | override 已把两处 /tmp/docreader 指向同一 bind |
| 半成品文件被同步 | 上游写一半被抓走 | 同步过滤 mtime < 2min 的文件 |

## 10. 回滚

- 容器层：`down` 后改 image tag 再 `up -d`
- 数据层：qdrant snapshot + pg_dump 恢复；**命名卷→bind 切换不可逆**，切换前先备份
- 引擎层：`.env.docker` 改回 `RETRIEVE_DRIVER=postgres` 可回老引擎（之后入库的数据在 qdrant，不会自动迁回）
