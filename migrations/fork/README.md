# migrations/fork（fork 迁移序列 · postgres）

本目录是 fork 自有迁移序列（postgres 方言），由 `internal/database/migration.go`
的双序列机制在启动时自动应用，记账表为 `fork_schema_migrations`，
与官方 `migrations/versioned`（记账表 `schema_migrations`）互不干扰。

## 编号约定（重要）

000001–000004 为 feat/jett-0.8.2 线的 semantic / automation 模块迁移。
**000003（automation）已移除**——官方已将该功能收编为 `migrations/versioned/
000128_automations`（表结构不兼容旧版,旧库需 DROP 后由官方迁移重建）;
序列号保留空洞,序列版本号 = 目录内最大文件号（当前 26）,与文件个数无关。
本分支（feat/ontology-modeling,基于官方 main）的模块迁移从 **000005** 起
编号:000005 本体核心 / 000006 数据连接 / 000007 提案 / … / 000014 pgvector /
… / **000026 删除 semantic_actions**（行动执行已由本体模块承接,语义模型只保留读侧）。

## 独立演进与合并纪律（重要）

- **本序列只由本分支演进**:官方仓库没有 fork 目录、没有 fork 运行器
  （`migration.go` 里的 fork 支持、`fork_schema_migrations` 记账表均为本线
  自有代码,上游 tree 已核实为 0 引用）。上游合并不会动这些行,auto-merge
  天然保留;官方迁移照常进 `migrations/versioned/`,两边水位互不可见。
- 执行顺序固定:**先官方 versioned,后 fork**（`RunMigrationsWithOptions`）,
  两序列各自记账、互不 shadow 编号。
- 若未来上游重构 `migration.go` 的共享部分（如 `runMigrationSource`）引发
  冲突:解法是**保留本线 fork 逻辑、吸收上游对共享部分的重构**;fork 运行器
  一旦丢失,`internal/database` 的版本测试会立刻失败（loudly）,不会静默。
- 只有当 fork 序列整体完成历史使命（模块全部收编官方）时,才把剩余迁移改号
  进 versioned 序列;在此之前不做,保持两边各自独立演进。

## 约定

- 官方迁移放 `migrations/versioned/`，编号接官方最新往下排；**不要**在官方目录加 fork 编号
- 本目录只放 fork 模块（知识图谱/本体建模等）的迁移，编号接 fork 最新往下排
- 每个迁移必须同时提供 postgres（本目录）与 sqlite（`migrations/fork-sqlite/`）两个方言
- DDL 全部幂等（`CREATE TABLE IF NOT EXISTS` 等）；目录为空（无 `.up.sql`）时启动自动跳过本序列
- 手动排查可用 `scripts/migrate.sh`，覆盖目录：`MIGRATIONS_DIR=migrations/fork`
