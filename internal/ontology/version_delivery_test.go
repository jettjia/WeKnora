package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func deliveryObject(t *testing.T, e *Engine) (*Object, *Attribute) {
	t.Helper()
	ctx := context.Background()
	d, err := e.CreateDomain(ctx, 7, "tester", &Domain{Name: "业务域", Status: StatusActive})
	require.NoError(t, err)
	o, err := e.CreateObject(ctx, 7, "tester", &Object{DomainID: d.ID, Name: "记录"})
	require.NoError(t, err)
	a, err := e.CreateAttribute(ctx, 7, "tester", &Attribute{ObjectID: o.ID, Name: "编号", Type: AttrString, Bind: "source.records.id", Mask: "mask", Note: "v1", SortOrder: 2})
	require.NoError(t, err)
	return o, a
}

func requireAttributeEqual(t *testing.T, want, got Attribute) {
	t.Helper()
	want.CreatedAt, want.UpdatedAt = want.CreatedAt.UTC(), want.UpdatedAt.UTC()
	got.CreatedAt, got.UpdatedAt = got.CreatedAt.UTC(), got.UpdatedAt.UTC()
	require.Equal(t, want, got)
}

func deliveryPublish(t *testing.T, e *Engine) *Version {
	t.Helper()
	res, err := e.Publish(context.Background(), 7, "tester", "test release")
	require.NoError(t, err)
	require.True(t, res.Published)
	v, err := e.latestVersion(context.Background(), 7)
	require.NoError(t, err)
	require.NotNil(t, v)
	return v
}

func TestDeliverySnapshotAndAttributeRollback(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	o, original := deliveryObject(t, e)
	removed, err := e.CreateAttribute(ctx, 7, "tester", &Attribute{ObjectID: o.ID, Name: "名称", Type: AttrString, Bind: "source.records.name"})
	require.NoError(t, err)
	first := deliveryPublish(t, e)
	var snapshot elementState
	require.NoError(t, json.Unmarshal(first.Snapshot, &snapshot))
	require.Equal(t, ObjectPublished, snapshot.Objects[0].Status, "快照应记录发布后的状态")

	changed := *original
	changed.Name, changed.Type, changed.Bind, changed.Mask, changed.Note = "新版编号", AttrInteger, "source.records.other", "hash", "v2"
	changed.Required, changed.SortOrder = true, 8
	require.NoError(t, r.SaveAttribute(ctx, &changed))
	require.NoError(t, r.DeleteAttribute(ctx, 7, removed.ID))
	_, err = e.CreateAttribute(ctx, 7, "tester", &Attribute{ObjectID: o.ID, Name: "新增", Type: AttrString})
	require.NoError(t, err)
	deliveryPublish(t, e)

	_, err = e.Rollback(ctx, 7, "tester", first.ID)
	require.NoError(t, err)
	attrs, err := r.ListAttributes(ctx, 7, o.ID)
	require.NoError(t, err)
	byID := map[string]Attribute{}
	for _, a := range attrs {
		byID[a.ID] = a
	}
	require.Len(t, byID, 2)
	requireAttributeEqual(t, *original, byID[original.ID])
	requireAttributeEqual(t, *removed, byID[removed.ID])
	got, err := r.GetObject(ctx, 7, o.ID)
	require.NoError(t, err)
	require.Equal(t, ObjectPublished, got.Status)
}

func TestDeliveryExplicitEmptyAttributes(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	o, a := deliveryObject(t, e)
	require.NoError(t, r.DeleteAttribute(ctx, 7, a.ID))
	v := deliveryPublish(t, e)
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(v.Snapshot, &raw))
	require.JSONEq(t, `[]`, string(raw["attributes"]))
	_, err := e.CreateAttribute(ctx, 7, "tester", &Attribute{ObjectID: o.ID, Name: "later"})
	require.NoError(t, err)
	_, err = e.Rollback(ctx, 7, "tester", v.ID)
	require.NoError(t, err)
	attrs, err := r.ListAttributes(ctx, 7, o.ID)
	require.NoError(t, err)
	require.Empty(t, attrs)
}

