package twinspec

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func validSpec() *Spec {
	return &Spec{
		SchemaVersion: SchemaVersion,
		Scene: Scene{
			ID: "scene-1", Name: "设备维保运行台",
			DomainID: "domain-1", DomainName: "设备维保域",
		},
		Layout: Layout{Type: "grid", Columns: 12, RowHeight: 64, Gap: 12, Density: "comfortable"},
		Sections: []Section{
			{
				ID: "kpi", Type: "kpi-grid", Title: "核心指标", Span: 12, Height: 2,
				Bindings: []Binding{
					{ID: "kpi-total", Kind: "metric", Ref: "metric:device_total", Limit: 500},
					{ID: "kpi-alarm", Kind: "metric", Ref: "metric:alarm_open", Limit: 500},
				},
			},
			{
				ID: "status", Type: "status-board", Title: "设备状态", Span: 8, Height: 4,
				Bindings: []Binding{
					{ID: "devices", Kind: "object_set", Object: "Device", LabelAttr: "name", StatusAttr: "status", Limit: 200},
				},
			},
			{
				ID: "topology", Type: "relation-topology", Title: "设备关系", Span: 8, Height: 4,
				Bindings: []Binding{
					{ID: "topo", Kind: "graph", RootObject: "Device", Relations: []string{"belongsTo", "connectedTo"}, Depth: 2, Limit: 300},
				},
			},
			{
				ID: "alarms", Type: "alarm-list", Title: "告警", Span: 4, Height: 4,
				Bindings: []Binding{
					{
						ID: "alarm-devices", Kind: "object_set", Object: "Device", LabelAttr: "name", StatusAttr: "status", Limit: 50,
						Filter: &Filter{Field: "status", Op: "in", Values: []any{"告警", "离线"}},
					},
				},
			},
			{
				ID: "trend", Type: "trend-chart", Title: "告警趋势", Span: 4, Height: 2,
				Bindings: []Binding{
					{ID: "trend-series", Kind: "metric_series", Ref: "metric:alarm_count", Window: "7d", Granularity: "day", Limit: 100},
				},
			},
		},
		Interactions: []Interaction{
			{ID: "open-device", Event: "select", Source: "status", Command: "open-object", Target: &InteractionTarget{Object: "Device", IDFrom: "selection"}},
			{ID: "ask-alarm", Event: "click", Source: "alarms", Command: "ask-ai", Prompt: "解释这条告警的根因"},
		},
		DataPolicies: DataPolicies{
			Refresh:           RefreshPolicy{Mode: "interval", IntervalSeconds: 30},
			MaxRowsPerSection: 500,
			Masking:           MaskingPolicy{Policy: "field-level", SmallCellSuppression: 5},
			StaleAfterSeconds: 120,
		},
		Permissions: Permissions{
			View:         ViewPermission{Mode: "domain_grant"},
			Interactions: InteractionPermissions{Drilldown: true, AskAI: true},
		},
		Renderer: RendererRef{Name: "twin-renderer", Version: "1.0.0"},
		Skills:   []SkillRef{{Name: "equipment-status", Version: "1.2.0", Role: "component"}},
		Theme:    Theme{DesignSystem: "industrial-dark"},
	}
}

func decodeValid(t *testing.T) *Spec {
	t.Helper()
	raw, err := json.Marshal(validSpec())
	require.NoError(t, err)
	spec, err := Decode(raw)
	require.NoError(t, err)
	return spec
}

func requireIssue(t *testing.T, err error, code string) {
	t.Helper()
	require.Error(t, err)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve)
	require.True(t, ve.Has(code), "want issue %q, got %v", code, ve.Issues)
}

func TestDecodeValid(t *testing.T) {
	spec := decodeValid(t)
	require.Equal(t, SchemaVersion, spec.SchemaVersion)
	require.Len(t, spec.Sections, 5)
	require.Equal(t, 12, spec.Layout.Columns)
	require.Equal(t, "twin-renderer", spec.Renderer.Name)
}

