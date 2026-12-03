package ontology

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/Tencent/WeKnora/internal/cubemodel"
)

const dbReadTargetFormat = 1

// DBReadTarget pins one explicitly qualified read target, without credentials.
// TargetHash binds the pair to the stable connection ID and endpoint digest.
type DBReadTarget struct {
	Format     int    `json:"format"`
	Schema     string `json:"schema"`
	Table      string `json:"table"`
	TargetHash string `json:"targetHash"`
}

// Reject unknown, missing and null contract fields rather than treating a
// malformed new capability as a legacy snapshot with no capability.
func (target *DBReadTarget) UnmarshalJSON(raw []byte) error {
	type plain DBReadTarget
	fields, err := dbReadContractFields(raw, "format", "schema", "table", "targetHash")
	if err != nil || len(fields) != 4 {
		return dbReadError("db_read_target_invalid")
	}
	for _, key := range []string{"format", "schema", "table", "targetHash"} {
		value, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return dbReadError("db_read_target_invalid")
		}
	}
	var decoded plain
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&decoded) != nil {
		return dbReadError("db_read_target_invalid")
	}
	*target = DBReadTarget(decoded)
	return nil
}

// Contracts require exact JSON keys and reject duplicate keys, including keys
// that encoding/json would otherwise accept case-insensitively or overwrite.
func dbReadContractFields(raw []byte, allowed ...string) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	open, err := decoder.Token()
	if err != nil || open != json.Delim('{') {
		return nil, dbReadError("db_read_target_invalid")
	}
	allow := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		allow[key] = true
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, dbReadError("db_read_target_invalid")
		}
		key, ok := token.(string)
		if !ok || !allow[key] || fields[key] != nil {
			return nil, dbReadError("db_read_target_invalid")
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return nil, dbReadError("db_read_target_invalid")
		}
		fields[key] = value
	}
	close, err := decoder.Token()
	if err != nil || close != json.Delim('}') {
		return nil, dbReadError("db_read_target_invalid")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, dbReadError("db_read_target_invalid")
	}
	return fields, nil
}

type dbReadTargetError struct{ code string }

func (err *dbReadTargetError) Error() string { return err.code }
func (err *dbReadTargetError) Unwrap() error { return ErrInvalid }
func dbReadError(code string) error          { return &dbReadTargetError{code: code} }

// dbReadErrorCode returns only stable, credential-free codes, never raw errors.
func dbReadErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var targetErr *dbReadTargetError
	if errors.As(err, &targetErr) {
		return targetErr.code
	}
	return "db_read_target_invalid"
}

func validDBReadErrorCode(code string) bool {
	switch code {
	case "binding_invalid", "binding_missing", "multi_table_binding", "source_executor_unsupported",
		"connection_target_changed", "structure_missing", "table_missing", "table_ambiguous",
		"table_namespace_unconfirmed", "table_namespace_mismatch", "column_missing", "column_ambiguous",
		"db_read_target_missing", "db_read_target_invalid":
		return true
	}
	return false
}

// dbReadIdentifier must accept exactly what the Cube generator accepts, so one
// business model can bind either executor. The shared rule rejects every
// SQL-quoting and Cube f-string metacharacter while allowing Unicode names.
func dbReadIdentifier(value string) bool {
	return cubemodel.ValidPhysicalIdentifierChars(value)
}

