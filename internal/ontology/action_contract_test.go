package ontology

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

const contractTestTenant uint64 = 981

func contractTestJSON(t *testing.T, value any) types.JSON {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return types.JSON(raw)
}

func contractTestFixture(t *testing.T) (*Engine, *Repository, *Action) {
	t.Helper()
	e, r := newTestEngineSecret(t, "contract-secret")
	e.actionIdentityResolver = func(_ context.Context, tenant uint64, user string) (types.TenantRole, bool, error) {
		if tenant != contractTestTenant || (user != "requester" && user != "approver") {
			return "", false, forbidden("unknown identity")
		}
		if user == "approver" {
			return types.TenantRoleAdmin, false, nil
		}
		return types.TenantRoleContributor, false, nil
	}
	d, err := e.CreateDomain(context.Background(), contractTestTenant, "requester", &Domain{Name: "contract-domain", Status: StatusActive})
	require.NoError(t, err)
	a := &Action{ID: newID(), TenantID: contractTestTenant, DomainID: d.ID, Name: "original-action", Status: ObjectPublished,
		Binding: ActionBindingAPI, Risk: RiskLow, ParamsSchema: types.JSON(`[{"name":"id","type":"string","required":true}]`),
		BindingConfig: types.JSON(`{"source":"inline","url":"https://example.invalid/orders/{id}","method":"POST","authType":"none"}`)}
	require.NoError(t, r.CreateAction(context.Background(), a))
	return e, r, a
}

func contractTestRun(t *testing.T, c *ActionContract) *ActionRun {
	t.Helper()
	raw, hash, err := encodeActionContract(c)
	require.NoError(t, err)
	return &ActionRun{ID: newID(), TenantID: c.Action.TenantID, ActionID: c.Action.ID, ActionName: c.Action.Name,
		DomainID: c.Action.DomainID, Binding: c.Action.Binding, TargetObjectID: c.Action.TargetObjectID,
		Params: append(types.JSON{}, c.Params...), ContractVersion: c.Format, Contract: raw, ContractHash: hash,
		ContractSource: c.Source, ModelVersionID: c.ModelVersionID, ModelVersion: c.ModelVersion, RequestedBy: "requester"}
}

func contractTestView(t *testing.T, e *Engine, r *Repository) (*PublishedReadView, *elementState) {
	t.Helper()
	st, err := r.snapshotTenant(context.Background(), contractTestTenant)
	require.NoError(t, err)
	raw := contractTestJSON(t, st)
	hash, err := snapshotContentHash(raw)
	require.NoError(t, err)
	v := &Version{ID: newID(), TenantID: contractTestTenant, Version: "v1.0.0", Kind: VersionRelease, Snapshot: raw, ContentHash: hash}
	require.NoError(t, r.CreateVersion(context.Background(), v))
	view, err := e.LoadPublishedReadView(context.Background(), contractTestTenant, v.ID)
	require.NoError(t, err)
	return view, st
}