func TestDecodeAppliesDefaults(t *testing.T) {
	spec := &Spec{
		Scene: Scene{ID: "scene-1", Name: "默认值", DomainID: "domain-1"},
		Sections: []Section{
			{ID: "kpi", Type: "kpi-grid", Bindings: []Binding{
				{ID: "m", Kind: "metric", Ref: "metric:total"},
			}},
		},
	}
	Normalize(spec)
	require.Equal(t, "1.0", spec.SchemaVersion)
	require.Equal(t, "grid", spec.Layout.Type)
	require.Equal(t, 12, spec.Layout.Columns)
	require.Equal(t, 12, spec.Sections[0].Span)
	require.Equal(t, 2, spec.Sections[0].Height)
	require.Equal(t, 500, spec.Sections[0].Bindings[0].Limit)
	require.Equal(t, "interval", spec.DataPolicies.Refresh.Mode)
	require.Equal(t, 60, spec.DataPolicies.Refresh.IntervalSeconds)
	require.Equal(t, "domain_grant", spec.Permissions.View.Mode)
	require.Equal(t, "twin-renderer", spec.Renderer.Name)
	require.Equal(t, "industrial-light", spec.Theme.DesignSystem)
	require.NoError(t, Validate(spec))
}

func TestDecodeRejectsUnknownField(t *testing.T) {
	raw, err := json.Marshal(validSpec())
	require.NoError(t, err)
	raw = bytes.Replace(raw, []byte(`"schemaVersion"`), []byte(`"unknownField":true,"schemaVersion"`), 1)
	_, err = Decode(raw)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown field")
}

func TestDecodeLenientIgnoresUnknownField(t *testing.T) {
	raw, err := json.Marshal(validSpec())
	require.NoError(t, err)
	raw = bytes.Replace(raw, []byte(`"schemaVersion"`), []byte(`"unknownField":true,"schemaVersion"`), 1)
	spec, err := DecodeLenient(raw)
	require.NoError(t, err)
	require.Equal(t, SchemaVersion, spec.SchemaVersion)
}

func TestDecodeRejectsOversize(t *testing.T) {
	_, err := Decode(bytes.Repeat([]byte("a"), MaxSpecBytes+1))
	require.Error(t, err)
	require.Contains(t, err.Error(), "limit is")
}

func TestValidateDuplicateSection(t *testing.T) {
	spec := validSpec()
	spec.Sections = append(spec.Sections, spec.Sections[0])
	requireIssue(t, Validate(spec), "duplicate_id")
}

func TestValidateSectionRules(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Spec)
		code   string
	}{
		{
			name:   "kpi requires a metric",
			mutate: func(s *Spec) { s.Sections[0].Bindings = nil },
			code:   "missing_binding",
		},
		{
			name:   "status board requires statusAttr",
			mutate: func(s *Spec) { s.Sections[1].Bindings[0].StatusAttr = "" },
			code:   "missing_status_attr",
		},
		{
			name:   "status board requires labelAttr",
			mutate: func(s *Spec) { s.Sections[1].Bindings[0].LabelAttr = "" },
			code:   "missing_label_attr",
		},
		{
			name:   "alarm list requires statusAttr",
			mutate: func(s *Spec) { s.Sections[3].Bindings[0].StatusAttr = "" },
			code:   "missing_status_attr",
		},
		{
			name:   "alarm list requires labelAttr",
			mutate: func(s *Spec) { s.Sections[3].Bindings[0].LabelAttr = "" },
			code:   "missing_label_attr",
		},
		{
			name:   "trend requires a window",
			mutate: func(s *Spec) { s.Sections[4].Bindings[0].Window = "" },
			code:   "invalid_window",
		},
		{
			name:   "graph requires relations",
			mutate: func(s *Spec) { s.Sections[2].Bindings[0].Relations = nil },
			code:   "missing_relations",
		},
		{
			name:   "span cannot exceed columns",
			mutate: func(s *Spec) { s.Sections[0].Span = 13 },
			code:   "out_of_range",
		},
		{
			name:   "unknown section type",
			mutate: func(s *Spec) { s.Sections[0].Type = "three-d" },
			code:   "unsupported_section",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := validSpec()
			tc.mutate(spec)
			requireIssue(t, Validate(spec), tc.code)
		})
	}
}

func TestValidateInteraction(t *testing.T) {
	spec := validSpec()
	spec.Interactions = append(spec.Interactions,
		Interaction{ID: "empty-ask", Event: "click", Source: "alarms", Command: "ask-ai"},
		Interaction{ID: "bad-action", Event: "click", Source: "alarms", Command: "request-action", ActionID: "action-1"},
		Interaction{ID: "bad-source", Event: "click", Source: "missing", Command: "refresh"},
	)
	err := Validate(spec)
	requireIssue(t, err, "empty")
	requireIssue(t, err, "action_not_permitted")
	requireIssue(t, err, "unknown_section")
}

