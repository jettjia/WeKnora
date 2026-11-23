package cubemodel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func sample() SourceSpec {
	return SourceSpec{TenantID: 42, Datasources: []DatasourceSpec{{ID: "erp-main", TargetHash: strings.Repeat("a", 64)}}, Objects: []ObjectSpec{
		{ID: "orders", Name: "Orders", DatasourceID: "erp-main", Schema: "Sales", Table: "Order", Dialect: "mysql",
			Attributes:    []AttributeSpec{{ID: "id", Column: "ID", Type: "number"}, {ID: "amount", Column: "Amount", Type: "number"}, {ID: "customer", Column: "CustomerID", Type: "number"}, {ID: "date", Column: "Date", Type: "time"}, {ID: "flag", Column: "Flag", Type: "boolean"}},
			PrimaryKeyIDs: []string{"id"}, Metrics: []MetricSpec{{ID: "count", Type: "count"}, {ID: "total", Type: "sum", AttributeID: "amount"}, {ID: "average", Type: "avg", AttributeID: "amount"}, {ID: "low", Type: "min", AttributeID: "amount"}, {ID: "high", Type: "max", AttributeID: "amount"}},
			Joins: []JoinSpec{{ID: "customer", ToObjectID: "customers", FromAttributeID: "customer", ToAttributeID: "id", Relationship: "many_to_one"}}},
		{ID: "customers", Name: "Customers", DatasourceID: "erp-main", Schema: "Sales", Table: "Customer", Dialect: "mysql", Attributes: []AttributeSpec{{ID: "id", Column: "ID", Type: "number"}, {ID: "name", Column: "Name", Type: "string"}}, PrimaryKeyIDs: []string{"id"}},
	}}
}
func built(t *testing.T, s SourceSpec) *Artifact {
	t.Helper()
	a, err := Build(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func cloneSpec(s SourceSpec) SourceSpec {
	data, _ := json.Marshal(s)
	var result SourceSpec
	_ = json.Unmarshal(data, &result)
	return result
}

func TestBuildDeterministicCanonicalAndStableReferences(t *testing.T) {
	spec := sample()
	before := cloneSpec(spec)
	first := built(t, spec)
	if !reflect.DeepEqual(before, spec) {
		t.Fatal("Build mutated caller")
	}
	canonical, err := first.CanonicalManifest()
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != hash(canonical) {
		t.Fatal("ID not canonical manifest hash")
	}
	if bytes.Contains(canonical, []byte("\n")) {
		t.Fatal("noncompact canonical manifest")
	}
	if first.Manifest.FormatVersion != 1 || first.Manifest.RuntimeVersion != "1.8.18" || first.Manifest.GeneratorVersion != "2" || first.Manifest.TenantID != 42 {
		t.Fatal("version/tenant contract")
	}
	reverse := cloneSpec(spec)
	sort.Slice(reverse.Objects, func(i, j int) bool { return reverse.Objects[i].ID > reverse.Objects[j].ID })
	for i := range reverse.Objects {
		o := &reverse.Objects[i]
		sort.Slice(o.Attributes, func(i, j int) bool { return o.Attributes[i].ID > o.Attributes[j].ID })
		sort.Slice(o.Metrics, func(i, j int) bool { return o.Metrics[i].ID > o.Metrics[j].ID })
	}
	second := built(t, reverse)
	if !reflect.DeepEqual(first, second) {
		t.Fatal("input ordering changed artifact")
	}
	if err := ValidateArtifact(first); err != nil {
		t.Fatal(err)
	}
	knownMembers := map[string]bool{}
	for _, m := range first.Manifest.Models {
		for _, d := range m.Dimensions {
			if knownMembers[d.Member] {
				t.Fatal("duplicate dimension")
			}
			knownMembers[d.Member] = true
		}
		for _, d := range m.Measures {
			if knownMembers[d.Member] {
				t.Fatal("duplicate member")
			}
			knownMembers[d.Member] = true
		}
	}
	for _, m := range first.Manifest.Models {
		if m.Grain.Kind != "primary_key" || !reflect.DeepEqual(m.Grain.AttributeIDs, []string{"id"}) {
			t.Fatal("grain mismatch")
		}
		var doc cubeDocument
		decoder := yaml.NewDecoder(bytes.NewReader(first.Files[m.File]))
		decoder.KnownFields(true)
		if err := decoder.Decode(&doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Cubes) != 1 {
			t.Fatal("wrong cube count")
		}
		c := doc.Cubes[0]
		if c.Public || c.Name != m.ModelName || c.DataSource != first.Manifest.Datasources[0].CubeName {
			t.Fatal("unsafe cube/binding")
		}
		primary := 0
		for _, d := range c.Dimensions {
			if d.Public {
				t.Fatal("public dimension")
			}
			if d.PrimaryKey {
				primary++
				if d.Name != dimensionName(m.ObjectID, "id") {
					t.Fatal("PK points at wrong stable ID")
				}
			}
		}
		if primary != 1 {
			t.Fatal("expected exactly one PK")
		}
		for _, measure := range c.Measures {
			if measure.Public {
				t.Fatal("public measure")
			}
			if measure.Type == "count" && measure.SQL != "" {
				t.Fatal("count SQL")
			}
		}
		for _, j := range m.Joins {
			if !knownMembers[j.FromMember] || !knownMembers[j.ToMember] || j.ToModelName != modelName(j.ToObjectID) {
				t.Fatal("unresolved join references")
			}
		}
	}
	if dimensionName("orders", "id") == dimensionName("customers", "id") || dimensionName("orders", "count") == measureName("orders", "count") {
		t.Fatal("member namespace collision")
	}
	renamed := cloneSpec(spec)
	renamed.Objects[0].Name = "${process.exit()}"
	changed := built(t, renamed)
	if changed.ID == first.ID {
		t.Fatal("source provenance omitted")
	}
	if !reflect.DeepEqual(changed.Files, first.Files) {
		t.Fatal("display name leaked into generated model")
	}
}

func TestGeneratedSQLAliasesFitPostgresAndRemainDistinct(t *testing.T) {
	s := sample()
	for i := range s.Objects {
		s.Objects[i].Dialect = "postgres"
	}
	a := built(t, s)
	aliases := map[string]bool{}
	labels := map[string]bool{}
	for _, mapping := range a.Manifest.Models {
		if len(mapping.ModelName) != 66 || mapping.File != mapping.ModelName+".yml" {
			t.Fatal("full-hash model/file identity changed")
		}
		if len(mapping.SQLAlias) != 22 || aliases[mapping.SQLAlias] {
			t.Fatal("cube SQL aliases must be short and artifact-unique")
		}
		aliases[mapping.SQLAlias] = true
		var doc cubeDocument
		if err := yaml.Unmarshal(a.Files[mapping.File], &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Cubes[0].SQLAlias != mapping.SQLAlias {
			t.Fatal("manifest/YAML alias mismatch")
		}
		for _, member := range append(append([]MemberMapping{}, mapping.Dimensions...), mapping.Measures...) {
			if len(member.Name) != 22 || member.Member != mapping.ModelName+"."+member.Name {
				t.Fatal("local member/full model reference contract")
			}
			// BaseQuery.aliasName uses sqlAlias + '__' + local member. Time
			// granularities add another suffix; include the longest shipped names.
			for _, granularity := range []string{"", "second", "minute", "hour", "day", "week", "month", "quarter", "year"} {
				label := mapping.SQLAlias + "__" + member.Name
				if granularity != "" {
					label += "_" + granularity
				}
				if len(label) > 63 {
					t.Fatalf("PostgreSQL would truncate %d-byte result label %q", len(label), label)
				}
				if labels[label] {
					t.Fatalf("colliding result label %q", label)
				}
				labels[label] = true
			}
		}
	}
	for _, binding := range a.Manifest.Datasources {
		if len(binding.CubeName) != 67 {
			t.Fatal("full-hash datasource identity changed")
		}
	}
	if len(labels) < 2 {
		t.Fatal("distinct output fields were not exercised")
	}
}

func TestGeneratedNameCollisionDetectionNeverOverwrites(t *testing.T) {
	// Deliberately feed collisions to the same registry used by Build. Finding
	// a real 80-bit SHA prefix collision is not a useful unit-test prerequisite.
	for _, namespace := range []string{"artifact cube aliases", "object dimension/measure members"} {
		t.Run(namespace, func(t *testing.T) {
			names := map[string]string{}
			if err := registerName(names, "o_01234567890123456789", "first"); err != nil {
				t.Fatal(err)
			}
			for _, owner := range []string{"second", "first"} {
				if err := registerName(names, "o_01234567890123456789", owner); err == nil {
					t.Fatal("accepted generated name collision")
				}
			}
			if names["o_01234567890123456789"] != "first" {
				t.Fatal("collision overwrote original owner")
			}
		})
	}
	// Namespace partitioning is explicit, not a global mutable registry.
	if err := registerName(map[string]string{}, "a_01234567890123456789", "different object"); err != nil {
		t.Fatal(err)
	}
}

func TestDialectQuotingAndExactIdentifiers(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		for _, schema := range []string{"", "Sales"} {
			t.Run(dialect+schema, func(t *testing.T) {
				s := sample()
				for i := range s.Objects {
					s.Objects[i].Dialect = dialect
					s.Objects[i].Schema = schema
				}
				a := built(t, s)
				var d cubeDocument
				_ = yaml.Unmarshal(a.Files[modelName("orders")+".yml"], &d)
				want := quote(dialect, "Order")
				if schema != "" {
					want = quote(dialect, schema) + "." + want
				}
				if d.Cubes[0].SQLTable != want {
					t.Fatalf("exact table changed: %q", d.Cubes[0].SQLTable)
				}
				if !strings.Contains(d.Cubes[0].Joins[0].SQL, "{CUBE}."+quote(dialect, "CustomerID")) || !strings.Contains(d.Cubes[0].Joins[0].SQL, "{"+modelName("customers")+"}."+quote(dialect, "ID")) {
					t.Fatal("incorrect quoted join")
				}
			})
		}
	}
}

func TestValidateRejectsInvalidGraphAndBounds(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*SourceSpec)
	}{
		{"zero tenant", func(s *SourceSpec) { s.TenantID = 0 }},
		{"no objects", func(s *SourceSpec) { s.Objects = nil }},
		{"too many objects", func(s *SourceSpec) { s.Objects = make([]ObjectSpec, MaxObjects+1) }},
		{"no bindings", func(s *SourceSpec) { s.Datasources = nil }},
		{"too many bindings", func(s *SourceSpec) { s.Datasources = make([]DatasourceSpec, MaxDatasources+1) }},
		{"duplicate binding", func(s *SourceSpec) { s.Datasources = append(s.Datasources, s.Datasources[0]) }},
		{"unused binding", func(s *SourceSpec) {
			s.Datasources = append(s.Datasources, DatasourceSpec{ID: "unused", TargetHash: strings.Repeat("b", 64)})
		}},
		{"unknown binding", func(s *SourceSpec) { s.Objects[0].DatasourceID = "missing" }},
		{"invalid target", func(s *SourceSpec) { s.Datasources[0].TargetHash = "not-sha256" }},
		{"uppercase target", func(s *SourceSpec) { s.Datasources[0].TargetHash = strings.Repeat("A", 64) }},
		{"duplicate object", func(s *SourceSpec) { s.Objects = append(s.Objects, s.Objects[0]) }},
		{"object ID too long", func(s *SourceSpec) { s.Objects[0].ID = strings.Repeat("x", MaxIDBytes+1) }},
		{"object name too long", func(s *SourceSpec) { s.Objects[0].Name = strings.Repeat("x", MaxNameBytes+1) }},
		{"object name control", func(s *SourceSpec) { s.Objects[0].Name = "a\nb" }},
		{"unknown dialect", func(s *SourceSpec) { s.Objects[0].Dialect = "sqlite" }},
		{"inconsistent dialect", func(s *SourceSpec) { s.Objects[0].Dialect = "postgres" }},
		{"missing PK", func(s *SourceSpec) { s.Objects[0].PrimaryKeyIDs = nil }},
		{"too many PK", func(s *SourceSpec) {
			ids := []string{}
			for i := 0; i <= MaxPrimaryKeyAttributes; i++ {
				id := "k" + string(rune('a'+i))
				ids = append(ids, id)
				s.Objects[0].Attributes = append(s.Objects[0].Attributes, AttributeSpec{ID: id, Column: "c" + string(rune('a'+i)), Type: "string"})
			}
			s.Objects[0].PrimaryKeyIDs = ids
		}},
		{"duplicate PK", func(s *SourceSpec) { s.Objects[0].PrimaryKeyIDs = []string{"id", "id"} }},
		{"unknown PK", func(s *SourceSpec) { s.Objects[0].PrimaryKeyIDs = []string{"unknown"} }},
		{"no attributes", func(s *SourceSpec) { s.Objects[0].Attributes = nil }},
		{"too many attrs", func(s *SourceSpec) { s.Objects[0].Attributes = make([]AttributeSpec, MaxAttributes+1) }},
		{"duplicate attr", func(s *SourceSpec) {
			s.Objects[0].Attributes = append(s.Objects[0].Attributes, s.Objects[0].Attributes[0])
		}},
		{"duplicate column", func(s *SourceSpec) { s.Objects[0].Attributes[1].Column = "ID" }},
		{"duplicate MySQL case-folded column", func(s *SourceSpec) { s.Objects[0].Attributes[1].Column = "id" }},
		{"invalid dimension type", func(s *SourceSpec) { s.Objects[0].Attributes[0].Type = "sql" }},
		{"too many metrics", func(s *SourceSpec) { s.Objects[0].Metrics = make([]MetricSpec, MaxMetrics+1) }},
		{"duplicate metric", func(s *SourceSpec) { s.Objects[0].Metrics = append(s.Objects[0].Metrics, s.Objects[0].Metrics[0]) }},
		{"unknown metric attr", func(s *SourceSpec) { s.Objects[0].Metrics[1].AttributeID = "missing" }},
		{"nonnumeric aggregate", func(s *SourceSpec) { s.Objects[0].Metrics[1].AttributeID = "date" }},
		{"count attribute", func(s *SourceSpec) { s.Objects[0].Metrics[0].AttributeID = "id" }},
		{"raw expression aggregate", func(s *SourceSpec) { s.Objects[0].Metrics[0].Type = "sum(1);" }},
		{"too many joins", func(s *SourceSpec) { s.Objects[0].Joins = make([]JoinSpec, MaxJoins+1) }},
		{"duplicate join", func(s *SourceSpec) { s.Objects[0].Joins = append(s.Objects[0].Joins, s.Objects[0].Joins[0]) }},
		{"parallel join", func(s *SourceSpec) {
			j := s.Objects[0].Joins[0]
			j.ID = "another"
			s.Objects[0].Joins = append(s.Objects[0].Joins, j)
		}},
		{"missing join target", func(s *SourceSpec) { s.Objects[0].Joins[0].ToObjectID = "missing" }},
		{"self join", func(s *SourceSpec) { s.Objects[0].Joins[0].ToObjectID = "orders" }},
		{"missing from attr", func(s *SourceSpec) { s.Objects[0].Joins[0].FromAttributeID = "missing" }},
		{"missing to attr", func(s *SourceSpec) { s.Objects[0].Joins[0].ToAttributeID = "missing" }},
		{"mismatched join types", func(s *SourceSpec) { s.Objects[0].Joins[0].ToAttributeID = "name" }},
		{"nonprimary target", func(s *SourceSpec) {
			s.Objects[1].Attributes = append(s.Objects[1].Attributes, AttributeSpec{ID: "other", Column: "Other", Type: "number"})
			s.Objects[0].Joins[0].ToAttributeID = "other"
		}},
		{"one to many not key", func(s *SourceSpec) { s.Objects[0].Joins[0].Relationship = "one_to_many" }},
		{"one to one not key", func(s *SourceSpec) { s.Objects[0].Joins[0].Relationship = "one_to_one" }},
		{"unknown relationship", func(s *SourceSpec) { s.Objects[0].Joins[0].Relationship = "many_to_many" }},
		{"cross datasource", func(s *SourceSpec) {
			s.Datasources = append(s.Datasources, DatasourceSpec{ID: "other", TargetHash: strings.Repeat("b", 64)})
			s.Objects[1].DatasourceID = "other"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := sample()
			tc.mutate(&s)
			if err := Validate(s); err == nil {
				t.Fatal("accepted invalid spec")
			}
			if a, err := Build(s); err == nil || a != nil {
				t.Fatal("Build accepted invalid spec")
			}
		})
	}
}

