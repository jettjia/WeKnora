package ontology

// 多格式 RDF 投影(外部评价改进项):与 ProjectTTL 同一套输入,补 JSON-LD 与 RDF/XML 导出,
// 以及 JSON-LD 回导。设计取舍:
//   - 纯 Go 手写渲染,不引入 RDF 库——knakk/rdf 已停维护(2017)、cayley 是图数据库而非
//     序列化库;我们的投影词汇表固定且很小(owl/rdfs/sh/skos/xsd),手写渲染与 ProjectTTL
//     同源同权,零新增依赖
//   - JSON-LD 面向 Web/API 生态,RDF/XML 面向 Protégé/RDF4J 传统工具链(二者均可直接打开);
//     TTL 仍是引擎往返的规范格式
//   - 回导仅 JSON-LD(与 parseTTLImport 同口径:对象/属性/关系核心三要素);
//     RDF/XML 仅导出(纯 Go 解析 RDF/XML 不成比例,包 JSON 仍是全量保真格式)
//   - "OWL Full"不是序列化格式而是 OWL 语义层级——此处导出带 owl:Ontology 头(IRI+版本),
//     Protégé/RDF4J 打开即是规范 OWL 本体

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ---- JSON-LD 导出 ----

// jsonldContext 固定 @context:kg 本体命名空间 + 常用谓词的紧凑别名。
func jsonldContext() map[string]any {
	sid := func(s string) map[string]any { return map[string]any{"@id": s, "@type": "@id"} }
	return map[string]any{
		"kg":          "http://weknora.dev/kg#",
		"owl":         "http://www.w3.org/2002/07/owl#",
		"rdfs":        "http://www.w3.org/2000/01/rdf-schema#",
		"sh":          "http://www.w3.org/ns/shacl#",
		"skos":        "http://www.w3.org/2004/02/skos/core#",
		"xsd":         "http://www.w3.org/2001/XMLSchema#",
		"label":       map[string]any{"@id": "rdfs:label"},
		"comment":     map[string]any{"@id": "rdfs:comment"},
		"subClassOf":  sid("rdfs:subClassOf"),
		"domain":      sid("rdfs:domain"),
		"range":       sid("rdfs:range"),
		"versionIRI":  sid("owl:versionIRI"),
		"targetClass": sid("sh:targetClass"),
		"property":    map[string]any{"@id": "sh:property", "@container": "@set"},
		"path":        sid("sh:path"),
		"datatype":    sid("sh:datatype"),
		"in":          map[string]any{"@id": "sh:in", "@container": "@list"},
		"minCount":    map[string]any{"@id": "sh:minCount", "@type": "xsd:integer"},
		"maxCount":    map[string]any{"@id": "sh:maxCount", "@type": "xsd:integer"},
		"prefLabel":   map[string]any{"@id": "skos:prefLabel"},
		"inScheme":    sid("skos:inScheme"),
		"broader":     sid("skos:broader"),
	}
}

