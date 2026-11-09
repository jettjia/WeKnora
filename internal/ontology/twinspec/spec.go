// Package twinspec defines the declarative Scene Spec for the AI digital twin
// module.
//
// A Scene Spec is the source of truth for a twin scene: layout, sections,
// semantic bindings, interactions, data policies, permissions and renderer
// references. It contains no business data. The runtime resolves bindings
// against the ontology and injects a per-viewer snapshot when the scene is
// rendered.
//
// The package deliberately validates more than JSON Schema can express:
// section/binding compatibility, interaction targets, size limits, custom HTML
// safety and, through SemanticResolver, the existence of the ontology objects,
// attributes, relations and metrics the spec references.
package twinspec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// SchemaVersion is the only spec version this package understands.
	SchemaVersion = "1.0"

	// MaxSpecBytes bounds a serialized spec. A scene spec is configuration, not
	// data: anything larger is almost certainly an embedded dataset.
	MaxSpecBytes = 256 << 10 // 256 KiB

	MaxSections           = 24
	MaxBindingsPerSection = 20
	MaxInteractions       = 50
	MaxSkills             = 20
	MaxAttributes         = 50
	MaxFilterValues       = 50
	MaxThresholds         = 10
	MaxPropsBytes         = 32 << 10 // 32 KiB
	MaxCustomHTMLBytes    = 128 << 10
)

// Spec is the root of a scene definition.
type Spec struct {
	SchemaVersion string        `json:"schemaVersion"`
	Scene         Scene         `json:"scene"`
	Layout        Layout        `json:"layout"`
	Sections      []Section     `json:"sections"`
	Interactions  []Interaction `json:"interactions,omitempty"`
	DataPolicies  DataPolicies  `json:"dataPolicies"`
	Permissions   Permissions   `json:"permissions"`
	Renderer      RendererRef   `json:"renderer"`
	Skills        []SkillRef    `json:"skills,omitempty"`
	Theme         Theme         `json:"theme"`
	Metadata      Metadata      `json:"metadata,omitempty"`
}

// Scene carries the stable identity of the twin scene.
type Scene struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	DomainID    string   `json:"domainId"`
	DomainName  string   `json:"domainName,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

// Layout describes the canvas grid the renderer uses.
type Layout struct {
	Type       string      `json:"type"` // grid
	Columns    int         `json:"columns,omitempty"`
	RowHeight  int         `json:"rowHeight,omitempty"`
	Gap        int         `json:"gap,omitempty"`
	Density    string      `json:"density,omitempty"` // compact|comfortable|spacious
	Responsive *Responsive `json:"responsive,omitempty"`
}

// Responsive holds the supported viewport range.
type Responsive struct {
	MinWidth int `json:"minWidth,omitempty"`
	MaxWidth int `json:"maxWidth,omitempty"`
}

// Section is one visual block of the scene. A section declares what it is and
// which semantic bindings it needs; it never carries business data.
type Section struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Title    string         `json:"title,omitempty"`
	Span     int            `json:"span,omitempty"`
	Height   int            `json:"height,omitempty"`
	Order    int            `json:"order,omitempty"`
	Props    map[string]any `json:"props,omitempty"`
	Bindings []Binding      `json:"bindings,omitempty"`
	// HTML is only valid for the custom-html section type. It is an
	// experimental escape hatch and is rejected by the production renderer
	// policy unless explicitly enabled by an administrator.
	HTML string `json:"html,omitempty"`
}

// Binding maps a visual block to ontology metadata. Ref names use the
// `metric:<name>` form; object, attribute and relation names are machine names
// from the ontology, never SQL.
type Binding struct {
	ID          string      `json:"id"`
	Kind        string      `json:"kind"` // metric|metric_series|object_set|object_detail|graph|relation_list
	Ref         string      `json:"ref,omitempty"`
	Object      string      `json:"object,omitempty"`
	LabelAttr   string      `json:"labelAttr,omitempty"`
	StatusAttr  string      `json:"statusAttr,omitempty"`
	GroupBy     string      `json:"groupBy,omitempty"`
	Attributes  []string    `json:"attributes,omitempty"`
	RootObject  string      `json:"rootObject,omitempty"`
	Relations   []string    `json:"relations,omitempty"`
	Depth       int         `json:"depth,omitempty"`
	Window      string      `json:"window,omitempty"`
	Granularity string      `json:"granularity,omitempty"`
	Filter      *Filter     `json:"filter,omitempty"`
	Limit       int         `json:"limit,omitempty"`
	Format      *Format     `json:"format,omitempty"`
	Thresholds  []Threshold `json:"thresholds,omitempty"`
}

// Filter is a structured, parameterized filter. There is deliberately no
// expression or SQL field: the server translates it into a whitelisted query.
type Filter struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"` // eq|neq|in|not_in|contains|gt|gte|lt|lte|between
	Value  any      `json:"value,omitempty"`
	Values []any    `json:"values,omitempty"`
	Min    *float64 `json:"min,omitempty"`
	Max    *float64 `json:"max,omitempty"`
}

// Format describes how a scalar value is displayed.
type Format struct {
	Type      string `json:"type"` // number|percent|currency|duration|date|text
	Precision int    `json:"precision,omitempty"`
	Unit      string `json:"unit,omitempty"`
}

// Threshold maps a metric value range to a semantic tone.
type Threshold struct {
	Op    string  `json:"op"` // gt|gte|lt|lte|eq|neq
	Value float64 `json:"value"`
	Tone  string  `json:"tone"` // ok|warn|alarm|neutral
	Label string  `json:"label,omitempty"`
}

