-- 000027: 规范化 ontology_attributes.type 到 canonical 取值。
--
-- 背景：CSV 导入与连接采样写入的是物理拼写（number / datetime），而
-- CanonicalAttrType 之前不存在，属性创建也不校验类型，于是这些值被原样
-- 存进 ontology_attributes。发布投影只渲染 canonical 类型
-- (string/enum/decimal/integer/date/boolean)，遇到 number 就整体失败，
-- 投影状态变成 degraded/render_invalid，kg_catalog 因此看不到任何域。
--
-- 现在写入侧已改为规范化并入参校验；本迁移修正历史数据。
-- 空类型按 string 处理，与属性编辑器留空时的默认一致。

UPDATE ontology_attributes SET type = 'decimal' WHERE type = 'number';
UPDATE ontology_attributes SET type = 'date'    WHERE type IN ('datetime', 'timestamp', 'timestamptz', 'time');
UPDATE ontology_attributes SET type = 'integer' WHERE type IN ('int', 'bigint', 'smallint', 'serial');
UPDATE ontology_attributes SET type = 'boolean' WHERE type IN ('bool', 'bit');
UPDATE ontology_attributes SET type = 'string'  WHERE type IS NULL OR btrim(type) = '';