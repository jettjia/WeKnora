package types

import "context"

// AI 数字孪生后端生成契约。定义在 types 是为了让 application/service 实现执行器
// 时不必反向依赖 ontology 模块。

type TwinRunExecutionRequest struct {
	RunID      string
	TenantID   uint64
	UserID     string
	DomainID   string
	SceneID    string
	SceneTitle string
	AgentID    string
	Skills     []string
	Prompt     string
	Mode       string
}

type TwinRunArtifact struct {
	Index    int
	FileName string
	HTML     string
}

type TwinRunExecutionResult struct {
	SessionID          string
	UserMessageID      string
	AssistantMessageID string
	AgentName          string
	ModelID            string
	Answer             string
	Usage              JSON
	Artifacts          []TwinRunArtifact
}

type TwinRunExecutor interface {
	Execute(ctx context.Context, req TwinRunExecutionRequest) (*TwinRunExecutionResult, error)
}