// Interaction maps a user event to a controlled command. The renderer never
// executes arbitrary script from the spec.
type Interaction struct {
	ID       string             `json:"id"`
	Event    string             `json:"event"`   // select|click|hover|load
	Source   string             `json:"source"`  // section id
	Command  string             `json:"command"` // open-object|filter|drilldown|ask-ai|switch-scene|refresh|open-sandbox|request-action
	Target   *InteractionTarget `json:"target,omitempty"`
	Prompt   string             `json:"prompt,omitempty"`
	ActionID string             `json:"actionId,omitempty"`
	SceneID  string             `json:"sceneId,omitempty"`
}

// InteractionTarget identifies the object a command acts on.
type InteractionTarget struct {
	Object  string `json:"object,omitempty"`
	IDFrom  string `json:"idFrom,omitempty"` // selection|binding|field
	Field   string `json:"field,omitempty"`
	Section string `json:"section,omitempty"`
}

// DataPolicies controls refresh, row limits, masking and staleness.
type DataPolicies struct {
	Refresh           RefreshPolicy `json:"refresh"`
	MaxRowsPerSection int           `json:"maxRowsPerSection,omitempty"`
	Masking           MaskingPolicy `json:"masking,omitempty"`
	StaleAfterSeconds int           `json:"staleAfterSeconds,omitempty"`
}

// RefreshPolicy controls how the runtime refreshes data without re-generating
// the scene.
type RefreshPolicy struct {
	Mode            string `json:"mode"` // manual|interval
	IntervalSeconds int    `json:"intervalSeconds,omitempty"`
}

// MaskingPolicy describes server-side masking and aggregation suppression.
type MaskingPolicy struct {
	Policy               string `json:"policy,omitempty"` // field-level|none
	SmallCellSuppression int    `json:"smallCellSuppression,omitempty"`
}

// Permissions describes the scene's visibility and allowed interactions. The
// server still re-checks every request; these are declarations, not grants.
type Permissions struct {
	View         ViewPermission         `json:"view"`
	Interactions InteractionPermissions `json:"interactions,omitempty"`
}

// ViewPermission is domain_grant|scene_acl|public_link.
type ViewPermission struct {
	Mode string `json:"mode"`
}

// InteractionPermissions lists interactivity that must also be authorized at
// the API layer.
type InteractionPermissions struct {
	Drilldown bool     `json:"drilldown,omitempty"`
	AskAI     bool     `json:"askAi,omitempty"`
	Actions   []string `json:"actions,omitempty"`
}

// RendererRef pins the renderer that must be used for this spec.
type RendererRef struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// SkillRef records the WeKnora skills used to author the scene. The runtime
// does not execute them; they are provenance and compatibility metadata.
type SkillRef struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Role    string `json:"role,omitempty"` // component|analysis|data|action
}

// Theme selects a design system and optional tenant branding.
type Theme struct {
	DesignSystem string `json:"designSystem,omitempty"`
	Brand        *Brand `json:"brand,omitempty"`
}

// Brand is limited to safe, inline assets. External logos are not allowed.
type Brand struct {
	Logo         string `json:"logo,omitempty"` // data:image/(png|jpeg|webp);base64,...
	PrimaryColor string `json:"primaryColor,omitempty"`
}

// Metadata records authoring provenance. Runtime provenance lives on the scene
// version, not in the spec.
type Metadata struct {
	CreatedBy string         `json:"createdBy,omitempty"`
	CreatedAt string         `json:"createdAt,omitempty"`
	Generator *GeneratorInfo `json:"generator,omitempty"`
	Notes     string         `json:"notes,omitempty"`
}

// GeneratorInfo identifies the agent/model that produced the spec.
type GeneratorInfo struct {
	AgentID        string `json:"agentId,omitempty"`
	ModelID        string `json:"modelId,omitempty"`
	PromptTemplate string `json:"promptTemplate,omitempty"`
}

// Issue is one validation finding. Path uses JSON Pointer-ish notation so the
// UI can point at the offending field.
type Issue struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ValidationError is returned when a spec violates the contract.
type ValidationError struct {
	Issues []Issue `json:"issues"`
}

func (e *ValidationError) Error() string {
	if e == nil || len(e.Issues) == 0 {
		return "scene spec validation failed"
	}
	parts := make([]string, 0, len(e.Issues))
	for _, issue := range e.Issues {
		if issue.Path == "" {
			parts = append(parts, issue.Code+": "+issue.Message)
			continue
		}
		parts = append(parts, issue.Path+": "+issue.Message)
	}
	return "scene spec validation failed: " + strings.Join(parts, "; ")
}

// Has reports whether any issue uses code.
func (e *ValidationError) Has(code string) bool {
	if e == nil {
		return false
	}
	for _, issue := range e.Issues {
		if issue.Code == code {
			return true
		}
	}
	return false
}

