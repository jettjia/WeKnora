-- 000026: 移除语义模型模块的 Action（声明式 webhook 操作）。
-- 行动执行已由本体/业务建模模块承接（ontology_actions / ontology_action_runs，
-- 经 kg_list_actions / kg_run_action 暴露给智能体），语义模型不再保留
-- 独立的 action 定义与执行链。
--
-- 这里直接 DROP：语义 action 从未被发布为不可变产物，也没有版本/快照引用，
-- 删除后 Cube 模型、连接、数据组、共享与审计表均不受影响。
DROP TABLE IF EXISTS semantic_actions;