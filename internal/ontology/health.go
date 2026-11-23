package ontology

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/gin-gonic/gin"
)

// T1 卫生 #3:聚合健康端点(试点监控)。
// 判定线:任一依赖 fail → status=degraded(端点本身恒 200,脚本读 status 字段)。
// 范围 = 本模块的三个运行依赖:postgres(平台状态)、cube(受治理执行)、
// semantica 引擎(图谱)。redis 属平台层,由容器健康检查与 /health 覆盖,
// 不在此重复;端点无鉴权面,载荷只有依赖状态,不携带任何业务/物理细节。

// DependencyHealth is one dependency's probe result.
type DependencyHealth struct {
	Name      string `json:"name"`
	Status    string `json:"status"` // ok | fail | disabled
	LatencyMS int64  `json:"latencyMs"`
	Detail    string `json:"detail,omitempty"`
}

// HealthReport aggregates the module's runtime dependencies.
type HealthReport struct {
	Status       string             `json:"status"` // ok | degraded
	CheckedAt    time.Time          `json:"checkedAt"`
	Dependencies []DependencyHealth `json:"dependencies"`
}

// HealthReport probes postgres / cube / semantica engine with a 2s budget each.
func (e *Engine) HealthReport(ctx context.Context) *HealthReport {
	report := &HealthReport{Status: "ok", CheckedAt: time.Now().UTC(), Dependencies: []DependencyHealth{}}
	fail := func(dep DependencyHealth) {
		dep.Status = "fail"
		report.Dependencies = append(report.Dependencies, dep)
		report.Status = "degraded"
	}
	ok := func(dep DependencyHealth) {
		dep.Status = "ok"
		report.Dependencies = append(report.Dependencies, dep)
	}
	disabled := func(name string) {
		report.Dependencies = append(report.Dependencies, DependencyHealth{Name: name, Status: "disabled"})
	}

	// 1) postgres:平台状态的唯一存放处,挂了等于整个模块不可用。
	{
		start := time.Now()
		pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := e.repo.DB().WithContext(pctx).Exec("SELECT 1").Error
		cancel()
		dep := DependencyHealth{Name: "postgres", LatencyMS: time.Since(start).Milliseconds()}
		if err != nil {
			dep.Detail = "SELECT 1 failed"
			fail(dep)
		} else {
			ok(dep)
		}
	}
	// 2) cube:受治理执行通道。任何 HTTP 响应(含 401/404)即证明可达。
	{
		if e.cube == nil || !e.cube.config.Enabled || e.cube.config.URL == "" {
			disabled("cube")
		} else {
			start := time.Now()
			status, err := probeHTTP(ctx, e.cube.config.URL, 2*time.Second)
			dep := DependencyHealth{Name: "cube", LatencyMS: time.Since(start).Milliseconds()}
			if err != nil {
				dep.Detail = "unreachable"
				fail(dep)
			} else {
				dep.Detail = fmt.Sprintf("http %d", status)
				ok(dep)
			}
		}
	}
	// 3) semantica 引擎:图谱/投影执行器。
	{
		if e.cfg.EngineURL == "" {
			disabled("engine")
		} else {
			start := time.Now()
			status, err := probeHTTP(ctx, e.cfg.EngineURL, 2*time.Second)
			dep := DependencyHealth{Name: "engine", LatencyMS: time.Since(start).Milliseconds()}
			if err != nil {
				dep.Detail = "unreachable"
				fail(dep)
			} else {
				dep.Detail = fmt.Sprintf("http %d", status)
				ok(dep)
			}
		}
	}
	return report
}

// probeHTTP returns the response status code; any completed HTTP exchange
// (even 401/404) proves reachability, which is all a health check needs.
func probeHTTP(ctx context.Context, url string, timeout time.Duration) (int, error) {
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

// OntologyHealth serves GET /api/v1/ontology/healthz (public, no middleware):
// always HTTP 200; consumers evaluate the status field. Path is healthz to
// avoid colliding with the existing viewer-authed /ontology/health (引擎心跳卡).
func (h *Handler) OntologyHealth(c *gin.Context) {
	report := h.engine.HealthReport(c.Request.Context())
	if report.Status != "ok" {
		logger.Warnf(c.Request.Context(), "[ontology] health degraded: %+v", report.Dependencies)
	}
	c.JSON(http.StatusOK, report)
}
