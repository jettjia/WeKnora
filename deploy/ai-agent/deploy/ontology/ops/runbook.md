# WeKnora 试点运维手册(Runbook)

适用:单机 docker compose 私有化部署,试点形态(单租户、单域、以只读问数为主)。
约定:本文所有命令在部署目录(deploy/ai-agent)执行;容器名可用环境变量覆盖
(见 `backup.sh` 头部)。**任何处置前先跑一遍 §1 的巡检命令拿现场事实。**

## 0. 架构一页图

```
用户 → app(golang, :8080) ─┬─ postgres(WeKnora-postgres)   平台唯一状态:模型/版本/审计/运行记录
                            ├─ cube(WeKnora-cube)           受治理执行通道(语义查询/聚合)
                            ├─ redis(WeKnora-redis)          会话/队列
                            └─ semantica 引擎                图谱/投影
健康探针:GET /api/v1/ontology/healthz(公共,聚合 postgres/cube/engine,恒 200 读 status 字段)
         GET /health(平台全站)
监控:ops/check.sh(cron 每 5 分钟)——healthz status + /health + 磁盘水位,非零退出即告警
备份:ops/backup.sh(cron 每小时)——主库 + .env + 两命名卷,目录 700/文件 600
```

## 1. 每日巡检(自动化 + 人工)

两条 cron(装好后不用管,告警看日志):

```bash
0 * * * *  cd /opt/weknora/deploy/ai-agent && ./../ontology/ops/backup.sh ./backups >> /var/log/weknora-backup.log 2>&1
*/5 * * * * /opt/weknora/deploy/ontology/ops/check.sh            >> /var/log/weknora-check.log 2>&1
```

人工巡检(每天一次,2 分钟):

```bash
./../ontology/ops/check.sh                      # 期望结尾 RESULT: OK
tail -5 /var/log/weknora-backup.log             # 期望"完成:";出现 WARN 卷未备份必须处理
ls -lt backups/ | head -5                       # 最新一份应是本小时
```

**WARN 的含义**:backup.sh 对任何"该备未备"必 WARN(卷名解析失败、环境覆盖无效),
并在结尾汇总"未备份清单"——看到就处理,别攒。

## 2. 常见故障 → 处置

### 2.1 check.sh FAIL:healthz 某 dependency=fail

```bash
curl -s localhost:8080/api/v1/ontology/healthz | python3 -m json.tool
```

| fail 项 | 最常见原因 | 处置 |
|---|---|---|
| postgres | 容器停/磁盘满/连接耗尽 | `docker compose ps`;`df -h`;`docker logs WeKnora-postgres --tail 100`。postgres 挂 = 平台全挂,**最优先** |
| cube | 容器重启中/OOM | `docker restart WeKnora-cube`;cube 挂只影响语义查询(治理链路报错降级),平台其余功能不死 |
| engine | 图谱引擎容器 | `docker restart semantica-engine-dev`(生产名按 compose) |

处置后必须复跑 check.sh 确认 RESULT: OK。

### 2.2 平台 /health 非 200(app 整体不可达)

```bash
docker compose ps && docker compose up -d app && sleep 30 && curl -s localhost:8080/health
```

仍失败:`docker logs <app容器> --tail 200` 抓 panic/启动失败原因。

### 2.3 锁屏"系统未激活"

授权码过期/缺失(fail-closed,设计行为):把新授权码写入 `.env` 的 `WEKNORA_LICENSE=`,
`docker compose up -d app` 重启即解锁。授权时间写在码内,客户改不了。

### 2.4 磁盘水位 ≥ 90%(check.sh FAIL disk)

```bash
df -h && du -sh /var/lib/docker/volumes/* 2>/dev/null | sort -h | tail -5
```

大头通常是:postgres 数据卷、备份目录、上传文件。备份目录可清:KEEP_BACKUPS 内的旧份
由脚本自动轮转,手工清只动 `backups/` 里带时间戳的旧文件。**严禁手工删 docker 卷。**

### 2.5 登录失败但 /health 200

账号层面:管理员在系统设置重置密码/角色;锁屏见 §2.3。查审计:`ontology_audit_logs`。

### 2.6 受治理查询报 400 invalid_cube_request(2026-11-24 实战案例)

按顺序排查(每步约 1 分钟):