func TestValidateFilter(t *testing.T) {
	spec := validSpec()
	spec.Sections[3].Bindings[0].Filter = &Filter{Field: "status", Op: "in"}
	requireIssue(t, Validate(spec), "missing_values")

	spec = validSpec()
	spec.Sections[3].Bindings[0].Filter = &Filter{Field: "status", Op: "between"}
	requireIssue(t, Validate(spec), "missing_range")
}

func TestValidateCustomHTML(t *testing.T) {
	require.NoError(t, ValidateCustomHTML(`<div class="card">ok</div>`))
	require.Error(t, ValidateCustomHTML(`<script>alert(1)</script>`))
	require.Error(t, ValidateCustomHTML(`<div onclick="evil()">x</div>`))
	require.Error(t, ValidateCustomHTML(`<img src="https://evil.example/x.png">`))
	require.Error(t, ValidateCustomHTML(`<div style="background:url(//evil.example/x)">x</div>`))
	require.Error(t, ValidateCustomHTML(`<meta http-equiv="refresh" content="0;url=https://evil.example">`))
	require.Error(t, ValidateCustomHTML(`<a href="//evil.example">x</a>`))
	require.Error(t, ValidateCustomHTML(`<div>document.write('x')</div>`))
	require.NoError(t, ValidateCustomHTML(`<div style="background:url(data:image/png;base64,AAAA)">x</div>`))
}

func TestValidateLogo(t *testing.T) {
	spec := validSpec()
	spec.Theme.Brand = &Brand{Logo: "https://evil.example/logo.png", PrimaryColor: "#0ea5e9"}
	requireIssue(t, Validate(spec), "unsafe_asset")

	spec = validSpec()
	spec.Theme.Brand = &Brand{Logo: "data:image/png;base64,AAAA", PrimaryColor: "red"}
	requireIssue(t, Validate(spec), "invalid_value")
}

type fakeResolver struct {
	objects   map[string]bool
	attrs     map[string]bool
	relations map[string]bool
	metrics   map[string]bool
}

func (f *fakeResolver) HasObject(_ context.Context, _ uint64, _, object string) (bool, error) {
	return f.objects[object], nil
}

func (f *fakeResolver) HasAttribute(_ context.Context, _ uint64, _, object, attr string) (bool, error) {
	return f.attrs[object+"."+attr], nil
}

func (f *fakeResolver) HasRelation(_ context.Context, _ uint64, _, relation string) (bool, error) {
	return f.relations[relation], nil
}

func (f *fakeResolver) HasMetric(_ context.Context, _ uint64, _, metricRef string) (bool, error) {
	return f.metrics[metricRef], nil
}

func completeResolver() *fakeResolver {
	return &fakeResolver{
		objects:   map[string]bool{"Device": true},
		attrs:     map[string]bool{"Device.name": true, "Device.status": true},
		relations: map[string]bool{"belongsTo": true, "connectedTo": true},
		metrics:   map[string]bool{"metric:device_total": true, "metric:alarm_open": true, "metric:alarm_count": true},
	}
}

func TestValidateSemantic(t *testing.T) {
	spec := validSpec()
	require.NoError(t, ValidateSemantic(context.Background(), 1, spec, completeResolver()))

	spec = validSpec()
	spec.Sections[0].Bindings[0].Ref = "metric:missing"
	requireIssue(t, ValidateSemantic(context.Background(), 1, spec, completeResolver()), "unknown_metric")

	spec = validSpec()
	spec.Sections[1].Bindings[0].Object = "Ghost"
	requireIssue(t, ValidateSemantic(context.Background(), 1, spec, completeResolver()), "unknown_object")

	spec = validSpec()
	resolver := completeResolver()
	delete(resolver.attrs, "Device.status")
	requireIssue(t, ValidateSemantic(context.Background(), 1, spec, resolver), "unknown_attribute")

	spec = validSpec()
	resolver = completeResolver()
	delete(resolver.relations, "connectedTo")
	requireIssue(t, ValidateSemantic(context.Background(), 1, spec, resolver), "unknown_relation")
}

func TestValidateRejectsRawHTMLInSpecProps(t *testing.T) {
	spec := validSpec()
	spec.Sections[0].Props = map[string]any{"html": strings.Repeat("x", MaxPropsBytes+1)}
	requireIssue(t, Validate(spec), "too_large")
}
