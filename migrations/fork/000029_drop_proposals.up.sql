-- 000029: 砍掉提案评审（proposals）功能。
--
-- 依据 2026-11-19 专项测评：/proposals 全租户 0 条记录（从未使用），评审
-- 流程与版本发布的门禁重复。按"砍掉"决策移除路由/引擎/模型，本迁移清掉
-- 两张表。审计日志里的 proposal.* 历史动作行保留（不丢证据）。

DROP TABLE IF EXISTS ontology_proposal_comments;
DROP TABLE IF EXISTS ontology_proposals;
