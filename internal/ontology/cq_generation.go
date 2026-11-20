package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// M1：CQ 验证规格批量生成（三轮评审定稿 2026-11-19）。
//
// 质量门（阴性对照 v1，机制判别力测试）：
//   - 正向：生成的 spec 落库后跑 VerifyCQ，真实数据必须 passed；
//   - 阴性：把 spec 的一个过滤值替换为哨兵值（必然 0 行）再跑，必须
//     assertion_failed。若阴性也 passed，说明该 spec 验证不出错误
//     （"验证器验证不出错误等于没有验证器"）→ 判废：清空 spec、不计覆盖；
//   - 生成器质量分 = 阴性捕获率（captured / (verified + double_pass)），
//     健康分接入在后续批次，本批次先落批报告与审计。
//   - 阳性非 passed（数据不符/源错误/依赖未就绪）同样不保留 spec：
//     生成的猜测不成立时留给人工判断，而不是把失败包装成已验证。

// CQSpecGenerator LLM 规格生成 seam。生产实现见 application 层
// OntologySpecGenerator（modelService.GetChatModel 一次性补全）；
// 测试注入 fake。nil = 批量生成端点直接报"未配置生成模型"。
type CQSpecGenerator interface {
	// Model 返回模型标识（审计与幂等：换模型可整体重生成）。
	Model() string
	// GenerateSpec 输入问题与发布模型定义级上下文，返回严格 spec JSON
	//（format 1 object_query）。实现方负责把模型输出裁剪为纯 JSON。
	GenerateSpec(ctx context.Context, req CQSpecPrompt) (string, error)
}

// CQSpecPrompt 只含发布定义级数据：对象/属性名与类型、描述、是否可过滤。
// 不含行级数据、物理凭据或掩码属性。
type CQSpecPrompt struct {
	Question   string
	DomainName string
	Objects    []CQSpecObjectInfo
}

type CQSpecObjectInfo struct {
	ID          string
	Name        string
	Description string
	Attributes  []CQSpecAttrInfo
}

type CQSpecAttrInfo struct {
	ID         string
	Name       string
	Type       string
	Filterable bool // 已发布且未命中掩码/PII
}

// SetCQSpecGenerator 注入生产生成器；nil 关闭批量生成能力。
func (e *Engine) SetCQSpecGenerator(g CQSpecGenerator) {
	e.cqSpecGenerator = g
}

// CQGenerationOutcome 单条 CQ 的批处理结果。
type CQGenerationOutcome struct {
	CQID     string `json:"cqId"`
	Question string `json:"question"`
	Outcome  string `json:"outcome"` // verified | invalid_spec | negative_control_failed | data_mismatch | source_error | generator_error
	Reason   string `json:"reason,omitempty"`
}

// CQGenerationReport 批量生成结果。CaptureRate = 阴性捕获率：
// captured/(verified+double_pass)，无样本时为 0。
type CQGenerationReport struct {
	Total          int                  `json:"total"`
	Verified       int                  `json:"verified"`
	RejectedSpec   int                  `json:"rejectedSpec"`
	DoublePass     int                  `json:"doublePass"`
	DataMismatch   int                  `json:"dataMismatch"`
	SourceError    int                  `json:"sourceError"`
	GeneratorError int                  `json:"generatorError"`
	CaptureRate    float64              `json:"captureRate"`
	Outcomes       []CQGenerationOutcome `json:"outcomes"`
}

// cqNegativeSentinel 阴性对照哨兵过滤值：合法可过滤文本（safeCQFilterValue
// 通过），但正常数据不会出现——阴性 run 期望 0 行触发 non_empty 失败。
const cqNegativeSentinel = "__nc_no_match_0"

// cqSpecGeneratorState LLM 生成器（nil=未配置）。见 service.go Engine。
// cqBatchGenerateLimit 单次端点调用处理的 CQ 上限（LLM 串行，防请求超时）。
const cqBatchGenerateLimit = 12

