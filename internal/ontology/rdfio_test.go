package ontology

import (
	"encoding/json"
	"encoding/xml"
	"strings"
	"testing"
)

// rdfioFixture 一个小而全的投影输入:2 对象(含父子)+ 属性(各类型)+ 关系 + 词表术语 + 约束。
func rdfioFixture() (*Domain, []Object, map[string][]Attribute, map[string][]VocabularyTerm, []Relation, []Shape) {
	d := &Domain{ID: "d1", Name: "灾备域", Description: "测试投影", IRI: "kg:domain-test"}
	objs := []Object{
		{ID: "o1", Name: "恢复任务", Description: "任务实体", Status: ObjectPublished},
		{ID: "o2", Name: "备份点", ParentID: "o1", Status: ObjectPublished},
	}
	attrs := map[string][]Attribute{
		"o1": {
			{ID: "a1", ObjectID: "o1", Name: "任务名称", Type: AttrString, Required: true},
			{ID: "a2", ObjectID: "o1", Name: "耗时", Type: AttrInteger},
			{ID: "a3", ObjectID: "o1", Name: "级别", Type: AttrEnum, VocabID: "v1"},
		},
	}
	terms := map[string][]VocabularyTerm{
		"v1": {{ID: "t1", VocabularyID: "v1", Label: "高"}, {ID: "t2", VocabularyID: "v1", Label: "低"}},
	}
	rels := []Relation{{ID: "r1", Name: "产生于", FromObjectID: "o1", ToObjectID: "o2", Status: ObjectPublished}}
	shapes := []Shape{{ID: "s1", TargetObjectID: "o1"}}
	return d, objs, attrs, terms, rels, shapes
}

// TestProjectJSONLDRoundTrip 导出→回导:对象/属性/关系 名称与结构一致。
func TestProjectJSONLDRoundTrip(t *testing.T) {
	d, objs, attrs, terms, rels, shapes := rdfioFixture()
	body, err := ProjectJSONLD(d, objs, attrs, terms, rels, shapes)
	if err != nil {
		t.Fatalf("ProjectJSONLD: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("输出不是合法 JSON: %v", err)
	}
	if _, ok := doc["@context"]; !ok {
		t.Fatal("缺少 @context")
	}
	pkg, err := ParseJSONLDImport(body)
	if err != nil {
		t.Fatalf("ParseJSONLDImport: %v", err)
	}
	if len(pkg.Objects) != 2 {
		t.Fatalf("对象数 = %d, want 2", len(pkg.Objects))
	}
	if len(pkg.Attributes) != 3 {
		t.Fatalf("属性数 = %d, want 3", len(pkg.Attributes))
	}
	if len(pkg.Relations) != 1 {
		t.Fatalf("关系数 = %d, want 1", len(pkg.Relations))
	}
	byName := map[string]Object{}
	for _, o := range pkg.Objects {
		byName[o.Name] = o
	}
	if byName["备份点"].ParentID == "" || byName[pkg.Objects[0].Name].Name == "" {
		t.Fatal("父子结构丢失")
	}
	rel := pkg.Relations[0]
	if rel.Name != "产生于" || rel.FromObjectID != byName["恢复任务"].ID || rel.ToObjectID != byName["备份点"].ID {
		t.Fatalf("关系端点解析错误: %+v", rel)
	}
	byAttr := map[string]Attribute{}
	for _, a := range pkg.Attributes {
		byAttr[a.Name] = a
	}
	if byAttr["耗时"].Type != AttrInteger {
		t.Fatalf("xsd:integer 反解失败: %s", byAttr["耗时"].Type)
	}
	if byAttr["任务名称"].Required {
		t.Log("必填标记不进 JSON-LD(TTL 投影同样不带),由约束随包补齐")
	}
}

// TestProjectRDFXMLWellFormed RDF/XML 输出必须良构(可被标准 XML 解析器读取),
// 且包含 owl:Class/ObjectProperty/NodeShape 与转义后的特殊字符。
func TestProjectRDFXMLWellFormed(t *testing.T) {
	d, objs, attrs, terms, rels, shapes := rdfioFixture()
	objs[0].Description = "含特殊字符 <>&\" 的描述"
	doc := ProjectRDFXML(d, objs, attrs, terms, rels, shapes)
	if !strings.HasPrefix(doc, `<?xml version="1.0"`) {
		t.Fatal("缺少 XML 声明")
	}
	decoder := xml.NewDecoder(strings.NewReader(doc))
	for {
		tok, err := decoder.Token()
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("XML 非良构: %v", err)
		}
		_ = tok
	}
	for _, want := range []string{"owl:Class", "owl:ObjectProperty", "sh:NodeShape", "skos:Concept", "&lt;&gt;&amp;"} {
		if !strings.Contains(doc, want) {
			t.Fatalf("输出缺少 %s", want)
		}
	}
}

// TestSniffImportFormat 三种形态的嗅探。
func TestSniffImportFormat(t *testing.T) {
	cases := map[string]string{
		`{"format":"weknora-ontology-package/1","objects":[]}`: "package",
		"{\"@context\":{...},\"@graph\":[{\"@type\":\"owl:Class\"}]}":         "jsonld",
		"@prefix kg: <http://weknora.dev/kg#> .\nkg:X a owl:Class .":          "ttl",
	}
	for content, want := range cases {
		if got := sniffImportFormat(content); got != want {
			t.Fatalf("sniff(%q) = %s, want %s", content[:20], got, want)
		}
	}
}
