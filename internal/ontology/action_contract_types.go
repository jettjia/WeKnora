package ontology

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

const actionContractFormat = 1

// ActionExecutionTarget contains only non-secret identity. Credentials are
// resolved at execution time and are never part of a run or model snapshot.
type ActionExecutionTarget struct {
	Kind         string `json:"kind"`
	ConnectionID string `json:"connectionId,omitempty"`
	ServiceID    string `json:"serviceId,omitempty"`
	TargetHash   string `json:"targetHash"`
	Transport    string `json:"transport,omitempty"`
	ToolName     string `json:"toolName,omitempty"`
	Schema       string `json:"schema,omitempty"`
}

// PublishedActionBinding pins an action's execution target at model publication.
// Error makes a definition explicitly non-executable; older snapshots have none.
type PublishedActionBinding struct {
	ActionID   string                `json:"actionId"`
	Target     ActionExecutionTarget `json:"target"`
	Config     types.JSON            `json:"config,omitempty"`
	RiskPolicy *RiskTypePolicy       `json:"riskPolicy,omitempty"`
	GuardHash  string                `json:"guardHash,omitempty"`
	Columns    []string              `json:"columns,omitempty"`
	Error      string                `json:"error,omitempty"`
}

// ActionContract is immutable once submitted. Params are covered by the same
// digest as the model definition. No client-supplied contract is trusted.
type ActionContract struct {
	Format         int                   `json:"format"`
	Source         string                `json:"source"`
	ModelVersionID string                `json:"modelVersionId,omitempty"`
	ModelVersion   string                `json:"modelVersion,omitempty"`
	Action         Action                `json:"action"`
	Attributes     []Attribute           `json:"attributes"`
	Params         types.JSON            `json:"params"`
	Target         ActionExecutionTarget `json:"target"`
	RiskPolicy     *RiskTypePolicy       `json:"riskPolicy,omitempty"`
	GuardHash      string                `json:"guardHash"`
	Columns        []string              `json:"columns,omitempty"`
}

// actionExecutionContext is short-lived runtime material. Never serialize it:
// Config/Connection/MCP may contain current credentials.
type actionExecutionContext struct {
	Contract       *ActionContract
	Config         ActionBindingConfig
	Connection     *Connection
	MCP            *actionMCPRuntime
	BeforeDispatch func(context.Context) error
}

type actionMCPRuntime struct {
	URL       string
	Transport string
	Headers   map[string]string
}

// actionExecutionOutcome distinguishes a safe pre-dispatch failure from an
// uncertain external effect. Unknown is never retryable.
type actionExecutionOutcome struct {
	Result    *RunActionResult
	Outcome   string
	Retryable bool
}

const (
	ActionOutcomeSuccess    = "success"
	ActionOutcomeNotStarted = "not_started"
	ActionOutcomeRejected   = "rejected"
	ActionOutcomeRolledBack = "rolled_back"
	ActionOutcomeUnknown    = "unknown"
)

// actionRulesOpener is injected only by local tests to use a scratch database.
type actionRulesOpener func(*Connection) (*gorm.DB, func(), error)
