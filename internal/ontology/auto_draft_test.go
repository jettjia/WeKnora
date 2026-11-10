package ontology

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
)

func autoDraftTestSnapshot() []SnapshotTable {
	return []SnapshotTable{
		{
			Schema: "demo", Name: "customers", Comment: "客户主数据",
			Columns: []dbinspector.ColumnSchema{
				{Name: "id", DataType: "bigint", ColumnType: "bigint", PrimaryKey: true},
				{Name: "name", DataType: "varchar", ColumnType: "varchar(128)", Comment: "客户名称"},
				{Name: "phone", DataType: "varchar", ColumnType: "varchar(32)", Comment: "手机号"},
			},
		},
		{
			Schema: "demo", Name: "orders",
			Columns: []dbinspector.ColumnSchema{
				{Name: "id", DataType: "bigint", ColumnType: "bigint", PrimaryKey: true},
				{Name: "customer_id", DataType: "bigint", ColumnType: "bigint", Comment: "客户ID"},
				{Name: "amount", DataType: "decimal", ColumnType: "decimal(10,2)"},
				{Name: "ordered_at", DataType: "datetime", ColumnType: "datetime"},
				{Name: "status", DataType: "enum", ColumnType: "enum('paid','open')"},
			},
			ForeignKeys: []dbinspector.ForeignKeySchema{{
				Name: "fk_orders_customer", Schema: "demo", Table: "orders",
				Columns: []string{"customer_id"}, RefSchema: "demo", RefTable: "customers",
				RefColumns: []string{"id"},
			}},
		},
	}
}

func autoDraftTestConn() *Connection {
	return &Connection{
		ID: "conn-auto-draft", TenantID: 7, Name: "erp", Kind: ConnKindDB,
		DBType: "mysql", Database: "demo", Status: ConnOK,
	}
}

func TestAutoDraftPlanDeterministic(t *testing.T) {
	domain := &Domain{ID: "dom", TenantID: 7, Name: "销售域"}
	conn := autoDraftTestConn()
	existing := autoDraftExisting{attrs: map[string][]Attribute{}}

	plan, err := buildAutoDraftPlan(domain, conn, autoDraftTestSnapshot(), nil, existing)
	require.NoError(t, err)
	require.Len(t, plan.Objects, 2)
	require.Len(t, plan.Relations, 1)
	require.Equal(t, AutoDraftCounts{Tables: 2, ObjectsNew: 2, AttributesNew: 8, RelationsNew: 1, Warnings: 1, Blockers: 0}, plan.Counts)
	require.NotEmpty(t, plan.PlanHash)

	byTable := map[string]AutoDraftObject{}
	for _, obj := range plan.Objects {
		byTable[obj.Table] = obj
	}
	customers := byTable["customers"]
	require.Equal(t, "Customers", customers.Name)
	require.Equal(t, "客户主数据", customers.Description)
	orders := byTable["orders"]
	require.Equal(t, "来自连接「erp」的表 demo.orders（结构草稿）", orders.Description)
	require.Len(t, orders.Attributes, 5)

	attrs := map[string]AutoDraftAttribute{}
	for _, a := range orders.Attributes {
		attrs[a.Column] = a
	}
	require.Equal(t, AttrInteger, attrs["id"].Type)
	require.Equal(t, AttrInteger, attrs["customer_id"].Type)
	require.Equal(t, AttrDecimal, attrs["amount"].Type)
	require.Equal(t, AttrDate, attrs["ordered_at"].Type)
	require.Equal(t, AttrString, attrs["status"].Type)
	require.Contains(t, attrs["status"].Note, "枚举取值")
	// The FK column remains an attribute: Cube joins and instance graphs need
	// its binding even though a relation is also planned.
	require.Equal(t, "erp.orders.customer_id", attrs["customer_id"].Bind)

	rel := plan.Relations[0]
	require.Equal(t, "Customers", rel.Name)
	require.Equal(t, "orders", rel.FromTable)
	require.Equal(t, "customers", rel.ToTable)
	require.Equal(t, "fk", rel.ViaType)
	require.Equal(t, "orders.customer_id → customers.id", rel.ViaNote)
	require.Equal(t, "N:1", rel.Cardinality)

	// PII is surfaced as a warning; the planner never sets a mask on its own.
	var phone AutoDraftAttribute
	for _, a := range byTable["customers"].Attributes {
		if a.Column == "phone" {
			phone = a
		}
	}
	require.True(t, phone.Sensitive)
	require.Empty(t, phone.ExistingAttributeID)
	var piiWarning bool
	for _, issue := range plan.Issues {
		if issue.Code == "pii_mask_required" && issue.Column == "phone" {
			piiWarning = true
		}
	}
	require.True(t, piiWarning)

	again, err := buildAutoDraftPlan(domain, conn, autoDraftTestSnapshot(), nil, existing)
	require.NoError(t, err)
	require.Equal(t, plan.PlanHash, again.PlanHash)
}