func TestHostileIdentifiersRejectedNotSanitized(t *testing.T) {
	hostile := []string{"", "two words", "a.b", "a/b", "../x", "a\\b", "x`", `x"`, "x'", "x;DROP_TABLE", "a--b", "a/*b*/", "${process.exit()}", "{CUBE}", "{{x}}", "a\n", "a\tb", "a\x00b", "\u202ex", "a\u200bb", strings.Repeat("a", MaxIdentifierBytes+1)}
	for _, value := range hostile {
		for _, field := range []string{"table", "schema", "column"} {
			if value == "" && field == "schema" {
				continue
			}
			t.Run(fmt.Sprintf("%s/%q", field, value), func(t *testing.T) {
				s := sample()
				switch field {
				case "table":
					s.Objects[0].Table = value
				case "schema":
					s.Objects[0].Schema = value
				case "column":
					s.Objects[0].Attributes[0].Column = value
				}
				if _, err := Build(s); err == nil {
					t.Fatal("accepted hostile identifier")
				}
			})
		}
	}
	for _, value := range []string{"../x", "${x}", "a b", "a\x00b", ""} {
		t.Run("id/"+value, func(t *testing.T) {
			s := sample()
			s.Objects[0].ID = value
			if err := Validate(s); err == nil {
				t.Fatal("unsafe ID")
			}
		})
	}
}