func TestActionContractHashAndRunDrift(t *testing.T) {
	e, _, a := contractTestFixture(t)
	c, err := e.buildWorkspaceActionContract(context.Background(), contractTestTenant, "requester", a.ID, map[string]any{"id": "1"})
	require.NoError(t, err)
	run := contractTestRun(t, c)
	require.Len(t, run.ContractHash, 64)
	decoded, err := decodeActionContract(run)
	require.NoError(t, err)
	require.Equal(t, c.Action.ID, decoded.Action.ID)

	for name, change := range map[string]func(*ActionRun){
		"legacy":           func(r *ActionRun) { r.ContractVersion = 0 },
		"missing-contract": func(r *ActionRun) { r.Contract = nil },
		"params":           func(r *ActionRun) { r.Params = types.JSON(`{"id":"changed"}`) },
		"tenant":           func(r *ActionRun) { r.TenantID++ },
		"action":           func(r *ActionRun) { r.ActionID = "changed" },
		"name":             func(r *ActionRun) { r.ActionName = "changed" },
		"domain":           func(r *ActionRun) { r.DomainID = "changed" },
		"binding":          func(r *ActionRun) { r.Binding = ActionBindingMCP },
		"object":           func(r *ActionRun) { r.TargetObjectID = "changed" },
		"source":           func(r *ActionRun) { r.ContractSource = "published" },
		"version-id":       func(r *ActionRun) { r.ModelVersionID = "changed" },
		"version-name":     func(r *ActionRun) { r.ModelVersion = "changed" },
		"hash":             func(r *ActionRun) { r.ContractHash = strings.Repeat("0", 64) },
		"frozen-definition": func(r *ActionRun) {
			r.Contract = types.JSON(strings.Replace(string(r.Contract), "original-action", "tampered-action", 1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			copy := *run
			change(&copy)
			_, err := decodeActionContract(&copy)
			require.ErrorIs(t, err, ErrInvalid)
		})
	}
	// JSONB formatting and exact numeric values (including >2^53) do not drift.
	a.ParamsSchema = types.JSON(`[{"name":"n","type":"number","required":true}]`)
	a.BindingConfig = types.JSON(`{"url":"https://example.invalid/run"}`)
	require.NoError(t, e.repo.SaveAction(context.Background(), a))
	c, err = e.buildWorkspaceActionContract(context.Background(), contractTestTenant, "requester", a.ID, map[string]any{"n": json.Number("9007199254740993")})
	require.NoError(t, err)
	run = contractTestRun(t, c)
	run.Params = types.JSON(`{ "n" : 9007199254740993.0 }`)
	_, err = decodeActionContract(run)
	require.NoError(t, err)
	run.Params = types.JSON(`{"n":9007199254740992}`)
	_, err = decodeActionContract(run)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestActionContractParamsValidation(t *testing.T) {
	e, r, a := contractTestFixture(t)
	ctx := context.Background()
	a.BindingConfig = types.JSON(`{"url":"https://example.invalid/run"}`)
	a.ParamsSchema = types.JSON(`[{"name":"id","type":"string","required":true},{"name":"count","type":"integer"},{"name":"state","type":"enum","enumValues":["ok","hold"]},{"name":"flag","type":"boolean"}]`)
	require.NoError(t, r.SaveAction(ctx, a))
	for name, params := range map[string]map[string]any{
		"missing-required": {}, "unknown": {"id": "1", "extra": true}, "null": {"id": nil},
		"wrong-type": {"id": 1}, "fraction": {"id": "1", "count": 1.2},
		"bad-enum": {"id": "1", "state": "bad"}, "bad-bool": {"id": "1", "flag": "true"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, params)
			require.ErrorIs(t, err, ErrInvalid)
		})
	}
	_, err := e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, map[string]any{"id": "1", "count": json.Number("1e2"), "state": "ok", "flag": true})
	require.NoError(t, err)
	for _, schema := range []string{`{"type":"object"}`, `[{"name":"v","type":"enum","vocabId":"live-vocab"}]`, `[{"name":"v","type":"string"},{"name":"v","type":"string"}]`} {
		a.ParamsSchema = types.JSON(schema)
		require.NoError(t, r.SaveAction(ctx, a))
		_, err := e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, nil)
		require.ErrorIs(t, err, ErrInvalid)
	}
}

func TestActionContractFreezeAndCredentialRotation(t *testing.T) {
	e, r, a := contractTestFixture(t)
	ctx := context.Background()
	cfg := ActionBindingConfig{Source: "inline", URL: "https://example.invalid/orders/{id}", Method: "POST", AuthType: "bearer", AuthData: map[string]string{"token": "first-secret"}}
	a.BindingConfig = contractTestJSON(t, cfg)
	require.NoError(t, e.sealBindingConfig(a))
	require.NoError(t, r.SaveAction(ctx, a))
	params := map[string]any{"id": "old-param"}
	c, err := e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, params)
	require.NoError(t, err)
	params["id"] = "changed-param"
	run := contractTestRun(t, c)
	require.NotContains(t, string(run.Contract), "first-secret")
	require.NotContains(t, string(run.Contract), "authData")
	require.JSONEq(t, `{"id":"old-param"}`, string(c.Params))

	cfg.AuthData["token"] = "rotated-secret"
	a.BindingConfig = contractTestJSON(t, cfg)
	a.Name, a.Impact, a.ParamsSchema = "new-name", "new-impact", types.JSON(`[]`)
	require.NoError(t, e.sealBindingConfig(a))
	require.NoError(t, r.SaveAction(ctx, a))
	material, err := e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.NoError(t, err)
	require.Equal(t, "original-action", material.Contract.Action.Name)
	require.Equal(t, "rotated-secret", material.Config.AuthData["token"])
	require.Equal(t, "POST", material.Config.Method)
	require.Contains(t, string(material.Contract.Action.ParamsSchema), "id")

	for _, bad := range []ActionBindingConfig{
		{URL: "https://other.invalid/run", Method: "POST", AuthType: "bearer"},
		{URL: cfg.URL, Method: "GET", AuthType: "bearer"},
		{URL: cfg.URL, Method: "POST", AuthType: "none"},
	} {
		a.BindingConfig = contractTestJSON(t, bad)
		require.NoError(t, r.SaveAction(ctx, a))
		_, err := e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
		require.ErrorIs(t, err, ErrInvalid)
	}
	a.BindingConfig = types.JSON(`{"source":"inline","url":"https://example.invalid/orders/{id}","method":"POST","authType":"bearer","authDataEnc":"bad-secret-ciphertext"}`)
	require.NoError(t, r.SaveAction(ctx, a))
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.ErrorIs(t, err, ErrInvalid)
	require.NotContains(t, err.Error(), "bad-secret-ciphertext")
}

