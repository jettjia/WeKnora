package service

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

var (
	errCQSpecNoJSON  = errors.New("生成模型未返回 JSON 对象")
	errCQSpecNoModel = errors.New("没有可用的对话模型，请先在模型管理中配置")
)

// OntologySpecGenerator M1 的生产 CQ 验证规格生成器：租户可用对话模型上的
// 一次性补全。实现 ontology.CQSpecGenerator seam（internal/ontology 不反向
// 依赖本层）。模型选择沿用知识库摘要的兜底链：ListModels → PickChatModel。
type OntologySpecGenerator struct {
	modelService interfaces.ModelService

	mu      sync.Mutex
	lastID  string
	lastSrc string
}

func NewOntologySpecGenerator(modelService interfaces.ModelService) *OntologySpecGenerator {
	return &OntologySpecGenerator{modelService: modelService}
}

// Model 返回最近一次实际使用的模型 ID（审计用）；未调用过时尽力预选。
func (g *OntologySpecGenerator) Model() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastID
}

const cqSpecSystemPrompt = `你是本体建模平台的能力问题(CQ)验证规格生成器。输入是一个业务问题与该域已发布的对象/属性清单，输出一个"验证规格"JSON，平台会对真实数据执行受限查询并断言结果形态。

严格输出契约：
1. 只输出一个 JSON 对象：不要 markdown 代码块、不要解释、不要多余字段。
2. 形如 {"format":1,"kind":"object_query","objectId":"<对象ID>","filters":[{"attributeId":"<属性ID>","value":"<字面值>"}],"limit":N,"assertions":[...]}
3. assertions 只允许三种：{"kind":"non_empty"}、{"kind":"column_present","attributeId":"..."}、{"kind":"sample_min_rows","minimum":K}（1≤K≤limit）。
4. 必须包含 non_empty 或 sample_min_rows 之一（数据存在性断言）。
5. objectId 必须取自清单对象；attributeId 必须取自所选对象的属性且 Filterable=true 才能进 filters；assertions 里 column_present 的属性也必须是该对象的。
6. filters 的 value 必须是问题中明确出现的字面值（状态、类别、名称等）；问题没有给出具体值就不要加 filters。
7. 1≤limit≤50，建议 5-20；filters 不超过 4 个。
8. 选择的对象必须与问题语义最匹配；宁可简单（non_empty + 关键列 column_present）也不要编造不存在的过滤值。`

// GenerateSpec 一次性补全：输入 CQ 与发布定义级上下文，返回纯 JSON 字符串。
func (g *OntologySpecGenerator) GenerateSpec(ctx context.Context, req ontology.CQSpecPrompt) (string, error) {
	modelID, err := g.pickModel(ctx)
	if err != nil {
		return "", err
	}
	chatModel, err := g.modelService.GetChatModel(ctx, modelID)
	if err != nil {
		return "", err
	}
	messages := []chat.Message{
		{Role: "system", Content: cqSpecSystemPrompt},
		{Role: "user", Content: ontology.CQSpecPromptJSON(req)},
	}
	resp, err := chatModel.Chat(ctx, messages, &chat.ChatOptions{Temperature: 0.1, MaxTokens: 800})
	if err != nil {
		return "", err
	}
	out := extractCQSpecJSON(resp.Content)
	if out == "" {
		logger.Infof(ctx, "[ontology][cq-gen] model %s returned no JSON object", modelID)
		return "", errCQSpecNoJSON
	}
	return out, nil
}

// pickModel 选租户可用对话模型；记住选择以便审计。
func (g *OntologySpecGenerator) pickModel(ctx context.Context) (string, error) {
	models, err := g.modelService.ListModels(ctx)
	if err != nil {
		return "", err
	}
	m := types.PickChatModel(models, "")
	if m == nil {
		return "", errCQSpecNoModel
	}
	g.mu.Lock()
	g.lastID, g.lastSrc = m.ID, m.Name
	g.mu.Unlock()
	return m.ID, nil
}

// extractCQSpecJSON 从模型输出里裁出第一个完整 JSON 对象（容忍代码围栏与前后闲话）。
func extractCQSpecJSON(content string) string {
	start := strings.Index(content, "{")
	if start < 0 {
		return ""
	}
	depth := 0
	inStr := false
	esc := false
	for i := start; i < len(content); i++ {
		r := content[i]
		if inStr {
			if esc {
				esc = false
			} else if r == '\\' {
				esc = true
			} else if r == '"' {
				inStr = false
			}
			continue
		}
		switch r {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return content[start : i+1]
			}
		}
	}
	return ""
}