func TestDeliveryRejectsIncompleteRollback(t *testing.T) {
	for _, snapshot := range []string{`{}`, `{"objects":[],"relations":[],"actions":[]}`, `{"objects":[],"attributes":null,"relations":[],"actions":[]}`, `{"attributes":[]}`, `not-json`} {
		t.Run(snapshot, func(t *testing.T) {
			ctx := context.Background()
			e, r := newTestEngine(t)
			o, a := deliveryObject(t, e)
			v := &Version{ID: newID(), TenantID: 7, Version: "v0.1.0", Snapshot: types.JSON(snapshot)}
			require.NoError(t, r.CreateVersion(ctx, v))
			_, err := e.Rollback(ctx, 7, "tester", v.ID)
			if snapshot == "not-json" {
				require.Error(t, err) // 数据库 JSON 扫描器先拒绝损坏字节。
			} else {
				require.ErrorIs(t, err, ErrInvalid)
			}
			var count int64
			require.NoError(t, r.DB().Model(&Version{}).Count(&count).Error)
			require.EqualValues(t, 1, count, "拒绝时不得创建回滚版本")
			attrs, err := r.ListAttributes(ctx, 7, o.ID)
			require.NoError(t, err)
			require.Len(t, attrs, 1)
			requireAttributeEqual(t, *a, attrs[0])
		})
	}
}

func TestDeliverySnapshotAttributeReadFailure(t *testing.T) {
	e, r := newTestEngine(t)
	deliveryObject(t, e)
	injected := errors.New("attribute read failed")
	require.NoError(t, r.DB().Callback().Query().Before("gorm:query").Register("test:attribute_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "ontology_attributes" {
			tx.AddError(injected)
		}
	}))
	t.Cleanup(func() { _ = r.DB().Callback().Query().Remove("test:attribute_failure") })
	_, err := r.snapshotTenant(context.Background(), 7)
	require.ErrorIs(t, err, injected)
}

func TestDeliveryPublishAtomic(t *testing.T) {
	for _, stage := range []string{"object", "relation", "action", "version", "change"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			e, r := newTestEngine(t)
			o, _ := deliveryObject(t, e)
			rel := &Relation{ID: newID(), TenantID: 7, DomainID: o.DomainID, Name: "关联", FromObjectID: o.ID, ToObjectID: o.ID, Status: ObjectDraft, ViaType: ViaForeignKey, ViaNote: "records.id"}
			require.NoError(t, r.CreateRelation(ctx, rel))
			act := &Action{ID: newID(), TenantID: 7, DomainID: o.DomainID, Name: "动作", Status: ObjectDraft}
			require.NoError(t, r.CreateAction(ctx, act))
			before, err := r.ListChanges(ctx, 7, "", ChangePending)
			require.NoError(t, err)
			injected := errors.New("publish " + stage + " failure")
			table := map[string]string{"object": "ontology_objects", "relation": "ontology_relations", "action": "ontology_actions", "version": "ontology_versions", "change": "ontology_changes"}[stage]
			fail := func(tx *gorm.DB) {
				if tx.Statement.Table == table {
					tx.AddError(injected)
				}
			}
			require.NoError(t, r.DB().Callback().Update().Before("gorm:update").Register("test:publish_failure", fail))
			require.NoError(t, r.DB().Callback().Create().Before("gorm:create").Register("test:publish_failure", fail))
			t.Cleanup(func() {
				_ = r.DB().Callback().Update().Remove("test:publish_failure")
				_ = r.DB().Callback().Create().Remove("test:publish_failure")
			})
			_, err = e.Publish(ctx, 7, "tester", "must fail")
			require.ErrorIs(t, err, injected)
			versions, err := r.ListVersions(ctx, 7)
			require.NoError(t, err)
			require.Empty(t, versions)
			got, err := r.GetObject(ctx, 7, o.ID)
			require.NoError(t, err)
			require.Equal(t, ObjectDraft, got.Status)
			gotRel, err := r.GetRelation(ctx, 7, rel.ID)
			require.NoError(t, err)
			require.Equal(t, ObjectDraft, gotRel.Status)
			gotAction, err := r.GetAction(ctx, 7, act.ID)
			require.NoError(t, err)
			require.Equal(t, ObjectDraft, gotAction.Status)
			after, err := r.ListChanges(ctx, 7, "", ChangePending)
			require.NoError(t, err)
			require.Len(t, after, len(before))
		})
	}
}