func TestAutoDraftPlanSelectedTableAndMissingTarget(t *testing.T) {
	domain := &Domain{ID: "dom", TenantID: 7, Name: "销售域"}
	plan, err := buildAutoDraftPlan(domain, autoDraftTestConn(), autoDraftTestSnapshot(), []string{"orders"}, autoDraftExisting{attrs: map[string][]Attribute{}})
	require.NoError(t, err)
	require.Len(t, plan.Objects, 1)
	require.Empty(t, plan.Relations)
	require.NotNil(t, plan.Relations, "empty relations must marshal as [] so the UI can read length")
	found := false
	for _, issue := range plan.Issues {
		if issue.Code == "fk_target_not_selected" {
			found = true
		}
	}
	require.True(t, found)
}

func TestAutoDraftPlanMultipleForeignKeysGetDistinctNames(t *testing.T) {
	snapshot := autoDraftTestSnapshot()
	snapshot[1].ForeignKeys = append(snapshot[1].ForeignKeys, dbinspector.ForeignKeySchema{
		Name: "fk_orders_ship_to", Schema: "demo", Table: "orders",
		Columns: []string{"ship_to_customer_id"}, RefSchema: "demo", RefTable: "customers",
		RefColumns: []string{"id"},
	})
	snapshot[1].Columns = append(snapshot[1].Columns, dbinspector.ColumnSchema{
		Name: "ship_to_customer_id", DataType: "bigint", ColumnType: "bigint",
	})
	plan, err := buildAutoDraftPlan(&Domain{ID: "dom"}, autoDraftTestConn(), snapshot, nil, autoDraftExisting{attrs: map[string][]Attribute{}})
	require.NoError(t, err)
	require.Len(t, plan.Relations, 2)
	names := map[string]bool{}
	for _, rel := range plan.Relations {
		names[rel.Name] = true
	}
	require.True(t, names["customer"])
	require.True(t, names["shipToCustomer"])
}

func TestAutoDraftPlanCompositeForeignKeyKeepsParseableViaNote(t *testing.T) {
	snapshot := autoDraftTestSnapshot()
	snapshot[1].ForeignKeys[0] = dbinspector.ForeignKeySchema{
		Name: "fk_orders_customer", Schema: "demo", Table: "orders",
		Columns: []string{"customer_id", "status"}, RefSchema: "demo", RefTable: "customers",
		RefColumns: []string{"id", "name"},
	}
	plan, err := buildAutoDraftPlan(&Domain{ID: "dom"}, autoDraftTestConn(), snapshot, nil, autoDraftExisting{attrs: map[string][]Attribute{}})
	require.NoError(t, err)
	require.Len(t, plan.Relations, 1)
	// Every declared pair reaches the note, so the instance graph can require
	// the whole key to match instead of joining on the first column alone.
	require.Equal(t, "orders.customer_id → customers.id, orders.status → customers.name", plan.Relations[0].ViaNote)
	pairs, ok := viaPairs(plan.Relations[0].ViaNote)
	require.True(t, ok)
	require.Len(t, pairs, 2)
	require.Contains(t, plan.Relations[0].Description, "customer_id → id")
	require.Contains(t, plan.Relations[0].Description, "status → name")
}