func TestValidRelationshipsAndBoundaryIdentifiers(t *testing.T) {
	for _, relationship := range []string{"many_to_one", "one_to_many", "one_to_one"} {
		t.Run(relationship, func(t *testing.T) {
			s := sample()
			s.Objects[0].Joins[0].Relationship = relationship
			s.Objects[0].Joins[0].FromAttributeID = "id"
			built(t, s)
		})
	}
	s := sample()
	s.Objects[0].Table = strings.Repeat("x", MaxIdentifierBytes)
	s.Objects[0].Name = strings.Repeat("x", MaxNameBytes)
	s.Objects[0].Metrics[0].ID = strings.Repeat("x", MaxIDBytes)
	built(t, s)
	for i := range s.Objects {
		s.Objects[i].Dialect = "postgres"
	}
	s.Objects[0].Table = strings.Repeat("x", 63)
	built(t, s)
	s.Objects[0].Table += "x"
	if _, err := Build(s); err == nil {
		t.Fatal("PostgreSQL would silently truncate 64-byte table")
	}
}

func TestMaximumCollectionBounds(t *testing.T) {
	s := sample()
	s.Objects[0].Joins = nil
	s.Objects = s.Objects[:1]
	base := s.Objects[0]
	base.Attributes = []AttributeSpec{{ID: "id", Column: "ID", Type: "number"}}
	base.Metrics = nil
	for i := 1; i < MaxAttributes; i++ {
		base.Attributes = append(base.Attributes, AttributeSpec{ID: fmt.Sprintf("attr%d", i), Column: fmt.Sprintf("Col%d", i), Type: "number"})
	}
	for i := 0; i < MaxMetrics; i++ {
		base.Metrics = append(base.Metrics, MetricSpec{ID: fmt.Sprintf("metric%d", i), Type: "sum", AttributeID: "id"})
	}
	s.Objects = []ObjectSpec{base}
	built(t, s)
	for i := 1; i < MaxObjects; i++ {
		o := sample().Objects[1]
		o.ID = fmt.Sprintf("object%d", i)
		s.Objects = append(s.Objects, o)
	}
	built(t, s)
	// Each datasource binding may be independently represented and used.
	s.Datasources = nil
	for i := range s.Objects {
		id := fmt.Sprintf("ds%d", i)
		s.Objects[i].DatasourceID = id
		s.Datasources = append(s.Datasources, DatasourceSpec{ID: id, TargetHash: strings.Repeat("a", 64)})
	}
	built(t, s)
}