// ProjectJSONLD 渲染域投影为 JSON-LD(与 ProjectTTL 同词汇表:owl:Class/属性/ObjectProperty/
// sh:NodeShape/skos:ConceptScheme)。
func ProjectJSONLD(domain *Domain, objects []Object, attrs map[string][]Attribute, terms map[string][]VocabularyTerm, relations []Relation, shapes []Shape) ([]byte, error) {
	nameOf := map[string]string{}
	for _, o := range objects {
		nameOf[o.ID] = o.Name
	}
	graph := []map[string]any{}
	domainNode := map[string]any{
		"@id":   fmt.Sprintf("kg:domain-%s", pascal(domain.Name)),
		"@type": "kg:Domain", "label": domain.Name, "comment": domain.Description,
	}
	if domain.IRI != "" {
		domainNode["versionIRI"] = domain.IRI
	}
	graph = append(graph, domainNode)

	for i := range objects {
		o := &objects[i]
		node := map[string]any{"@id": classIRI(o.Name), "@type": "owl:Class", "label": o.Name}
		if o.ParentID != "" && nameOf[o.ParentID] != "" {
			node["subClassOf"] = classIRI(nameOf[o.ParentID])
		}
		if o.Description != "" {
			node["comment"] = o.Description
		}
		graph = append(graph, node)
		for _, a := range attrs[o.ID] {
			graph = append(graph, map[string]any{
				"@id": classIRI(camel(a.Name)), "@type": "owl:DatatypeProperty",
				"label": a.Name, "domain": classIRI(o.Name), "range": xsdFor(a.Type),
			})
		}
	}
	for _, e := range relations {
		fromName, toName := nameOf[e.FromObjectID], nameOf[e.ToObjectID]
		if fromName == "" || toName == "" {
			continue
		}
		graph = append(graph, map[string]any{
			"@id": classIRI(camel(e.Name)), "@type": "owl:ObjectProperty",
			"label": e.Name, "domain": classIRI(fromName), "range": classIRI(toName),
		})
	}
	for _, s := range shapes {
		target := nameOf[s.TargetObjectID]
		if target == "" {
			continue
		}
		props := []map[string]any{}
		for _, a := range attrs[s.TargetObjectID] {
			p := map[string]any{"path": classIRI(camel(a.Name))}
			if a.Required {
				p["minCount"] = 1
				p["maxCount"] = 1
			}
			if a.Type != AttrEnum {
				p["datatype"] = xsdFor(a.Type)
			} else if a.VocabID != "" && len(terms[a.VocabID]) > 0 {
				vals := make([]string, 0, len(terms[a.VocabID]))
				for _, t := range terms[a.VocabID] {
					vals = append(vals, t.Label)
				}
				p["in"] = vals
			} else {
				continue
			}
			props = append(props, p)
		}
		if len(props) == 0 {
			continue
		}
		graph = append(graph, map[string]any{
			"@id": classIRI(target) + "Shape", "@type": "sh:NodeShape",
			"targetClass": classIRI(target), "property": props,
		})
	}
	vocabIDs := make([]string, 0, len(terms))
	for id := range terms {
		vocabIDs = append(vocabIDs, id)
	}
	sort.Strings(vocabIDs)
	for _, vid := range vocabIDs {
		scheme := "kg:scheme-" + termFragment(vid)
		graph = append(graph, map[string]any{"@id": scheme, "@type": "skos:ConceptScheme"})
		iris, resolveParent := termIRIs(scheme, terms[vid])
		for _, t := range terms[vid] {
			term := map[string]any{
				"@id": iris[t.ID], "@type": "skos:Concept",
				"prefLabel": t.Label, "inScheme": scheme,
			}
			if t.ParentID != "" {
				if parent, ok := resolveParent(t.ParentID); ok {
					term["broader"] = parent
				}
			}
			graph = append(graph, term)
		}
	}
	out, err := json.MarshalIndent(map[string]any{
		"@context": jsonldContext(),
		"@graph":   graph,
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ---- RDF/XML 导出 ----

// xmlEsc 转义 XML 文本节点与属性值。XML 1.0 不允许裸 C0/C1 控制字符
// (制表/换行/回车除外),Excel 粘贴带进来的控制字节会让整个文档解析失败,
// 这里直接剔除。
func xmlEsc(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return r
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, s)
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// ProjectRDFXML 渲染域投影为 RDF/XML(Protégé/RDF4J 传统工具链直读)。
func ProjectRDFXML(domain *Domain, objects []Object, attrs map[string][]Attribute, terms map[string][]VocabularyTerm, relations []Relation, shapes []Shape) string {
	nameOf := map[string]string{}
	for _, o := range objects {
		nameOf[o.ID] = o.Name
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"` + "\n")
	b.WriteString(`        xmlns:owl="http://www.w3.org/2002/07/owl#"` + "\n")
	b.WriteString(`        xmlns:rdfs="http://www.w3.org/2000/01/rdf-schema#"` + "\n")
	b.WriteString(`        xmlns:sh="http://www.w3.org/ns/shacl#"` + "\n")
	b.WriteString(`        xmlns:skos="http://www.w3.org/2004/02/skos/core#"` + "\n")
	b.WriteString(`        xmlns:xsd="http://www.w3.org/2001/XMLSchema#"` + "\n")
	b.WriteString(`        xmlns:kg="http://weknora.dev/kg#">` + "\n")
	b.WriteString(fmt.Sprintf("  <owl:Ontology rdf:about=\"kg:domain-%s\">\n    <rdfs:label>%s</rdfs:label>\n    <rdfs:comment>%s</rdfs:comment>\n  </owl:Ontology>\n",
		pascal(domain.Name), xmlEsc(domain.Name), xmlEsc(domain.Description)))
	for i := range objects {
		o := &objects[i]
		b.WriteString(fmt.Sprintf("  <owl:Class rdf:about=\"kg:%s\">\n    <rdfs:label>%s</rdfs:label>\n", pascal(o.Name), xmlEsc(o.Name)))
		if o.ParentID != "" && nameOf[o.ParentID] != "" {
			b.WriteString(fmt.Sprintf("    <rdfs:subClassOf rdf:resource=\"kg:%s\"/>\n", pascal(nameOf[o.ParentID])))
		}
		if o.Description != "" {
			b.WriteString(fmt.Sprintf("    <rdfs:comment>%s</rdfs:comment>\n", xmlEsc(o.Description)))
		}
		b.WriteString("  </owl:Class>\n")
		for _, a := range attrs[o.ID] {
			b.WriteString(fmt.Sprintf("  <owl:DatatypeProperty rdf:about=\"kg:%s\">\n    <rdfs:label>%s</rdfs:label>\n    <rdfs:domain rdf:resource=\"kg:%s\"/>\n    <rdfs:range rdf:resource=\"%s\"/>\n  </owl:DatatypeProperty>\n",
				camel(a.Name), xmlEsc(a.Name), pascal(o.Name), xsdFor(a.Type)))
		}
	}
	for _, e := range relations {
		fromName, toName := nameOf[e.FromObjectID], nameOf[e.ToObjectID]
		if fromName == "" || toName == "" {
			continue
		}
		b.WriteString(fmt.Sprintf("  <owl:ObjectProperty rdf:about=\"kg:%s\">\n    <rdfs:label>%s</rdfs:label>\n    <rdfs:domain rdf:resource=\"kg:%s\"/>\n    <rdfs:range rdf:resource=\"kg:%s\"/>\n  </owl:ObjectProperty>\n",
			camel(e.Name), xmlEsc(e.Name), pascal(fromName), pascal(toName)))
	}
	for _, s := range shapes {
		target := nameOf[s.TargetObjectID]
		if target == "" {
			continue
		}
		b.WriteString(fmt.Sprintf("  <sh:NodeShape rdf:about=\"kg:%sShape\">\n    <sh:targetClass rdf:resource=\"kg:%s\"/>\n", pascal(target), pascal(target)))
		for _, a := range attrs[s.TargetObjectID] {
			hasAny := a.Required || a.Type != AttrEnum || (a.Type == AttrEnum && a.VocabID != "" && len(terms[a.VocabID]) > 0)
			if !hasAny {
				continue
			}
			b.WriteString("    <sh:property>\n      <rdf:Description>\n")
			b.WriteString(fmt.Sprintf("        <sh:path rdf:resource=\"kg:%s\"/>\n", camel(a.Name)))
			if a.Required {
				b.WriteString("        <sh:minCount rdf:datatype=\"xsd:integer\">1</sh:minCount>\n")
				b.WriteString("        <sh:maxCount rdf:datatype=\"xsd:integer\">1</sh:maxCount>\n")
			}
			if a.Type != AttrEnum {
				b.WriteString(fmt.Sprintf("        <sh:datatype rdf:resource=\"%s\"/>\n", xsdFor(a.Type)))
			} else if a.VocabID != "" && len(terms[a.VocabID]) > 0 {
				b.WriteString("        <sh:in rdf:parseType=\"Collection\">\n")
				for _, t := range terms[a.VocabID] {
					b.WriteString(fmt.Sprintf("          <rdf:Description rdf:value=\"%s\"/>\n", xmlEsc(t.Label)))
				}
				b.WriteString("        </sh:in>\n")
			}
			b.WriteString("      </rdf:Description>\n    </sh:property>\n")
		}
		b.WriteString("  </sh:NodeShape>\n")
	}
	schemeIDs := make([]string, 0, len(terms))
	for id := range terms {
		schemeIDs = append(schemeIDs, id)
	}
	sort.Strings(schemeIDs)
	for _, vid := range schemeIDs {
		scheme := "kg:scheme-" + termFragment(vid)
		b.WriteString(fmt.Sprintf("  <skos:ConceptScheme rdf:about=\"%s\"/>\n", scheme))
		iris, resolveParent := termIRIs(scheme, terms[vid])
		for _, t := range terms[vid] {
			b.WriteString(fmt.Sprintf("  <skos:Concept rdf:about=\"%s\">\n    <skos:prefLabel>%s</skos:prefLabel>\n    <skos:inScheme rdf:resource=\"%s\"/>\n",
				iris[t.ID], xmlEsc(t.Label), scheme))
			if t.ParentID != "" {
				if parent, ok := resolveParent(t.ParentID); ok {
					b.WriteString(fmt.Sprintf("    <skos:broader rdf:resource=\"%s\"/>\n", parent))
				}
			}
			b.WriteString("  </skos:Concept>\n")
		}
	}
	b.WriteString("</rdf:RDF>\n")
	return b.String()
}

// ---- JSON-LD 回导(与 parseTTLImport 同口径:对象/属性/关系) ----

// ParseJSONLDImport 把本模块导出的 JSON-LD(@graph + owl:Class/DatatypeProperty/ObjectProperty)
// 解析为导入包;其余 JSON-LD(缺 owl:Class)报错提示。
func ParseJSONLDImport(content []byte) (*DomainPackage, error) {
	var doc struct {
		Graph []map[string]any `json:"@graph"`
	}
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("JSON-LD 解析失败: %w", err)
	}
	pkg := &DomainPackage{Format: "weknora-ontology-package/1"}
	byIRI := map[string]*Object{}
	propDomain := map[string]string{} // 属性 IRI → rdfs:domain 类 IRI
	propRange := map[string]string{}
	propLabel := map[string]string{}
	propIsObject := map[string]bool{}
	for _, n := range doc.Graph {
		id, _ := n["@id"].(string)
		typ, _ := n["@type"].(string)
		label, _ := n["label"].(string)
		comment, _ := n["comment"].(string)
		switch typ {
		case "owl:Class":
			if id == "" || label == "" {
				continue
			}
			o := &Object{ID: id, Name: label, Description: comment}
			if sub, ok := n["subClassOf"].(string); ok {
				o.ParentID = sub // 先记父 IRI,装配阶段解析成对象 ID
			}
			byIRI[id] = o
			pkg.Objects = append(pkg.Objects, *o)
		case "owl:DatatypeProperty":
			propLabel[id] = label
			if d, ok := n["domain"].(string); ok {
				propDomain[id] = d
			}
			if r, ok := n["range"].(string); ok {
				propRange[id] = r
			}
		case "owl:ObjectProperty":
			propLabel[id] = label
			propIsObject[id] = true
			if d, ok := n["domain"].(string); ok {
				propDomain[id] = d
			}
			if r, ok := n["range"].(string); ok {
				propRange[id] = r
			}
		}
	}
	// 父类 IRI → 包内对象 ID
	byName := map[string]int{}
	for i := range pkg.Objects {
		byName[pkg.Objects[i].Name] = i
	}
	for i := range pkg.Objects {
		if p := pkg.Objects[i].ParentID; p != "" {
			if parent, ok := byIRI[p]; ok {
				for j := range pkg.Objects {
					if pkg.Objects[j].Name == parent.Name {
						pkg.Objects[i].ParentID = pkg.Objects[j].ID
						break
					}
				}
			}
		}
	}
	// 属性 → 属性/关系(域类须在包内;range 的 xsd 类型反解为属性类型)
	xsdBack := map[string]string{
		"xsd:decimal": AttrDecimal, "xsd:integer": AttrInteger, "xsd:date": AttrDate,
		"xsd:boolean": AttrBoolean, "xsd:string": AttrString,
	}
	iriToLocal := map[string]string{} // 类 IRI → 本地 ID
	for iri, o := range byIRI {
		for i := range pkg.Objects {
			if pkg.Objects[i].Name == o.Name {
				iriToLocal[iri] = pkg.Objects[i].ID
			}
		}
	}
	for iri, dIRI := range propDomain {
		oid, ok := iriToLocal[dIRI]
		if !ok {
			continue
		}
		label := propLabel[iri]
		if label == "" {
			continue
		}
		if propIsObject[iri] {
			tIRI := propRange[iri]
			tid, ok := iriToLocal[tIRI]
			if !ok {
				continue
			}
			pkg.Relations = append(pkg.Relations, Relation{
				ID: iri, Name: label, FromObjectID: oid, ToObjectID: tid,
				Cardinality: "N:1", ViaType: "fk", Status: ObjectDraft,
			})
			continue
		}
		at := AttrString
		if t, ok := xsdBack[propRange[iri]]; ok {
			at = t
		}
		pkg.Attributes = append(pkg.Attributes, Attribute{
			ID: iri, ObjectID: oid, Name: label, Type: at,
		})
	}
	if len(pkg.Objects) == 0 {
		return nil, fmt.Errorf("JSON-LD 中没有 owl:Class 声明,不是本模块导出的本体文档")
	}
	return pkg, nil
}

// sniffImportFormat 自动检测导入格式:包 JSON / JSON-LD / Turtle。
func sniffImportFormat(content string) string {
	s := strings.TrimSpace(strings.TrimPrefix(content, "\ufeff"))
	if strings.HasPrefix(s, "{") {
		if strings.Contains(content, `"@context"`) && strings.Contains(content, `"@graph"`) {
			return "jsonld"
		}
		return "package"
	}
	return "ttl"
}
