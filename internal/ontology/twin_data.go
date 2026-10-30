package ontology

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// MaxTwinHTMLBytes bounds a signed scene artifact. Larger files usually mean
	// embedded assets and should go through the renderer/asset registry instead.
	MaxTwinHTMLBytes      = 3 << 20 // 3 MiB
	TwinDataSchemaVersion = "1.0"

	// TwinCSP is injected as both a header and a meta tag. It allows the
	// artifact's own inline CSS/JS (the renderer contract), but no network,
	// forms, frames or base URL changes.
	TwinCSP = "default-src 'none'; img-src data: blob:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; font-src data:; media-src data:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'"
)

// buildTwinData resolves a scene's runtime data for the caller. It reuses the
// existing instance push-down (masked) and never copies source data.
func (e *Engine) buildTwinData(ctx context.Context, tenantID uint64, sceneID, title, domainID string) (*TwinData, error) {
	snap, err := e.buildTwinSnapshot(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	data := &TwinData{
		SchemaVersion: TwinDataSchemaVersion,
		SceneID:       sceneID,
		SceneTitle:    title,
		DomainID:      snap.DomainID,
		DomainName:    snap.DomainName,
		GeneratedAt:   now,
		DataAsOf:      now,
		Stats: TwinDataStats{
			Entities:  snap.Entities,
			Objects:   len(snap.Objects),
			Relations: len(snap.Relations),
			Alarms:    snap.AlarmTotal,
			Warns:     snap.WarnTotal,
			Health:    snap.Health,
		},
	}
	healthTone := "ok"
	switch {
	case snap.Health < 60:
		healthTone = "alarm"
	case snap.Health < 80:
		healthTone = "warn"
	}
	data.KPIs = []TwinDataKPI{
		{ID: "entities", Label: "实体总数", Value: float64(snap.Entities)},
		{ID: "objects", Label: "对象类型", Value: float64(len(snap.Objects))},
		{ID: "relations", Label: "关系类型", Value: float64(len(snap.Relations))},
		{ID: "alarms", Label: "告警", Value: float64(snap.AlarmTotal), Tone: "alarm"},
		{ID: "warns", Label: "预警", Value: float64(snap.WarnTotal), Tone: "warn"},
		{ID: "health", Label: "健康分", Value: float64(snap.Health), Unit: "分", Tone: healthTone},
	}
	for _, o := range snap.Objects {
		data.Objects = append(data.Objects, TwinDataObject{
			Name: o.Name, Alias: o.Alias, Count: o.Count,
			AlarmCount: o.AlarmCount, WarnCount: o.WarnCount,
			StatusCounts: o.StatusCounts, Tone: o.Tone,
			Columns: o.Columns, Rows: o.Rows,
		})
	}
	for _, r := range snap.Relations {
		data.Relations = append(data.Relations, TwinDataRelation{Name: r.Name, From: r.From, To: r.To})
	}
	for _, s := range snap.StatusBars {
		data.StatusBars = append(data.StatusBars, TwinDataStatusBar{Status: s.Status, Count: s.Count})
	}
	return data, nil
}

// ---- snapshot (内部) ----

type twinSnapObject struct {
	Name         string
	Alias        string
	Columns      []string
	Rows         []map[string]any
	Count        int
	AlarmCount   int
	WarnCount    int
	StatusCounts map[string]int
	Tone         string
}

type twinSnapRelation struct {
	Name string
	From string
	To   string
}

type twinSnapshot struct {
	DomainID    string
	DomainName  string
	Objects     []twinSnapObject
	Relations   []twinSnapRelation
	Entities    int
	AlarmTotal  int
	WarnTotal   int
	Health      int
	StatusBars  []twinStatusBar
	GeneratedAt time.Time
}

type twinStatusBar struct {
	Status string
	Count  int
}

func twinStatusOf(row map[string]any) string {
	for k, v := range row {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "status") || strings.Contains(lk, "state") ||
			strings.Contains(k, "状态") || strings.Contains(k, "健康") {
			return strings.TrimSpace(fmt.Sprintf("%v", v))
		}
	}
	return ""
}

