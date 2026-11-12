package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// TestKgDomainRunNote 回归 O-1:未绑定业务域时必须在系统提示里说明本体能力关闭,
// 绑定域或模块未启用时不注入。
func TestKgDomainRunNote(t *testing.T) {
	t.Cleanup(func() { ontology.SetDefault(nil) })

	ontology.SetDefault(nil)
	require.Empty(t, kgDomainRunNote(nil, ""), "模块未启用时不注入")
	require.Empty(t, kgDomainRunNote([]string{"供应链域"}, ""))

	ontology.SetDefault(&ontology.Engine{})
	require.Empty(t, kgDomainRunNote([]string{"供应链域"}, "selected"), "已绑定域时不应提示能力关闭")
	note := kgDomainRunNote(nil, "")
	require.Contains(t, note, "no business domain bound")
	require.Contains(t, note, "kg_run_action")
	require.Contains(t, note, "kg_catalog")
	require.Contains(t, note, "graph_database_engine")
	require.Contains(t, note, "permissions")
}

// An "all domains" binding stores an empty ID list until the run expands it.
// The unbound note must not fire there: it would tell the model the tools are
// missing while the run is about to register them.
func TestKgDomainRunNoteAllModeIsNotUnbound(t *testing.T) {
	t.Cleanup(func() { ontology.SetDefault(nil) })
	ontology.SetDefault(&ontology.Engine{})

	require.Empty(t, kgDomainRunNote(nil, types.KgModeAll))
	require.NotEmpty(t, kgDomainRunNote(nil, types.KgModeSelected))
}