func dbReadTargetHash(connectionID, endpointHash string, target *DBReadTarget) string {
	raw, _ := json.Marshal([]any{target.Format, connectionID, endpointHash, target.Schema, target.Table})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func dbReadConnection(conn *Connection) error {
	if conn == nil || conn.ID == "" || conn.Kind != ConnKindDB {
		return dbReadError("source_executor_unsupported")
	}
	switch conn.DBType {
	case "postgres", "sqlserver", "oracle", "mysql", "mariadb", "tidb", "oceanbase", "doris", "clickhouse":
		return nil
	default:
		return dbReadError("source_executor_unsupported")
	}
}

// All bound attributes must describe one object, connection name and bare table.
// Unbound conceptual attributes do not contribute executable columns.
func dbReadAttributeParts(attrs []Attribute) (string, string, []string, error) {
	name, table, objectID := "", "", ""
	columns := []string{}
	for _, attr := range attrs {
		if attr.Bind == "" {
			continue
		}
		parts := strings.Split(attr.Bind, ".")
		if len(attr.Bind) > 255 || len(parts) != 3 || parts[0] == "" || strings.TrimSpace(parts[0]) != parts[0] || !dbReadIdentifier(parts[1]) || !dbReadIdentifier(parts[2]) {
			return "", "", nil, dbReadError("binding_invalid")
		}
		if len(columns) > 0 && (name != parts[0] || table != parts[1] || objectID != attr.ObjectID) {
			return "", "", nil, dbReadError("multi_table_binding")
		}
		name, table, objectID = parts[0], parts[1], attr.ObjectID
		columns = append(columns, parts[2])
	}
	if len(columns) == 0 {
		return "", "", nil, dbReadError("binding_missing")
	}
	return name, table, columns, nil
}

func dbReadStructure(conn *Connection) ([]SnapshotTable, error) {
	var tables []SnapshotTable
	if json.Unmarshal(conn.StructureSnapshot, &tables) != nil || len(tables) == 0 {
		return nil, dbReadError("structure_missing")
	}
	return tables, nil
}

func dbReadTableEvidence(conn *Connection, table *SnapshotTable, columns []string) error {
	if table.Schema == "" {
		return dbReadError("table_namespace_unconfirmed")
	}
	if !dbReadIdentifier(table.Schema) || !dbReadIdentifier(table.Name) {
		return dbReadError("binding_invalid")
	}
	switch conn.DBType {
	case "mysql", "mariadb", "tidb", "oceanbase", "doris", "clickhouse":
		if conn.Database == "" {
			return dbReadError("table_namespace_unconfirmed")
		}
		if !dbReadIdentifier(conn.Database) || table.Schema != conn.Database {
			return dbReadError("table_namespace_mismatch")
		}
	}
	if len(table.Columns) == 0 {
		return dbReadError("structure_missing")
	}
	counts := map[string]int{}
	for _, col := range table.Columns {
		counts[col.Name]++
	}
	for _, column := range columns {
		if counts[column] == 0 {
			return dbReadError("column_missing")
		}
		if counts[column] != 1 {
			return dbReadError("column_ambiguous")
		}
	}
	return nil
}

// resolveDBReadTarget uses stored metadata only. A new capture requires a unique
// bare table, and never guesses public/dbo or substitutes the database as schema.
func resolveDBReadTarget(conn *Connection, attrs []Attribute) (*DBReadTarget, error) {
	if err := dbReadConnection(conn); err != nil {
		return nil, err
	}
	name, table, columns, err := dbReadAttributeParts(attrs)
	if err != nil {
		return nil, err
	}
	if name != conn.Name {
		return nil, dbReadError("binding_invalid")
	}
	tables, err := dbReadStructure(conn)
	if err != nil {
		return nil, err
	}
	var match *SnapshotTable
	for i := range tables {
		if tables[i].Name != table {
			continue
		}
		if match != nil {
			return nil, dbReadError("table_ambiguous")
		}
		match = &tables[i]
	}
	if match == nil {
		return nil, dbReadError("table_missing")
	}
	if err := dbReadTableEvidence(conn, match, columns); err != nil {
		return nil, err
	}
	target := &DBReadTarget{Format: dbReadTargetFormat, Schema: match.Schema, Table: match.Name}
	target.TargetHash = dbReadTargetHash(conn.ID, connectionTargetHash(conn), target)
	return target, nil
}

// validateDBReadTarget validates only the frozen pair. New same-name tables in
// other schemas cannot redirect or unnecessarily invalidate a published target.
func validateDBReadTarget(conn *Connection, target *DBReadTarget, attrs []Attribute) (*SnapshotTable, error) {
	if err := dbReadConnection(conn); err != nil {
		return nil, err
	}
	_, table, columns, err := dbReadAttributeParts(attrs)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, dbReadError("db_read_target_missing")
	}
	if target.Format != dbReadTargetFormat || !dbReadIdentifier(target.Schema) || !dbReadIdentifier(target.Table) || target.Table != table {
		return nil, dbReadError("db_read_target_invalid")
	}
	if target.TargetHash != dbReadTargetHash(conn.ID, connectionTargetHash(conn), target) {
		return nil, dbReadError("connection_target_changed")
	}
	tables, err := dbReadStructure(conn)
	if err != nil {
		return nil, err
	}
	var match *SnapshotTable
	for i := range tables {
		if tables[i].Schema != target.Schema || tables[i].Name != target.Table {
			continue
		}
		if match != nil {
			return nil, dbReadError("table_ambiguous")
		}
		match = &tables[i]
	}
	if match == nil {
		return nil, dbReadError("table_missing")
	}
	if err := dbReadTableEvidence(conn, match, columns); err != nil {
		return nil, err
	}
	return match, nil
}

// validateDBReadTargetContract is deliberately independent of current workspace
// connections, structure and defaults, so historical decoding is reproducible.
func validateDBReadTargetContract(binding PublishedBinding, attr Attribute) error {
	target := binding.DBReadTarget
	if target == nil {
		return dbReadError("db_read_target_missing")
	}
	name, table, _, err := dbReadAttributeParts([]Attribute{attr})
	if err != nil {
		return err
	}
	digest, hashErr := hex.DecodeString(binding.TargetHash)
	if binding.Error != "" || binding.DBReadError != "" || binding.AttributeID != attr.ID || binding.ConnectionID == "" || binding.ConnectionName != name || hashErr != nil || len(digest) != sha256.Size || target.Format != dbReadTargetFormat || !dbReadIdentifier(target.Schema) || !dbReadIdentifier(target.Table) || target.Table != table || target.TargetHash != dbReadTargetHash(binding.ConnectionID, binding.TargetHash, target) {
		return dbReadError("db_read_target_invalid")
	}
	return nil
}