func TestAutoDraftPlanJunctionAndNoColumns(t *testing.T) {
	snapshot := []SnapshotTable{
		{
			Schema: "demo", Name: "order_items",
			Columns: []dbinspector.ColumnSchema{
				{Name: "order_id", DataType: "bigint", PrimaryKey: true},
				{Name: "product_id", DataType: "bigint", PrimaryKey: true},
				{Name: "quantity", DataType: "int"},
			},
			ForeignKeys: []dbinspector.ForeignKeySchema{
				{Name: "fk_item_order", Schema: "demo", Table: "order_items", Columns: []string{"order_id"}, RefSchema: "demo", RefTable: "orders", RefColumns: []string{"id"}},
				{Name: "fk_item_product", Schema: "demo", Table: "order_items", Columns: []string{"product_id"}, RefSchema: "demo", RefTable: "products", RefColumns: []string{"id"}},
			},
		},
		{Schema: "demo", Name: "empty_table"},
	}
	// Add the two target tables so the FKs resolve.
	snapshot = append(snapshot,
		SnapshotTable{Schema: "demo", Name: "orders", Columns: []dbinspector.ColumnSchema{{Name: "id", DataType: "bigint", PrimaryKey: true}}},
		SnapshotTable{Schema: "demo", Name: "products", Columns: []dbinspector.ColumnSchema{{Name: "id", DataType: "bigint", PrimaryKey: true}}},
	)
	plan, err := buildAutoDraftPlan(&Domain{ID: "dom"}, autoDraftTestConn(), snapshot, nil, autoDraftExisting{attrs: map[string][]Attribute{}})
	require.NoError(t, err)
	require.Len(t, plan.Relations, 2)
	var junction, noColumns bool
	for _, issue := range plan.Issues {
		switch issue.Code {
		case "junction_table":
			junction = true
		case "table_has_no_columns":
			noColumns = true
		}
	}
	require.True(t, junction)
	require.True(t, noColumns)
	for _, obj := range plan.Objects {
		if obj.Table == "empty_table" {
			require.Equal(t, autoDraftActionSkip, obj.Action)
		}
	}
}

func TestAutoDraftPlanMergesExistingObjectByBind(t *testing.T) {
	snapshot := autoDraftTestSnapshot()
	existingObject := Object{ID: "obj-customers", Name: "Customers", Status: ObjectDraft}
	existingAttr := Attribute{ID: "attr-id", ObjectID: existingObject.ID, Name: "id", Bind: "erp.customers.id"}
	plan, err := buildAutoDraftPlan(&Domain{ID: "dom"}, autoDraftTestConn(), snapshot, nil, autoDraftExisting{
		objects: []Object{existingObject},
		attrs:   map[string][]Attribute{existingObject.ID: {existingAttr}},
	})
	require.NoError(t, err)
	var customers AutoDraftObject
	for _, obj := range plan.Objects {
		if obj.Table == "customers" {
			customers = obj
		}
	}
	require.Equal(t, autoDraftActionKeep, customers.Action)
	require.Equal(t, existingObject.ID, customers.ExistingObjectID)
	var id, name AutoDraftAttribute
	for _, a := range customers.Attributes {
		switch a.Column {
		case "id":
			id = a
		case "name":
			name = a
		}
	}
	require.Equal(t, autoDraftActionKeep, id.Action)
	require.Equal(t, "attr-id", id.ExistingAttributeID)
	require.Equal(t, autoDraftActionNew, name.Action)
}

func TestAutoDraftPlanObjectNameConflictAndTableCap(t *testing.T) {
	conflict := []SnapshotTable{
		{Schema: "demo", Name: "sales_order", Columns: []dbinspector.ColumnSchema{{Name: "id", DataType: "bigint"}}},
		{Schema: "demo", Name: "salesOrder", Columns: []dbinspector.ColumnSchema{{Name: "id", DataType: "bigint"}}},
	}
	plan, err := buildAutoDraftPlan(&Domain{ID: "dom"}, autoDraftTestConn(), conflict, nil, autoDraftExisting{attrs: map[string][]Attribute{}})
	require.NoError(t, err)
	var blocker bool
	for _, issue := range plan.Issues {
		if issue.Code == "object_name_conflict" {
			blocker = true
		}
	}
	require.True(t, blocker)

	tooMany := make([]SnapshotTable, 0, autoDraftMaxTables+1)
	for i := 0; i <= autoDraftMaxTables; i++ {
		tooMany = append(tooMany, SnapshotTable{Schema: "demo", Name: "t" + strings.Repeat("x", i%3) + string(rune('a'+i%26)) + string(rune('a'+i/26)), Columns: []dbinspector.ColumnSchema{{Name: "id"}}})
	}
	_, err = buildAutoDraftPlan(&Domain{ID: "dom"}, autoDraftTestConn(), tooMany, nil, autoDraftExisting{attrs: map[string][]Attribute{}})
	require.ErrorIs(t, err, ErrInvalid)
}