// Decode parses, normalizes and validates a spec. Unknown top-level and
// section fields are rejected so a typo cannot silently drop configuration.
func Decode(data []byte) (*Spec, error) {
	if len(data) == 0 {
		return nil, errors.New("scene spec is empty")
	}
	if len(data) > MaxSpecBytes {
		return nil, fmt.Errorf("scene spec is %d bytes; limit is %d", len(data), MaxSpecBytes)
	}
	if !utf8.Valid(data) {
		return nil, errors.New("scene spec is not valid UTF-8")
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var spec Spec
	if err := dec.Decode(&spec); err != nil {
		return nil, fmt.Errorf("decode scene spec: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("scene spec contains more than one JSON value")
		}
		return nil, fmt.Errorf("decode scene spec trailing data: %w", err)
	}
	Normalize(&spec)
	if err := Validate(&spec); err != nil {
		return nil, err
	}
	return &spec, nil
}

// DecodeLenient parses, normalizes and validates a spec while ignoring unknown
// fields. Adopters use it for model-authored artifacts: an extra annotation
// must not make an otherwise valid scene unadoptable, but every known field is
// still checked. Authoring tools should use Decode to catch typos.
func DecodeLenient(data []byte) (*Spec, error) {
	if len(data) == 0 {
		return nil, errors.New("scene spec is empty")
	}
	if len(data) > MaxSpecBytes {
		return nil, fmt.Errorf("scene spec is %d bytes; limit is %d", len(data), MaxSpecBytes)
	}
	if !utf8.Valid(data) {
		return nil, errors.New("scene spec is not valid UTF-8")
	}
	var spec Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		return nil, fmt.Errorf("decode scene spec: %w", err)
	}
	Normalize(&spec)
	if err := Validate(&spec); err != nil {
		return nil, err
	}
	return &spec, nil
}

// Normalize applies safe defaults. It is idempotent and never invents semantic
// content: it only fills presentation and policy defaults.
func Normalize(s *Spec) {
	if s == nil {
		return
	}
	if s.SchemaVersion == "" {
		s.SchemaVersion = SchemaVersion
	}
	if s.Layout.Type == "" {
		s.Layout.Type = "grid"
	}
	if s.Layout.Columns == 0 {
		s.Layout.Columns = 12
	}
	if s.Layout.RowHeight == 0 {
		s.Layout.RowHeight = 64
	}
	if s.Layout.Gap == 0 {
		s.Layout.Gap = 12
	}
	if s.Layout.Density == "" {
		s.Layout.Density = "comfortable"
	}
	if s.DataPolicies.Refresh.Mode == "" {
		s.DataPolicies.Refresh.Mode = "interval"
	}
	if s.DataPolicies.Refresh.Mode == "interval" && s.DataPolicies.Refresh.IntervalSeconds == 0 {
		s.DataPolicies.Refresh.IntervalSeconds = 60
	}
	if s.DataPolicies.MaxRowsPerSection == 0 {
		s.DataPolicies.MaxRowsPerSection = 500
	}
	if s.DataPolicies.Masking.Policy == "" {
		s.DataPolicies.Masking.Policy = "field-level"
	}
	if s.DataPolicies.Masking.SmallCellSuppression == 0 {
		s.DataPolicies.Masking.SmallCellSuppression = 5
	}
	if s.DataPolicies.StaleAfterSeconds == 0 {
		s.DataPolicies.StaleAfterSeconds = 120
	}
	if s.Permissions.View.Mode == "" {
		s.Permissions.View.Mode = "domain_grant"
	}
	if s.Renderer.Name == "" {
		s.Renderer.Name = "twin-renderer"
	}
	if s.Renderer.Version == "" {
		s.Renderer.Version = "1.0.0"
	}
	if s.Theme.DesignSystem == "" {
		// Default to the light design system so new scenes match WeKnora's
		// default appearance. Authors may still opt into industrial-dark.
		s.Theme.DesignSystem = "industrial-light"
	}
	for i := range s.Sections {
		if s.Sections[i].Span == 0 {
			s.Sections[i].Span = s.Layout.Columns
		}
		if s.Sections[i].Height == 0 {
			s.Sections[i].Height = 2
		}
		for j := range s.Sections[i].Bindings {
			if s.Sections[i].Bindings[j].Limit == 0 {
				s.Sections[i].Bindings[j].Limit = s.DataPolicies.MaxRowsPerSection
			}
			if s.Sections[i].Bindings[j].Depth == 0 {
				s.Sections[i].Bindings[j].Depth = 2
			}
		}
	}
}

// sectionRule describes the binding shape a section type requires.
type sectionRule struct {
	requiredKind string
	minBindings  int
	maxBindings  int
}

var sectionRules = map[string]sectionRule{
	"kpi-grid":           {requiredKind: "metric", minBindings: 1},
	"status-board":       {requiredKind: "object_set", minBindings: 1, maxBindings: 1},
	"relation-topology":  {requiredKind: "graph", minBindings: 1, maxBindings: 1},
	"alarm-list":         {requiredKind: "object_set", minBindings: 1, maxBindings: 1},
	"instance-table":     {requiredKind: "object_set", minBindings: 1, maxBindings: 1},
	"trend-chart":        {requiredKind: "metric_series", minBindings: 1, maxBindings: 1},
	"distribution-chart": {requiredKind: "object_set", minBindings: 1, maxBindings: 1},
	"text-note":          {minBindings: 0, maxBindings: 0},
	"custom-html":        {minBindings: 0, maxBindings: 0},
}

var allowedBindingKinds = map[string]bool{
	"metric":        true,
	"metric_series": true,
	"object_set":    true,
	"object_detail": true,
	"graph":         true,
	"relation_list": true,
}

var allowedInteractionCommands = map[string]bool{
	"open-object":    true,
	"filter":         true,
	"drilldown":      true,
	"ask-ai":         true,
	"switch-scene":   true,
	"refresh":        true,
	"open-sandbox":   true,
	"request-action": true,
}

var allowedInteractionEvents = map[string]bool{
	"select": true,
	"click":  true,
	"hover":  true,
	"load":   true,
}

var allowedFilterOps = map[string]bool{
	"eq": true, "neq": true, "in": true, "not_in": true, "contains": true,
	"gt": true, "gte": true, "lt": true, "lte": true, "between": true,
}

