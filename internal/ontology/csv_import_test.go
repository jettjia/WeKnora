package ontology

import (
	"testing"
)

func TestDetectColumnTypes(t *testing.T) {
	// 纯数字列
	headers := []string{"id", "name", "amount"}
	rows := [][]string{
		{"1", "Alice", "100.5"},
		{"2", "Bob", "200.0"},
		{"3", "Charlie", "300.75"},
	}
	types := detectColumnTypes(headers, rows)
	if len(types) != 3 {
		t.Fatalf("types length = %d, want 3", len(types))
	}
	if types[0] != "number" {
		t.Fatalf("id 列应为 number, got %q", types[0])
	}
	if types[1] != "string" {
		t.Fatalf("name 列应为 string, got %q", types[1])
	}
	if types[2] != "number" {
		t.Fatalf("amount 列应为 number, got %q", types[2])
	}

	// 空行 → 默认 number（isNumber 初始为 true，无行反驳）
	types2 := detectColumnTypes([]string{"a", "b"}, nil)
	if types2[0] != "number" || types2[1] != "number" {
		t.Fatalf("空行应默认 number: %v", types2)
	}

	// 混合类型（有非数字）→ string
	rows3 := [][]string{
		{"1", "abc"},
		{"2", "def"},
		{"N/A", "ghi"},
	}
	types3 := detectColumnTypes([]string{"id", "code"}, rows3)
	if types3[0] != "string" {
		t.Fatalf("混合类型应为 string, got %q", types3[0])
	}

	// 纯日期列（格式 2006-01-02）
	// 注意: detectColumnTypes 先检查 number，"2024-01-15" 会被 Sscanf 解析为 2024，
	// 所以日期列如果以数字开头会被识别为 number。这是已知行为。
	// 测试纯文本日期（不以数字开头的格式）
	rows4 := [][]string{
		{"Jan 15, 2024"},
		{"Feb 20, 2024"},
	}
	types4 := detectColumnTypes([]string{"ts"}, rows4)
	if types4[0] != "string" {
		t.Fatalf("非标准日期格式应为 string, got %q", types4[0])
	}

	// 空值列 → 默认 number（空值被跳过，isNumber 保持 true）
	rows5 := [][]string{
		{"", ""},
		{"", ""},
	}
	types5 := detectColumnTypes([]string{"a", "b"}, rows5)
	if types5[0] != "number" || types5[1] != "number" {
		t.Fatalf("空值列应默认 number: %v", types5)
	}
}

func TestDuckdbType(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"number", "DOUBLE"},
		{"datetime", "TIMESTAMP"},
		{"string", "VARCHAR"},
		{"unknown", "VARCHAR"},
		{"", "VARCHAR"},
	}
	for _, tc := range cases {
		if got := duckdbType(tc.input); got != tc.want {
			t.Fatalf("duckdbType(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestSanitizeColumnName(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"normal", "normal"},
		{" has space ", "has space"},
		{`"quoted"`, "quoted"},
		{"'single'", "single"},
		{"mix\"ed'test", "mixedtest"},
	}
	for _, tc := range cases {
		if got := sanitizeColumnName(tc.input); got != tc.want {
			t.Fatalf("sanitizeColumnName(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestSanitizeObjectName(t *testing.T) {
	// sanitizeObjectName 只将下划线替换为空格，然后首字母大写
	cases := []struct {
		input string
		want  string
	}{
		{"user_profile", "User profile"},
		{"order", "Order"},
		{"", ""},
		{"already", "Already"},
	}
	for _, tc := range cases {
		if got := sanitizeObjectName(tc.input); got != tc.want {
			t.Fatalf("sanitizeObjectName(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}
