package ontology

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// 本文件实现三件引擎降级时仍可用的 Go 侧计算：
//  1. SHACL Turtle 实时投影（约束页「查看原文」，§5.3.2 约束模块）
//  2. 发布门禁 BLOCKER 判定（必填未绑定 / 草稿关系路径未补，对应原型 dynBlockers）
//  3. 能力问题 trace_to_elements 降级（按概念/属性/关系名关键词匹配）

// iriRuneAllowed reports whether a rune can appear in a prefixed-name local
// part. Business names are free text (and sometimes pasted from spreadsheets),
// so punctuation and control bytes have to be dropped: one stray 0x02 used to
// turn the whole Turtle projection into a parse error at engine load.
func iriRuneAllowed(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}

// pascal converts a business name into a PascalCase IRI fragment.
func pascal(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool {
		return r == ' ' || r == '_' || r == '-' || r == '/' || r == '.' || !iriRuneAllowed(r)
	})
	var b strings.Builder
	for _, p := range parts {
		r := []rune(p)
		if r[0] >= 'a' && r[0] <= 'z' {
			r[0] = r[0] - 32
		}
		b.WriteString(string(r))
	}
	if b.Len() == 0 {
		return "Unnamed"
	}
	return b.String()
}

// camel converts a business name into a camelCase property IRI fragment.
func camel(name string) string {
	p := pascal(name)
	if p == "" {
		return p
	}
	r := []rune(p)
	if r[0] >= 'A' && r[0] <= 'Z' {
		r[0] = r[0] + 32
	}
	return string(r)
}

func xsdFor(attrType string) string {
	switch attrType {
	case AttrDecimal:
		return "xsd:decimal"
	case AttrInteger:
		return "xsd:integer"
	case AttrDate:
		return "xsd:date"
	case AttrBoolean:
		return "xsd:boolean"
	default:
		return "xsd:string"
	}
}

