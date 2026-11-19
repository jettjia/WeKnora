package ontology

// 推演报告:把一次沙盘推演的世界概要/态势/KPI/因果链渲染成可分享的 Markdown。
// 数据全部来自 simulation_* 克隆态与既有账本;报告明确标注"模拟结论,未写业务库"。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// SandboxReport 渲染世界的推演报告(Markdown)。
func (e *Engine) SandboxReport(ctx context.Context, tenantID uint64, userID, worldID string) (string, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return "", err
	}
	if err := e.authorizeActionPrincipal(ctx, tenantID, userID, w.DomainID, GrantViewer); err != nil {
		return "", err
	}
	dom, _ := e.repo.GetDomain(ctx, tenantID, w.DomainID)
	domName := w.DomainID
	if dom != nil {
		domName = dom.Name
	}
	cfg := parseWorldConfig(w.Config)
	posture := parseWorldPosture(w.Posture)
	ents, _ := e.sandboxRawEntities(ctx, w)
	rules, _ := e.ListSimRules(ctx, tenantID, userID, w.DomainID)
	ruleNames := map[string]string{}
	for _, r := range rules {
		ruleNames[r.ID] = r.Name
	}
	acts, _ := e.repo.ListActions(ctx, tenantID, w.DomainID)
	actNames := map[string]string{}
	for _, a := range acts {
		actNames[a.ID] = a.Name
	}

	var b strings.Builder
	wr := func(format string, args ...any) {
		fmt.Fprintf(&b, format+"\n", args...)
	}
	wr("# 沙盘推演报告 · %s", w.Name)
	wr("")
	wr("> 结论为沙盘模拟结果:全部推演发生在隔离克隆态(simulation_*),业务数据库零写入。")
	wr("")
	wr("## 世界概要")
	wr("")
	wr("| 项目 | 值 |")
	wr("|---|---|")
	wr("| 业务域 | %s |", domName)
	wr("| 状态 | %s |", worldStatusLabel(w.Status))
	wr("| 推演进度 | T%d(每 Tick %d 分钟) |", w.Tick, cfg.TickMinutes)
	wr("| 模拟时间 | %s |", w.SimTime.Format("2006-01-02 15:04"))
	wr("| 构建时间 | %s |", w.CreatedAt.Format("2006-01-02 15:04"))
	wr("| 克隆规模 | %d 实体(每对象上限 %d) |", len(ents), cfg.SamplePerObject)
	wr("| 构建人 | %s |", w.CreatedBy)
	wr("")

	wr("## 态势与风险")
	wr("")
	wr("- 态势:**%s**(健康度 %s,可控性 %s,活跃告警 %d)", postureStatusLabel(posture.Status), posture.Health, posture.Controllability, posture.Alerts)
	wr("- 摘要:%s", posture.Summary)
	if len(posture.Risks) > 0 {
		wr("")
		wr("| 风险实体 | 对象 | 风险分 | 原因 |")
		wr("|---|---|---|---|")
		for _, r := range posture.Risks {
			wr("| %s | %s | %.2f | %s |", r.Label, r.ObjectName, r.Score, strings.Join(r.Reasons, ";"))
		}
	}
	wr("")

	wr("## KPI")
	wr("")
	if len(cfg.Kpis) == 0 {
		wr("本世界未定义 KPI。")
	} else {
		kpis, _ := e.sandboxKpiHist(ctx, w, 0)
		first := map[string]float64{}
		latest := map[string]float64{}
		if len(kpis) > 0 {
			_ = json.Unmarshal(kpis[len(kpis)-1].Values, &latest) // sandboxKpiHist 按 tick 倒序,末行=最早
			_ = json.Unmarshal(kpis[0].Values, &first)
		}
		wr("| 指标 | 目标 | 最早 | 当前 | 变化 |")
		wr("|---|---|---|---|---|")
		for _, k := range cfg.Kpis {
			target := "—"
			if k.Target != 0 {
				target = fmtVal(k.Target)
			}
			from, hasF := first[k.Name]
			to, hasT := latest[k.Name]
			delta := "—"
			if hasF && hasT {
				delta = fmt.Sprintf("%+.4g", to-from)
			}
			fv, lv := "—", "—"
			if hasF {
				fv = fmtVal(from)
			}
			if hasT {
				lv = fmtVal(to)
			}
			wr("| %s | %s | %s | %s | %s |", k.Name, target, fv, lv, delta)
		}
	}
	wr("")

	l1, l2 := e.sandboxReportEffects(ctx, w)
	wr("## 行动与假设(L1 直接效果,最近 %d 条)", len(l1))
	wr("")
	if len(l1) == 0 {
		wr("尚无行动或假设注入。")
	} else {
		wr("| Tick | 来源 | 内容 |")
		wr("|---|---|---|")
		for _, ef := range l1 {
			wr("| T%d | %s | %s |", ef.Tick, sandboxEffectSource(ef, actNames, ruleNames), effectText(ef))
		}
	}
	wr("")
	wr("## 规则传播(L2 传导效果,最近 %d 条)", len(l2))
	wr("")
	if len(l2) == 0 {
		wr("推演窗口内没有规则传导。")
	} else {
		wr("| Tick | 规则 | 内容 |")
		wr("|---|---|---|")
		for _, ef := range l2 {
			wr("| T%d | %s | %s |", ef.Tick, sandboxEffectSource(ef, actNames, ruleNames), effectText(ef))
		}
	}
	wr("")
	wr("## 传播图")
	wr("")
	wr("- 因果链明细可在沙盘「推演传播」页签查看;本报告仅为文本摘要。")
	wr("")
	wr("---")
	wr("")
	wr("*报告生成时间:%s · 引擎:WeKnora 本体沙盘*", time.Now().Format("2006-01-02 15:04"))
	return b.String(), nil
}

