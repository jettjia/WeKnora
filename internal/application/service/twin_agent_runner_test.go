package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestValidateTwinRunSkills(t *testing.T) {
	tests := []struct {
		name     string
		mode     string
		selected []string
		request  []string
		wantErr  bool
	}{
		{name: "all accepts any skill", mode: "all", request: []string{"ai-twin-scene"}},
		{name: "all accepts no pin", mode: "all"},
		{name: "selected accepts enabled", mode: "selected", selected: []string{"ai-twin-scene"}, request: []string{"ai-twin-scene"}},
		{name: "selected rejects unknown", mode: "selected", selected: []string{"other"}, request: []string{"ai-twin-scene"}, wantErr: true},
		{name: "selected with no pin inherits agent selection", mode: "selected", selected: []string{"ai-twin-scene"}},
		{name: "none rejects any skill", mode: "none", request: []string{"ai-twin-scene"}, wantErr: true},
		{name: "empty mode rejects", mode: "", request: []string{"ai-twin-scene"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := &types.CustomAgent{Config: types.CustomAgentConfig{
				SkillsSelectionMode: tt.mode,
				SelectedSkills:      tt.selected,
			}}
			err := validateTwinRunSkills(agent, tt.request)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestTwinAgentRunnerRequiresDependencies(t *testing.T) {
	runner := &TwinAgentRunner{}
	_, err := runner.Execute(context.Background(), types.TwinRunExecutionRequest{})
	require.Error(t, err)
}
