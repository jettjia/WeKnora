package ontology

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// P0-G2/G3 发布语义门禁(工程计划 v4 §4.2)。三类机械可判的事实:
//   G2a 行域恒空(硬拦)、G2b scope 值域越界(硬拦,仅当画像新鲜且未截断——
//   截断集合不完整,罕见真实取值会被误拦)、G3a 口径未声明 + G3b 命中率披露
//   (强制确认:发布请求必须携带 acknowledgedWarnings 指纹,确认者进审计)。
//   「该不该写口径」不可机械判定,所以硬拦只拦机械错,意图由具名确认承担。
//   一切消费 FreshProfiles:陈旧/缺失画像降级,永不硬拦。

type semanticWarning struct {
	Fingerprint string
	Text        string
}

type semanticFindings struct {
	Blockers []Blocker
	Warnings []semanticWarning
}

func semanticGateEnabled() bool { return envBool("ONTOLOGY_SEM_GATE", false) }

// semanticWarningFingerprint derives a stable id from the structured fact, not
// the wording: copy changes must not invalidate acknowledgements (v4 ⚑1).
func semanticWarningFingerprint(kind string, parts ...string) string {
	sum := sha256.Sum256([]byte(kind + "|" + strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])[:16]
}

func (w semanticWarning) display() string { return w.Fingerprint + " " + w.Text }

// computeSemanticFindings evaluates the publish-time semantic gates against the
// freshest available profiles. Gate off or no profiles → no findings (degrade).
// scope 限制评估范围(P0-B2 验收修订):只算本次发布相对上一版本的变更对象——
// 全租户聚合曾让「改明鸿域」被 24 条无关警告挡住。nil = 全部(首次发布/回退路径)。
func (e *Engine) computeSemanticFindings(ctx context.Context, tenantID uint64, snap *elementState, scope map[string]bool) semanticFindings {
	findings := semanticFindings{}
	if !semanticGateEnabled() || snap == nil || snap.Cube == nil {
		return findings
	}
	cfg := loadSemanticProfileConfig()
	profilesByObject, err := e.repo.FreshProfiles(ctx, tenantID, cfg.MaxAge)
	if err != nil {
		logger.Warnf(ctx, "[ontology] semantic gate: profiles unavailable, degraded: %v", err)
		return findings
	}
	runsByObject, err := e.repo.ListProfileRuns(ctx, tenantID)
	if err != nil {
		runsByObject = nil // 台账不可用只影响 G2c 的原因措辞,不阻断
	}
	attrName := map[string]string{}
	for _, a := range snap.Attributes {
		attrName[a.ID] = a.Name
	}
	for _, spec := range snap.Cube.Spec.Objects {
		if scope != nil && !scope[spec.ID] {
			continue
		}
		profiles := profilesByObject[spec.ID]
		if len(profiles) == 0 {
			// G2c 画像覆盖(P0-B1):变更对象无新鲜画像 → 具名警告,降级透明化。
			// 非DB源等画像永不可用的对象(run=skipped)豁免——警告只留给「本可画像
			// 却没画像」:从未画像(饿死/调度未跑)、画像失败、画像过期。
			if run, hasRun := runsByObject[spec.ID]; hasRun {
				e.warnProfileCoverage(&findings, spec, &run)
			} else {
				e.warnProfileCoverage(&findings, spec, nil)
			}
			continue
		}
		specAttr := map[string]cubemodel.AttributeSpec{}
		for _, a := range spec.Attributes {
			specAttr[a.ID] = a
		}
		referenced := map[string]bool{}
		for _, f := range spec.Where {
			referenced[f.AttributeID] = true
			findings.merge(checkScopeValues(spec, f.AttributeID, f.Values, profiles, specAttr, attrName))
		}
		for _, m := range spec.Metrics {
			for _, f := range m.Filters {
				referenced[f.AttributeID] = true
				findings.merge(checkScopeValues(spec, f.AttributeID, f.Values, profiles, specAttr, attrName))
			}
		}
		// G2a 行域恒空改由发布期实时探测承担(probeChangedWhereDomains):
		// 旧画像 hit_rows 是上一版 where 的产物,拿来校验新 where 既漏掉
		// 「合法值空交集」(R7)又会反向卡死正确映射。
		if len(spec.Metrics) == 0 {
			continue
		}
		// G3a:带聚合度量的对象,存在未被任何 where/scope 引用的低基数 string 列。
		for attrID, profile := range profiles {
			if referenced[attrID] || profile.Truncated || profile.DistinctInSample > cubemodel.ProfileTopValues {
				continue
			}
			if cubeAttributeType(specAttr[attrID].Type) != "string" {
				continue
			}
			findings.warn(semanticWarning{
				Fingerprint: semanticWarningFingerprint("g3a", spec.ID, attrID, profileValuesKey(profile)),
				Text: fmt.Sprintf("对象「%s」的列「%s」有 %d 个实际取值 {%s}，聚合将包含全部取值；如需口径请声明对象行域(where)或指标过滤(filters)",
					spec.Name, attrNameOr(attrID, specAttr, attrName), profile.DistinctInSample, profileTopKey(profile)),
			})
		}
		if len(spec.Where) > 0 {
			findings.warn(hitRateWarning(spec, profiles, specAttr, attrName))
		}
	}
	return findings
}