func TestStrictSourceDecode(t *testing.T) {
	raw, _ := json.Marshal(sample())
	if _, err := DecodeSource(raw); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{
		"unknown":          bytes.Replace(raw, []byte(`"tenant_id":42`), []byte(`"tenant_id":42,"sql":"SELECT 1"`), 1),
		"duplicate":        bytes.Replace(raw, []byte(`"tenant_id":42`), []byte(`"tenant_id":42,"tenant_id":43`), 1),
		"case alias":       bytes.Replace(raw, []byte(`"tenant_id":42`), []byte(`"TENANT_ID":42`), 1),
		"nested unknown":   bytes.Replace(raw, []byte(`"column":"ID"`), []byte(`"column":"ID","sql":"x"`), 1),
		"nested duplicate": bytes.Replace(raw, []byte(`"column":"ID"`), []byte(`"column":"ID","column":"other"`), 1),
		"null scalar":      bytes.Replace(raw, []byte(`"schema":"Sales"`), []byte(`"schema":null`), 1),
		"invalid UTF8":     bytes.Replace(raw, []byte(`"name":"Orders"`), []byte{'"', 'n', 'a', 'm', 'e', '"', ':', '"', 0xff, '"'}, 1),
		"trailing":         append(append([]byte{}, raw...), []byte(` {}`)...),
		"negative tenant":  bytes.Replace(raw, []byte(`"tenant_id":42`), []byte(`"tenant_id":-1`), 1),
		"fraction tenant":  bytes.Replace(raw, []byte(`"tenant_id":42`), []byte(`"tenant_id":1.5`), 1),
		"overflow tenant":  bytes.Replace(raw, []byte(`"tenant_id":42`), []byte(`"tenant_id":18446744073709551616`), 1),
		"null":             []byte(`null`), "yaml": []byte("tenant_id: 42"), "empty": nil, "large": bytes.Repeat([]byte(" "), MaxSourceBytes+1),
		"deep": []byte(strings.Repeat("[", 40) + strings.Repeat("]", 40)),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeSource(input); err == nil {
				t.Fatal("accepted invalid JSON")
			}
		})
	}
	max := sample()
	max.TenantID = ^uint64(0)
	raw, _ = json.Marshal(max)
	if result, err := DecodeSource(raw); err != nil || result.TenantID != max.TenantID {
		t.Fatalf("lost uint64 tenant: %v", err)
	}
}

