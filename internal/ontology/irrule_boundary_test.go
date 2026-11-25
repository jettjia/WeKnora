package ontology

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestOdooDSLStaysBehindAdapterBoundary 是 P2-A 的第一项守卫:Odoo 的
// ir_rule/domain_force 文法只允许出现在 irrule.go 适配器与它的注册入口里,
// 通用查询/策略核心(query/cube/db_read/published_view)不得引用。
// 一旦守卫失败,说明 Odoo 特定 DSL 开始渗入通用执行路径——新数据集将无法
// 替换 Odoo 夹具,违反路线图"测试集可替换"的边界。
func TestOdooDSLStaysBehindAdapterBoundary(t *testing.T) {
	_, err := os.Stat(filepath.Join("irrule.go"))
	if err != nil {
		t.Fatalf("irrule.go 适配器文件缺失: %v", err)
	}
	// Odoo 专属符号:irRule 解析器族 + ir_rule/domain_force SQL 引用。
	odooSymbols := regexp.MustCompile(`irRule|parseIrDomain|domain_force|ir_rule`)
	// 派生入口对 dry-run 是合法消费者;通用读路径不是。
	genericCore := []string{
		"query.go", "cube_query.go", "db_read_query.go",
		"published_view.go", "cube_admission.go",
	}
	for _, name := range genericCore {
		src, err := os.ReadFile(filepath.Join(name))
		if err != nil {
			t.Fatalf("读取 %s: %v", name, err)
		}
		if loc := odooSymbols.Find(src); loc != nil {
			line := 1 + countLines(src[:loc[0]])
			t.Errorf("Odoo 专属 ir_rule/domain_force 符号渗入通用核心 %s:%d —— 请改经 irrule.go 适配器边界消费", name, line)
		}
	}
}

func countLines(b []byte) int {
	n := 0
	for _, c := range b {
		if c == '\n' {
			n++
		}
	}
	return n
}
