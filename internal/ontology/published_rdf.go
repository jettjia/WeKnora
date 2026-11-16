package ontology

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const publishedPrefixes = `@prefix rdf: <http://www.w3.org/1999/02/22-rdf-syntax-ns#> .
@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .
@prefix owl: <http://www.w3.org/2002/07/owl#> .
@prefix xsd: <http://www.w3.org/2001/XMLSchema#> .
@prefix skos: <http://www.w3.org/2004/02/skos/core#> .
@prefix sh: <http://www.w3.org/ns/shacl#> .
@prefix wk: <https://weknora.local/ontology/> .

`

// Encode every non-unreserved UTF-8 byte, including slash and percent. IDs,
// never mutable names or user-supplied IRIs, define published resource identity.
func publishedID(id string) string {
	var b strings.Builder
	for _, c := range []byte(id) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~", rune(c)) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
func publishedIRI(domainID, kind, id string) string {
	base := "<https://weknora.local/ontology/domain/" + publishedID(domainID)
	if kind != "" {
		base += "/" + kind + "/" + publishedID(id)
	}
	return base + ">"
}

// renderPublishedProjection is pure: publication bytes are the sole model
// source. Three separately parseable graphs share stable IDs, never workspace
// definitions. An unsupported SHACL definition rejects the whole engine package;
// callers can keep the PG publication and report projection degradation.
func renderPublishedProjection(v *Version) ([]ProjectionDomain, string, error) {
	if v == nil {
		return nil, "", invalidInput("缺少发布版本")
	}
	st, err := decodePublishedSnapshot(v.Snapshot, v.TenantID)
	if err != nil {
		return nil, "", err
	}
	hash, err := snapshotContentHash(v.Snapshot)
	if err != nil {
		return nil, "", err
	}
	if v.ContentHash == "" || v.ContentHash != hash {
		return nil, "", invalidInput("发布快照内容校验失败")
	}
	sort.Slice(st.Domains, func(i, j int) bool { return st.Domains[i].ID < st.Domains[j].ID })
	sort.Slice(st.Objects, func(i, j int) bool { return st.Objects[i].ID < st.Objects[j].ID })
	sort.Slice(st.Attributes, func(i, j int) bool { return st.Attributes[i].ID < st.Attributes[j].ID })
	sort.Slice(st.Relations, func(i, j int) bool { return st.Relations[i].ID < st.Relations[j].ID })
	sort.Slice(st.Vocabularies, func(i, j int) bool { return st.Vocabularies[i].ID < st.Vocabularies[j].ID })
	sort.Slice(st.Terms, func(i, j int) bool { return st.Terms[i].ID < st.Terms[j].ID })
	sort.Slice(st.Shapes, func(i, j int) bool { return st.Shapes[i].ID < st.Shapes[j].ID })
	objects := map[string]Object{}
	attrs := map[string][]Attribute{}
	terms := map[string][]VocabularyTerm{}
	for _, o := range st.Objects {
		objects[o.ID] = o
	}
	for _, a := range st.Attributes {
		attrs[a.ObjectID] = append(attrs[a.ObjectID], a)
	}
	for _, t := range st.Terms {
		terms[t.VocabularyID] = append(terms[t.VocabularyID], t)
	}
	domains := make([]ProjectionDomain, 0, len(st.Domains))
	for _, d := range st.Domains {
		var schema, vocab, shapes strings.Builder
		schema.WriteString(publishedPrefixes)
		vocab.WriteString(publishedPrefixes)
		shapes.WriteString(publishedPrefixes)
		fmt.Fprintf(&schema, "%s a owl:Ontology ; rdfs:label %s ; rdfs:comment %s .\n", publishedIRI(d.ID, "", ""), ttlLit(d.Name), ttlLit(d.Description))
		for _, o := range st.Objects {
			if o.DomainID != d.ID {
				continue
			}
			oi := publishedIRI(d.ID, "object", o.ID)
			fmt.Fprintf(&schema, "%s a owl:Class ; rdfs:label %s ; rdfs:comment %s", oi, ttlLit(o.Name), ttlLit(o.Description))
			if p, ok := objects[o.ParentID]; ok {
				if p.DomainID == d.ID {
					fmt.Fprintf(&schema, " ; rdfs:subClassOf %s", publishedIRI(d.ID, "object", p.ID))
				} else {
					fmt.Fprintf(&schema, " ; wk:crossDomain true ; wk:targetDomainID %s", ttlLit(p.DomainID))
				}
			}
			schema.WriteString(" .\n")
			// Attribute-derived shapes are always present, even without saved Shape rows.
			fmt.Fprintf(&shapes, "%s a sh:NodeShape ; sh:targetClass %s", publishedIRI(d.ID, "derived-shape", o.ID), oi)
			for _, a := range attrs[o.ID] {
				datatype, err := publishedDatatype(a.Type)
				if err != nil {
					return nil, "", err
				}
				ai := publishedIRI(d.ID, "attribute", a.ID)
				fmt.Fprintf(&schema, "%s a owl:DatatypeProperty ; rdfs:label %s ; rdfs:domain %s ; rdfs:range %s .\n", ai, ttlLit(a.Name), oi, datatype)
				fmt.Fprintf(&shapes, " ; sh:property [ sh:path %s ; sh:datatype %s", ai, datatype)
				if a.Required {
					shapes.WriteString(" ; sh:minCount 1")
				}
				if a.VocabID != "" {
					shapes.WriteString(" ; sh:in (")
					for _, t := range terms[a.VocabID] {
						shapes.WriteString(" " + ttlLit(t.Label))
					}
					shapes.WriteString(" )")
				}
				shapes.WriteString(" ]")
			}
			shapes.WriteString(" .\n")
		}
		for _, r := range st.Relations {
			if r.DomainID != d.ID {
				continue
			}
			fmt.Fprintf(&schema, "%s a owl:ObjectProperty ; rdfs:label %s", publishedIRI(d.ID, "relation", r.ID), ttlLit(r.Name))
			for i, id := range []string{r.FromObjectID, r.ToObjectID} {
				if o, ok := objects[id]; ok {
					if o.DomainID == d.ID {
						fmt.Fprintf(&schema, " ; rdfs:%s %s", []string{"domain", "range"}[i], publishedIRI(d.ID, "object", id))
					} else {
						// Reference metadata only: no foreign endpoint IRI, label, attributes,
						// description or other definitions enter this domain's query graph.
						fmt.Fprintf(&schema, " ; wk:crossDomain true ; wk:targetDomainID %s", ttlLit(o.DomainID))
					}
				}
			}
			schema.WriteString(" .\n")
		}
		for _, v := range st.Vocabularies {
			if v.DomainID != d.ID {
				continue
			}
			vi := publishedIRI(d.ID, "vocabulary", v.ID)
			fmt.Fprintf(&vocab, "%s a skos:ConceptScheme ; skos:prefLabel %s ; skos:note %s .\n", vi, ttlLit(v.Name), ttlLit(v.Purpose))
			for _, t := range terms[v.ID] {
				fmt.Fprintf(&vocab, "%s a skos:Concept ; skos:prefLabel %s ; skos:inScheme %s", publishedIRI(d.ID, "term", t.ID), ttlLit(t.Label), vi)
				if t.ParentID != "" {
					fmt.Fprintf(&vocab, " ; skos:broader %s", publishedIRI(d.ID, "term", t.ParentID))
				}
				vocab.WriteString(" .\n")
			}
		}
		for _, s := range st.Shapes {
			if s.DomainID != d.ID {
				continue
			}
			body, err := publishedShapeConstraints(s, attrs[s.TargetObjectID], terms)
			if err != nil {
				return nil, "", err
			}
			fmt.Fprintf(&shapes, "%s a sh:NodeShape ; sh:targetClass %s%s .\n", publishedIRI(d.ID, "shape", s.ID), publishedIRI(d.ID, "object", s.TargetObjectID), body)
		}
		domains = append(domains, ProjectionDomain{DomainID: d.ID, SchemaTTL: schema.String(), VocabTTL: vocab.String(), ShapesTTL: shapes.String()})
	}
	rows := make([][]string, 0, len(domains))
	for _, d := range domains {
		rows = append(rows, []string{d.DomainID, d.SchemaTTL, d.VocabTTL, d.ShapesTTL})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rows); err != nil {
		return nil, "", err
	}
	payload := bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})
	// Go escapes U+2028/U+2029 even with EscapeHTML disabled; Python's
	// ensure_ascii=false does not. Decode only actual JSON UCHAR escapes,
	// preserving escaped backslashes in TTL literal text (e.g. \\u2028).
	var canonical bytes.Buffer
	for i := 0; i < len(payload); i++ {
		if payload[i] == '\\' && i+1 < len(payload) {
			if i+5 < len(payload) && (string(payload[i:i+6]) == `\u2028` || string(payload[i:i+6]) == `\u2029`) {
				if payload[i+5] == '8' {
					canonical.WriteRune('\u2028')
				} else {
					canonical.WriteRune('\u2029')
				}
				i += 5
			} else {
				canonical.Write(payload[i : i+2])
				i++
			}
		} else {
			canonical.WriteByte(payload[i])
		}
	}
	digest := sha256.Sum256(canonical.Bytes())
	return domains, hex.EncodeToString(digest[:]), nil
}