func TestDeliveryRollbackAtomic(t *testing.T) {
	for _, stage := range []string{"attribute", "delete", "version"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			e, r := newTestEngine(t)
			o, a := deliveryObject(t, e)
			v := deliveryPublish(t, e)
			a.Name = "new name"
			require.NoError(t, r.SaveAttribute(ctx, a))
			_, err := e.CreateAttribute(ctx, 7, "tester", &Attribute{ObjectID: o.ID, Name: "extra"})
			require.NoError(t, err)
			before, err := r.ListAttributes(ctx, 7, o.ID)
			require.NoError(t, err)
			injected := errors.New("rollback " + stage + " failure")
			fail := func(tx *gorm.DB) {
				if stage == "version" && tx.Statement.Table == "ontology_versions" || stage != "version" && tx.Statement.Table == "ontology_attributes" {
					tx.AddError(injected)
				}
			}
			switch stage {
			case "version":
				require.NoError(t, r.DB().Callback().Create().Before("gorm:create").Register("test:rollback_failure", fail))
				t.Cleanup(func() { _ = r.DB().Callback().Create().Remove("test:rollback_failure") })
			case "attribute":
				require.NoError(t, r.DB().Callback().Update().Before("gorm:update").Register("test:rollback_failure", fail))
				t.Cleanup(func() { _ = r.DB().Callback().Update().Remove("test:rollback_failure") })
			case "delete":
				require.NoError(t, r.DB().Callback().Delete().Before("gorm:delete").Register("test:rollback_failure", fail))
				t.Cleanup(func() { _ = r.DB().Callback().Delete().Remove("test:rollback_failure") })
			}
			_, err = e.Rollback(ctx, 7, "tester", v.ID)
			require.ErrorIs(t, err, injected)
			after, err := r.ListAttributes(ctx, 7, o.ID)
			require.NoError(t, err)
			require.Equal(t, before, after)
			versions, err := r.ListVersions(ctx, 7)
			require.NoError(t, err)
			require.Len(t, versions, 1)
		})
	}
}

func TestDeliveryPublishOnlyCapturedChanges(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	deliveryObject(t, e)
	lateID := newID()
	inserted := false
	require.NoError(t, r.DB().Callback().Create().After("gorm:create").Register("test:late_change", func(tx *gorm.DB) {
		if tx.Statement.Table != "ontology_versions" || inserted {
			return
		}
		inserted = true
		tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Create(&Change{ID: lateID, TenantID: 7, Status: ChangePending, Section: "对象", Op: "编辑"}).Error)
	}))
	t.Cleanup(func() { _ = r.DB().Callback().Create().Remove("test:late_change") })
	deliveryPublish(t, e)
	pending, err := r.ListChanges(ctx, 7, "", ChangePending)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	require.Equal(t, lateID, pending[0].ID)
}

func TestDeliveryCredentialsNotVersioned(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngineSecret(t, "delivery-secret")
	o, _ := deliveryObject(t, e)
	a, err := e.CreateAction(ctx, 7, "tester", &Action{DomainID: o.DomainID, Name: "外部操作", Binding: ActionBindingAPI, BindingConfig: types.JSON(`{"source":"inline","url":"http://example.invalid/action","authType":"bearer","authData":{"token":"old-secret"}}`)})
	require.NoError(t, err)
	v := deliveryPublish(t, e)
	require.NotContains(t, string(v.Snapshot), authDataEncKey)
	require.NotContains(t, string(v.Snapshot), "authData")

	current, err := r.GetActionSealed(ctx, 7, a.ID)
	require.NoError(t, err)
	current.BindingConfig = types.JSON(`{"source":"inline","url":"http://example.invalid/action","method":"POST","authType":"bearer","authData":{"token":"rotated-secret"}}`)
	require.NoError(t, e.sealBindingConfig(current))
	require.NoError(t, r.SaveAction(ctx, current))
	_, err = e.Rollback(ctx, 7, "tester", v.ID)
	require.NoError(t, err)
	got, err := r.GetActionSealed(ctx, 7, a.ID)
	require.NoError(t, err)
	var cfg map[string]any
	require.NoError(t, json.Unmarshal(got.BindingConfig, &cfg))
	sealed, ok := cfg[authDataEncKey].(string)
	require.True(t, ok)
	plain, err := decryptSecret(e.cfg.SecretKey, sealed)
	require.NoError(t, err)
	require.Contains(t, plain, "rotated-secret")
	require.NotContains(t, plain, "old-secret")
}