// sandboxReportEffects 拉取 L1/L2 效果(各按 tick 倒序取最近 50 条)。
func (e *Engine) sandboxReportEffects(ctx context.Context, w *SimulationWorld) (l1, l2 []SimulationEffect) {
	all := []SimulationEffect{}
	e.repo.DB().WithContext(ctx).Where("world_id = ?", w.ID).
		Order("tick DESC, created_at DESC").Limit(200).Find(&all)
	for _, ef := range all {
		switch ef.Level {
		case EffectL1:
			if len(l1) < 50 {
				l1 = append(l1, ef)
			}
		case EffectL2:
			if len(l2) < 50 {
				l2 = append(l2, ef)
			}
		}
	}
	return l1, l2
}

// sandboxEffectSource 效果来源显示名(行动/假设/规则)。
func sandboxEffectSource(ef SimulationEffect, actNames, ruleNames map[string]string) string {
	if ef.ActionID == hypothesisActionID {
		return "假设注入"
	}
	if ef.ActionID != "" {
		if n := actNames[ef.ActionID]; n != "" {
			return "行动「" + n + "」"
		}
		return "行动"
	}
	if ef.RuleID != "" {
		if n := ruleNames[ef.RuleID]; n != "" {
			return "规则「" + n + "」"
		}
		return "规则"
	}
	return "系统"
}

// effectText 效果一句话(detail.desc 优先,回退 before→after)。
func effectText(ef SimulationEffect) string {
	var detail map[string]any
	_ = json.Unmarshal(ef.Detail, &detail)
	if d, ok := detail["desc"].(string); ok && strings.TrimSpace(d) != "" {
		return d
	}
	var before, after map[string]any
	_ = json.Unmarshal(ef.Before, &before)
	_ = json.Unmarshal(ef.After, &after)
	parts := []string{}
	for k, v := range after {
		parts = append(parts, fmt.Sprintf("%s: %v → %v", k, before[k], v))
	}
	if len(parts) == 0 {
		return "(登记,无值变更)"
	}
	return strings.Join(parts, "; ")
}

func worldStatusLabel(s string) string {
	if s == WorldArchived {
		return "已归档"
	}
	return "活跃"
}

func postureStatusLabel(s string) string {
	switch s {
	case PostureWatch:
		return "关注"
	case PostureAlert:
		return "告警"
	default:
		return "平稳"
	}
}