// GenerateCQVerifications 批量为"已覆盖但未配验证"的 CQ 生成并验证规格。
// 编辑者门禁；逐条隔离：单条失败不影响其余；全程使用当前发布版本。
func (e *Engine) GenerateCQVerifications(ctx context.Context, tenantID uint64, userID, domainID string, cqIDs []string) (*CQGenerationReport, error) {
	if e.cqSpecGenerator == nil {
		return nil, invalidInput("未配置验证规格生成模型，请联系管理员")
	}
	if err := e.cqAuthorizeEditor(ctx, tenantID, userID, domainID); err != nil {
		return nil, err
	}
	view, err := e.LoadPublishedReadView(ctx, tenantID, "")
	if err != nil {
		return nil, invalidInput("没有可验证的完整发布版本，请先发布模型")
	}
	// 发布定义级上下文：域内对象 + 非掩码属性（可过滤=true）。
	promptObjects := cqSpecPromptObjects(view, domainID)
	if len(promptObjects) == 0 {
		return nil, invalidInput("该域没有已发布对象，无法生成验证规格")
	}
	workspaceObjects, err := e.repo.ListObjects(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}

	wanted := map[string]bool{}
	for _, id := range cqIDs {
		wanted[id] = true
	}
	cqs, err := e.repo.ListCQs(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	pending := make([]CompetencyQuestion, 0, len(cqs))
	for _, q := range cqs {
		if len(q.VerificationSpec) > 0 {
			continue
		}
		if len(wanted) > 0 && !wanted[q.ID] {
			continue
		}
		pending = append(pending, q)
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].CreatedAt.Before(pending[j].CreatedAt) })
	if len(pending) > cqBatchGenerateLimit {
		pending = pending[:cqBatchGenerateLimit]
	}

	report := &CQGenerationReport{Total: len(pending), Outcomes: []CQGenerationOutcome{}}
	captured, discriminating := 0, 0
	for _, q := range pending {
		outcome := e.generateOneCQVerification(ctx, tenantID, userID, view, workspaceObjects, promptObjects, q)
		report.Outcomes = append(report.Outcomes, outcome)
		switch outcome.Outcome {
		case "verified":
			report.Verified++
			discriminating++
			captured++
		case "invalid_spec":
			report.RejectedSpec++
		case "negative_control_failed":
			report.DoublePass++
			discriminating++
		case "data_mismatch":
			report.DataMismatch++
		case "source_error":
			report.SourceError++
		case "generator_error":
			report.GeneratorError++
		}
	}
	if discriminating > 0 {
		report.CaptureRate = float64(captured) / float64(discriminating)
	}
	e.audit(ctx, tenantID, userID, "cq.verification.batch_generate", "domain:"+domainID, map[string]any{
		"total": report.Total, "verified": report.Verified, "doublePass": report.DoublePass,
		"captureRate": report.CaptureRate, "generator": e.cqSpecGenerator.Model(),
	})
	return report, nil
}