func twinClassifyStatus(v string) (alarm, warn bool) {
	lv := strings.ToLower(v)
	for _, kw := range []string{"alarm", "fault", "error", "offline", "critical", "告警", "故障", "离线", "停", "异常"} {
		if strings.Contains(lv, kw) || strings.Contains(v, kw) {
			return true, false
		}
	}
	for _, kw := range []string{"warning", "warn", "预警", "关注", "降级"} {
		if strings.Contains(lv, kw) || strings.Contains(v, kw) {
			return false, true
		}
	}
	return false, false
}

func (e *Engine) buildTwinSnapshot(ctx context.Context, tenantID uint64, domainID string) (*twinSnapshot, error) {
	dom, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	objs, err := e.repo.ListObjects(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	rels, err := e.repo.ListRelations(ctx, tenantID, domainID)
	if err != nil {
		rels = nil
	}
	snap := &twinSnapshot{
		DomainID: dom.ID, DomainName: dom.Name, GeneratedAt: time.Now(),
	}
	objName := map[string]string{}
	for _, o := range objs {
		objName[o.ID] = o.Name
	}
	for _, r := range rels {
		if len(snap.Relations) >= 8 {
			break
		}
		snap.Relations = append(snap.Relations, twinSnapRelation{Name: r.Name, From: objName[r.FromObjectID], To: objName[r.ToObjectID]})
	}

	published := make([]Object, 0, len(objs))
	for _, o := range objs {
		if o.Status == ObjectPublished {
			published = append(published, o)
		}
	}
	if len(published) == 0 {
		return nil, fmt.Errorf("该业务域还没有已发布对象，无法生成孪生场景")
	}
	statusAll := map[string]int{}
	for i, o := range published {
		if i >= 6 {
			break
		}
		so := twinSnapObject{Name: o.Name, Alias: o.Alias, StatusCounts: map[string]int{}, Tone: "ok"}
		if page, err := e.ObjectInstances(ctx, tenantID, o.ID, InstancesQuery{Limit: 12}); err == nil && page != nil {
			for _, c := range page.Columns {
				so.Columns = append(so.Columns, c.Name)
			}
			so.Rows = page.Rows
			if page.Total > 0 {
				so.Count = int(page.Total)
			} else {
				so.Count = len(page.Rows)
			}
			for _, row := range page.Rows {
				st := twinStatusOf(row)
				if st == "" {
					continue
				}
				so.StatusCounts[st]++
				statusAll[st]++
				alarm, warn := twinClassifyStatus(st)
				if alarm {
					so.AlarmCount++
				}
				if warn {
					so.WarnCount++
				}
			}
		}
		if so.AlarmCount > 0 {
			so.Tone = "alarm"
		} else if so.WarnCount > 0 {
			so.Tone = "warn"
		} else if len(so.Rows) == 0 {
			so.Tone = "idle"
		}
		snap.Entities += so.Count
		snap.AlarmTotal += so.AlarmCount
		snap.WarnTotal += so.WarnCount
		snap.Objects = append(snap.Objects, so)
	}
	snap.Health = 100
	if snap.Entities > 0 {
		penalty := (float64(snap.AlarmTotal) + 0.4*float64(snap.WarnTotal)) / float64(snap.Entities) * 100
		snap.Health = int(100 - penalty + 0.5)
		if snap.Health < 0 {
			snap.Health = 0
		}
	}
	type kv struct {
		k string
		v int
	}
	pairs := make([]kv, 0, len(statusAll))
	for k, v := range statusAll {
		pairs = append(pairs, kv{k, v})
	}
	for i := 0; i < len(pairs); i++ {
		for j := i + 1; j < len(pairs); j++ {
			if pairs[j].v > pairs[i].v {
				pairs[i], pairs[j] = pairs[j], pairs[i]
			}
		}
	}
	for i, p := range pairs {
		if i >= 6 {
			break
		}
		snap.StatusBars = append(snap.StatusBars, twinStatusBar{Status: p.k, Count: p.v})
	}
	return snap, nil
}

// ---- HTML validation / rendering ----

// ValidateTwinHTML is a defence-in-depth blocklist for a signed scene artifact.
// It allows the artifact's inline CSS/JS (dashboards need them) but rejects
// external resources, frames, forms, navigation, storage and network APIs. The
// renderer still serves the result in a sandboxed iframe with TwinCSP.
func ValidateTwinHTML(html string) error {
	if strings.TrimSpace(html) == "" {
		return fmt.Errorf("%w: HTML artifact is empty", ErrTwinInvalid)
	}
	if len(html) > MaxTwinHTMLBytes {
		return fmt.Errorf("%w: HTML artifact is %d bytes; limit is %d", ErrTwinInvalid, len(html), MaxTwinHTMLBytes)
	}
	if !utf8.ValidString(html) {
		return fmt.Errorf("%w: HTML artifact is not valid UTF-8", ErrTwinInvalid)
	}
	lower := strings.ToLower(html)
	if !strings.Contains(lower, "<html") || !strings.Contains(lower, "<body") {
		return fmt.Errorf("%w: HTML artifact must be a complete document (<html> and <body>)", ErrTwinInvalid)
	}
	blocked := []string{
		"<script src", "<link", "@import", "<iframe", "<object", "<embed", "<form",
		"<base", "<meta http-equiv=\"refresh\"", "<meta http-equiv='refresh'",
		"javascript:", "data:text/html", "http://", "https://",
		"fetch(", "xmlhttprequest", "websocket", "eventsource", "sendbeacon",
		"navigator.sendbeacon", "window.open", "window.location", "document.location",
		"location.href", "location.assign", "location.replace", "document.write",
		"srcdoc", "top.location", "parent.location", "document.cookie",
		"localstorage", "sessionstorage", "indexeddb",
		"src=\"//", "src='//", "srcset=\"//", "srcset='//",
		"href=\"//", "href='//", "href=//", "url(//",
	}
	for _, token := range blocked {
		if strings.Contains(lower, token) {
			return fmt.Errorf("%w: HTML artifact contains a blocked construct: %s", ErrTwinInvalid, token)
		}
	}
	return nil
}

var twinSpecBlockRe = regexp.MustCompile(`(?is)<script[^>]*\bid\s*=\s*["']twin-spec["'][^>]*>(.*?)</script>`)

// ExtractTwinSpec returns the Scene Spec JSON embedded in the artifact.
func ExtractTwinSpec(html string) ([]byte, bool) {
	m := twinSpecBlockRe.FindStringSubmatch(html)
	if len(m) < 2 {
		return nil, false
	}
	raw := strings.TrimSpace(m[1])
	if raw == "" {
		return nil, false
	}
	return []byte(raw), true
}

// TwinHTMLSHA256 returns the lowercase hex SHA-256 of an artifact.
func TwinHTMLSHA256(html string) string {
	sum := sha256.Sum256([]byte(html))
	return hex.EncodeToString(sum[:])
}

var twinHeadRe = regexp.MustCompile(`(?is)<head[^>]*>`)

// RenderTwinHTML injects the CSP meta tag and the per-viewer runtime payload.
// The payload is escaped so it cannot close the script element.
func RenderTwinHTML(html string, data *TwinData) string {
	payload, err := json.Marshal(data)
	if err != nil {
		payload = []byte(`{"schemaVersion":"1.0","degraded":true,"error":"data unavailable"}`)
	}
	safe := strings.ReplaceAll(string(payload), "<", `\u003c`)
	inject := `<meta http-equiv="Content-Security-Policy" content="` + TwinCSP + `">` +
		`<meta name="viewport" content="width=device-width, initial-scale=1">` +
		`<script>window.__TWIN_DATA__=` + safe + `;</script>`
	if loc := twinHeadRe.FindStringIndex(html); loc != nil {
		return html[:loc[1]] + inject + html[loc[1]:]
	}
	return "<!doctype html><html><head>" + inject + "</head><body>" + html + "</body></html>"
}

// TwinDataFingerprint hashes the stable content of a runtime payload. It
// excludes generatedAt/dataAsOf so a periodic freshness probe can tell real
// data drift from the clock moving.
func TwinDataFingerprint(data *TwinData) string {
	if data == nil {
		return ""
	}
	payload := struct {
		Stats      TwinDataStats       `json:"stats"`
		KPIs       []TwinDataKPI       `json:"kpis"`
		Objects    []TwinDataObject    `json:"objects"`
		Relations  []TwinDataRelation  `json:"relations"`
		StatusBars []TwinDataStatusBar `json:"statusBars"`
	}{
		Stats: data.Stats, KPIs: data.KPIs, Objects: data.Objects,
		Relations: data.Relations, StatusBars: data.StatusBars,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