func TestValidateArtifactRejectsMutations(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Artifact)
	}{
		{"ID", func(a *Artifact) { a.ID = strings.Repeat("a", 64) }},
		{"runtime", func(a *Artifact) { a.Manifest.RuntimeVersion = "1.0" }},
		{"format", func(a *Artifact) { a.Manifest.FormatVersion = 2 }},
		{"generator", func(a *Artifact) { a.Manifest.GeneratorVersion = "1" }},
		{"SQL alias", func(a *Artifact) { a.Manifest.Models[0].SQLAlias = "other_alias" }},
		{"tenant", func(a *Artifact) { a.Manifest.TenantID++ }},
		{"binding", func(a *Artifact) { a.Manifest.Datasources[0].TargetHash = strings.Repeat("b", 64) }},
		{"model mapping", func(a *Artifact) { a.Manifest.Models[0].Dimensions[0].Member = "arbitrary.member" }},
		{"grain", func(a *Artifact) { a.Manifest.Models[0].Grain.Kind = "unknown" }},
		{"source order", func(a *Artifact) {
			a.Manifest.Source.Objects[0], a.Manifest.Source.Objects[1] = a.Manifest.Source.Objects[1], a.Manifest.Source.Objects[0]
		}},
		{"extra file", func(a *Artifact) { a.Files["evil.js"] = []byte("process.exit()") }},
		{"missing file", func(a *Artifact) { delete(a.Files, a.Manifest.Files[0].Path) }},
		{"file content", func(a *Artifact) { a.Files[a.Manifest.Files[0].Path] = []byte("cubes: []") }},
		{"path traversal", func(a *Artifact) { a.Manifest.Files[0].Path = "../outside" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := built(t, sample())
			tc.mutate(a)
			manifest, _ := a.CanonicalManifest()
			if tc.name != "ID" {
				a.ID = hash(manifest)
			}
			if err := ValidateArtifact(a); err == nil {
				t.Fatal("accepted tampered artifact")
			}
		})
	}
	if err := ValidateArtifact(nil); err == nil {
		t.Fatal("accepted nil")
	}
}