```bash
# a) cube 重启过 → 先强制重推投影与准入登记
curl -X POST localhost:8080/api/v1/ontology/projection/retry -H "Authorization: Bearer $ADMIN_TOKEN"
# b) healthz 看 cube 是否 ok;源库容器是否存活(连接指向谁就查谁):
docker ps --format '{{.Names}}\t{{.Status}}' | grep -i '<源库容器>'
#    实战案例:明鸿域源库是 odoo-erp-db 容器(compose 网络内 IP 172.31.50.10),
#    容器退出后 cube 侧 EHOSTUNREACH,docker start <源库容器> 即恢复。
# c) 仍失败 → 看应用日志的准入拒绝阶段(cube_admission 的 stage 日志):
#    - "connection config" = 连接密码解密失败(ONTOLOGY_SECRET_KEY 轮换后旧连接失效),
#      重录连接密码即修(管理页或 PUT /ontology/connections/:id)。
#    - "material mismatch"/无日志 = 联系平台方,带 diag 包。
```

要点:**cube 重启会清空其内存准入登记**;健康探针只证明 cube 进程活着,不证明
"cube→源库"与"准入登记"可用——check.sh 的 healthz ok 不是查询可用的充分条件。

### 2.7 页头红标"Cube 服务不可用",但治理问答正常(2026-11-24 实战案例)

现象:`数据建模`页(SemanticStudio)页头红标,业务建模/受治理问答全部正常。

根因:红标只反映 **semantic 模块**(数据建模页)的自检 `GET /api/v1/semantic/info`
的 `cube_ready`,与 ontology 治理链路相互独立。宿主机进程形态下两类问题都会触发:

```bash
# 1) /semantic/info 404 → 模块没注册,看应用启动日志:
#    "model directory not writable /cube-workspace/model: permission denied"
#    = CUBE_MODEL_DIR / CUBE_DATASOURCES_FILE 还是容器路径。宿主机进程必须
#    指向宿主机 bind-mount 实路径(compose 把 deploy/cube/workspace 挂进 cube 容器):
#      CUBE_MODEL_DIR=<repo>/deploy/cube/workspace/model
#      CUBE_DATASOURCES_FILE=<repo>/deploy/cube/workspace/datasources.yaml
# 2) cube_ready=false 且 cube_error 是 "lookup cube ... timeout"
#    = CUBE_API_URL 用了容器主机名。宿主机进程改回环地址:
#      CUBE_API_URL=http://127.0.0.1:4000/cubejs-api/v1   (cube 端口已映射宿主)
# 同族:RETRIEVE 的 QDRANT_HOST 也必须 127.0.0.1(容器主机名在宿主机不可解析)。
# 改完 up 重启应用,验证:curl /api/v1/semantic/info → "cube_ready":true
```

判定口诀:**页面红标只管"数据建模"这一个模块;治理问答好坏看 /ontology 链路。**
两者都挂才需要怀疑 cube 容器本身(docker ps + cube 日志)。

### 2.8 源库停机的真实失败模式:静默陈旧,不是报错(2026-11-24 故障注入实测)

停掉业务源库(实测 odoo-erp-db)后,逐层观测:

| 层 | 表现 |
|---|---|
| healthz / check.sh | 全绿(依赖探针只测进程,不测 app→cube→源库链路) |
| 已查过的指标(热查询) | **200 + 返回缓存旧值,无任何错误信号**(Cube 结果缓存;cube 日志里有 EHOSTUNREACH,但调用方看不到) |
| 没查过的指标(冷查询) | **请求挂死直至超时**(cube 等源库连接) |

结论:**"查询还通"不等于"数据还是新的"。** 源库故障的两个暴露面:
1. 数据新鲜度劣化(静默)——只有业务侧发现数字不对才会暴露;
2. 新口径/新对象查询悬挂(慢)——表现为问答超时。

缓解(发布检查单 B3/B4 项):
- check.sh 第 4 项**端到端金丝雀**(配 `WEKNORA_CANARY_USER/PASSWORD` 可选启用):
  登录→挑域→**按时间轮换带指标对象**→真实治理聚合查询。轮换是关键:固定打
  一个点会被缓存掩盖永远绿;轮换提高未命中缓存的概率。它验证的是
  app→cube→模型链(准入/JWT/策略),对"源库停机+缓存命中"仍可能绿。
- **源库存活必须直连监控**:cron 里加一行(部署方按实际源库替换):
  `docker ps --format '{{.Names}} {{.Status}}' | grep -E '<源库容器>.*(healthy|Up)' || 告警`
  或对源库端口做 `pg_isready`/TCP 探测。
- 业务侧口径:关键数字有"发布期基线"(ONTOLOGY_SEM_BASELINE=on)时,
  指标对账(make verify-metrics)能发现缓存陈旧与源库漂移。

## 3. 灾难恢复(RTO ≤ 30 分钟,RPO ≤ 1 小时)

**实测基线(2026-11-23,14MB 规模)**:全量备份(库+卷+.env)**4 秒**;恢复到一次性库+
合成卷(DB 应用 + 自检 + 两卷)**9 秒**;14 张关键表逐行数与源库**全部一致**。
恢复耗时随数据量线性增长,试点规模(≤ 数百 MB)分钟级。

