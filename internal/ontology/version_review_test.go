package ontology

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDeliverySnapshotDownloadSanitized(t *testing.T) {
	router, e := newTestRouter(t)
	raw := types.JSON(`{"objects":[],"attributes":[],"relations":[],"actions":[{"bindingConfig":{"authDataEnc":"sealed-secret","authData":{"token":"plain-secret"},"url":"http://example.invalid"}}]}`)
	v := &Version{ID: newID(), TenantID: 7, Version: "v0.1.0", Snapshot: raw, ContentHash: ContentHash(raw)}
	require.NoError(t, e.repo.CreateVersion(context.Background(), v))
	response, _ := doGET(router, "/api/v1/ontology/versions/"+v.ID+"/snapshot")
	require.Equal(t, http.StatusOK, response.Code)
	require.NotContains(t, response.Body.String(), "authData")
	require.NotContains(t, response.Body.String(), "secret")
	require.Contains(t, response.Body.String(), "example.invalid")
	var stored Version
	require.NoError(t, e.repo.DB().First(&stored, "id = ?", v.ID).Error)
	require.JSONEq(t, string(raw), string(stored.Snapshot))
}

func TestDeliveryRejectsCurrentPlaintextCredentials(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	o, _ := deliveryObject(t, e)
	// 历史导入允许原始配置落库,回滚不能静默清空当前凭据。
	a := &Action{ID: newID(), TenantID: 7, DomainID: o.DomainID, Name: "历史导入", Binding: ActionBindingAPI,
		BindingConfig: types.JSON(`{"source":"inline","url":"http://example.invalid","authData":{"token":"current-plain"}}`)}
	require.NoError(t, r.CreateAction(ctx, a))
	v := deliveryPublish(t, e)
	_, err := e.Rollback(ctx, 7, "tester", v.ID)
	require.ErrorIs(t, err, ErrInvalid)
	require.ErrorContains(t, err, "重新保存")
	current, err := r.GetActionSealed(ctx, 7, a.ID)
	require.NoError(t, err)
	require.JSONEq(t, string(a.BindingConfig), string(current.BindingConfig))
	versions, err := r.ListVersions(ctx, 7)
	require.NoError(t, err)
	require.Len(t, versions, 1)
}

func TestDeliveryMalformedOldSnapshotDoesNotBlockPublication(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	deliveryObject(t, e)
	bad := &Version{ID: newID(), TenantID: 7, Version: "v0.1.0", PublishedAt: time.Now().Add(-time.Hour),
		Snapshot: types.JSON(`{"actions":[{"bindingConfig":[]}]}`)}
	require.NoError(t, r.CreateVersion(ctx, bad))
	good := deliveryPublish(t, e)
	_, err := e.Rollback(ctx, 7, "tester", good.ID)
	require.NoError(t, err)
	_, err = r.GetVersion(ctx, 7, bad.ID)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestDeliverySnapshotHashIgnoresJSONBFormatting(t *testing.T) {
	// 模拟 JSONB 的键排序、空白、数字尺度与指数改写,不冒充真实 PG 联调。
	first := []byte(`{"z":{"n":1e3,"large":9007199254740993,"zero":-0.00},"a":[1.2300,2,true,"文本"]}`)
	second := []byte(`{ "a": [1.23, 2.0, true, "文本"], "z": {"zero": 0, "large": 9007199254740993.0, "n": 1000} }`)
	a, err := snapshotContentHash(first)
	require.NoError(t, err)
	b, err := snapshotContentHash(second)
	require.NoError(t, err)
	require.Equal(t, a, b)
	require.Len(t, a, 30)
	c, err := snapshotContentHash([]byte(`{"z":{"n":1000,"large":9007199254740992,"zero":0},"a":[1.23,2,true,"文本"]}`))
	require.NoError(t, err)
	require.NotEqual(t, a, c, "不能用 float64 舍入大整数")
	_, err = snapshotContentHash([]byte(`not-json`))
	require.Error(t, err)
}

func TestDeliverySnapshotHashReadAndDownload(t *testing.T) {
	router, e := newTestRouter(t)
	deliveryObject(t, e)
	v := deliveryPublish(t, e)
	// 模拟存储端改写格式,逻辑 JSON 内容不变。
	var value any
	require.NoError(t, json.Unmarshal(v.Snapshot, &value))
	formatted, err := json.MarshalIndent(value, "", "  ")
	require.NoError(t, err)
	require.NoError(t, e.repo.DB().Model(&Version{}).Where("id = ?", v.ID).Update("snapshot", types.JSON(formatted)).Error)
	response, _ := doGET(router, "/api/v1/ontology/versions/"+v.ID+"/snapshot")
	require.Equal(t, http.StatusOK, response.Code)
	hash, err := snapshotContentHash(response.Body.Bytes())
	require.NoError(t, err)
	require.Equal(t, v.ContentHash, hash)
}