// A compound key is expressed as several primary_key dimensions. Cube ANDs them
// for row counting and deduplication, so the generator must mark every key
// column and record the whole grain in the manifest.
func TestCompoundPrimaryKeyGeneratesEveryKeyDimension(t *testing.T) {
	s := sample()
	s.Objects[0].Attributes = append(s.Objects[0].Attributes, AttributeSpec{ID: "tenant", Column: "Tenant", Type: "string"})
	s.Objects[0].PrimaryKeyIDs = []string{"id", "tenant"}

	artifact, err := Build(s)
	if err != nil {
		t.Fatalf("compound key must build: %v", err)
	}
	var grain []string
	for _, m := range artifact.Manifest.Models {
		if m.ObjectID == "orders" {
			grain = m.Grain.AttributeIDs
		}
	}
	if !reflect.DeepEqual(grain, []string{"id", "tenant"}) {
		t.Fatalf("grain mismatch: %v", grain)
	}
	for _, m := range artifact.Manifest.Models {
		if m.ObjectID != "orders" {
			continue
		}
		var doc cubeDocument
		if err := yaml.NewDecoder(bytes.NewReader(artifact.Files[m.File])).Decode(&doc); err != nil {
			t.Fatal(err)
		}
		marked := map[string]bool{}
		for _, d := range doc.Cubes[0].Dimensions {
			if d.PrimaryKey {
				marked[memberID(t, m, d.Name)] = true
			}
		}
		if len(marked) != 2 || !marked["id"] || !marked["tenant"] {
			t.Fatalf("every key column must carry primaryKey: %v", marked)
		}
	}
}

func memberID(t *testing.T, m ModelMapping, member string) string {
	t.Helper()
	for _, entry := range m.Dimensions {
		if entry.Name == member {
			return entry.ID
		}
	}
	t.Fatalf("unmapped generated member %q", member)
	return ""
}