// generateOneCQVerification 单条流水线：生成 → 校验引用 → 落库 → 正向 run
// → 阴性变体 run → 按"正向 passed 且阴性 failed"决定保留或回滚。
func (e *Engine) generateOneCQVerification(
	ctx context.Context, tenantID uint64, userID string,
	view *PublishedReadView, workspaceObjects []Object,
	promptObjects []CQSpecObjectInfo, q CompetencyQuestion,
) CQGenerationOutcome {
	outcome := CQGenerationOutcome{CQID: q.ID, Question: q.Question}
	domainName := ""
	if d, ok := view.domains[q.DomainID]; ok {
		domainName = d.Name
	}
	raw, err := e.cqSpecGenerator.GenerateSpec(ctx, CQSpecPrompt{
		Question: q.Question, DomainName: domainName, Objects: promptObjects,
	})
	if err != nil {
		outcome.Outcome, outcome.Reason = "generator_error", truncRunes(err.Error(), 200)
		return outcome
	}
	spec, err := parseCQVerificationSpec(types.JSON(raw))
	if err != nil {
		outcome.Outcome, outcome.Reason = "invalid_spec", truncRunes(err.Error(), 200)
		return outcome
	}
	// 引用校验两遍：发布态（运行语义）与工作区态（落库校验用同一套）。
	if err := validateCQVerificationSpec(spec, q.DomainID, view.state.Objects, view.state.Attributes); err != nil {
		outcome.Outcome, outcome.Reason = "invalid_spec", truncRunes(err.Error(), 200)
		return outcome
	}
	workspaceAttrs, err := e.repo.ListAttributes(ctx, tenantID, spec.ObjectID)
	if err != nil {
		outcome.Outcome, outcome.Reason = "invalid_spec", "读取工作区属性失败"
		return outcome
	}
	if err := validateCQVerificationSpec(spec, q.DomainID, workspaceObjects, workspaceAttrs); err != nil {
		outcome.Outcome, outcome.Reason = "invalid_spec", truncRunes(err.Error(), 200)
		return outcome
	}
	// 生成契约：必须含 non_empty 或 sample_min_rows——只验列存在的 spec
	// 对"数据为空"不敏感，阴性对照无从谈起。
	hasExistence := false
	for _, a := range spec.Assertions {
		if a.Kind == "non_empty" || a.Kind == "sample_min_rows" {
			hasExistence = true
			break
		}
	}
	if !hasExistence {
		outcome.Outcome, outcome.Reason = "invalid_spec", "缺少 non_empty/sample_min_rows 断言，无法判别数据存在性"
		return outcome
	}

	// 生成期自检：直接带 spec 跑执行核心（发布读路径零写入的纪律不变——
	// run 是证据行，spec 只有质量门全过才落库；验证"规格在发布版本里"的
	// 治理级验证由发布后的正常 VerifyCQ 承担）。
	selfCheck := func(s *CQVerificationSpec) *CQValidationRun {
		run := &CQValidationRun{ID: newID(), TenantID: tenantID, DomainID: q.DomainID, CQID: q.ID,
			ModelVersionID: view.VersionID(), ModelVersion: view.VersionName(), RequestedBy: userID,
			CreatedAt: time.Now(), Status: "unsupported", Checks: types.JSON("[]")}
		specJSON, _ := json.Marshal(s)
		run.SpecHash, _ = cqSpecHash(specJSON)
		if err := e.runCQValidationCore(ctx, tenantID, userID, view, &q, s, run, false); err != nil {
			run.Status, run.ErrorCode = "source_error", "self_check_error"
		}
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		completed, ferr := e.finishCQVerification(finishCtx, run, userID, time.Now())
		if ferr != nil {
			logger.Infof(ctx, "[ontology][cq-gen] self-check run persist failed cq=%s: %v", q.ID, ferr)
			return run
		}
		return completed
	}

	posRun := selfCheck(spec)
	if posRun.Status != "passed" {
		switch {
		case posRun.Status == "assertion_failed":
			outcome.Outcome, outcome.Reason = "data_mismatch", "正向验证 assertion_failed：" + posRun.ErrorCode
		case posRun.Status == "source_error" || posRun.Status == "stale" || posRun.Status == "blocked" || posRun.Status == "unsupported":
			outcome.Outcome, outcome.Reason = "source_error", "正向验证 "+posRun.Status+"："+posRun.ErrorCode
		default:
			outcome.Outcome, outcome.Reason = "data_mismatch", "正向验证 "+posRun.Status+"："+posRun.ErrorCode
		}
		return outcome
	}
	// 阴性对照：哨兵过滤值 → 期望 assertion_failed。阴性匹配到行说明
	// 该 spec 区分不出错误数据（"验证器验证不出错误等于没有验证器"）→ 判废。
	negSpec := negControlSpec(spec, view.state.Attributes)
	negRun := selfCheck(negSpec)
	switch negRun.Status {
	case "assertion_failed":
		// 质量门全过：此时才落库 spec（UpdateCQ 内还有一层工作区校验）。
		current, err := e.repo.GetCQ(ctx, tenantID, q.ID)
		if err != nil {
			outcome.Outcome, outcome.Reason = "generator_error", "读取工作区 CQ 失败"
			return outcome
		}
		current.VerificationSpec = types.JSON(raw)
		if _, err := e.UpdateCQ(ctx, tenantID, userID, current); err != nil {
			outcome.Outcome, outcome.Reason = "invalid_spec", truncRunes(err.Error(), 200)
			return outcome
		}
		outcome.Outcome = "verified"
		return outcome
	case "passed":
		outcome.Outcome, outcome.Reason = "negative_control_failed", "阴性对照未失败：该 spec 区分不出错误数据，判废"
		return outcome
	default:
		// 阴性 run 因环境原因没跑到断言：机制证据不足，按未验证处理。
		outcome.Outcome, outcome.Reason = "source_error", "阴性 run "+negRun.Status+"："+negRun.ErrorCode
		return outcome
	}
}