func (f *semanticFindings) warn(w semanticWarning) {
	if w.Text == "" {
		return
	}
	f.Warnings = append(f.Warnings, w)
}

// warnProfileCoverage emits the G2c named warning for a changed object without
// fresh profiles. The fingerprint encodes the coverage state (none/error/stale),
// not the wording: while the state persists the ack persists with it; once
// profiles arrive the warning disappears on its own.
func (e *Engine) warnProfileCoverage(findings *semanticFindings, spec cubemodel.ObjectSpec, run *ProfileRun) {
	state := "none"
	hint := "从未画像（画像调度未覆盖或预算未轮到）"
	if run != nil {
		switch run.Status {
		case "skipped":
			return // non_db_source 等:画像对其永不适用,不算覆盖缺口
		case "error":
			state, hint = "error", "画像执行失败（"+run.Reason+"）"
		default:
			state, hint = "stale", "画像已过期（超过新鲜窗口）或全部列被跳过"
		}
	}
	findings.warn(semanticWarning{
		Fingerprint: semanticWarningFingerprint("g2c", spec.ID, state),
		Text: fmt.Sprintf("对象「%s」无新鲜数据画像（%s），值域/行域/命中率闸对其降级；请等待画像调度覆盖后重发布，或确认放行",
			spec.Name, hint),
	})
}

func (f *semanticFindings) merge(blocker *Blocker) {
	if blocker != nil {
		f.Blockers = append(f.Blockers, *blocker)
	}
}

// checkWhereEmpty 已删除(R7 修订):画像 hit_rows 反映的是「画像时刻的 where」,
// 发布时校验候选 where 必须实时探测 —— 见 probeChangedWhereDomains。