// Cube join SQL is one column comparison, so a key-based join cannot name a
// compound endpoint. The rejection must name the single-column rule, not claim
// that compound keys are unsupported in general.
func TestCompoundKeyRejectedAsJoinEndpoint(t *testing.T) {
	s := sample()
	for i := range s.Objects {
		if s.Objects[i].ID == "customers" {
			s.Objects[i].Attributes = append(s.Objects[i].Attributes, AttributeSpec{ID: "region", Column: "Region", Type: "string"})
			s.Objects[i].PrimaryKeyIDs = []string{"id", "region"}
		}
	}
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "single-column primary key") {
		t.Fatalf("expected a single-column join rule, got %v", err)
	}
	// The same compound key is fine when nothing joins to it.
	s.Objects[0].Joins = nil
	if err := Validate(s); err != nil {
		t.Fatalf("compound key must be valid as a query root: %v", err)
	}
}

// Real ERP schemas use non-ASCII column and table names. Those are safe because
// the generator quotes them; only quoting/template metacharacters stay rejected.
func TestUnicodeIdentifiersAcceptedAndQuoted(t *testing.T) {
	s := sample()
	s.Objects[0].Schema = "销售"
	s.Objects[0].Table = "订单"
	s.Objects[0].Attributes[0].Column = "订单号"
	s.Objects[1].Table = "客户"
	s.Objects[1].Attributes[0].Column = "客户编号"
	s.Objects[0].Joins[0].FromAttributeID = "id"
	s.Objects[0].Joins[0].ToAttributeID = "id"
	artifact := built(t, s)
	joined := ""
	for _, content := range artifact.Files {
		joined += string(content)
	}
	for _, want := range []string{"`订单号`", "`销售`.`订单`", "`客户编号`", "`客户`"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("generated models must quote the exact identifier %s:\n%s", want, joined)
		}
	}
	// Length limits are byte-based and dialect-specific.
	s.Objects[0].Table = strings.Repeat("订", 22) // 66 bytes
	if _, err := Build(s); err == nil {
		t.Fatal("MySQL identifier longer than the byte limit must be rejected")
	}
}

func findMeasureName(t *testing.T, a *Artifact, objectID, metricID string) string {
	t.Helper()
	for _, m := range a.Manifest.Models {
		if m.ObjectID != objectID {
			continue
		}
		for _, measure := range m.Measures {
			if measure.ID == metricID {
				return measure.Name
			}
		}
	}
	t.Fatalf("measure %s/%s missing", objectID, metricID)
	return ""
}

func TestScopeBakesObjectWhereAndMetricFiltersIntoModel(t *testing.T) {
	spec := sample()
	spec.Objects[0].Where = []ScopeFilterSpec{{AttributeID: "flag", Operator: "equals", Values: []string{"posted"}}}
	spec.Objects[0].Metrics[1].Filters = []ScopeFilterSpec{{AttributeID: "customer", Operator: "equals", Values: []string{"42"}}}
	spec.Objects[0].Metrics[0].Filters = []ScopeFilterSpec{{AttributeID: "flag", Operator: "notEquals", Values: []string{"draft", "cancel"}}}
	artifact := built(t, spec)
	var orders *ModelMapping
	for i := range artifact.Manifest.Models {
		if artifact.Manifest.Models[i].ObjectID == "orders" {
			orders = &artifact.Manifest.Models[i]
		}
	}
	var doc cubeDocument
	if err := yaml.Unmarshal(artifact.Files[orders.File], &doc); err != nil {
		t.Fatal(err)
	}
	cube := doc.Cubes[0]
	if cube.SQLTable != "" {
		t.Fatalf("scoped cube must not emit sql_table, got %q", cube.SQLTable)
	}
	// MySQL dialect: backtick identifiers, SQL-escaped literals.
	if cube.SQL != "SELECT * FROM `Sales`.`Order` WHERE `Flag` = 'posted'" {
		t.Fatalf("object where SQL mismatch: %q", cube.SQL)
	}
	want := map[string]string{
		findMeasureName(t, artifact, "orders", "count"): "CASE WHEN {CUBE}.`Flag` NOT IN ('draft', 'cancel') THEN 1 END",
		findMeasureName(t, artifact, "orders", "total"): "CASE WHEN {CUBE}.`CustomerID` = '42' THEN {CUBE}.`Amount` END",
	}
	for _, measure := range cube.Measures {
		expect, scoped := want[measure.Name]
		if scoped && measure.SQL != expect {
			t.Fatalf("measure %s scope mismatch: got %q want %q", measure.Name, measure.SQL, expect)
		}
		if !scoped && measure.Type == "count" && measure.SQL != "" {
			t.Fatalf("unscoped count measure must stay sql-free, got %q", measure.SQL)
		}
	}
}