var allowedThresholdOps = map[string]bool{
	"gt": true, "gte": true, "lt": true, "lte": true, "eq": true, "neq": true,
}

var allowedTones = map[string]bool{
	"ok": true, "warn": true, "alarm": true, "neutral": true,
}

var allowedFormatTypes = map[string]bool{
	"number": true, "percent": true, "currency": true, "duration": true, "date": true, "text": true,
}

var allowedDensities = map[string]bool{
	"compact": true, "comfortable": true, "spacious": true,
}

var allowedViewModes = map[string]bool{
	"domain_grant": true, "scene_acl": true, "public_link": true,
}

var allowedSkillRoles = map[string]bool{
	"component": true, "analysis": true, "data": true, "action": true,
}

var allowedDesignSystems = map[string]bool{
	"industrial-dark": true, "industrial-light": true, "neutral-dark": true, "neutral-light": true,
}

var (
	idRe           = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
	nameRe         = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}_.-]{0,127}$`)
	metricRefRe    = regexp.MustCompile(`^metric:[\p{L}\p{N}_.-]{1,128}$`)
	windowRe       = regexp.MustCompile(`^[1-9][0-9]*[smhdw]$`)
	versionRe      = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,3}([-+][A-Za-z0-9.-]+)?$`)
	colorRe        = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	eventHandlerRe = regexp.MustCompile(`\son[a-z]+\s*=`)
)

