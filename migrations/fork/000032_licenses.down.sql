-- 000032 down: 移除授权表。授权状态随表删除(重新导入授权码即恢复)。
DROP TABLE IF EXISTS licenses;
