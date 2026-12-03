package ontology

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/stretchr/testify/require"
)

func dbReadTargetFixture(t *testing.T, dbType, schema string) (*Connection, []Attribute) {
	t.Helper()
	conn := &Connection{ID: "stable-id", Name: "source", Kind: ConnKindDB, DBType: dbType, Database: "business", Host: "never-connect.invalid", Port: 1}
	tables := []SnapshotTable{{Schema: schema, Name: "records", Columns: []dbinspector.ColumnSchema{{Name: "id"}, {Name: "label"}}}}
	raw, err := json.Marshal(tables)
	require.NoError(t, err)
	conn.StructureSnapshot = raw
	return conn, []Attribute{{ID: "a", ObjectID: "object", Bind: "source.records.id"}, {ID: "b", ObjectID: "object", Bind: "source.records.label"}, {ID: "concept", ObjectID: "object"}}
}

func dbReadTables(t *testing.T, conn *Connection) []SnapshotTable {
	t.Helper()
	var tables []SnapshotTable
	require.NoError(t, json.Unmarshal(conn.StructureSnapshot, &tables))
	return tables
}

func setDBReadTables(t *testing.T, conn *Connection, tables []SnapshotTable) {
	t.Helper()
	raw, err := json.Marshal(tables)
	require.NoError(t, err)
	conn.StructureSnapshot = raw
}

func TestDBReadTargetSupportedDialectsAndNoSecrets(t *testing.T) {
	for _, dbType := range []string{"postgres", "sqlserver", "oracle", "mysql", "mariadb", "tidb", "oceanbase", "doris", "clickhouse"} {
		t.Run(dbType, func(t *testing.T) {
			schema := "business"
			if dbType == "postgres" || dbType == "sqlserver" || dbType == "oracle" {
				schema = "nondefault"
			}
			conn, attrs := dbReadTargetFixture(t, dbType, schema)
			conn.PasswordEnc, conn.AuthEnc = "secret-password", "secret-auth"
			target, err := resolveDBReadTarget(conn, attrs)
			require.NoError(t, err)
			require.Equal(t, schema, target.Schema)
			require.Equal(t, "records", target.Table)
			require.Equal(t, 1, target.Format)
			_, err = validateDBReadTarget(conn, target, attrs)
			require.NoError(t, err)
			binding := PublishedBinding{AttributeID: attrs[0].ID, ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: target}
			require.NoError(t, validateDBReadTargetContract(binding, attrs[0]))
			raw, err := json.Marshal(binding)
			require.NoError(t, err)
			require.NotContains(t, string(raw), "secret-")
			require.NotContains(t, string(raw), conn.Host)
			conn.Name, conn.PasswordEnc, conn.AuthEnc, conn.Status = "renamed", "rotated", "rotated", ConnOff
			_, err = validateDBReadTarget(conn, target, attrs)
			require.NoError(t, err, "live status is enforced by caller; rename and credentials are not target identity")
		})
	}
}

func TestDBReadTargetFailureCodes(t *testing.T) {
	cases := []struct {
		name string
		code string
		edit func(*Connection, []Attribute)
	}{
		{"missing schema", "table_namespace_unconfirmed", func(c *Connection, _ []Attribute) {
			ts := dbReadTables(t, c)
			ts[0].Schema = ""
			setDBReadTables(t, c, ts)
		}},
		{"duplicate bare table", "table_ambiguous", func(c *Connection, _ []Attribute) {
			ts := dbReadTables(t, c)
			other := ts[0]
			other.Schema = "other"
			setDBReadTables(t, c, append(ts, other))
		}},
		{"duplicate exact table", "table_ambiguous", func(c *Connection, _ []Attribute) { ts := dbReadTables(t, c); setDBReadTables(t, c, append(ts, ts[0])) }},
		{"missing table", "table_missing", func(c *Connection, _ []Attribute) {
			ts := dbReadTables(t, c)
			ts[0].Name = "elsewhere"
			setDBReadTables(t, c, ts)
		}},
		{"missing structure", "structure_missing", func(c *Connection, _ []Attribute) { c.StructureSnapshot = nil }},
		{"bad structure", "structure_missing", func(c *Connection, _ []Attribute) { c.StructureSnapshot = []byte(`{}`) }},
		{"missing column", "column_missing", func(c *Connection, _ []Attribute) {
			ts := dbReadTables(t, c)
			ts[0].Columns = ts[0].Columns[:1]
			setDBReadTables(t, c, ts)
		}},
		{"duplicate column", "column_ambiguous", func(c *Connection, _ []Attribute) {
			ts := dbReadTables(t, c)
			ts[0].Columns = append(ts[0].Columns, ts[0].Columns[0])
			setDBReadTables(t, c, ts)
		}},
		{"cross table", "multi_table_binding", func(_ *Connection, as []Attribute) { as[1].Bind = "source.other.label" }},
		{"cross connection", "multi_table_binding", func(_ *Connection, as []Attribute) { as[1].Bind = "other.records.label" }},
		{"cross object", "multi_table_binding", func(_ *Connection, as []Attribute) { as[1].ObjectID = "other" }},
		{"extra segment", "binding_invalid", func(_ *Connection, as []Attribute) { as[1].Bind = "source.schema.records.label" }},
		{"unsafe table", "binding_invalid", func(_ *Connection, as []Attribute) { as[0].Bind = "source.records;drop.id" }},
		{"unsafe column", "binding_invalid", func(_ *Connection, as []Attribute) { as[0].Bind = "source.records.i-d" }},
		{"unsafe schema", "binding_invalid", func(c *Connection, _ []Attribute) {
			ts := dbReadTables(t, c)
			ts[0].Schema = "default.schema"
			setDBReadTables(t, c, ts)
		}},
		{"mysql wrong database", "table_namespace_mismatch", func(c *Connection, _ []Attribute) { c.DBType = "mysql" }},
		{"mysql absent database", "table_namespace_unconfirmed", func(c *Connection, _ []Attribute) { c.DBType, c.Database = "mysql", "" }},
		{"unsupported", "source_executor_unsupported", func(c *Connection, _ []Attribute) { c.DBType = "sqlite" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, attrs := dbReadTargetFixture(t, "postgres", "nondefault")
			tc.edit(conn, attrs)
			target, err := resolveDBReadTarget(conn, attrs)
			require.Nil(t, target)
			require.ErrorIs(t, err, ErrInvalid)
			require.Equal(t, tc.code, dbReadErrorCode(err))
		})
	}
	require.Equal(t, "db_read_target_invalid", dbReadErrorCode(errors.New("password=secret")))
	require.Empty(t, dbReadErrorCode(nil))
}

