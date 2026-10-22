# 仓储管理演示问答

## 演示动线

### 场景1：库存查询
**Q**: 华东仓有哪些低库存商品？
**A**: 查询 inventory 表，筛选 warehouse_id='W001' 且 quantity <= min_stock
**预期结果**: 纸巾（20箱，低于安全库存50箱）

### 场景2：补货决策
**Q**: 纸巾库存不足，需要补货吗？
**A**: 
1. 查询当前库存：20箱
2. 查询安全库存：50箱
3. 查询在途入库单：IB002（200箱，在途）
4. 建议：等待IB002到货，预计10月21日到达
**决策**: 暂不补货，等待在途订单

### 场景3：出库状态更新
**Q**: 把OB001订单标记为已发货
**A**: 执行动作"更新出库单状态"
- 参数：order_id=OB001, new_status=shipped
**结果**: 订单状态更新为 shipped

### 场景4：仓库利用率分析
**Q**: 各仓库的利用率是多少？
**A**: 计算每个仓库的 used_capacity / capacity
**预期结果**:
- 华东仓：(2500+1800)/10000 = 43%
- 华南仓：(2000+1200)/8000 = 40%
- 华北仓：(3500+2800)/12000 = 52.5%

## 备用问题

1. 华南仓有哪些食品类库存？
2. 今天有哪些待处理的入库单？
3. SKU-E001（iPhone 15）在哪些仓库有货？
4. 最近一周的出库量是多少？
5. 哪个库区的利用率最高？

## 演示前重置

```sql
-- 重置出库单状态
UPDATE demo_warehouse.outbound_order SET status='pending' WHERE order_id='OB001';
UPDATE demo_warehouse.outbound_order SET status='pending', ship_date=NULL WHERE order_id='OB003';

-- 重置入库单状态
UPDATE demo_warehouse.inbound_order SET status='pending', actual_date=NULL WHERE order_id='IB002';
```