// ttlLit renders a Turtle string literal in one pass: the characters Turtle
// defines an escape for, plus every other control character as \uXXXX.
// Go's %q is not a Turtle quoter — it emits \xNN, which the engine's parser
// rejects, so a single stray control byte aborted the whole projection.
func ttlLit(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			// C0/C1 controls and the Unicode line/paragraph separators are
			// legal in a Turtle literal only through UCHAR.
			if r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == '\u2028' || r == '\u2029' {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// EngineOntologyIRI 是租户级投影的规范 IRI:引擎以加载 Turtle 里的 owl:Ontology
// 主语注册本体的 URI,缺少该声明时注册 URI 为空,后续 SHACL generate/validate
// 永远匹配不到(实测根因,2026-10-10 校准)。
const EngineOntologyIRI = "http://weknora.local/ontology/weknora"

// termFragment keeps a term identifier usable inside a prefixed name. Term ids
// are UUIDs today, but older imports stored the parent's label in ParentID, so
// labels such as "物料需求计划(MRP)" reached the IRI and the parentheses made
// the whole Turtle document unparseable.
func termFragment(s string) string {
	var b strings.Builder
	for _, r := range s {
		if iriRuneAllowed(r) {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "term"
	}
	return b.String()
}

// termIRIs maps each vocabulary term to its concept IRI and resolves a parent
// reference (term id, or the legacy label) to that IRI. Unknown parents are
// reported as unresolved instead of emitting a dangling IRI.
func termIRIs(scheme string, terms []VocabularyTerm) (map[string]string, func(string) (string, bool)) {
	iris := make(map[string]string, len(terms))
	byLabel := make(map[string]string, len(terms))
	for i := range terms {
		iris[terms[i].ID] = scheme + "-concept-" + termFragment(terms[i].ID)
		if _, ok := byLabel[terms[i].Label]; !ok {
			byLabel[terms[i].Label] = terms[i].ID
		}
	}
	resolve := func(ref string) (string, bool) {
		if iri, ok := iris[ref]; ok {
			return iri, true
		}
		if id, ok := byLabel[ref]; ok {
			iri, ok := iris[id]
			return iri, ok
		}
		return "", false
	}
	return iris, resolve
}

// classIRI 对象在投影里的类 IRI(ProjectTTL 以 kg:<业务名> 命名,与引擎图节点一致)。
func classIRI(name string) string { return "http://weknora.dev/kg#" + name }

// VocabSKOS renders one vocabulary as skos:ConceptScheme + skos:Concept
// (词表随投影进引擎图,SPARQL/graph API 可查;层级用 skos:broader)。
func VocabSKOS(v *Vocabulary, terms []VocabularyTerm) string {
	var b strings.Builder
	scheme := "kg:vocab-" + termFragment(v.ID)
	b.WriteString(fmt.Sprintf("%s a skos:ConceptScheme ; skos:prefLabel %s", scheme, ttlLit(v.Name)))
	if strings.TrimSpace(v.Purpose) != "" {
		b.WriteString(fmt.Sprintf(" ; skos:note %s", ttlLit(v.Purpose)))
	}
	b.WriteString(" .\n")
	iris, resolveParent := termIRIs(scheme, terms)
	for _, t := range terms {
		b.WriteString(fmt.Sprintf("%s a skos:Concept ; skos:prefLabel %s ; skos:inScheme %s",
			iris[t.ID], ttlLit(t.Label), scheme))
		if t.ParentID != "" {
			if parent, ok := resolveParent(t.ParentID); ok {
				b.WriteString(" ; skos:broader " + parent)
			}
		}
		b.WriteString(" .\n")
	}
	return b.String()
}

// OntologyHeader renders the owl:Ontology declaration block that makes the
// engine register the projection under EngineOntologyIRI.
func OntologyHeader(version string) string {
	return OntologyHeaderIRI(EngineOntologyIRI, version)
}

// OntologyHeaderIRI 以指定 IRI 渲染 owl:Ontology 头(词表等子投影用独立 IRI,
// 避免与主本体在引擎注册表里互相覆盖)。
func OntologyHeaderIRI(iri, version string) string {
	var b strings.Builder
	// Turtle 前缀必须先声明后使用:头部自带声明(域 TTL 里的重复声明合法;
	// kg: 一并声明——词表等独立子文档没有域 TTL 的前缀块)
	b.WriteString("@prefix owl: <http://www.w3.org/2002/07/owl#> .\n")
	b.WriteString("@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .\n")
	b.WriteString("@prefix kg: <http://weknora.dev/kg#> .\n")
	b.WriteString("@prefix skos: <http://www.w3.org/2004/02/skos/core#> .\n")
	b.WriteString(fmt.Sprintf("<%s> a owl:Ontology ;\n", iri))
	b.WriteString("  rdfs:label \"WeKnora 业务建模\" ;\n")
	b.WriteString(fmt.Sprintf("  owl:versionInfo %s .\n\n", ttlLit(version)))
	return b.String()
}

// ProjectTTL renders the ontology (classes / data & object properties / NodeShapes)
// for one domain as Turtle. 词表引用生成 sh:in，随词表版本自动跟随（§5.3.1a ①）。
func ProjectTTL(domain *Domain, objects []Object, attrs map[string][]Attribute, terms map[string][]VocabularyTerm, relations []Relation, shapes []Shape) string {
	var b strings.Builder
	b.WriteString("@prefix kg: <http://weknora.dev/kg#> .\n")
	b.WriteString("@prefix owl: <http://www.w3.org/2002/07/owl#> .\n")
	b.WriteString("@prefix sh: <http://www.w3.org/ns/shacl#> .\n")
	b.WriteString("@prefix skos: <http://www.w3.org/2004/02/skos/core#> .\n")
	b.WriteString("@prefix xsd: <http://www.w3.org/2001/XMLSchema#> .\n")
	b.WriteString("@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .\n\n")

	b.WriteString(fmt.Sprintf("kg:domain-%s a kg:Domain ; rdfs:label %s ; rdfs:comment %s .\n\n",
		pascal(domain.Name), ttlLit(domain.Name), ttlLit(domain.Description)))

	for i := range objects {
		o := &objects[i]
		b.WriteString(fmt.Sprintf("kg:%s a owl:Class ; rdfs:label %s", pascal(o.Name), ttlLit(o.Name)))
		if o.ParentID != "" {
			for _, p := range objects {
				if p.ID == o.ParentID {
					b.WriteString(fmt.Sprintf(" ; rdfs:subClassOf kg:%s", pascal(p.Name)))
				}
			}
		}
		if o.Description != "" {
			b.WriteString(fmt.Sprintf(" ; rdfs:comment %s", ttlLit(o.Description)))
		}
		b.WriteString(" .\n")
		for _, a := range attrs[o.ID] {
			b.WriteString(fmt.Sprintf("kg:%s a owl:DatatypeProperty ; rdfs:label %s ; rdfs:domain kg:%s ; rdfs:range %s .\n",
				camel(a.Name), ttlLit(a.Name), pascal(o.Name), xsdFor(a.Type)))
		}
	}
	for _, e := range relations {
		var fromName, toName string
		for _, o := range objects {
			if o.ID == e.FromObjectID {
				fromName = pascal(o.Name)
			}
			if o.ID == e.ToObjectID {
				toName = pascal(o.Name)
			}
		}
		if fromName == "" || toName == "" {
			continue
		}
		b.WriteString(fmt.Sprintf("kg:%s a owl:ObjectProperty ; rdfs:label %s ; rdfs:domain kg:%s ; rdfs:range kg:%s .\n",
			camel(e.Name), ttlLit(e.Name), fromName, toName))
	}

	// NodeShapes：必填→minCount/maxCount、类型→datatype、enum+词表→sh:in
	for _, s := range shapes {
		var target string
		for _, o := range objects {
			if o.ID == s.TargetObjectID {
				target = pascal(o.Name)
			}
		}
		if target == "" {
			continue
		}
		b.WriteString(fmt.Sprintf("\nkg:%sShape a sh:NodeShape ; sh:targetClass kg:%s", target, target))
		propCount := 0
		for _, a := range attrs[s.TargetObjectID] {
			var props []string
			if a.Required {
				props = append(props, "sh:minCount 1", "sh:maxCount 1")
			}
			if a.Type != AttrEnum {
				props = append(props, "sh:datatype "+xsdFor(a.Type))
			}
			if a.Type == AttrEnum && a.VocabID != "" {
				values := terms[a.VocabID]
				if len(values) > 0 {
					lits := make([]string, 0, len(values))
					for _, t := range values {
						lits = append(lits, ttlLit(t.Label))
					}
					props = append(props, "sh:in ("+strings.Join(lits, " ")+")")
				}
			}
			if len(props) == 0 {
				continue
			}
			if propCount == 0 {
				b.WriteString(" ;\n")
			}
			b.WriteString(fmt.Sprintf("    sh:property [ sh:path kg:%s ; %s ] ", camel(a.Name), strings.Join(props, " ; ")))
			propCount++
			if propCount < len(attrs[s.TargetObjectID]) {
				b.WriteString(";\n")
			}
		}
		b.WriteString(" .\n")
	}

	// 词表（SKOS ConceptScheme + broader 层级）。terms 已包含本域全部词表，
	// 不再只遍历属性引用，否则未被属性使用的受控词表会在 TTL 中静默丢失。
	vocabIDs := make([]string, 0, len(terms))
	for id := range terms {
		vocabIDs = append(vocabIDs, id)
	}
	sort.Strings(vocabIDs)
	for _, vid := range vocabIDs {
		scheme := "kg:scheme-" + termFragment(vid)
		b.WriteString(fmt.Sprintf("\n%s a skos:ConceptScheme", scheme))
		labels := terms[vid]
		if len(labels) > 0 {
			b.WriteString(fmt.Sprintf(" ; rdfs:label %s", ttlLit(labels[0].Label)))
		}
		b.WriteString(" .\n")
		iris, resolveParent := termIRIs(scheme, labels)
		for _, t := range labels {
			b.WriteString(fmt.Sprintf("%s a skos:Concept ; skos:prefLabel %s ; skos:inScheme %s", iris[t.ID], ttlLit(t.Label), scheme))
			if t.ParentID != "" {
				if parent, ok := resolveParent(t.ParentID); ok {
					b.WriteString(" ; skos:broader " + parent)
				}
			}
			b.WriteString(" .\n")
		}
	}
	return b.String()
}

// Blocker is a publish-gate violation (BLOCKER 一票否决, §5.3.4 ④).
type Blocker struct {
	Section string `json:"section"` // 对象|关系
	Name    string `json:"name"`
	Reason  string `json:"reason"`
	GoTo    string `json:"goTo"` // 前端定位：objects|relations
	ID      string `json:"id"`
}

// ComputeBlockers mirrors the prototype's dynBlockers: unpublished concepts
// with required-but-unbound attributes, and draft relations missing a physical path.
func ComputeBlockers(objects []Object, attrs map[string][]Attribute, relations []Relation) []Blocker {
	var out []Blocker
	for i := range objects {
		o := &objects[i]
		for _, a := range attrs[o.ID] {
			if a.Required && a.Bind == "" {
				out = append(out, Blocker{
					Section: "对象", Name: o.Name,
					Reason: fmt.Sprintf("必填属性「%s」尚未绑定物理字段", a.Name),
					GoTo:   "objects", ID: o.ID,
				})
				break
			}
		}
	}
	for i := range relations {
		e := &relations[i]
		if e.ViaType == "" || e.ViaNote == "" {
			out = append(out, Blocker{
				Section: "关系", Name: e.Name,
				Reason: "物理路径待补充（路径类型/说明缺失）",
				GoTo:   "relations", ID: e.ID,
			})
		}
	}
	return out
}

// TraceHit is one trace_to_elements hit for a competency question.
type TraceHit struct {
	Kind string `json:"kind"` // 概念|属性|关系
	Name string `json:"name"`
}

// TraceCQ is the Go fallback of the engine's trace_to_elements: keyword match
// of concept/attribute/relation names inside the question text. Hit count maps
// to the answerability tri-state (≥3 可答 / 2 部分可答 / <2 不可答).
func TraceCQ(question string, objects []Object, attrs map[string][]Attribute, relations []Relation) ([]TraceHit, string) {
	q := strings.ToLower(question)
	seen := map[string]bool{}
	var hits []TraceHit
	add := func(kind, name string) {
		key := kind + ":" + name
		if !seen[key] {
			seen[key] = true
			hits = append(hits, TraceHit{Kind: kind, Name: name})
		}
	}
	for i := range objects {
		o := &objects[i]
		if matchKeyword(q, o.Name, o.Alias) {
			add("概念", o.Name)
		}
	}
	for i := range objects {
		for _, a := range attrs[objects[i].ID] {
			if matchKeyword(q, a.Name, "") {
				add("属性", a.Name)
			}
		}
	}
	for i := range relations {
		if matchKeyword(q, relations[i].Name, "") {
			add("关系", relations[i].Name)
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Kind < hits[j].Kind })
	status := CQUnanswerable
	if len(hits) >= 3 {
		status = CQAnswerable
	} else if len(hits) == 2 {
		status = CQPartial
	}
	return hits, status
}

// matchKeyword requires a full-name hit (or the alias); short names (1 rune)
// never match to avoid noise.
func matchKeyword(q, name, alias string) bool {
	name = strings.TrimSpace(strings.ToLower(name))
	if len([]rune(name)) < 2 {
		return false
	}
	if strings.Contains(q, name) {
		return true
	}
	// 别名约定为逗号/顿号分隔列表(与 kg_search 的包含式匹配对齐),逐个匹配
	for _, part := range splitAlias(alias) {
		if len([]rune(part)) >= 2 && strings.Contains(q, part) {
			return true
		}
	}
	return false
}

// splitAlias 把别名串按中英文逗号/顿号/分号/斜杠拆分为规范化别名列表。
func splitAlias(alias string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(alias, func(r rune) bool {
		return r == ',' || r == '，' || r == '、' || r == ';' || r == '；' || r == '/'
	}) {
		if p := strings.TrimSpace(strings.ToLower(part)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ContentHash is a short FNV-1a hash of the snapshot bytes (快照哈希,类似 snap_xxxxxxxx).
func ContentHash(data []byte) string {
	var h uint64 = 14695981039346656037
	for _, b := range data {
		h ^= uint64(b)
		h *= 1099511628211
	}
	return fmt.Sprintf("snap_%08x", uint32(h))
}
