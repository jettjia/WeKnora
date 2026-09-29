# migrations/fork-sqlite（fork 迁移序列 · sqlite）

`migrations/fork/` 的 sqlite 方言镜像目录，与 postgres 版一一对应
（`INTEGER` 主键/外键、`TEXT` 代替 JSONB、无部分索引）。记账表同为
`fork_schema_migrations`。编号约定与保留规则见 `migrations/fork/README.md`
（000001–000004 保留，本分支从 000005 起）。