// Validate performs structural and safety validation. It does not check that
// the referenced ontology objects exist; call ValidateSemantic for that.
func Validate(s *Spec) error {
	if s == nil {
		return &ValidationError{Issues: []Issue{{Code: "nil_spec", Message: "scene spec is nil"}}}
	}
	var issues []Issue
	add := func(path, code, msg string) {
		issues = append(issues, Issue{Path: path, Code: code, Message: msg})
	}

	if s.SchemaVersion != SchemaVersion {
		add("schemaVersion", "unsupported_schema", fmt.Sprintf("want %q, got %q", SchemaVersion, s.SchemaVersion))
	}
	if !idRe.MatchString(s.Scene.ID) {
		add("scene.id", "invalid_id", "must start with a letter or digit and contain only letters, digits, _ . : -")
	}
	if strings.TrimSpace(s.Scene.Name) == "" || utf8.RuneCountInString(s.Scene.Name) > 120 {
		add("scene.name", "invalid_name", "must be 1-120 characters")
	}
	if !idRe.MatchString(s.Scene.DomainID) {
		add("scene.domainId", "invalid_id", "must be a valid domain id")
	}
	if len(s.Scene.Tags) > 20 {
		add("scene.tags", "too_many", "at most 20 tags")
	}

	if s.Layout.Type != "grid" {
		add("layout.type", "unsupported_layout", "v1 supports grid only")
	}
	if s.Layout.Columns < 1 || s.Layout.Columns > 24 {
		add("layout.columns", "out_of_range", "must be between 1 and 24")
	}
	if s.Layout.RowHeight < 16 || s.Layout.RowHeight > 256 {
		add("layout.rowHeight", "out_of_range", "must be between 16 and 256")
	}
	if s.Layout.Gap < 0 || s.Layout.Gap > 64 {
		add("layout.gap", "out_of_range", "must be between 0 and 64")
	}
	if !allowedDensities[s.Layout.Density] {
		add("layout.density", "invalid_value", "must be compact, comfortable or spacious")
	}

	if len(s.Sections) == 0 {
		add("sections", "empty", "at least one section is required")
	}
	if len(s.Sections) > MaxSections {
		add("sections", "too_many", fmt.Sprintf("at most %d sections", MaxSections))
	}
	sectionIDs := make(map[string]bool, len(s.Sections))
	for i, sec := range s.Sections {
		path := fmt.Sprintf("sections[%d]", i)
		if !idRe.MatchString(sec.ID) {
			add(path+".id", "invalid_id", "section id is invalid")
		} else if sectionIDs[sec.ID] {
			add(path+".id", "duplicate_id", "section id is duplicated")
		} else {
			sectionIDs[sec.ID] = true
		}
		rule, ok := sectionRules[sec.Type]
		if !ok {
			add(path+".type", "unsupported_section", "unsupported section type "+sec.Type)
			continue
		}
		if sec.Span < 1 || sec.Span > s.Layout.Columns {
			add(path+".span", "out_of_range", fmt.Sprintf("must be between 1 and %d", s.Layout.Columns))
		}
		if sec.Height < 1 || sec.Height > 24 {
			add(path+".height", "out_of_range", "must be between 1 and 24")
		}
		if len(sec.Bindings) < rule.minBindings {
			add(path+".bindings", "missing_binding", fmt.Sprintf("%s requires at least %d %s binding(s)", sec.Type, rule.minBindings, rule.requiredKind))
		}
		if rule.maxBindings > 0 && len(sec.Bindings) > rule.maxBindings {
			add(path+".bindings", "too_many", fmt.Sprintf("%s allows at most %d binding(s)", sec.Type, rule.maxBindings))
		}
		if len(sec.Bindings) > MaxBindingsPerSection {
			add(path+".bindings", "too_many", fmt.Sprintf("at most %d bindings per section", MaxBindingsPerSection))
		}
		if props, err := json.Marshal(sec.Props); err == nil && len(props) > MaxPropsBytes {
			add(path+".props", "too_large", fmt.Sprintf("props exceed %d bytes", MaxPropsBytes))
		}
		switch sec.Type {
		case "custom-html":
			if strings.TrimSpace(sec.HTML) == "" {
				add(path+".html", "missing_html", "custom-html requires inline HTML")
			} else if len(sec.HTML) > MaxCustomHTMLBytes {
				add(path+".html", "too_large", fmt.Sprintf("custom HTML exceeds %d bytes", MaxCustomHTMLBytes))
			} else if err := ValidateCustomHTML(sec.HTML); err != nil {
				add(path+".html", "unsafe_html", err.Error())
			}
		case "text-note":
			if text, _ := sec.Props["text"].(string); strings.TrimSpace(text) == "" {
				add(path+".props.text", "missing_text", "text-note requires props.text")
			}
		}
		bindingIDs := make(map[string]bool, len(sec.Bindings))
		for j := range sec.Bindings {
			bpath := fmt.Sprintf("%s.bindings[%d]", path, j)
			b := &sec.Bindings[j]
			if !idRe.MatchString(b.ID) {
				add(bpath+".id", "invalid_id", "binding id is invalid")
			} else if bindingIDs[b.ID] {
				add(bpath+".id", "duplicate_id", "binding id is duplicated in this section")
			} else {
				bindingIDs[b.ID] = true
			}
			validateBinding(add, bpath, b, s.DataPolicies.MaxRowsPerSection)
		}
		if rule.requiredKind != "" && !hasBindingKind(sec.Bindings, rule.requiredKind) {
			add(path+".bindings", "missing_binding", fmt.Sprintf("%s requires a %s binding", sec.Type, rule.requiredKind))
		}
		if sec.Type == "status-board" {
			for _, b := range sec.Bindings {
				if b.Kind != "object_set" {
					continue
				}
				if strings.TrimSpace(b.StatusAttr) == "" {
					add(path+".bindings", "missing_status_attr", "status-board requires statusAttr")
				}
				if strings.TrimSpace(b.LabelAttr) == "" {
					add(path+".bindings", "missing_label_attr", "status-board requires labelAttr")
				}
			}
		}
		if sec.Type == "alarm-list" {
			for _, b := range sec.Bindings {
				if b.Kind != "object_set" {
					continue
				}
				if strings.TrimSpace(b.StatusAttr) == "" {
					add(path+".bindings", "missing_status_attr", "alarm-list requires statusAttr")
				}
				if strings.TrimSpace(b.LabelAttr) == "" {
					add(path+".bindings", "missing_label_attr", "alarm-list requires labelAttr")
				}
			}
		}
		if sec.Type == "distribution-chart" {
			for _, b := range sec.Bindings {
				if b.Kind == "object_set" && strings.TrimSpace(b.GroupBy) == "" {
					add(path+".bindings", "missing_group_by", "distribution-chart requires groupBy")
				}
			}
		}
		if sec.Type == "relation-topology" {
			for _, b := range sec.Bindings {
				if b.Kind == "graph" && (strings.TrimSpace(b.RootObject) == "" || len(b.Relations) == 0) {
					add(path+".bindings", "missing_graph_root", "relation-topology requires rootObject and at least one relation")
				}
			}
		}
	}

	if len(s.Interactions) > MaxInteractions {
		add("interactions", "too_many", fmt.Sprintf("at most %d interactions", MaxInteractions))
	}
	interactionIDs := make(map[string]bool, len(s.Interactions))
	for i, in := range s.Interactions {
		path := fmt.Sprintf("interactions[%d]", i)
		if !idRe.MatchString(in.ID) {
			add(path+".id", "invalid_id", "interaction id is invalid")
		} else if interactionIDs[in.ID] {
			add(path+".id", "duplicate_id", "interaction id is duplicated")
		} else {
			interactionIDs[in.ID] = true
		}
		if !allowedInteractionEvents[in.Event] {
			add(path+".event", "invalid_value", "unsupported event "+in.Event)
		}
		if in.Source != "" && !sectionIDs[in.Source] {
			add(path+".source", "unknown_section", "source section does not exist")
		}
		if !allowedInteractionCommands[in.Command] {
			add(path+".command", "invalid_value", "unsupported command "+in.Command)
			continue
		}
		switch in.Command {
		case "open-object":
			if in.Target == nil || !nameRe.MatchString(in.Target.Object) {
				add(path+".target.object", "missing_target", "open-object requires target.object")
			}
		case "ask-ai":
			if strings.TrimSpace(in.Prompt) == "" {
				add(path+".prompt", "empty", "ask-ai requires a prompt")
			}
		case "switch-scene":
			if !idRe.MatchString(in.SceneID) {
				add(path+".sceneId", "invalid_id", "switch-scene requires a sceneId")
			}
		case "request-action":
			if !idRe.MatchString(in.ActionID) {
				add(path+".actionId", "invalid_id", "request-action requires an actionId")
			}
			if !containsString(s.Permissions.Interactions.Actions, in.ActionID) {
				add(path+".actionId", "action_not_permitted", "actionId must be listed in permissions.interactions.actions")
			}
		}
	}

	if s.DataPolicies.Refresh.Mode != "manual" && s.DataPolicies.Refresh.Mode != "interval" {
		add("dataPolicies.refresh.mode", "invalid_value", "must be manual or interval")
	}
	if s.DataPolicies.Refresh.Mode == "interval" {
		if s.DataPolicies.Refresh.IntervalSeconds < 5 || s.DataPolicies.Refresh.IntervalSeconds > 3600 {
			add("dataPolicies.refresh.intervalSeconds", "out_of_range", "must be between 5 and 3600 seconds")
		}
	}
	if s.DataPolicies.MaxRowsPerSection < 1 || s.DataPolicies.MaxRowsPerSection > 5000 {
		add("dataPolicies.maxRowsPerSection", "out_of_range", "must be between 1 and 5000")
	}
	if s.DataPolicies.Masking.Policy != "field-level" && s.DataPolicies.Masking.Policy != "none" {
		add("dataPolicies.masking.policy", "invalid_value", "must be field-level or none")
	}
	if s.DataPolicies.Masking.SmallCellSuppression < 0 || s.DataPolicies.Masking.SmallCellSuppression > 100 {
		add("dataPolicies.masking.smallCellSuppression", "out_of_range", "must be between 0 and 100")
	}
	if s.DataPolicies.StaleAfterSeconds < 0 || s.DataPolicies.StaleAfterSeconds > 86400 {
		add("dataPolicies.staleAfterSeconds", "out_of_range", "must be between 0 and 86400 seconds")
	}
	if s.DataPolicies.StaleAfterSeconds > 0 && s.DataPolicies.Refresh.Mode == "interval" {
		if s.DataPolicies.StaleAfterSeconds < s.DataPolicies.Refresh.IntervalSeconds {
			add("dataPolicies.staleAfterSeconds", "invalid_value", "must be greater than or equal to the refresh interval")
		}
	}

	if !allowedViewModes[s.Permissions.View.Mode] {
		add("permissions.view.mode", "invalid_value", "must be domain_grant, scene_acl or public_link")
	}
	if len(s.Permissions.Interactions.Actions) > 20 {
		add("permissions.interactions.actions", "too_many", "at most 20 actions")
	}
	for i, id := range s.Permissions.Interactions.Actions {
		if !idRe.MatchString(id) {
			add(fmt.Sprintf("permissions.interactions.actions[%d]", i), "invalid_id", "action id is invalid")
		}
	}

	if s.Renderer.Name == "" || !nameRe.MatchString(s.Renderer.Name) {
		add("renderer.name", "invalid_value", "renderer name is invalid")
	}
	if !versionRe.MatchString(s.Renderer.Version) {
		add("renderer.version", "invalid_value", "renderer version must look like 1.0.0")
	}

	if len(s.Skills) > MaxSkills {
		add("skills", "too_many", fmt.Sprintf("at most %d skills", MaxSkills))
	}
	skillNames := make(map[string]bool, len(s.Skills))
	for i, sk := range s.Skills {
		path := fmt.Sprintf("skills[%d]", i)
		if !nameRe.MatchString(sk.Name) {
			add(path+".name", "invalid_value", "skill name is invalid")
		} else if skillNames[sk.Name] {
			add(path+".name", "duplicate_id", "skill name is duplicated")
		} else {
			skillNames[sk.Name] = true
		}
		if sk.Version != "" && !versionRe.MatchString(sk.Version) {
			add(path+".version", "invalid_value", "skill version must look like 1.0.0")
		}
		if sk.Role != "" && !allowedSkillRoles[sk.Role] {
			add(path+".role", "invalid_value", "must be component, analysis, data or action")
		}
	}

	if s.Theme.DesignSystem != "" && !allowedDesignSystems[s.Theme.DesignSystem] {
		add("theme.designSystem", "invalid_value", "unsupported design system")
	}
	if s.Theme.Brand != nil {
		if s.Theme.Brand.PrimaryColor != "" && !colorRe.MatchString(s.Theme.Brand.PrimaryColor) {
			add("theme.brand.primaryColor", "invalid_value", "must be a hex color")
		}
		if s.Theme.Brand.Logo != "" {
			if err := validateLogo(s.Theme.Brand.Logo); err != nil {
				add("theme.brand.logo", "unsafe_asset", err.Error())
			}
		}
	}

	if s.Metadata.CreatedAt != "" {
		if _, err := time.Parse(time.RFC3339, s.Metadata.CreatedAt); err != nil {
			add("metadata.createdAt", "invalid_time", "must be RFC3339")
		}
	}

	if raw, err := json.Marshal(s); err == nil && len(raw) > MaxSpecBytes {
		add("", "too_large", fmt.Sprintf("serialized spec exceeds %d bytes", MaxSpecBytes))
	}

	if len(issues) > 0 {
		return &ValidationError{Issues: issues}
	}
	return nil
}