// checkScopeValues 硬拦:scope/where 声明的值不在列的实际取值集合中。仅在画像
// 完整(未截断)时判定;截断集合不完整,可能漏掉罕见真实取值,不硬拦。
func checkScopeValues(spec cubemodel.ObjectSpec, attributeID string, values []string, profiles map[string]ColumnProfile, specAttr map[string]cubemodel.AttributeSpec, attrName map[string]string) *Blocker {
	profile, ok := profiles[attributeID]
	if !ok || profile.Truncated || profile.DistinctInSample > cubemodel.ProfileTopValues {
		return nil
	}
	actual := map[string]bool{}
	for _, row := range decodeTopValues(profile.TopValues) {
		if row.Value != cubemodel.ProfileNullValue {
			actual[row.Value] = true
		}
	}
	missing := []string{}
	for _, v := range values {
		if !actual[v] {
			missing = append(missing, v)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return &Blocker{
		Section: "cube", Name: spec.Name, GoTo: "objects", ID: spec.ID,
		Reason: fmt.Sprintf("scope 值域越界：取值 [%s] 不在列「%s」的实际取值 {%s} 中",
			strings.Join(missing, ", "), attrNameOr(attributeID, specAttr, attrName), strings.Join(sortedKeys(actual), ", ")),
	}
}

// hitRateWarning G3b:命中率与声明外取值披露(随 G3a 走强制确认)。
func hitRateWarning(spec cubemodel.ObjectSpec, profiles map[string]ColumnProfile, specAttr map[string]cubemodel.AttributeSpec, attrName map[string]string) semanticWarning {
	whereValues := map[string]bool{}
	for _, f := range spec.Where {
		for _, v := range f.Values {
			whereValues[v] = true
		}
	}
	var refProfile *ColumnProfile
	for _, f := range spec.Where {
		if p, ok := profiles[f.AttributeID]; ok {
			refProfile = &p
			break
		}
	}
	if refProfile == nil {
		for _, p := range profiles {
			p := p
			refProfile = &p
			break
		}
	}
	if refProfile == nil || refProfile.SampleRows == 0 {
		return semanticWarning{}
	}
	sample, hit := refProfile.SampleRows, refProfile.HitRows
	outs := map[string]int64{}
	for _, row := range decodeTopValues(refProfile.TopValues) {
		if row.Value != cubemodel.ProfileNullValue && !whereValues[row.Value] {
			outs[row.Value] = row.Count
		}
	}
	if len(outs) == 0 {
		return semanticWarning{}
	}
	parts := make([]string, 0, len(outs))
	for _, key := range sortedCountKeys(outs) {
		parts = append(parts, fmt.Sprintf("%s(%d%%)", key, outs[key]*100/sample))
	}
	attr := ""
	if len(spec.Where) > 0 {
		attr = attrNameOr(spec.Where[0].AttributeID, specAttr, attrName)
	}
	return semanticWarning{
		Fingerprint: semanticWarningFingerprint("g3b", spec.ID, fmt.Sprint(hit), fmt.Sprint(sample), profileValuesKey(*refProfile)),
		Text: fmt.Sprintf("对象「%s」行域命中率 %d%%（%d/%d，属性「%s」）；声明外取值 %s 已按口径排除",
			spec.Name, hit*100/sample, hit, sample, attr, strings.Join(parts, ", ")),
	}
}

// probeChangedWhereDomains G2a(R7 修订 + R8 扩展):对本次发布变更集内的对象,
// 用候选口径对源库做有界 EXISTS 探测 —— 对象行域(where)与每个带过滤指标的
// 完整口径(where∧filters)各探一次。「值都在值域里但交集为空」(R7 对象级、
// R8 指标级)和「坏发布后旧画像反向卡死正确 where」都由此堵死:判定对象是
// 正在发布的口径本身,不是上一版口径算出来的画像。探测失败(源不可达等)
// 降级不拦:连接故障由基线预步与画像台账暴露,门禁只对"确定的事实"硬拦。
func (e *Engine) probeChangedWhereDomains(ctx context.Context, tenantID uint64, snap *elementState, scope map[string]bool) []Blocker {
	blockers := []Blocker{}
	if !semanticGateEnabled() || snap == nil || snap.Cube == nil {
		return blockers
	}
	cfg := loadSemanticProfileConfig()
	attrByID := map[string]Attribute{}
	for _, a := range snap.Attributes {
		attrByID[a.ID] = a
	}
	metricName := map[string]string{}
	for _, m := range snap.Metrics {
		metricName[m.ID] = m.Name
	}
	open := e.dbReadOpen
	if open == nil {
		open = e.openDBRead
	}
	probeZero := func(db *gorm.DB, probe string) (bool, bool) {
		// 返回 (恒空, 探测成功);失败 = "不知道",不是"恒空"。
		pctx, pcancel := context.WithTimeout(ctx, cfg.Timeout)
		defer pcancel()
		var row struct{ ReconcileValue *string }
		if err := db.WithContext(pctx).Raw(probe).Scan(&row).Error; err != nil || row.ReconcileValue == nil {
			return false, false
		}
		if n, ok := reconcileFloat(*row.ReconcileValue); ok {
			return n == 0, true
		}
		return false, false
	}
	for _, spec := range snap.Cube.Spec.Objects {
		if scope != nil && !scope[spec.ID] {
			continue
		}
		if len(spec.Where) == 0 && !specHasScopedMetrics(spec) {
			continue
		}
		connName := ""
		for _, a := range spec.Attributes {
			if attr, ok := attrByID[a.ID]; ok && attr.Bind != "" {
				if parts := strings.SplitN(attr.Bind, ".", 3); len(parts) == 3 {
					connName = parts[0]
					break
				}
			}
		}
		if connName == "" {
			continue
		}
		conn, err := e.repo.GetConnectionByName(ctx, tenantID, connName)
		if err != nil || conn == nil || conn.Kind != ConnKindDB {
			continue
		}
		db, cleanup, err := open(ctx, conn)
		if err != nil {
			continue // 源不可达:降级,不在此拦
		}
		// R7:对象行域探测。
		if len(spec.Where) > 0 {
			if probe, err := cubemodel.WhereProbeSQL(spec); err == nil {
				if empty, decided := probeZero(db, probe); decided && empty {
					blockers = append(blockers, Blocker{
						Section: "cube", Name: spec.Name, GoTo: "objects", ID: spec.ID,
						Reason: "行域恒空（实时探测）：候选 where 与源数据交集为 0 行，发布后任何聚合都不会命中；请检查取值组合或列语义",
					})
				}
			}
		}
		// R8:指标级口径(where∧filters)逐度量探测。
		for _, m := range spec.Metrics {
			if len(m.Filters) == 0 {
				continue
			}
			probe, err := cubemodel.MetricScopeProbeSQL(spec, m)
			if err != nil {
				continue
			}
			if empty, decided := probeZero(db, probe); decided && empty {
				name := metricName[m.ID]
				if name == "" {
					name = m.ID
				}
				blockers = append(blockers, Blocker{
					Section: "cube", Name: spec.Name, GoTo: "objects", ID: spec.ID,
					Reason: fmt.Sprintf("候选口径交集为 0 行（实时探测）：指标「%s」的行域∧指标过滤与源数据无交集，发布后该指标聚合永不命中；请检查取值组合或列语义", name),
				})
			}
		}
		cleanup()
	}
	return blockers
}

// specHasScopedMetrics reports whether any metric declares its own filters —
// such metrics join the publish-time emptiness probe even on objects without
// an object-level where (R8).
func specHasScopedMetrics(spec cubemodel.ObjectSpec) bool {
	for _, m := range spec.Metrics {
		if len(m.Filters) > 0 {
			return true
		}
	}
	return false
}

// ---- 确认校验 ----

// unacknowledgedWarnings returns warnings whose fingerprints the publish
// request did not carry.
func unacknowledgedWarnings(warnings []semanticWarning, acknowledged []string) []semanticWarning {
	acked := map[string]bool{}
	for _, a := range acknowledged {
		acked[strings.TrimSpace(a)] = true
	}
	out := []semanticWarning{}
	for _, w := range warnings {
		if !acked[w.Fingerprint] {
			out = append(out, w)
		}
	}
	return out
}

// applyAcknowledgedWarnings merges semantic findings into a PublishResult: hard
// blockers pass through as-is; warnings become BindingWarnings entries and an
// ack-gate blocker stops the publish until the request carries their
// fingerprints. Blocking before warning-display keeps the caller on one code
// path: 422 with everything it needs to acknowledge.
func applyAcknowledgedWarnings(result *PublishResult, findings semanticFindings, acknowledged []string) {
	if len(findings.Blockers) > 0 {
		result.Blockers = append(result.Blockers, findings.Blockers...)
		return
	}
	if len(findings.Warnings) == 0 {
		return
	}
	for _, w := range findings.Warnings {
		result.BindingWarnings = append(result.BindingWarnings, w.display())
	}
	if unacked := unacknowledgedWarnings(findings.Warnings, acknowledged); len(unacked) > 0 {
		texts := make([]string, 0, len(unacked))
		for _, w := range unacked {
			texts = append(texts, w.display())
		}
		result.Blockers = append(result.Blockers, Blocker{
			Section: "warnings", Name: "语义口径警告待确认", GoTo: "objects",
			Reason: "存在未确认的口径警告，重新发布时在 acknowledgedWarnings 中携带以下指纹: " + strings.Join(texts, "；"),
		})
	}
}

// ---- 小工具 ----

func decodeTopValues(raw types.JSON) []profileValue {
	out := []profileValue{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func profileTopKey(profile ColumnProfile) string {
	values := make([]string, 0, cubemodel.ProfileTopValues)
	for _, row := range decodeTopValues(profile.TopValues) {
		values = append(values, row.Value)
	}
	return strings.Join(values, ",")
}

func profileValuesKey(profile ColumnProfile) string {
	return fmt.Sprint(profile.SampleRows, "/", profile.HitRows, "/", profile.DistinctInSample, "/", profileTopKey(profile))
}

func attrNameOr(attributeID string, specAttr map[string]cubemodel.AttributeSpec, attrName map[string]string) string {
	if name := attrName[attributeID]; name != "" {
		return name
	}
	return attributeID
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedCountKeys(m map[string]int64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return m[out[i]] > m[out[j]] })
	return out
}
