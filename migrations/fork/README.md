# migrations/fork（fork 迁移序列 · postgres）

本目录是 fork 自有迁移序列（postgres 方言），由 `internal/database/migration.go`
的双序列机制在启动时自动应用，记账表为 `fork_schema_migrations`，
与官方 `migrations/versioned`（记账表 `schema_migrations`）互不干扰。

## 编号约定（重要）

**000001–000004 为 feat/jett-0.8.2 线的 semantic / automation 模块迁移**
（本分支已从该线复制进来,内容一致:两条线共享同一个 fork 目录视图,任何数据库
在两条线之间切换水位都连续）。本分支（feat/ontology-modeling,基于官方 main）
的模块迁移从 **000005** 起编号:000005 本体核心 / 000006 数据连接 / 000007 提案。

## 约定

- 官方迁移放 `migrations/versioned/`，编号接官方最新往下排；**不要**在官方目录加 fork 编号
- 本目录只放 fork 模块（知识图谱/本体建模等）的迁移，编号接 fork 最新往下排
- 每个迁移必须同时提供 postgres（本目录）与 sqlite（`migrations/fork-sqlite/`）两个方言
- DDL 全部幂等（`CREATE TABLE IF NOT EXISTS` 等）；目录为空（无 `.up.sql`）时启动自动跳过本序列
- 手动排查可用 `scripts/migrate.sh`，覆盖目录：`MIGRATIONS_DIR=migrations/fork`