func TestDeliveryLegacyCredentialReadsAndRollback(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngineSecret(t, "delivery-secret")
	o, _ := deliveryObject(t, e)
	a, err := e.CreateAction(ctx, 7, "tester", &Action{DomainID: o.DomainID, Name: "历史行动", Binding: ActionBindingAPI, BindingConfig: types.JSON(`{"source":"inline","url":"http://example.invalid/action","authType":"bearer","authData":{"token":"current"}}`)})
	require.NoError(t, err)
	v := deliveryPublish(t, e)
	hash, err := snapshotContentHash(v.Snapshot)
	require.NoError(t, err)
	require.Equal(t, hash, v.ContentHash)
	var snapshot elementState
	require.NoError(t, json.Unmarshal(v.Snapshot, &snapshot))
	snapshot.Objects[0].Status = ObjectDraft // 历史版本在发布前生成。
	snapshot.Actions[0].Status = ObjectDraft
	snapshot.Actions[0].BindingConfig = types.JSON(`{"source":"inline","url":"http://example.invalid/action","method":"POST","authType":"bearer","authDataEnc":"historical-ciphertext","authData":{"token":"historical-plaintext"}}`)
	raw, err := json.Marshal(snapshot)
	require.NoError(t, err)
	legacy := &Version{ID: newID(), TenantID: 7, Version: "v0.9.0", Snapshot: raw, ContentHash: ContentHash(raw), PublishedAt: time.Now()}
	require.NoError(t, r.CreateVersion(ctx, legacy))
	read, err := r.GetVersion(ctx, 7, legacy.ID)
	require.NoError(t, err)
	require.NotContains(t, string(read.Snapshot), "historical-")
	versions, err := r.ListVersions(ctx, 7)
	require.NoError(t, err)
	for _, item := range versions {
		require.NotContains(t, string(item.Snapshot), "authData")
	}
	// 读取净化不重写历史存储或历史哈希。
	var stored Version
	require.NoError(t, r.DB().First(&stored, "id = ?", legacy.ID).Error)
	require.Contains(t, string(stored.Snapshot), "historical-ciphertext")
	require.Equal(t, legacy.ContentHash, stored.ContentHash)
	rolled, err := e.Rollback(ctx, 7, "tester", legacy.ID)
	require.NoError(t, err)
	require.NotContains(t, string(rolled.Snapshot), "authData")
	hash, err = snapshotContentHash(rolled.Snapshot)
	require.NoError(t, err)
	require.Equal(t, hash, rolled.ContentHash)
	got, err := r.GetObject(ctx, 7, o.ID)
	require.NoError(t, err)
	require.Equal(t, ObjectPublished, got.Status)
	sealed, err := r.GetActionSealed(ctx, 7, a.ID)
	require.NoError(t, err)
	var cfg map[string]string
	require.NoError(t, json.Unmarshal(sealed.BindingConfig, &cfg))
	secret, err := decryptSecret(e.cfg.SecretKey, cfg[authDataEncKey])
	require.NoError(t, err)
	require.Contains(t, secret, "current")
}