func TestScopelessArtifactOmitsScopeFieldsAndStaysStable(t *testing.T) {
	artifact := built(t, sample())
	canonical, err := artifact.CanonicalManifest()
	if err != nil {
		t.Fatal(err)
	}
	// A scope-less spec must build byte-identically to pre-scope generators, or
	// every stored publication would fail its integrity check after upgrade.
	if bytes.Contains(canonical, []byte(`"where"`)) || bytes.Contains(canonical, []byte(`"filters"`)) {
		t.Fatal("scope fields leaked into scope-less artifact manifest")
	}
}

func TestScopeLiteralEscaping(t *testing.T) {
	if got := escapeSQLLiteral("it's"); got != "'it''s'" {
		t.Fatalf("SQL literal escaping: %q", got)
	}
	// Cube compiles YAML values as f-strings: braces double, backslashes escape.
	if got := scopeLiteralSQL("{x}"); got != "'{{x}}'" {
		t.Fatalf("brace escaping: %q", got)
	}
	if got := scopeLiteralSQL(`a\b`); got != `'a\\b'` {
		t.Fatalf("backslash escaping: %q", got)
	}
}

func TestValidateRejectsInvalidScopes(t *testing.T) {
	base := sample()
	mutations := map[string]func(*SourceSpec){
		"unknown attribute": func(s *SourceSpec) {
			s.Objects[0].Where = []ScopeFilterSpec{{AttributeID: "nope", Operator: "equals", Values: []string{"x"}}}
		},
		"unknown operator": func(s *SourceSpec) {
			s.Objects[0].Where = []ScopeFilterSpec{{AttributeID: "flag", Operator: "contains", Values: []string{"x"}}}
		},
		"alias operator": func(s *SourceSpec) {
			s.Objects[0].Where = []ScopeFilterSpec{{AttributeID: "flag", Operator: "=", Values: []string{"x"}}}
		},
		"empty values": func(s *SourceSpec) {
			s.Objects[0].Where = []ScopeFilterSpec{{AttributeID: "flag", Operator: "equals", Values: nil}}
		},
		"multi comparison": func(s *SourceSpec) {
			s.Objects[0].Where = []ScopeFilterSpec{{AttributeID: "flag", Operator: "gt", Values: []string{"1", "2"}}}
		},
		"metric bad attr": func(s *SourceSpec) {
			s.Objects[0].Metrics[1].Filters = []ScopeFilterSpec{{AttributeID: "nope", Operator: "equals", Values: []string{"x"}}}
		},
		"metric bad op": func(s *SourceSpec) {
			s.Objects[0].Metrics[1].Filters = []ScopeFilterSpec{{AttributeID: "flag", Operator: "like", Values: []string{"x"}}}
		},
		"control character": func(s *SourceSpec) {
			s.Objects[0].Where = []ScopeFilterSpec{{AttributeID: "flag", Operator: "equals", Values: []string{"a\nb"}}}
		},
	}
	for name, mutate := range mutations {
		spec := cloneSpec(base)
		mutate(&spec)
		if err := Validate(spec); err == nil {
			t.Fatalf("%s: expected rejection", name)
		}
	}
}

func TestScopeNormalizationIsCanonical(t *testing.T) {
	spec := sample()
	spec.Objects[0].Where = []ScopeFilterSpec{
		{AttributeID: "flag", Operator: "equals", Values: []string{"posted"}},
		{AttributeID: "amount", Operator: "gt", Values: []string{"1"}},
	}
	spec.Objects[0].Metrics[1].Filters = []ScopeFilterSpec{
		{AttributeID: "customer", Operator: "equals", Values: []string{"2"}},
		{AttributeID: "customer", Operator: "equals", Values: []string{"1"}},
	}
	reverse := cloneSpec(spec)
	reverse.Objects[0].Where = []ScopeFilterSpec{spec.Objects[0].Where[1], spec.Objects[0].Where[0]}
	reverse.Objects[0].Metrics[1].Filters = []ScopeFilterSpec{spec.Objects[0].Metrics[1].Filters[1], spec.Objects[0].Metrics[1].Filters[0]}
	first, second := built(t, spec), built(t, reverse)
	if !reflect.DeepEqual(first, second) {
		t.Fatal("scope input ordering changed artifact")
	}
}
