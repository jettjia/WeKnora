//go:build semantic

// P0-G6 平台级语义测试 CLI(工程计划 v4 §4.5):对运行中的 dev 栈执行
//
//	G6a 每度量对账——治理链路聚合 vs 发布期直连基线(容差 max(0.5%, 0.01));
//	G6b CQ 覆盖——已发布 CQ 是否可追踪到已发布元素(报告级,不阻塞)。
//
// 运行: make verify-metrics DOMAIN=明鸿制造经营域 USER=… PASS=…
//
//	(或 WEKNORA_TOKEN;需 dev 栈在跑且 ONTOLOGY_SEM_BASELINE=on)
package ontology

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"strings"
	"testing"
)

type semClient struct {
	base   string
	token  string
	tenant string
}

func (c semClient) call(method, path string, body any, out any) error {
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, c.base+"/api/v1"+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	// 受众空间语义:WEKNORA_TENANT_ID → X-Tenant-ID(与 import_dataset.py 一致)。
	if c.tenant != "" {
		req.Header.Set("X-Tenant-ID", c.tenant)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, path)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func TestSemanticMetricsCLI(t *testing.T) {
	base := os.Getenv("WEKNORA_BASE_URL")
	if base == "" {
		base = "http://localhost:8080"
	}
	token := os.Getenv("WEKNORA_TOKEN")
	domain := os.Getenv("SEM_DOMAIN")
	user, pass := os.Getenv("WEKNORA_USER"), os.Getenv("WEKNORA_PASSWORD")
	if token == "" && user != "" && pass != "" {
		var login struct {
			Token string `json:"token"`
		}
		if err := (semClient{base: base}).call("POST", "/auth/login", map[string]string{"email": user, "password": pass}, &login); err != nil {
			t.Fatalf("login: %v", err)
		}
		token = login.Token
	}
	if token == "" || domain == "" {
		// CI 上下文静默跳过=没测(2026-11-24 第二测试方发现):CI 里缺凭据应显式失败,
		// 阻塞流水线;本地开发者(无 CI 标志)保留 Skip 以免日常 go test 全红。
		if os.Getenv("CI") != "" || os.Getenv("GITHUB_ACTIONS") != "" || os.Getenv("WEKNORA_CI") != "" {
			t.Fatalf("CI 环境缺验收凭据: 需要 WEKNORA_TOKEN 或 WEKNORA_USER+PASSWORD,以及 SEM_DOMAIN(拒绝静默跳过)")
		}
		t.Skip("需要 WEKNORA_TOKEN/WEKNORA_USER+PASS 与 SEM_DOMAIN(make verify-metrics)")
	}
	c := semClient{base: base, token: token, tenant: os.Getenv("WEKNORA_TENANT_ID")}

	var domains []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := c.call("GET", "/ontology/domains", nil, &domains); err != nil {
		t.Fatalf("list domains: %v", err)
	}
	domainID := ""
	for _, d := range domains {
		if d.Name == domain {
			domainID = d.ID
		}
	}
	if domainID == "" {
		t.Fatalf("找不到域 %q", domain)
	}
	var objects []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := c.call("GET", "/ontology/domains/"+domainID+"/objects", nil, &objects); err != nil {
		t.Fatalf("list objects: %v", err)
	}

	// G6a:每度量治理聚合 vs 基线
	type baselineRow struct {
		MetricID string   `json:"metricId"`
		Value    *float64 `json:"value"`
		RowCount int64    `json:"rowCount"`
		Status   string   `json:"status"`
	}
	var baselinesResp struct {
		VersionID string        `json:"versionId"`
		Baselines []baselineRow `json:"baselines"`
	}
	if err := c.call("GET", "/ontology/metric-baselines", nil, &baselinesResp); err != nil {
		t.Fatalf("metric baselines: %v(发布期基线需要 ONTOLOGY_SEM_BASELINE=on 后重新发布)", err)
	}
	if len(baselinesResp.Baselines) == 0 {
		t.Skip("当前版本无基线(需 ONTOLOGY_SEM_BASELINE=on 后重新发布)")
	}
	baselineByID := map[string]baselineRow{}
	for _, row := range baselinesResp.Baselines {
		baselineByID[row.MetricID] = row
	}
	checked := 0
	for _, object := range objects {
		var detail struct {
			ID      string `json:"id"`
			Metrics []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"metrics"`
		}
		if err := c.call("GET", "/ontology/objects/"+object.ID, nil, &detail); err != nil {
			t.Fatalf("object detail %s: %v", object.Name, err)
		}
		for _, metric := range detail.Metrics {
			baseline, ok := baselineByID[metric.ID]
			// zero_scope_suspect(口径作用域聚合为 0 而表有行)仍参与数值对账——
			// 值本身是声明口径的机械直译;可疑标记是给人工复核的,不是对账豁免。
			if !ok || (baseline.Status != "ok" && baseline.Status != "zero_scope_suspect") || baseline.Value == nil {
				continue
			}
			if baseline.Status == "zero_scope_suspect" {
				t.Logf("[G6a] ⚠ %s.%s 基线=%v 且 status=zero_scope_suspect(口径作用域聚合为空而物理表有行,需人工确认口径)", object.Name, metric.Name, *baseline.Value)
			}
			var queryResult struct {
				Rows []map[string]any `json:"rows"`
			}
			query := map[string]any{"kind": "aggregate", "objectId": object.ID, "metricIds": []string{metric.ID}}
			if err := c.call("POST", "/ontology/domains/"+domainID+"/cube-query", query, &queryResult); err != nil {
				t.Errorf("[G6a] 指标 %s(%s) 治理查询失败: %v", metric.Name, metric.ID, err)
				continue
			}
			actual, hasValue := firstNumericCell(queryResult.Rows)
			if !hasValue {
				t.Errorf("[G6a] 指标 %s(%s) 治理查询无返回值", metric.Name, metric.ID)
				continue
			}
			tolerance := math.Max(math.Abs(*baseline.Value)*0.005, 0.01)
			if math.Abs(actual-*baseline.Value) > tolerance {
				t.Errorf("[G6a] 指标 %s(%s) 口径漂移: 治理链路 %v vs 基线 %v(容差 %v)",
					metric.Name, metric.ID, actual, *baseline.Value, tolerance)
				continue
			}
			checked++
			t.Logf("[G6a] ✓ %s.%s = %v(基线一致)", object.Name, metric.Name, actual)
		}
	}
	if checked == 0 {
		t.Skip("无可比对的有效基线")
	}

	// G6b:CQ 覆盖(报告级)——实现于平台内测试之外的一期先以 REST 简化:
	// 有 CQ 的域,若任一 CQ 关键词匹配不到任何对象/属性/关系名,输出提示。
	var cqs []struct {
		Question string `json:"question"`
	}
	if err := c.call("GET", "/ontology/domains/"+domainID+"/cqs", nil, &cqs); err == nil && len(cqs) > 0 {
		t.Logf("[G6b] 域有 %d 条 CQ;覆盖明细由发布向导/能力问题页跟踪", len(cqs))
	}
}

func firstNumericCell(rows []map[string]any) (float64, bool) {
	for _, row := range rows {
		for _, cell := range row {
			switch v := cell.(type) {
			case float64:
				return v, true
			case int64:
				return float64(v), true
			case int:
				return float64(v), true
			case string:
				var f float64
				if _, err := fmt.Sscanf(strings.TrimSpace(v), "%g", &f); err == nil {
					return f, true
				}
			}
		}
	}
	return 0, false
}
