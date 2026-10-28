package ontology

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTwinSceneLifecycle 生成 → 列表(不含 HTML) → 详情(含 HTML) → 发布 → 删除。
func TestTwinSceneLifecycle(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "设备维保域", Status: StatusActive})
	require.NoError(t, err)
	grade, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "设备", Alias: "工业设备", Status: ObjectPublished})
	require.NoError(t, err)
	work, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "工单", Status: ObjectPublished})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{ObjectID: grade.ID, Name: "设备编号", Type: AttrString})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{ObjectID: grade.ID, Name: "温度", Type: AttrDecimal})
	require.NoError(t, err)
	_, err = eng.CreateRelation(ctx, tenant, user, &Relation{
		DomainID: dom.ID, Name: "设备工单", FromObjectID: grade.ID, ToObjectID: work.ID, Status: ObjectPublished,
	})
	require.NoError(t, err)

	scene, err := eng.GenerateTwinScene(ctx, tenant, user, TwinSceneGenInput{
		DomainID: dom.ID,
		Prompt:   "生成设备维保监控大屏,突出高温告警设备",
	})
	require.NoError(t, err)
	require.NotEmpty(t, scene.ID)
	require.Equal(t, TwinSceneDraft, scene.Status)
	require.Contains(t, scene.Title, "设备维保域")
	require.Contains(t, scene.DomainName, "设备维保域")
	require.NotEmpty(t, scene.HTML)
	require.Contains(t, scene.HTML, "设备维保域")
	require.Contains(t, scene.HTML, "智能孪生大屏")
	require.Contains(t, scene.HTML, "设备工单") // 关系进入产物
	require.NotEmpty(t, scene.Spec)
	require.NotEmpty(t, scene.Skills)
	require.NotEmpty(t, scene.Stats)

	// 列表不带 HTML 正文
	list, err := eng.ListTwinScenes(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Empty(t, list[0].HTML)

	// 详情含 HTML
	got, err := eng.GetTwinScene(ctx, tenant, scene.ID)
	require.NoError(t, err)
	require.NotEmpty(t, got.HTML)

	// 发布
	pub, err := eng.PublishTwinScene(ctx, tenant, user, scene.ID)
	require.NoError(t, err)
	require.Equal(t, TwinScenePublished, pub.Status)

	// 删除后 404
	require.NoError(t, eng.DeleteTwinScene(ctx, tenant, user, scene.ID))
	_, err = eng.GetTwinScene(ctx, tenant, scene.ID)
	require.ErrorIs(t, err, ErrNotFound)
}

// TestTwinSceneDomainGuard 无已发布对象的域不能生成。
func TestTwinSceneDomainGuard(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)

	dom, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "空域", Status: StatusActive})
	require.NoError(t, err)
	_, err = eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "草稿对象", Status: ObjectDraft})
	require.NoError(t, err)
	_, err = eng.GenerateTwinScene(ctx, tenant, "tester", TwinSceneGenInput{DomainID: dom.ID})
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "已发布对象"))
}

// TestTwinSkills 推荐逻辑:域名关键词命中;无命中回退基础四项。
func TestTwinSkills(t *testing.T) {
	require.NotEmpty(t, TwinSkillsCatalog())
	dev := RecommendSkills("设备维保域")
	require.Contains(t, dev, "skill_3d_scene")
	require.Contains(t, dev, "skill_alarm_linkage")
	base := RecommendSkills("财务域")
	require.Equal(t, []string{"skill_3d_scene", "skill_entity_status", "skill_kpi_cards", "skill_alarm_linkage"}, base)
}

// TestHandlerTwinScene 新孪生 HTTP 主路径:skills → generate → list → detail → publish → delete。
func TestHandlerTwinScene(t *testing.T) {
	r, eng := newTestRouter(t)
	ctx := context.Background()
	const tenant = uint64(7)
	dom, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "供应链域", Status: StatusActive})
	require.NoError(t, err)
	_, err = eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "库存", Status: ObjectPublished})
	require.NoError(t, err)

	w, out := doGET(r, "/api/v1/ontology/twin/skills")
	require.Equal(t, 200, w.Code, out)
	require.NotEmpty(t, out["skills"])

	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/scenes/generate",
		map[string]any{"domainId": dom.ID, "prompt": "生成库存监控孪生大屏", "skills": []string{"skill_kpi_cards"}})
	require.Equal(t, 200, w.Code, out)
	sid, _ := out["id"].(string)
	require.NotEmpty(t, sid)
	require.NotEmpty(t, out["html"])

	w, _ = doGET(r, "/api/v1/ontology/twin/scenes")
	require.Equal(t, 200, w.Code)
	w, _ = doGET(r, "/api/v1/ontology/twin/scenes/"+sid)
	require.Equal(t, 200, w.Code)
	w, _ = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/scenes/"+sid+"/publish", nil)
	require.Equal(t, 200, w.Code)
	w, _ = doJSON(r, http.MethodDelete, "/api/v1/ontology/twin/scenes/"+sid, nil)
	require.Equal(t, 200, w.Code)
	w, _ = doGET(r, "/api/v1/ontology/twin/scenes/"+sid)
	require.Equal(t, 404, w.Code)
}