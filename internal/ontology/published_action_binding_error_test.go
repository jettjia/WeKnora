package ontology

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// The publication must expose why an action could not freeze, but never a raw
// driver/parser message. Constructed validation text is safe and tells the model
// which reference to repair; unknown errors stay generic.
func TestSafeActionCaptureErrorNamesSafeCauses(t *testing.T) {
	require.Contains(t, safeActionCaptureError(invalidInput("行动风险策略不可用，请重新提交")), "行动风险策略不可用")
	require.Contains(t, safeActionCaptureError(forbidden("行动连接已停用")), "行动连接已停用")

	raw := errors.New("driver: password=secret; select * from users")
	got := safeActionCaptureError(raw)
	require.Equal(t, "行动执行绑定无法安全冻结，请修复配置后重新发布", got)
	require.NotContains(t, got, "secret")
	require.NotContains(t, got, "select")
}