func validateBinding(add func(path, code, msg string), path string, b *Binding, maxRows int) {
	if !allowedBindingKinds[b.Kind] {
		add(path+".kind", "invalid_value", "unsupported binding kind "+b.Kind)
		return
	}
	switch b.Kind {
	case "metric", "metric_series":
		if !metricRefRe.MatchString(b.Ref) {
			add(path+".ref", "invalid_metric_ref", "metric bindings require ref of the form metric:<name>")
		}
		if b.Kind == "metric_series" {
			if !windowRe.MatchString(b.Window) {
				add(path+".window", "invalid_window", "metric_series requires a window such as 7d or 24h")
			}
			if b.Granularity != "" && b.Granularity != "hour" && b.Granularity != "day" && b.Granularity != "week" && b.Granularity != "month" {
				add(path+".granularity", "invalid_value", "must be hour, day, week or month")
			}
		}
	case "object_set", "object_detail", "relation_list":
		if !nameRe.MatchString(b.Object) {
			add(path+".object", "invalid_object", "binding requires a valid object name")
		}
		if b.Kind == "relation_list" && len(b.Relations) == 0 {
			add(path+".relations", "missing_relations", "relation_list requires at least one relation")
		}
	case "graph":
		if !nameRe.MatchString(b.RootObject) {
			add(path+".rootObject", "invalid_object", "graph binding requires a valid rootObject")
		}
		if len(b.Relations) == 0 {
			add(path+".relations", "missing_relations", "graph binding requires at least one relation")
		}
		if b.Depth < 1 || b.Depth > 3 {
			add(path+".depth", "out_of_range", "graph depth must be between 1 and 3")
		}
	}
	if b.LabelAttr != "" && !nameRe.MatchString(b.LabelAttr) {
		add(path+".labelAttr", "invalid_attr", "labelAttr is invalid")
	}
	if b.StatusAttr != "" && !nameRe.MatchString(b.StatusAttr) {
		add(path+".statusAttr", "invalid_attr", "statusAttr is invalid")
	}
	if b.GroupBy != "" && !nameRe.MatchString(b.GroupBy) {
		add(path+".groupBy", "invalid_attr", "groupBy is invalid")
	}
	if len(b.Attributes) > MaxAttributes {
		add(path+".attributes", "too_many", fmt.Sprintf("at most %d attributes", MaxAttributes))
	}
	for i, attr := range b.Attributes {
		if !nameRe.MatchString(attr) {
			add(fmt.Sprintf("%s.attributes[%d]", path, i), "invalid_attr", "attribute name is invalid")
		}
	}
	for i, rel := range b.Relations {
		if !nameRe.MatchString(rel) {
			add(fmt.Sprintf("%s.relations[%d]", path, i), "invalid_relation", "relation name is invalid")
		}
	}
	if b.Limit < 1 || b.Limit > maxRows {
		add(path+".limit", "out_of_range", fmt.Sprintf("must be between 1 and %d", maxRows))
	}
	if b.Filter != nil {
		validateFilter(add, path+".filter", b.Filter)
	}
	if b.Format != nil {
		if !allowedFormatTypes[b.Format.Type] {
			add(path+".format.type", "invalid_value", "unsupported format type")
		}
		if b.Format.Precision < 0 || b.Format.Precision > 6 {
			add(path+".format.precision", "out_of_range", "must be between 0 and 6")
		}
	}
	if len(b.Thresholds) > MaxThresholds {
		add(path+".thresholds", "too_many", fmt.Sprintf("at most %d thresholds", MaxThresholds))
	}
	for i, th := range b.Thresholds {
		tpath := fmt.Sprintf("%s.thresholds[%d]", path, i)
		if !allowedThresholdOps[th.Op] {
			add(tpath+".op", "invalid_value", "unsupported threshold op")
		}
		if !allowedTones[th.Tone] {
			add(tpath+".tone", "invalid_value", "must be ok, warn, alarm or neutral")
		}
	}
}