func publishedDatatype(kind string) (string, error) {
	// An empty type means "unset" in the attribute editor; render it as string
	// rather than failing, since a published snapshot is immutable and a single
	// bad row used to degrade the whole projection and empty kg_catalog.
	if strings.TrimSpace(kind) == "" {
		return xsdFor(AttrString), nil
	}
	// Canonical types render directly; legacy spellings ("number", "datetime")
	// are accepted too. A published snapshot is immutable, so versions written
	// before CanonicalAttrType existed must still render.
	if canonical, ok := CanonicalAttrType(kind); ok {
		return xsdFor(canonical), nil
	}
	return "", invalidInput("不支持的发布属性类型 %q", kind)
}

// Minimal saved SHACL contract (not arbitrary raw SHACL): array entries contain
// type, value, optional note, and optional attributeId (stable ID on the target
// object). Supported types are minCount/maxCount (nonnegative integer), datatype
// (xsd:string/decimal/integer/date/boolean), and in (array of string literals).
// Legacy {type,value,note} entries have no structural path. We accept them ONLY
// when the exact constraint is already derived from a target attribute, rather
// than guessing a Field/Name or assigning a property constraint to a NodeShape.
// All unknown keys, unresolved paths and unsupported constraints fail explicitly.
func publishedShapeConstraints(s Shape, attrs []Attribute, terms map[string][]VocabularyTerm) (string, error) {
	if len(s.Constraints) == 0 {
		return "", invalidInput("约束 %s 缺少约束集合", s.ID)
	}
	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(s.Constraints, &entries); err != nil || entries == nil {
		return "", invalidInput("约束 %s 的集合无效", s.ID)
	}
	var b strings.Builder
	for _, entry := range entries {
		for k := range entry {
			if k != "type" && k != "value" && k != "note" && k != "attributeId" {
				return "", invalidInput("约束 %s 含不支持字段 %s", s.ID, k)
			}
		}
		var kind, id, note string
		if json.Unmarshal(entry["type"], &kind) != nil {
			return "", invalidInput("约束 %s 缺少类型", s.ID)
		}
		if raw, ok := entry["attributeId"]; ok {
			if json.Unmarshal(raw, &id) != nil || id == "" {
				return "", invalidInput("约束属性标识无效")
			}
		}
		if raw, ok := entry["note"]; ok {
			if json.Unmarshal(raw, &note) != nil {
				return "", invalidInput("约束注释无效")
			}
		}
		value, err := publishedConstraintValue(kind, entry["value"])
		if err != nil {
			return "", err
		}
		if id == "" {
			matched := false
			for _, a := range attrs {
				switch kind {
				case "minCount":
					matched = matched || a.Required && value == "1"
				case "datatype":
					dt, e := publishedDatatype(a.Type)
					matched = matched || e == nil && value == dt
				case "in":
					if a.VocabID != "" {
						matched = matched || publishedInMatches(entry["value"], terms[a.VocabID])
					}
				}
			}
			if !matched {
				return "", invalidInput("约束 %s 缺少结构化 attributeId 且不能从属性验证", s.ID)
			}
			continue
		}
		found := false
		for _, a := range attrs {
			found = found || a.ID == id
		}
		if !found {
			return "", invalidInput("约束 %s 的属性不属于目标对象", s.ID)
		}
		fmt.Fprintf(&b, " ; sh:property [ sh:path %s ; sh:%s %s", publishedIRI(s.DomainID, "attribute", id), kind, value)
		if note != "" {
			fmt.Fprintf(&b, " ; sh:message %s", ttlLit(note))
		}
		b.WriteString(" ]")
	}
	return b.String(), nil
}