func TestDBReadTargetFrozenPairDoesNotRetarget(t *testing.T) {
	conn, attrs := dbReadTargetFixture(t, "postgres", "frozen")
	target, err := resolveDBReadTarget(conn, attrs)
	require.NoError(t, err)
	tables := dbReadTables(t, conn)
	other := tables[0]
	other.Schema = "new_schema"
	setDBReadTables(t, conn, append(tables, other))
	_, err = resolveDBReadTarget(conn, attrs)
	require.Equal(t, "table_ambiguous", dbReadErrorCode(err))
	match, err := validateDBReadTarget(conn, target, attrs)
	require.NoError(t, err)
	require.Equal(t, "frozen", match.Schema)
	setDBReadTables(t, conn, []SnapshotTable{other})
	_, err = validateDBReadTarget(conn, target, attrs)
	require.Equal(t, "table_missing", dbReadErrorCode(err))
	setDBReadTables(t, conn, append(tables, tables[0]))
	_, err = validateDBReadTarget(conn, target, attrs)
	require.Equal(t, "table_ambiguous", dbReadErrorCode(err))
	conn.Host = "changed.invalid"
	_, err = validateDBReadTarget(conn, target, attrs)
	require.Equal(t, "connection_target_changed", dbReadErrorCode(err))
}

func TestDBReadTargetStrictJSONFields(t *testing.T) {
	for _, raw := range []string{
		`null`,
		`{"format":1,"schema":"frozen","table":"records","targetHash":"abc","unknown":true}`,
		`{"format":1,"schema":"frozen","table":"records"}`,
		`{"format":1,"schema":null,"table":"records","targetHash":"abc"}`,
		`{"format":1,"schema":"frozen","schema":"other","table":"records","targetHash":"abc"}`,
		`{"Format":1,"schema":"frozen","table":"records","targetHash":"abc"}`,
	} {
		var target DBReadTarget
		require.Error(t, json.Unmarshal([]byte(raw), &target), raw)
	}
	for _, raw := range []string{
		`{"attributeId":"a","dbReadTarget":null}`,
		`{"attributeId":"a","dbReadError":null}`,
		`{"attributeId":"a","dbReadTarget":null,"dbReadTarget":{}}`,
		`{"attributeId":"a","DbReadTarget":{}}`,
		`{"attributeId":"a","attributeId":"b"}`,
	} {
		var binding PublishedBinding
		require.Error(t, json.Unmarshal([]byte(raw), &binding), raw)
	}
}

func TestDBReadTargetContractTamperAndStrictIdentifiers(t *testing.T) {
	conn, attrs := dbReadTargetFixture(t, "postgres", "frozen")
	target, err := resolveDBReadTarget(conn, attrs)
	require.NoError(t, err)
	binding := PublishedBinding{AttributeID: attrs[0].ID, ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: target}
	for _, mutate := range []func(*PublishedBinding){
		func(b *PublishedBinding) { b.ConnectionID = "other" },
		func(b *PublishedBinding) { b.TargetHash = connectionTargetHash(&Connection{}) },
		func(b *PublishedBinding) { b.DBReadTarget.Format++ },
		func(b *PublishedBinding) { b.DBReadTarget.Schema = "other" },
		func(b *PublishedBinding) { b.DBReadTarget.Table = "other" },
		func(b *PublishedBinding) { b.DBReadTarget.TargetHash = "bad" },
		func(b *PublishedBinding) { b.DBReadError = "table_missing" },
	} {
		copyBinding, copyTarget := binding, *target
		copyBinding.DBReadTarget = &copyTarget
		mutate(&copyBinding)
		require.Error(t, validateDBReadTargetContract(copyBinding, attrs[0]))
	}
	for _, name := range []string{"id", "A_09", "valid$", "订单号", "客户_编号", "é"} {
		require.True(t, dbReadIdentifier(name))
	}
	for _, name := range []string{"", "id ", "a-b", "a.b", "a b", "[id]", "id;", "a{b}", "a`b", `a"b`, "a\u200bb"} {
		require.False(t, dbReadIdentifier(name), name)
	}
}