func TestDeliveryRejectsCredentialDestinationChange(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngineSecret(t, "delivery-secret")
	o, _ := deliveryObject(t, e)
	a, err := e.CreateAction(ctx, 7, "tester", &Action{DomainID: o.DomainID, Name: "外部操作", Binding: ActionBindingAPI, BindingConfig: types.JSON(`{"source":"inline","url":"http://example.invalid/original","authType":"bearer","authData":{"token":"secret"}}`)})
	require.NoError(t, err)
	v := deliveryPublish(t, e)
	current, err := r.GetActionSealed(ctx, 7, a.ID)
	require.NoError(t, err)
	var cfg map[string]any
	require.NoError(t, json.Unmarshal(current.BindingConfig, &cfg))
	cfg["url"] = "http://example.invalid/new-target"
	current.BindingConfig, err = json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, r.SaveAction(ctx, current))
	_, err = e.Rollback(ctx, 7, "tester", v.ID)
	require.ErrorIs(t, err, ErrInvalid)
	got, err := r.GetActionSealed(ctx, 7, a.ID)
	require.NoError(t, err)
	require.JSONEq(t, string(current.BindingConfig), string(got.BindingConfig))
	versions, err := r.ListVersions(ctx, 7)
	require.NoError(t, err)
	require.Len(t, versions, 1)
}

func TestDeliveryRestoresDeletedElements(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	o, a := deliveryObject(t, e)
	rel := &Relation{ID: newID(), TenantID: 7, DomainID: o.DomainID, Name: "关联", FromObjectID: o.ID, ToObjectID: o.ID, Status: ObjectDraft, ViaType: ViaForeignKey, ViaNote: "records.id"}
	require.NoError(t, r.CreateRelation(ctx, rel))
	act := &Action{ID: newID(), TenantID: 7, DomainID: o.DomainID, Name: "行动", Status: ObjectDraft}
	require.NoError(t, r.CreateAction(ctx, act))
	v := deliveryPublish(t, e)
	require.NoError(t, r.DeleteRelation(ctx, 7, rel.ID))
	require.NoError(t, r.DeleteAction(ctx, 7, act.ID))
	require.NoError(t, r.DeleteObject(ctx, 7, o.ID))
	_, err := e.Rollback(ctx, 7, "tester", v.ID)
	require.NoError(t, err)
	got, err := r.GetObject(ctx, 7, o.ID)
	require.NoError(t, err)
	require.Equal(t, ObjectPublished, got.Status)
	attrs, err := r.ListAttributes(ctx, 7, o.ID)
	require.NoError(t, err)
	require.Len(t, attrs, 1)
	requireAttributeEqual(t, *a, attrs[0])
	gotRel, err := r.GetRelation(ctx, 7, rel.ID)
	require.NoError(t, err)
	require.False(t, gotRel.DeletedAt.Valid)
	gotAction, err := r.GetAction(ctx, 7, act.ID)
	require.NoError(t, err)
	require.False(t, gotAction.DeletedAt.Valid)
}

