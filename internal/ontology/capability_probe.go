package ontology

import (
	"context"
)

// ProbeDomainCapabilities 对报告里连接类 unconfirmed 条目做一次真实握手
// （复用 TestConnection：TCP/鉴权/SELECT 1，不读业务行），然后返回刷新后的
// 报告。未验证 ≠ 不可用：探测把"连接从未测过"变成有证据的 ok/fail，报告
// 据此把条目升到 ready 或 blocked，而不是停在 unconfirmed。
func (e *Engine) ProbeDomainCapabilities(ctx context.Context, tenantID uint64, userID, domainID, source, versionID string) (*CapabilityReport, int, error) {
	report, err := e.DomainCapabilities(ctx, tenantID, userID, domainID, source, versionID)
	if err != nil {
		return nil, 0, err
	}
	probed := map[string]bool{}
	for _, item := range report.Items {
		if item.Readiness != "unconfirmed" || item.ConnectionID == "" || probed[item.ConnectionID] {
			continue
		}
		probed[item.ConnectionID] = true
		// 探测失败时 TestConnection 已把状态落库为 fail 并以 error 返回;
		// 失败本身就是证据,继续探测其余连接,不中断整轮。
		_, _ = e.TestConnection(ctx, tenantID, userID, item.ConnectionID)
	}
	if len(probed) == 0 {
		return report, 0, nil
	}
	fresh, err := e.DomainCapabilities(ctx, tenantID, userID, domainID, source, versionID)
	if err != nil {
		return report, len(probed), err
	}
	return fresh, len(probed), nil
}