// publishedInMatches compares a legacy sh:in value list with a vocabulary as
// sets, not as ordered tuples.
//
// The renderer sorts terms by ID before building the vocabulary map, so the
// derived order is stable but unrelated to the order a legacy shape stored.
// A shape listing ["cancelled","completed","pending"] was rejected against the
// same three terms in ["pending","completed","cancelled"] order; because the
// error degrades the entire projection, the durable projection stayed at the
// last version that rendered. sh:in is unordered, so set equality is the
// correct test.
func publishedInMatches(raw json.RawMessage, terms []VocabularyTerm) bool {
	var vals []string
	if json.Unmarshal(raw, &vals) != nil || vals == nil || len(vals) != len(terms) {
		return false
	}
	counts := make(map[string]int, len(vals))
	for _, value := range vals {
		counts[value]++
	}
	for _, term := range terms {
		counts[term.Label]--
		if counts[term.Label] < 0 {
			return false
		}
	}
	for _, count := range counts {
		if count != 0 {
			return false
		}
	}
	return true
}

func publishedConstraintValue(kind string, raw json.RawMessage) (string, error) {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", invalidInput("发布 SHACL 约束 %q 缺少有效值", kind)
	}
	switch kind {
	case "minCount", "maxCount":
		var n int64
		if json.Unmarshal(raw, &n) == nil && n >= 0 {
			return strconv.FormatInt(n, 10), nil
		}
	case "datatype":
		var dt string
		if json.Unmarshal(raw, &dt) == nil {
			for _, k := range []string{AttrString, AttrDecimal, AttrInteger, AttrDate, AttrBoolean} {
				if dt == xsdFor(k) {
					return dt, nil
				}
			}
		}
	case "in":
		var vals []json.RawMessage
		if json.Unmarshal(raw, &vals) == nil && vals != nil {
			var b strings.Builder
			b.WriteString("(")
			for _, rawValue := range vals {
				var v string
				if bytes.Equal(bytes.TrimSpace(rawValue), []byte("null")) || json.Unmarshal(rawValue, &v) != nil {
					return "", invalidInput("发布 SHACL in 约束只支持字符串值")
				}
				b.WriteString(" " + ttlLit(v))
			}
			b.WriteString(" )")
			return b.String(), nil
		}
	}
	return "", invalidInput("不支持的发布 SHACL 约束或值 %q", kind)
}