func TestDeliveryProjectionAfterCommit(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	o, _ := deliveryObject(t, e)
	var calls atomic.Int32
	var unavailable atomic.Bool
	var stored ProjectionReceipt
	observed := make(chan error, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		var count int64
		if err := r.DB().Model(&Version{}).Count(&count).Error; err != nil {
			observed <- err
		} else if count == 0 {
			observed <- fmt.Errorf("projection ran before version commit")
		} else if got, err := r.GetObject(ctx, 7, o.ID); err != nil || got.Status != ObjectPublished {
			observed <- fmt.Errorf("projection ran before object publication: %v", err)
		} else {
			observed <- nil
		}
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/api/weknora/published/capabilities":
			_ = json.NewEncoder(w).Encode(map[string]bool{publishedProjectionCapability: true})
		case "/api/weknora/published/replace":
			var pkg ProjectionPackage
			if json.NewDecoder(req.Body).Decode(&pkg) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			stored = ProjectionReceipt{Key: pkg.Key, Generation: pkg.Generation, VersionID: pkg.VersionID, Version: pkg.Version, SnapshotHash: pkg.SnapshotHash, PayloadHash: pkg.PayloadHash}
			_ = json.NewEncoder(w).Encode(stored)
		case "/api/weknora/published/status":
			_ = json.NewEncoder(w).Encode(stored)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	e.ec = NewEngineClient(server.URL, time.Second)
	result, err := e.Publish(ctx, 7, "tester", "project")
	require.NoError(t, err)
	require.True(t, result.Published)
	require.True(t, result.ProjectOK)
	require.EqualValues(t, 3, calls.Load())
	for i := 0; i < 3; i++ {
		require.NoError(t, <-observed)
	}
	v, err := e.latestVersion(ctx, 7)
	require.NoError(t, err)
	unavailable.Store(true)
	rolled, err := e.Rollback(ctx, 7, "tester", v.ID)
	require.NoError(t, err)
	require.NotNil(t, rolled.ProjectOK)
	require.False(t, *rolled.ProjectOK)
	require.NoError(t, <-observed)
	versions, err := r.ListVersions(ctx, 7)
	require.NoError(t, err)
	require.Len(t, versions, 2, "projection failure must not undo the committed rollback")
	before := calls.Load()
	injected := errors.New("version creation failure")
	require.NoError(t, r.DB().Callback().Create().Before("gorm:create").Register("test:no_projection", func(tx *gorm.DB) {
		if tx.Statement.Table == "ontology_versions" {
			tx.AddError(injected)
		}
	}))
	t.Cleanup(func() { _ = r.DB().Callback().Create().Remove("test:no_projection") })
	_, err = e.Publish(ctx, 7, "tester", "failure")
	require.ErrorIs(t, err, injected)
	require.Equal(t, before, calls.Load(), "failed transaction must not project")
}

func TestDeliveryConcurrentPublish(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	deliveryObject(t, e)
	// 两个发布均已读取工作区后再允许写入;SQLite 必须拒绝一个过期事务,
	// 不能将两个不同的成功提交都编号为 v1.0.0。
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	require.NoError(t, r.DB().Callback().Query().After("gorm:query").Register("test:concurrent_publish", func(tx *gorm.DB) {
		if tx.Statement.Table == "ontology_attributes" {
			select {
			case ready <- struct{}{}:
			default:
			}
			<-release
		}
	}))
	t.Cleanup(func() { _ = r.DB().Callback().Query().Remove("test:concurrent_publish") })
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			res, err := e.Publish(ctx, 7, "tester", "concurrent")
			if err == nil && !res.Published {
				err = fmt.Errorf("unexpected publication blocker")
			}
			results <- err
		}()
	}
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for i := 0; i < 2; i++ {
		select {
		case <-ready:
		case <-timer.C:
			close(release)
			t.Fatal("concurrent publishers did not reach snapshot barrier")
		}
	}
	close(release)
	var successes int
	for i := 0; i < 2; i++ {
		if err := <-results; err == nil {
			successes++
		}
	}
	require.Equal(t, 1, successes)
	versions, err := r.ListVersions(ctx, 7)
	require.NoError(t, err)
	require.Len(t, versions, 1)
	pending, err := r.ListChanges(ctx, 7, "", ChangePending)
	require.NoError(t, err)
	require.Empty(t, pending)
	// 失败的调用可由用户重新发起,使用新的版本号而不是覆盖成功版本。
	retry := deliveryPublish(t, e)
	require.Equal(t, "v1.0.1", retry.Version)
}

// The version list is UI metadata, not a bulk snapshot export. Returning full
// snapshots made a 19-version list 3.99 MB and exposed every domain to any
// tenant viewer; the dedicated snapshot endpoint remains the explicit read.
func TestListVersionsReturnsMetadataWithoutSnapshots(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	deliveryObject(t, e)
	published := deliveryPublish(t, e)

	versions, err := r.ListVersions(ctx, 7)
	require.NoError(t, err)
	require.Len(t, versions, 1)
	require.Nil(t, versions[0].Snapshot, "list responses must not carry full snapshots")

	full, err := r.GetVersion(ctx, 7, published.ID)
	require.NoError(t, err)
	require.NotEmpty(t, full.Snapshot, "the explicit version read still returns the snapshot")
}