```bash
# 1) 找最近完好备份(ls -lt backups/;用 gzip -t 验压缩完整性)
# 2) 恢复(脚本自动停应用;找不到运行中的应用容器会拒绝执行,按提示处理)
./../ontology/ops/restore.sh backups/weknora-db-XXXX.sql.gz \
    --volumes backups/<发布投影卷>.tgz backups/<redis卷>.tgz --yes
# 3) 重启 + 三查
docker compose up -d app
#    三查:登录可用 / 发布版本号与备份时一致 / 一条语义查询结果与备份前一致
```

- **RPO ≤ 1 小时**:备份 cron 每小时(单次 4s/14MB,成本可忽略);`KEEP_BACKUPS=48`
  保留 48 份 ≈ 700MB。注:无 WAL 归档,两次备份之间的写入会丢——试点接受,升级为
  流复制/WAL 归档是 T2 之后的容量工程范围。
- **RTO ≤ 30 分钟**:监控发现(≤5min)+ 决策 + 恢复(分钟级)+ compose up + 三查。
- 恢复只覆盖平台自身状态(建模是"纯链接",源业务数据在客户系统,不受影响)。

## 4. 发布(语义变更上线)

发布走门禁:实时探针(where/口径交集)+ 值域 + 覆盖告警 + 基线,blocker 一票否决(422);
警告需逐条确认(ack 按快照持久化,同快照不重复确认)。发布即产生新版本(不可回退版本链,
回退 = §3 恢复到备份点)。发布后核对:版本号、投影状态 synced、一条语义查询。

## 5. 升级(新镜像)

```bash
docker load -i weknora-images.tar.gz   # 或 docker pull <registry>/...:<tag>
docker compose up -d app               # migration 已在镜像构建期完成
curl -s localhost:8080/api/v1/ontology/healthz | grep -o '"status":"[a-z]*"'
```

升级前先 backup.sh(回滚手段 = §3 恢复 + 回退旧镜像 tag)。升级窗口内 check.sh FAIL
属预期,结束后确认 RESULT: OK。

## 6. 找不到解法时:收集诊断包再求助

```bash
{ docker compose ps; docker ps -a --format '{{.Names}}\t{{.Status}}';
  curl -s localhost:8080/api/v1/ontology/healthz; df -h;
  docker logs WeKnora-postgres --tail 100; docker logs WeKnora-cube --tail 100;
  docker logs <app容器> --tail 200; tail -50 /var/log/weknora-check.log; } > diag-$(date +%F-%H%M).txt
```

把 diag 文件 + 最近一次备份的时间点 + 复现步骤一起发。

## 7. 附录:实测基线

### 7.1 备份/恢复(2026-11-23,dev 14MB 规模)

| 项 | 数字 |
|---|---|
| 全量备份(库 14.4MB gz + 2 卷 tgz + .env) | 4s |
| 恢复(DB + 自检 + 2 卷) | 9s |
| 恢复保真 | 14/14 关键表行数一致(对象 50/版本 83/画像 338/审计 7860/策略 71) |
| 单份数据量 | ~14.5MB;每小时 × KEEP_BACKUPS=48 ≈ 700MB |
| healthz 探测 | postgres 0-2ms / cube ~20ms / engine ~5ms,恒 200 |
| check.sh 周期 | 5 分钟;备份周期 1 小时 |

### 7.2 容量/并发(2026-11-24,独立容量域:10 万订单/40 万订单行/10 公司/2000 客户)

直连受治理 cube-query(平台侧路径,不含 agent LLM 时间),混合负载
(聚合×2 + 明细分页),分层并发:

| 并发 | 请求数 | 错误 | P50 | P95 | max | 吞吐 |
|---|---|---|---|---|---|---|
| 1 | 60 | 0 | 1.9s | 2.4s | 2.7s | 0.5 rps |
| 2 | 120 | 0 | 1.6s | 1.9s | 2.1s | 1.2 rps |
| 4 | 237 | 1 | 4.4s | 7.6s | 8.6s | 0.8 rps |
| 8 | 480 | 0 | 6.2s | 8.3s | 14.6s | 1.2 rps |

- 正确性:订单数 66,667 与源库 SQL 真值一致;金额 SUM 无漂移。
- 结论:**平台侧 P95 ≤ 8.3s @ 8 并发(10 万行规模),为验收线 P95 ≤ 60s 的
  强下限**;资源水位极低(cube 205MB / postgres 232MB,快照期 CPU 近空闲)。
  端到端 P95 = LLM 推理时间 + 平台时间,验收以端到端口径执行。
- 容量域(容量测试域 + capacity 库 + 容量测试源连接)保留为常驻压测资产,
  回归时可直接复跑 `/tmp/load_test_capacity.py` 同款分层压测。