func TestAutoDraftAttrType(t *testing.T) {
	cases := map[string]string{
		"bigint":                      AttrInteger,
		"bigint unsigned":             AttrInteger,
		"int(11)":                     AttrInteger,
		"tinyint(1)":                  AttrBoolean,
		"tinyint(1) unsigned":         AttrBoolean,
		"tinyint(4)":                  AttrInteger,
		"bit(1)":                      AttrBoolean,
		"decimal(10,2)":               AttrDecimal,
		"decimal(10,2) unsigned":      AttrDecimal,
		"numeric(10,2)":               AttrDecimal,
		"double precision":            AttrDecimal,
		"datetime":                    AttrDate,
		"timestamp without time zone": AttrDate,
		"date":                        AttrDate,
		"enum('a','b')":               AttrString,
		"character varying(255)":      AttrString,
		"json":                        AttrString,
	}
	for input, want := range cases {
		got := autoDraftAttrType(dbinspector.ColumnSchema{ColumnType: input})
		require.Equal(t, want, got, input)
	}
}

func TestAutoDraftPreviewApplyAndStaleHash(t *testing.T) {
	ctx := context.Background()
	eng, repo := newTestEngineEnforce(t, true)
	const tenant = uint64(151)

	dom, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "自动草稿域", Status: StatusActive})
	require.NoError(t, err)
	snapshot, err := jsonMarshalSnapshot(autoDraftTestSnapshot())
	require.NoError(t, err)
	conn := autoDraftTestConn()
	conn.TenantID = tenant
	conn.StructureSnapshot = snapshot
	require.NoError(t, repo.CreateConnection(ctx, conn))

	// Viewer may preview; only editors may apply.
	_, err = eng.CreateGrant(ctx, tenant, "owner", &Grant{
		DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: "viewer", Role: GrantViewer,
	})
	require.NoError(t, err)
	viewerPlan, err := eng.PreviewAutoDraft(ctx, tenant, "viewer", dom.ID, AutoDraftRequest{ConnectionID: conn.ID})
	require.NoError(t, err)
	require.Len(t, viewerPlan.Objects, 2)
	_, err = eng.ApplyAutoDraft(ctx, tenant, "viewer", dom.ID, AutoDraftRequest{ConnectionID: conn.ID, PlanHash: viewerPlan.PlanHash})
	require.ErrorIs(t, err, ErrForbidden)
	_, err = eng.PreviewAutoDraft(ctx, tenant, "stranger", dom.ID, AutoDraftRequest{ConnectionID: conn.ID})
	require.ErrorIs(t, err, ErrForbidden)

	// Preview writes nothing.
	objects, err := repo.ListObjects(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Empty(t, objects)

	plan, err := eng.PreviewAutoDraft(ctx, tenant, "owner", dom.ID, AutoDraftRequest{ConnectionID: conn.ID})
	require.NoError(t, err)
	require.Equal(t, 2, plan.Counts.ObjectsNew)
	require.Equal(t, 8, plan.Counts.AttributesNew)
	require.Equal(t, 1, plan.Counts.RelationsNew)
	applied, err := eng.ApplyAutoDraft(ctx, tenant, "owner", dom.ID, AutoDraftRequest{ConnectionID: conn.ID, PlanHash: plan.PlanHash})
	require.NoError(t, err)
	require.Equal(t, 2, applied.Counts.ObjectsNew)

	objects, err = repo.ListObjects(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Len(t, objects, 2)
	for _, obj := range objects {
		require.Equal(t, ObjectDraft, obj.Status)
		attrs, err := repo.ListAttributes(ctx, tenant, obj.ID)
		require.NoError(t, err)
		require.NotEmpty(t, attrs)
	}
	relations, err := repo.ListRelations(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Len(t, relations, 1)
	require.Equal(t, ObjectDraft, relations[0].Status)
	require.Equal(t, "orders.customer_id → customers.id", relations[0].ViaNote)

	changes, err := repo.ListChanges(ctx, tenant, dom.ID, "")
	require.NoError(t, err)
	draftChanges := 0
	for _, c := range changes {
		if strings.HasPrefix(c.Description, "结构草稿") {
			draftChanges++
			require.Equal(t, OriginExtract, c.Origin)
		}
	}
	require.GreaterOrEqual(t, draftChanges, 3) // two objects + one relation summary
	audits, err := repo.ListAudits(ctx, tenant, 50)
	require.NoError(t, err)
	foundAudit := false
	for _, a := range audits {
		if a.Action == "auto_draft.apply" {
			foundAudit = true
		}
	}
	require.True(t, foundAudit)

	// Second preview is fully idempotent; the old hash is now stale.
	again, err := eng.PreviewAutoDraft(ctx, tenant, "owner", dom.ID, AutoDraftRequest{ConnectionID: conn.ID})
	require.NoError(t, err)
	require.Equal(t, 0, again.Counts.ObjectsNew)
	require.Equal(t, 0, again.Counts.AttributesNew)
	require.Equal(t, 0, again.Counts.RelationsNew)
	require.Equal(t, 2, again.Counts.ObjectsExisting)
	require.Equal(t, 1, again.Counts.RelationsExisting)
	_, err = eng.ApplyAutoDraft(ctx, tenant, "owner", dom.ID, AutoDraftRequest{ConnectionID: conn.ID, PlanHash: plan.PlanHash})
	require.ErrorIs(t, err, ErrAutoDraftStale)
	_, err = eng.ApplyAutoDraft(ctx, tenant, "owner", dom.ID, AutoDraftRequest{ConnectionID: conn.ID})
	require.ErrorIs(t, err, ErrInvalid)
}

func jsonMarshalSnapshot(tables []SnapshotTable) (types.JSON, error) {
	raw, err := json.Marshal(tables)
	if err != nil {
		return nil, err
	}
	return types.JSON(raw), nil
}

func TestAutoDraftHandlersPreviewApplyAndConflict(t *testing.T) {
	router, eng := newTestRouter(t)
	ctx := context.Background()
	dom, err := eng.CreateDomain(ctx, 7, "tester", &Domain{Name: "HTTP 草稿域", Status: StatusActive})
	require.NoError(t, err)
	snapshot, err := jsonMarshalSnapshot(autoDraftTestSnapshot())
	require.NoError(t, err)
	conn := autoDraftTestConn()
	conn.TenantID = 7
	conn.StructureSnapshot = snapshot
	require.NoError(t, eng.repo.CreateConnection(ctx, conn))

	path := "/api/v1/ontology/domains/" + dom.ID + "/auto-draft/preview"
	w, out := doJSON(router, http.MethodPost, path, map[string]any{"connectionId": conn.ID})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	planHash, _ := out["planHash"].(string)
	require.NotEmpty(t, planHash)
	counts, ok := out["counts"].(map[string]any)
	require.True(t, ok)
	require.EqualValues(t, 2, counts["objectsNew"])
	objects, err := eng.repo.ListObjects(ctx, 7, dom.ID)
	require.NoError(t, err)
	require.Empty(t, objects, "preview must not write")

	applyPath := "/api/v1/ontology/domains/" + dom.ID + "/auto-draft/apply"
	w, out = doJSON(router, http.MethodPost, applyPath, map[string]any{
		"connectionId": conn.ID, "planHash": planHash,
	})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	objects, err = eng.repo.ListObjects(ctx, 7, dom.ID)
	require.NoError(t, err)
	require.Len(t, objects, 2)

	w, _ = doJSON(router, http.MethodPost, applyPath, map[string]any{
		"connectionId": conn.ID, "planHash": planHash,
	})
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
}