func validateFilter(add func(path, code, msg string), path string, f *Filter) {
	if !nameRe.MatchString(f.Field) {
		add(path+".field", "invalid_field", "filter field must be an ontology attribute name")
	}
	if !allowedFilterOps[f.Op] {
		add(path+".op", "invalid_value", "unsupported filter op")
	}
	if f.Op == "in" || f.Op == "not_in" {
		if len(f.Values) == 0 {
			add(path+".values", "missing_values", "in/not_in requires values")
		}
		if len(f.Values) > MaxFilterValues {
			add(path+".values", "too_many", fmt.Sprintf("at most %d values", MaxFilterValues))
		}
		for i, v := range f.Values {
			if !isScalar(v) {
				add(fmt.Sprintf("%s.values[%d]", path, i), "invalid_value", "filter values must be scalar")
			}
		}
	}
	if f.Op == "between" {
		if f.Min == nil || f.Max == nil {
			add(path, "missing_range", "between requires min and max")
		} else if *f.Min > *f.Max {
			add(path, "invalid_range", "min must be less than or equal to max")
		}
	}
	if f.Value != nil && !isScalar(f.Value) {
		add(path+".value", "invalid_value", "filter value must be scalar")
	}
}

func hasBindingKind(bindings []Binding, kind string) bool {
	for _, b := range bindings {
		if b.Kind == kind {
			return true
		}
	}
	return false
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func isScalar(v any) bool {
	switch v.(type) {
	case nil, string, bool, float64, json.Number:
		return true
	default:
		return false
	}
}

func validateLogo(logo string) error {
	lower := strings.ToLower(logo)
	if !strings.HasPrefix(lower, "data:image/png;base64,") &&
		!strings.HasPrefix(lower, "data:image/jpeg;base64,") &&
		!strings.HasPrefix(lower, "data:image/webp;base64,") {
		return errors.New("logo must be an inline png, jpeg or webp data URI")
	}
	if len(logo) > 128<<10 {
		return errors.New("logo exceeds 128 KiB")
	}
	return nil
}

// ValidateCustomHTML is a defence-in-depth blocklist for the experimental
// custom-html section. It is not a sandbox: the renderer must still place the
// result in a sandboxed iframe with a strict CSP. Production scenes should not
// enable custom-html without an explicit administrator policy.
func ValidateCustomHTML(html string) error {
	lower := strings.ToLower(html)
	blocked := []string{
		"<script", "<link", "@import", "<iframe", "<object", "<embed", "<form",
		"<base", "<meta http-equiv",
		"javascript:", "data:text/html", "http://", "https://",
		"fetch(", "xmlhttprequest", "websocket", "eventsource", "sendbeacon",
		"window.open", "window.location", "document.location", "location.href",
		"location.assign", "location.replace", "document.write", "srcdoc",
		"top.location", "parent.location", "document.cookie",
		"localstorage", "sessionstorage", "indexeddb",
		"src=\"//", "src='//", "srcset=\"//", "srcset='//",
		"href=\"//", "href='//", "href=//",
	}
	for _, token := range blocked {
		if strings.Contains(lower, token) {
			return fmt.Errorf("custom HTML contains a blocked construct: %s", token)
		}
	}
	if eventHandlerRe.MatchString(lower) {
		return errors.New("custom HTML must not contain inline event handlers (on*=)")
	}
	// url(...) may still point at the network even without "http" in the
	// literal, e.g. url(//evil.example). Only data: URLs are acceptable.
	re := regexp.MustCompile(`url\(\s*['"]?([^'")]+)`)
	for _, m := range re.FindAllStringSubmatch(lower, -1) {
		if len(m) < 2 {
			continue
		}
		dest := strings.TrimSpace(m[1])
		if strings.HasPrefix(dest, "data:") {
			continue
		}
		return fmt.Errorf("custom HTML url() may only reference data: URIs, got %q", dest)
	}
	return nil
}

// Resolver answers whether the semantic references in a spec exist and are
// published. The ontology engine implements this interface in production;
// tests use a fake.
type Resolver interface {
	HasObject(ctx context.Context, tenantID uint64, domainID, object string) (bool, error)
	HasAttribute(ctx context.Context, tenantID uint64, domainID, object, attribute string) (bool, error)
	HasRelation(ctx context.Context, tenantID uint64, domainID, relation string) (bool, error)
	HasMetric(ctx context.Context, tenantID uint64, domainID, metricRef string) (bool, error)
}

// ValidateSemantic checks every object, attribute, relation and metric the spec
// references. tenantID scopes the lookup; the caller must already have checked
// that the user can read the domain.
func ValidateSemantic(ctx context.Context, tenantID uint64, s *Spec, r Resolver) error {
	if s == nil {
		return &ValidationError{Issues: []Issue{{Code: "nil_spec", Message: "scene spec is nil"}}}
	}
	if r == nil {
		return &ValidationError{Issues: []Issue{{Code: "resolver_missing", Message: "semantic resolver is nil"}}}
	}
	var issues []Issue
	add := func(path, code, msg string) {
		issues = append(issues, Issue{Path: path, Code: code, Message: msg})
	}
	checkObject := func(path, object string) {
		if object == "" {
			return
		}
		ok, err := r.HasObject(ctx, tenantID, s.Scene.DomainID, object)
		if err != nil {
			add(path, "semantic_lookup_failed", err.Error())
			return
		}
		if !ok {
			add(path, "unknown_object", "object not found or not published: "+object)
		}
	}
	checkAttr := func(path, object, attr string) {
		if object == "" || attr == "" {
			return
		}
		ok, err := r.HasAttribute(ctx, tenantID, s.Scene.DomainID, object, attr)
		if err != nil {
			add(path, "semantic_lookup_failed", err.Error())
			return
		}
		if !ok {
			add(path, "unknown_attribute", fmt.Sprintf("attribute %s.%s not found or not published", object, attr))
		}
	}
	for i, sec := range s.Sections {
		for j, b := range sec.Bindings {
			path := fmt.Sprintf("sections[%d].bindings[%d]", i, j)
			switch b.Kind {
			case "metric", "metric_series":
				ok, err := r.HasMetric(ctx, tenantID, s.Scene.DomainID, b.Ref)
				if err != nil {
					add(path+".ref", "semantic_lookup_failed", err.Error())
				} else if !ok {
					add(path+".ref", "unknown_metric", "metric not found or not published: "+b.Ref)
				}
			case "object_set", "object_detail", "relation_list":
				checkObject(path+".object", b.Object)
				checkAttr(path+".labelAttr", b.Object, b.LabelAttr)
				checkAttr(path+".statusAttr", b.Object, b.StatusAttr)
				checkAttr(path+".groupBy", b.Object, b.GroupBy)
				if b.Filter != nil {
					checkAttr(path+".filter.field", b.Object, b.Filter.Field)
				}
				for k, attr := range b.Attributes {
					checkAttr(fmt.Sprintf("%s.attributes[%d]", path, k), b.Object, attr)
				}
				for k, rel := range b.Relations {
					ok, err := r.HasRelation(ctx, tenantID, s.Scene.DomainID, rel)
					if err != nil {
						add(fmt.Sprintf("%s.relations[%d]", path, k), "semantic_lookup_failed", err.Error())
					} else if !ok {
						add(fmt.Sprintf("%s.relations[%d]", path, k), "unknown_relation", "relation not found or not published: "+rel)
					}
				}
			case "graph":
				checkObject(path+".rootObject", b.RootObject)
				for k, rel := range b.Relations {
					ok, err := r.HasRelation(ctx, tenantID, s.Scene.DomainID, rel)
					if err != nil {
						add(fmt.Sprintf("%s.relations[%d]", path, k), "semantic_lookup_failed", err.Error())
					} else if !ok {
						add(fmt.Sprintf("%s.relations[%d]", path, k), "unknown_relation", "relation not found or not published: "+rel)
					}
				}
			}
		}
	}
	for i, in := range s.Interactions {
		if in.Command == "open-object" && in.Target != nil {
			checkObject(fmt.Sprintf("interactions[%d].target.object", i), in.Target.Object)
		}
	}
	if len(issues) > 0 {
		return &ValidationError{Issues: issues}
	}
	return nil
}

// SanitizeBrandColor returns a safe default when a brand color is invalid.
func SanitizeBrandColor(color string) string {
	if colorRe.MatchString(color) {
		return color
	}
	return ""
}

// SafeLink returns true for absolute http(s) links that are safe to show as
// text (never fetched by the runtime).
func SafeLink(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http"
}