func TestActionContractPublishedCapabilityAndLegacy(t *testing.T) {
	e, r, a := contractTestFixture(t)
	ctx := context.WithValue(context.Background(), types.UserIDContextKey, "requester")
	view, st := contractTestView(t, e, r)
	require.Equal(t, publishedActionCapability, st.ActionCapability)
	require.Len(t, st.ActionBindings, 1)
	require.Empty(t, st.ActionBindings[0].Error)
	list, err := e.ActionsPublishedView(ctx, contractTestTenant, view, []string{a.DomainID})
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.True(t, list[0].Executable, "required parameters must not make a definition non-executable")
	var runs int64
	require.NoError(t, r.db.Model(&ActionRun{}).Count(&runs).Error)
	require.Zero(t, runs, "listing cannot submit an action")
	_, err = e.buildPublishedActionContract(ctx, contractTestTenant, "requester", view, a.ID, nil, []string{a.DomainID})
	require.ErrorIs(t, err, ErrInvalid, "submission still validates required parameter values")
	_, err = e.buildPublishedActionContract(ctx, contractTestTenant, "requester", view, a.ID, map[string]any{"id": "1"}, nil)
	require.ErrorIs(t, err, ErrForbidden)
	_, err = e.buildPublishedActionContract(ctx, contractTestTenant, "requester", view, a.ID, map[string]any{"id": "1"}, []string{"other"})
	require.ErrorIs(t, err, ErrForbidden)

	a.Name, a.ParamsSchema = "new-name", types.JSON(`[{"name":"newRequired","type":"boolean","required":true}]`)
	require.NoError(t, r.SaveAction(ctx, a))
	c, err := e.buildPublishedActionContract(ctx, contractTestTenant, "requester", view, a.ID, map[string]any{"id": "1"}, []string{a.DomainID})
	require.NoError(t, err)
	require.Equal(t, "original-action", c.Action.Name)
	require.Equal(t, view.VersionID(), c.ModelVersionID)
	_, err = decodeActionContract(contractTestRun(t, c))
	require.NoError(t, err)

	st.ActionCapability, st.ActionBindings = 0, nil
	legacy, err := decodePublishedSnapshot(contractTestJSON(t, st), contractTestTenant)
	require.NoError(t, err)
	view.state = legacy
	list, err = e.ActionsPublishedView(ctx, contractTestTenant, view, []string{a.DomainID})
	require.NoError(t, err)
	require.False(t, list[0].Executable)
	require.Contains(t, list[0].ExecutionBlockReason, "重新发布")
	_, err = e.buildPublishedActionContract(ctx, contractTestTenant, "requester", view, a.ID, map[string]any{"id": "1"}, []string{a.DomainID})
	require.ErrorIs(t, err, ErrInvalid)
	st.ActionCapability = publishedActionCapability
	_, err = decodePublishedSnapshot(contractTestJSON(t, st), contractTestTenant)
	require.ErrorIs(t, err, ErrInvalid, "new snapshots cannot silently omit action references")
}

func TestActionContractPublicationDoesNotLeakOrBlockReadOnly(t *testing.T) {
	for name, cfg := range map[string]string{
		"userinfo":       `{"url":"https://user:never-persist@example.invalid/run","authData":{"token":"never-auth"}}`,
		"query":          `{"url":"https://example.invalid/run?access_token=never-persist","authDataEnc":"never-auth"}`,
		"invalid-config": `{"url":42}`,
	} {
		t.Run(name, func(t *testing.T) {
			e, r, a := contractTestFixture(t)
			a.BindingConfig = types.JSON(cfg)
			a.Impact = composeBindingImpact(a)
			require.NoError(t, r.SaveAction(context.Background(), a))
			_, st := contractTestView(t, e, r)
			require.Len(t, st.ActionBindings, 1)
			require.NotEmpty(t, st.ActionBindings[0].Error)
			raw := contractTestJSON(t, st)
			require.NotContains(t, string(raw), "never-persist")
			require.NotContains(t, string(raw), "never-auth")
			require.NotContains(t, string(raw), "authData")
		})
	}
	for _, raw := range []string{"https://u:p@host.invalid/x", "https://host.invalid/?api_key=x", "https://host.invalid/?PASSWORD=x", "https://host.invalid/?aUtH=x", "https://host.invalid/?signature=x", "https://host.invalid/#secret", "://bad-secret"} {
		_, err := safeActionURL(raw)
		require.ErrorIs(t, err, ErrInvalid)
		require.NotContains(t, err.Error(), raw)
	}
	_, err := safeActionURL("http://internal.local/run/{id}?mode=safe")
	require.NoError(t, err)
}