// revertCQSpec 判废/失败时清空工作区 spec（不删除任何 CQValidationRun——
// 它们是审计证据）。注意不能走 UpdateCQ：它对空 spec 有"回填旧值"语义，
// 清空会被静默撤销——这里必须直接 Save。
func (e *Engine) revertCQSpec(ctx context.Context, tenantID uint64, userID, cqID string) {
	current, err := e.repo.GetCQ(ctx, tenantID, cqID)
	if err != nil {
		return
	}
	current.VerificationSpec = nil
	if err := e.cqAuthorizeEditor(ctx, tenantID, userID, current.DomainID); err != nil {
		logger.Infof(ctx, "[ontology][cq-gen] revert spec unauthorized cq=%s: %v", cqID, err)
		return
	}
	if err := e.repo.SaveCQ(ctx, current); err != nil {
		logger.Infof(ctx, "[ontology][cq-gen] revert spec failed cq=%s: %v", cqID, err)
	}
}

// negControlSpec 阴性变体：优先改写第一个过滤器的值为哨兵；无过滤器时在
// 一个未过滤且可过滤的属性上追加哨兵过滤。生成的变体必然 0 行。
func negControlSpec(spec *CQVerificationSpec, attrs []Attribute) *CQVerificationSpec {
	out := *spec
	out.Filters = make([]CQFilter, len(spec.Filters))
	copy(out.Filters, spec.Filters)
	filtered := map[string]bool{}
	for _, f := range out.Filters {
		filtered[f.AttributeID] = true
	}
	if len(out.Filters) > 0 {
		out.Filters[0].Value = cqNegativeSentinel
		return &out
	}
	// 找第一个未出现在过滤器里的属性（validateCQVerificationSpec 已确认可过滤）。
	usedInAssertions := map[string]bool{}
	for _, a := range spec.Assertions {
		if a.AttributeID != "" {
			usedInAssertions[a.AttributeID] = true
		}
	}
	for _, a := range attrs {
		if !filtered[a.ID] && !usedInAssertions[a.ID] {
			out.Filters = append(out.Filters, CQFilter{AttributeID: a.ID, Value: cqNegativeSentinel})
			return &out
		}
	}
	// 全部属性都被过滤/断言占用：退而求其次改写第一个过滤器值（上面已处理
	// 有过滤器的情况），到这里说明原 spec 无过滤器且属性全被断言引用——
	// 用第一个断言引用的属性做过滤器。
	for _, a := range spec.Assertions {
		if a.AttributeID != "" {
			out.Filters = append(out.Filters, CQFilter{AttributeID: a.AttributeID, Value: cqNegativeSentinel})
			return &out
		}
	}
	return &out
}

// cqSpecPromptObjects 发布定义级上下文：域内对象 + 未掩码属性。
func cqSpecPromptObjects(view *PublishedReadView, domainID string) []CQSpecObjectInfo {
	objects := make([]Object, 0)
	for _, o := range view.state.Objects {
		if o.DomainID == domainID {
			objects = append(objects, o)
		}
	}
	sort.Slice(objects, func(i, j int) bool { return objects[i].ID < objects[j].ID })
	out := make([]CQSpecObjectInfo, 0, len(objects))
	for _, o := range objects {
		info := CQSpecObjectInfo{ID: o.ID, Name: o.Name, Description: strings.TrimSpace(o.Description)}
		for _, a := range view.state.Attributes {
			if a.ObjectID != o.ID {
				continue
			}
			level, _ := matchPII(a.Name, a.Note, a.Bind)
			filterable := level == "" && (a.Mask == "" || a.Mask == MaskNone)
			info.Attributes = append(info.Attributes, CQSpecAttrInfo{ID: a.ID, Name: a.Name, Type: a.Type, Filterable: filterable})
		}
		out = append(out, info)
	}
	return out
}

// CQSpecPromptJSON 供生成器实现组装提示词时使用：把上下文压成紧凑 JSON。
func CQSpecPromptJSON(req CQSpecPrompt) string {
	b, err := json.Marshal(map[string]any{"question": req.Question, "domain": req.DomainName, "objects": req.Objects})
	if err != nil {
		return fmt.Sprintf(`{"question":%q,"domain":%q}`, req.Question, req.DomainName)
	}
	return string(b)
}