func TestActionContractLivePolicyAndLifecycle(t *testing.T) {
	e, r, a := contractTestFixture(t)
	ctx := context.Background()
	risk := &RiskType{ID: newID(), TenantID: contractTestTenant, Name: "risk-name", Level: RiskHigh, Policy: "approval", Triggers: "write", Status: ObjectPublished}
	require.NoError(t, r.db.Create(risk).Error)
	a.RiskTypeID = risk.ID
	require.NoError(t, r.SaveAction(ctx, a))
	c, err := e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, map[string]any{"id": "1"})
	require.NoError(t, err)
	require.True(t, c.Action.ApprovalRequired, "high risk policy must force approval")
	risk.Name = "renamed-risk"
	require.NoError(t, r.db.Save(risk).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.NoError(t, err, "risk display-name edits are not security-policy changes")
	risk.Policy = "new-approval-policy"
	require.NoError(t, r.db.Save(risk).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.ErrorIs(t, err, ErrInvalid)
	risk.Policy = "approval"
	require.NoError(t, r.db.Save(risk).Error)

	a.Conditions = types.JSON(`[{"propertyId":"new-condition","op":"notEmpty"}]`)
	require.NoError(t, r.SaveAction(ctx, a))
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.ErrorIs(t, err, ErrInvalid)
	a.Conditions, a.Status = nil, ObjectDraft
	require.NoError(t, r.SaveAction(ctx, a))
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.ErrorIs(t, err, ErrInvalid)
	a.Status = ObjectPublished
	require.NoError(t, r.SaveAction(ctx, a))
	require.NoError(t, r.db.Model(&Domain{}).Where("id = ?", a.DomainID).Update("status", StatusDraft).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.ErrorIs(t, err, ErrForbidden)
	require.NoError(t, r.db.Model(&Domain{}).Where("id = ?", a.DomainID).Update("status", StatusActive).Error)
	require.NoError(t, r.db.Delete(risk).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.ErrorIs(t, err, ErrInvalid, "deleted risk must not become a nil/no-policy fallback")
}

func TestActionContractPrincipalIndependentOfCaller(t *testing.T) {
	e, r, a := contractTestFixture(t)
	ctx := context.Background()
	e.actionIdentityResolver = nil
	// Narrow real tables exercise production readers without GORM model hooks
	// or importing unrelated tenant/auth services into the contract fixture.
	require.NoError(t, r.db.Exec(`CREATE TABLE users (id TEXT PRIMARY KEY, is_active BOOLEAN, is_system_admin BOOLEAN, deleted_at DATETIME)`).Error)
	require.NoError(t, r.db.Exec(`CREATE TABLE tenant_members (id INTEGER PRIMARY KEY, tenant_id INTEGER, user_id TEXT, role TEXT, status TEXT, deleted_at DATETIME)`).Error)
	require.NoError(t, r.db.Exec(`INSERT INTO users(id,is_active,is_system_admin) VALUES ('requester',1,0),('approver',1,0),('system',1,1),('outsider',1,0)`).Error)
	require.NoError(t, r.db.Exec(`INSERT INTO tenant_members(tenant_id,user_id,role,status) VALUES (?, 'requester','contributor','active'), (?, 'approver','admin','active')`, contractTestTenant, contractTestTenant).Error)
	// ctx belongs to an administrator, NOT to requester.
	ctx = context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleAdmin)
	ctx = context.WithValue(ctx, types.UserIDContextKey, "approver")
	require.NoError(t, e.authorizeActionPrincipal(ctx, contractTestTenant, "requester", a.DomainID, GrantEditor))
	require.NoError(t, e.authorizeActionPrincipal(ctx, contractTestTenant, "system", a.DomainID, GrantOwner))
	require.ErrorIs(t, e.authorizeActionPrincipal(ctx, contractTestTenant, "outsider", a.DomainID, GrantEditor), ErrForbidden)
	require.ErrorIs(t, e.authorizeActionPrincipal(ctx, contractTestTenant, "", a.DomainID, GrantEditor), ErrForbidden)
	ok, err := e.canApproveActionRun(ctx, contractTestTenant, "approver", a.DomainID)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, r.db.Model(&Grant{}).Where("tenant_id = ? AND domain_id = ? AND subject_id = ?", contractTestTenant, a.DomainID, "requester").Delete(&Grant{}).Error)
	require.ErrorIs(t, e.authorizeActionPrincipal(ctx, contractTestTenant, "requester", a.DomainID, GrantEditor), ErrForbidden)
	// Current role-subject grants use requester's live role, never ctx role.
	require.NoError(t, r.CreateGrant(ctx, &Grant{ID: newID(), TenantID: contractTestTenant, DomainID: a.DomainID, SubjectType: SubjectRole, SubjectID: "admin", Role: GrantOwner}))
	require.ErrorIs(t, e.authorizeActionPrincipal(ctx, contractTestTenant, "requester", a.DomainID, GrantEditor), ErrForbidden)
	require.NoError(t, r.CreateGrant(ctx, &Grant{ID: newID(), TenantID: contractTestTenant, DomainID: a.DomainID, SubjectType: SubjectRole, SubjectID: "contributor", Role: GrantEditor}))
	require.NoError(t, e.authorizeActionPrincipal(ctx, contractTestTenant, "requester", a.DomainID, GrantEditor))
	ok, err = e.canApproveActionRun(ctx, contractTestTenant, "requester", a.DomainID)
	require.NoError(t, err)
	require.False(t, ok)
	for _, statement := range []string{
		`UPDATE tenant_members SET status='suspended' WHERE user_id='requester'`,
		`UPDATE tenant_members SET status='active', deleted_at=CURRENT_TIMESTAMP WHERE user_id='requester'`,
		`UPDATE tenant_members SET deleted_at=NULL WHERE user_id='requester'; UPDATE users SET is_active=0 WHERE id='requester'`,
		`UPDATE users SET is_active=1, deleted_at=CURRENT_TIMESTAMP WHERE id='requester'`,
	} {
		require.NoError(t, r.db.Exec(statement).Error)
		require.ErrorIs(t, e.authorizeActionPrincipal(ctx, contractTestTenant, "requester", a.DomainID, GrantEditor), ErrForbidden)
	}
}

func TestActionContractRulesFrozenColumnsAndConditions(t *testing.T) {
	e, r, a := contractTestFixture(t)
	ctx := context.Background()
	conn := &Connection{ID: newID(), TenantID: contractTestTenant, Name: "business", Kind: ConnKindDB, DBType: "postgres", Host: "db.internal", Port: 5432, Database: "app", Status: ConnOK,
		StructureSnapshot: types.JSON(`[{"name":"orders","schema":"app","columns":[{"name":"id"},{"name":"state"}]}]`)}
	require.NoError(t, r.CreateConnection(ctx, conn))
	obj := &Object{ID: newID(), TenantID: contractTestTenant, DomainID: a.DomainID, Name: "order", Status: ObjectPublished}
	require.NoError(t, r.CreateObject(ctx, obj))
	attr := &Attribute{ID: newID(), TenantID: contractTestTenant, ObjectID: obj.ID, Name: "state", Bind: "business.orders.state", Type: AttrString}
	require.NoError(t, r.CreateAttribute(ctx, attr))
	cfg := ActionBindingConfig{ConnectionID: conn.ID, Table: "orders", Where: []RuleWhere{{Column: "id", Param: "id"}}, Effects: []RuleEffect{{Column: "state", Param: "state"}}}
	a.Binding, a.TargetObjectID = ActionBindingRules, obj.ID
	a.BindingConfig = contractTestJSON(t, cfg)
	a.ParamsSchema = types.JSON(`[{"name":"id","type":"string"},{"name":"state","type":"string"}]`)
	a.Conditions = contractTestJSON(t, []ActionCondition{{PropertyID: attr.ID, PropertyName: "state", Op: "eq", Value: "pending"}})
	require.NoError(t, r.SaveAction(ctx, a))
	_, err := e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, map[string]any{"id": "1"})
	require.ErrorIs(t, err, ErrInvalid, "effect params are mandatory even when schema says optional")
	c, err := e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, map[string]any{"id": "1", "state": "done"})
	require.NoError(t, err)
	require.Equal(t, []string{"id", "state"}, c.Columns)
	view, _ := contractTestView(t, e, r)
	attr.Bind = "other.orders.unknown"
	require.NoError(t, r.SaveAttribute(ctx, attr))
	conn.StructureSnapshot = types.JSON(`[{"name":"orders","schema":"app","columns":[{"name":"id"},{"name":"state"},{"name":"later-column"}]}]`)
	require.NoError(t, r.db.Save(conn).Error)
	cfg.Effects = []RuleEffect{{Column: "id", Param: "id"}}
	a.BindingConfig = contractTestJSON(t, cfg)
	a.ParamsSchema, a.Name = types.JSON(`[]`), "new-name"
	require.NoError(t, r.SaveAction(ctx, a))
	material, err := e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.NoError(t, err)
	require.Equal(t, "state", material.Config.Effects[0].Column)
	require.Equal(t, conn.ID+".orders.state", material.Contract.Attributes[0].Bind)
	require.Equal(t, "business.orders.state", view.attributes[obj.ID][0].Bind, "contract normalization must not mutate the pinned read view")
	require.Equal(t, []string{"id", "state"}, material.Contract.Columns)
	frozen, err := e.buildPublishedActionContract(ctx, contractTestTenant, "requester", view, a.ID, map[string]any{"id": "1", "state": "done"}, []string{a.DomainID})
	require.NoError(t, err)
	require.Equal(t, []string{"id", "state"}, frozen.Columns)
	conn.Host = "different.internal"
	require.NoError(t, r.db.Save(conn).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestActionContractAPIConnectionAndMCPGuards(t *testing.T) {
	e, r, a := contractTestFixture(t)
	ctx := context.Background()
	conn := &Connection{ID: newID(), TenantID: contractTestTenant, Name: "api", Kind: ConnKindAPI, URL: "https://example.invalid/orders/{id}", AuthType: "none", Status: ConnOK}
	require.NoError(t, r.CreateConnection(ctx, conn))
	a.BindingConfig = contractTestJSON(t, ActionBindingConfig{Source: "connection", ConnectionID: conn.ID, Method: "POST"})
	require.NoError(t, r.SaveAction(ctx, a))
	c, err := e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, map[string]any{"id": "1"})
	require.NoError(t, err)
	require.Equal(t, conn.ID, c.Target.ConnectionID)
	require.Contains(t, string(c.Action.BindingConfig), conn.URL)
	conn.Name = "renamed"
	require.NoError(t, r.db.Save(conn).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.NoError(t, err)
	conn.AuthType = "bearer"
	require.NoError(t, r.db.Save(conn).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.ErrorIs(t, err, ErrInvalid)

	u := "https://mcp.internal/tools"
	svc := &types.MCPService{ID: newID(), TenantID: contractTestTenant, Name: "mcp", Enabled: true, TransportType: types.MCPTransportHTTPStreamable, URL: &u,
		Headers: types.MCPHeaders{"Authorization": "mcp-secret"}}
	require.NoError(t, r.db.Create(svc).Error)
	a.Binding = ActionBindingMCP
	a.BindingConfig = contractTestJSON(t, ActionBindingConfig{ServiceID: svc.ID, ToolName: "update_order"})
	require.NoError(t, r.SaveAction(ctx, a))
	c, err = e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, map[string]any{"id": "1"})
	require.NoError(t, err)
	require.NotContains(t, string(contractTestRun(t, c).Contract), "mcp-secret")
	_, st := contractTestView(t, e, r)
	require.NotContains(t, string(contractTestJSON(t, st)), "mcp-secret")
	svc.Headers = types.MCPHeaders{"Authorization": "rotated-mcp-secret"}
	require.NoError(t, r.db.Save(svc).Error)
	material, err := e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.NoError(t, err)
	require.Equal(t, "rotated-mcp-secret", material.MCP.Headers["Authorization"])
	for _, auth := range []string{
		`{"auth_type":"api_key","api_key":"never-store-host-secret"}`,
		`{"auth_type":"oauth","client_secret":"never-store-host-secret"}`,
		`{"auth_type":"bearer","token":"never-store-host-secret"}`,
		`{"custom_headers":{"X-Token":"never-store-host-secret"}}`,
		`{"auth_type":42}`,
		`{malformed-never-store-host-secret`,
	} {
		require.NoError(t, r.db.Table("mcp_services").Where("id = ?", svc.ID).Update("auth_config", auth).Error)
		_, err := e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
		require.ErrorIs(t, err, ErrInvalid, "host-managed auth must not silently execute anonymously")
		require.NotContains(t, err.Error(), "never-store-host-secret")
		_, err = e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, map[string]any{"id": "1"})
		require.ErrorIs(t, err, ErrInvalid)
		_, state := contractTestView(t, e, r)
		require.NotEmpty(t, state.ActionBindings[0].Error)
		require.NotContains(t, string(contractTestJSON(t, state)), "never-store-host-secret")
	}
	require.NoError(t, r.db.Table("mcp_services").Where("id = ?", svc.ID).Update("auth_config", nil).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.NoError(t, err, "headers-only services remain supported")
	svc.Enabled = false
	require.NoError(t, r.db.Save(svc).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.ErrorIs(t, err, ErrForbidden)
	svc.Enabled, svc.TransportType = true, types.MCPTransportSSE
	require.NoError(t, r.db.Save(svc).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestActionContractRulesNamespaceResolution(t *testing.T) {
	for _, tc := range []struct {
		name, dbType, database, snapshot, schema string
	}{
		{"pg-unique-not-database", "postgres", "appdb", `[{"name":"orders","schema":"business","columns":[{"name":"id"}]}]`, "business"},
		{"pg-two-schemas-distinct-tables", "postgres", "public", `[{"name":"orders","schema":"business","columns":[{"name":"id"}]},{"name":"unrelated","schema":"public","columns":[{"name":"id"}]}]`, "business"},
		{"pg-two-schemas-same-table", "postgres", "public", `[{"name":"orders","schema":"public","columns":[{"name":"id"}]},{"name":"orders","schema":"business","columns":[{"name":"id"}]}]`, ""},
		{"pg-no-schema-even-database-set", "postgres", "public", `[{"name":"orders","columns":[{"name":"id"}]}]`, ""},
		{"pg-duplicate-table", "postgres", "appdb", `[{"name":"orders","schema":"business","columns":[{"name":"id"}]},{"name":"orders","schema":"business","columns":[{"name":"id"}]}]`, ""},
		{"invalid-schema", "postgres", "appdb", `[{"name":"orders","schema":"public.orders;DROP","columns":[{"name":"id"}]}]`, ""},
		{"mysql-default-namespace", "mysql", "appdb", `[{"name":"orders","columns":[{"name":"id"}]}]`, "appdb"},
		{"mysql-explicit-namespace", "mysql", "appdb", `[{"name":"orders","schema":"business","columns":[{"name":"id"}]}]`, "business"},
		{"sqlite-test-main", "sqlite", "/tmp/source.db", `[{"name":"orders","columns":[{"name":"id"}]}]`, "main"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &Connection{ID: "stable", Kind: ConnKindDB, DBType: tc.dbType, Database: tc.database, StructureSnapshot: types.JSON(tc.snapshot)}
			target, err := actionRulesTarget(conn, "orders")
			if tc.schema == "" {
				require.ErrorIs(t, err, ErrInvalid)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.schema, target.Schema)
			require.Equal(t, conn.ID, target.ConnectionID)
			require.NotEqual(t, connectionTargetHash(conn), target.TargetHash)
		})
	}
	conn := &Connection{ID: "stable", Kind: ConnKindDB, DBType: "postgres", Database: "appdb", StructureSnapshot: types.JSON(`[{"name":"orders","schema":"business"},{"name":"archive","schema":"business"}]`)}
	orders, err := actionRulesTarget(conn, "orders")
	require.NoError(t, err)
	archive, err := actionRulesTarget(conn, "archive")
	require.NoError(t, err)
	require.NotEqual(t, orders.TargetHash, archive.TargetHash, "the target digest must cover the table")
	conn.StructureSnapshot = types.JSON(`[{"name":"orders","schema":"different"}]`)
	other, err := actionRulesTarget(conn, "orders")
	require.NoError(t, err)
	require.NotEqual(t, orders.TargetHash, other.TargetHash, "the target digest must cover the namespace")
}

func TestActionContractRulesNamespaceFrozenAndLiveGuards(t *testing.T) {
	e, r, a := contractTestFixture(t)
	ctx := context.Background()
	original := types.JSON(`[{"name":"orders","schema":"business","columns":[{"name":"id"},{"name":"state"}]}]`)
	conn := &Connection{ID: newID(), TenantID: contractTestTenant, Name: "business-connection", Kind: ConnKindDB,
		DBType: "postgres", Database: "public", Host: "db.internal", Status: ConnOK, StructureSnapshot: original}
	require.NoError(t, r.CreateConnection(ctx, conn))
	cfg := ActionBindingConfig{ConnectionID: conn.ID, Table: "orders", Where: []RuleWhere{{Column: "id", Param: "id"}}, Effects: []RuleEffect{{Column: "state", Param: "state"}}}
	a.Binding, a.BindingConfig = ActionBindingRules, contractTestJSON(t, cfg)
	a.ParamsSchema = types.JSON(`[{"name":"id","type":"string"},{"name":"state","type":"string"}]`)
	require.NoError(t, r.SaveAction(ctx, a))
	params := map[string]any{"id": "1", "state": "done"}
	c, err := e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, params)
	require.NoError(t, err)
	require.Equal(t, "business", c.Target.Schema)
	view, st := contractTestView(t, e, r)
	require.Equal(t, "business", st.ActionBindings[0].Target.Schema)
	frozen, err := e.buildPublishedActionContract(ctx, contractTestTenant, "requester", view, a.ID, params, []string{a.DomainID})
	require.NoError(t, err)
	require.Equal(t, c.Target, frozen.Target)
	run := contractTestRun(t, c)
	decoded, err := decodeActionContract(run)
	require.NoError(t, err)
	require.Equal(t, "business", decoded.Target.Schema)

	for _, schema := range []string{"", "public.orders", "public;DELETE", " public"} {
		copy := *c
		copy.Target.Schema = schema
		_, _, err := encodeActionContract(&copy)
		require.ErrorIs(t, err, ErrInvalid)
		_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", &copy)
		require.ErrorIs(t, err, ErrInvalid)
		modified := *run
		modified.Contract = contractTestJSON(t, copy)
		modified.ContractHash, err = actionJSONHash(modified.Contract)
		require.NoError(t, err)
		_, err = decodeActionContract(&modified)
		require.ErrorIs(t, err, ErrInvalid, "even a matching whole-contract digest cannot admit missing/invalid namespace")
		st.ActionBindings[0].Target.Schema = schema
		_, err = decodePublishedSnapshot(contractTestJSON(t, st), contractTestTenant)
		require.ErrorIs(t, err, ErrInvalid)
	}
	st.ActionBindings[0].Target = c.Target
	copy := *c
	copy.Target.Schema = "public"
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", &copy)
	require.ErrorIs(t, err, ErrInvalid, "a different valid namespace cannot reuse the frozen target")

	for _, snapshot := range []string{
		`[{"name":"orders","schema":"other","columns":[{"name":"id"},{"name":"state"}]}]`,
		`[{"name":"orders","schema":"public","columns":[{"name":"id"},{"name":"state"}]},{"name":"orders","schema":"business","columns":[{"name":"id"},{"name":"state"}]}]`,
		`[{"name":"orders","columns":[{"name":"id"},{"name":"state"}]}]`,
		`[]`,
	} {
		conn.StructureSnapshot = types.JSON(snapshot)
		require.NoError(t, r.db.Save(conn).Error)
		_, err := e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
		require.ErrorIs(t, err, ErrInvalid, "current namespace must not retarget a frozen action")
		_, err = e.buildPublishedActionContract(ctx, contractTestTenant, "requester", view, a.ID, params, []string{a.DomainID})
		require.ErrorIs(t, err, ErrInvalid)
	}
	conn.StructureSnapshot = types.JSON(`[{"name":"orders","schema":"public","columns":[{"name":"id"},{"name":"state"}]},{"name":"orders","schema":"business","columns":[{"name":"id"},{"name":"state"}]}]`)
	require.NoError(t, r.db.Save(conn).Error)
	_, err = e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, params)
	require.ErrorIs(t, err, ErrInvalid)
	_, blocked := contractTestView(t, e, r)
	require.NotEmpty(t, blocked.ActionBindings[0].Error, "ambiguous table capture remains read-only")
	conn.StructureSnapshot = original
	require.NoError(t, r.db.Save(conn).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.NoError(t, err)
}

func TestActionContractMCPRejectsSSEEverywhere(t *testing.T) {
	e, r, a := contractTestFixture(t)
	ctx := context.WithValue(context.Background(), types.UserIDContextKey, "requester")
	url := "https://mcp.internal/tools"
	svc := &types.MCPService{ID: newID(), TenantID: contractTestTenant, Name: "stream", Enabled: true, TransportType: types.MCPTransportHTTPStreamable, URL: &url}
	require.NoError(t, r.db.Create(svc).Error)
	a.Binding = ActionBindingMCP
	a.BindingConfig = contractTestJSON(t, ActionBindingConfig{ServiceID: svc.ID, ToolName: "update_order"})
	require.NoError(t, r.SaveAction(ctx, a))
	c, err := e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, map[string]any{"id": "1"})
	require.NoError(t, err)
	run := contractTestRun(t, c)
	view, st := contractTestView(t, e, r)
	svc.TransportType = types.MCPTransportSSE
	require.NoError(t, r.db.Save(svc).Error)
	_, err = e.validateFrozenAction(ctx, contractTestTenant, "requester", c)
	require.ErrorIs(t, err, ErrInvalid)
	_, err = e.buildWorkspaceActionContract(ctx, contractTestTenant, "requester", a.ID, map[string]any{"id": "1"})
	require.ErrorIs(t, err, ErrInvalid)
	list, err := e.ActionsPublishedView(ctx, contractTestTenant, view, []string{a.DomainID})
	require.NoError(t, err)
	require.False(t, list[0].Executable)
	blockedView, blockedState := contractTestView(t, e, r)
	require.NotEmpty(t, blockedState.ActionBindings[0].Error)
	list, err = e.ActionsPublishedView(ctx, contractTestTenant, blockedView, []string{a.DomainID})
	require.NoError(t, err)
	require.False(t, list[0].Executable)
	// A pre-fix SSE contract must fail at encode/decode as well, not just on
	// live transport comparison. No legacy transport is silently promoted.
	c.Target.Transport = string(types.MCPTransportSSE)
	_, _, err = encodeActionContract(c)
	require.ErrorIs(t, err, ErrInvalid)
	run.Contract = contractTestJSON(t, c)
	run.ContractHash, err = actionJSONHash(run.Contract)
	require.NoError(t, err)
	_, err = decodeActionContract(run)
	require.ErrorIs(t, err, ErrInvalid)
	st.ActionBindings[0].Target.Transport = string(types.MCPTransportSSE)
	_, err = decodePublishedSnapshot(contractTestJSON(t, st), contractTestTenant)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestActionContractInstanceConditionsRequireRules(t *testing.T) {
	e, r, a := contractTestFixture(t)
	a.Conditions = types.JSON(`[{"propertyId":"status","op":"eq","value":"ready"}]`)
	require.NoError(t, r.SaveAction(context.Background(), a))
	_, err := e.buildWorkspaceActionContract(context.Background(), contractTestTenant, "requester", a.ID, map[string]any{"id": "1"})
	require.ErrorIs(t, err, ErrInvalid)
	// No object or condition is required for a plain API action.
	a.Conditions = types.JSON(`[]`)
	require.NoError(t, r.SaveAction(context.Background(), a))
	_, err = e.buildWorkspaceActionContract(context.Background(), contractTestTenant, "requester", a.ID, map[string]any{"id": "1"})
	require.NoError(t, err)
}
