package ontology

import (
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// CSVImportRequest is the request body for CSV import.
type CSVImportRequest struct {
	DomainID  string `json:"domainId" binding:"required"`
	TableName string `json:"tableName,omitempty"` // Optional, auto-generated if empty
}

// CSVImportResponse is the response for CSV import.
type CSVImportResponse struct {
	ConnectionID string `json:"connectionId"`
	ObjectID     string `json:"objectId"`
	TableName    string `json:"tableName"`
	RowCount     int    `json:"rowCount"`
	ColumnCount  int    `json:"columnCount"`
}

// ImportCSV handles CSV file upload and import into DuckDB.
func (h *Handler) ImportCSV(c *gin.Context) {
	tenantID, _ := types.TenantIDFromContext(c.Request.Context())
	if tenantID == 0 {
		writeError(c, 400, gin.H{"error": "tenant ID required"})
		return
	}

	// Parse form data
	domainID := c.PostForm("domainId")
	if domainID == "" {
		writeError(c, 400, gin.H{"error": "domainId required"})
		return
	}

	// Get uploaded file
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		writeError(c, 400, gin.H{"error": "file upload required"})
		return
	}
	defer file.Close()

	// Read and parse CSV
	reader := csv.NewReader(file)
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true

	// Read header
	headers, err := reader.Read()
	if err != nil {
		writeError(c, 400, gin.H{"error": fmt.Sprintf("failed to read CSV header: %v", err)})
		return
	}

	// Read all rows
	var rows [][]string
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeError(c, 400, gin.H{"error": fmt.Sprintf("failed to read CSV row: %v", err)})
			return
		}
		rows = append(rows, record)
	}

	if len(rows) == 0 {
		writeError(c, 400, gin.H{"error": "CSV file is empty"})
		return
	}

	// Detect column types
	colTypes := detectColumnTypes(headers, rows)

	// Generate table name
	tableName := c.PostForm("tableName")
	if tableName == "" {
		tableName = fmt.Sprintf("csv_%s", uuid.New().String()[:8])
	}

	// Load into DuckDB
	duckdbPath := getDuckDBPath()
	db, err := sql.Open("duckdb", duckdbPath)
	if err != nil {
		writeError(c, 500, gin.H{"error": fmt.Sprintf("failed to open duckdb: %v", err)})
		return
	}
	defer db.Close()

	// Create table - use VARCHAR for all columns to avoid type conversion issues
	colDefs := make([]string, len(headers))
	for i, h := range headers {
		colDefs[i] = fmt.Sprintf("\"%s\" VARCHAR", sanitizeColumnName(h))
	}
	createSQL := fmt.Sprintf("CREATE TABLE IF NOT EXISTS \"%s\" (%s)", tableName, strings.Join(colDefs, ", "))
	if _, err := db.Exec(createSQL); err != nil {
		writeError(c, 500, gin.H{"error": fmt.Sprintf("failed to create table: %v", err)})
		return
	}

	// Insert data using db.Exec (simpler method)
	// Open log file for debugging
	logFile, _ := os.OpenFile("/tmp/csv_import_debug.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	defer logFile.Close()

	for i, row := range rows {
		// Build VALUES clause for this row
		valueStrs := make([]string, len(row))
		for j, v := range row {
			// Escape single quotes in string values
			escaped := strings.ReplaceAll(v, "'", "''")
			valueStrs[j] = fmt.Sprintf("'%s'", escaped)
		}
		insertSQL := fmt.Sprintf("INSERT INTO \"%s\" VALUES (%s)", tableName, strings.Join(valueStrs, ", "))

		logFile.WriteString(fmt.Sprintf("[%s] Executing: %s\n", time.Now().Format("15:04:05"), insertSQL))
		result, err := db.Exec(insertSQL)
		if err != nil {
			logFile.WriteString(fmt.Sprintf("[%s] ERROR on row %d: %v\n", time.Now().Format("15:04:05"), i+1, err))
			fmt.Printf("[CSV Import] ERROR on row %d: %v\n", i+1, err)
			logger.Errorf(c.Request.Context(), "[CSV Import] Failed to insert row %d: %v", i+1, err)
		} else {
			rowsAffected, _ := result.RowsAffected()
			logFile.WriteString(fmt.Sprintf("[%s] SUCCESS row %d, affected: %d\n", time.Now().Format("15:04:05"), i+1, rowsAffected))
			fmt.Printf("[CSV Import] SUCCESS row %d, affected: %d\n", i+1, rowsAffected)
		}
	}
	logFile.WriteString(fmt.Sprintf("[%s] All rows inserted for table %s\n", time.Now().Format("15:04:05"), tableName))
	logger.Infof(c.Request.Context(), "[CSV Import] All rows inserted")

	// Create connection
	connName := tableName
	conn := &Connection{
		ID:       uuid.New().String(),
		TenantID: tenantID,
		Name:     connName,
		Kind:     ConnKindDuckDB,
		Database: duckdbPath,
		Status:   "ok",
	}
	if err := h.engine.repo.CreateConnection(c.Request.Context(), conn); err != nil {
		writeError(c, 500, gin.H{"error": fmt.Sprintf("failed to create connection: %v", err)})
		return
	}

	// Create object
	obj := &Object{
		ID:          uuid.New().String(),
		TenantID:    tenantID,
		DomainID:    domainID,
		Name:        sanitizeObjectName(tableName),
		Description: fmt.Sprintf("CSV 导入表：%s", header.Filename),
		Status:      "published",
	}
	if err := h.engine.repo.CreateObject(c.Request.Context(), obj); err != nil {
		writeError(c, 500, gin.H{"error": fmt.Sprintf("failed to create object: %v", err)})
		return
	}

	// Create attributes. The inferred spelling is physical ("number"/"datetime");
	// ontology state and the published projection only accept canonical types.
	for i, colName := range headers {
		typeName := colTypes[i]
		if canonical, ok := CanonicalAttrType(typeName); ok {
			typeName = canonical
		} else {
			typeName = AttrString
		}
		attr := &Attribute{
			ID:       uuid.New().String(),
			TenantID: tenantID,
			ObjectID: obj.ID,
			Name:     colName,
			Type:     typeName,
			Required: false,
			Bind:     fmt.Sprintf("%s.%s.%s", connName, tableName, sanitizeColumnName(colName)),
		}
		if err := h.engine.repo.CreateAttribute(c.Request.Context(), attr); err != nil {
			logger.Warnf(c.Request.Context(), "[CSV Import] Failed to create attribute %s: %v", colName, err)
		}
	}

	c.JSON(200, CSVImportResponse{
		ConnectionID: conn.ID,
		ObjectID:     obj.ID,
		TableName:    tableName,
		RowCount:     len(rows),
		ColumnCount:  len(headers),
	})
}

func detectColumnTypes(headers []string, rows [][]string) []string {
	types := make([]string, len(headers))
	for i := range headers {
		types[i] = "string" // default
	}

	// Sample first 10 rows
	sampleSize := 10
	if len(rows) < sampleSize {
		sampleSize = len(rows)
	}

	for i := range headers {
		isNumber := true
		isDate := true
		for j := 0; j < sampleSize; j++ {
			if i >= len(rows[j]) {
				continue
			}
			v := strings.TrimSpace(rows[j][i])
			if v == "" {
				continue
			}
			// Try number
			var f float64
			if _, err := fmt.Sscanf(v, "%f", &f); err != nil {
				isNumber = false
			}
			// Try date
			if _, err := time.Parse("2006-01-02", v); err != nil {
				if _, err := time.Parse("2006-01-02 15:04:05", v); err != nil {
					isDate = false
				}
			}
		}
		if isNumber {
			types[i] = "number"
		} else if isDate {
			types[i] = "datetime"
		}
	}
	return types
}

func duckdbType(t string) string {
	switch t {
	case "number":
		return "DOUBLE"
	case "datetime":
		return "TIMESTAMP"
	default:
		return "VARCHAR"
	}
}

func sanitizeColumnName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\"", "")
	name = strings.ReplaceAll(name, "'", "")
	return name
}

func sanitizeObjectName(name string) string {
	// Convert snake_case to readable name
	name = strings.ReplaceAll(name, "_", " ")
	// Capitalize first letter
	if len(name) > 0 {
		name = strings.ToUpper(name[:1]) + name[1:]
	}
	return name
}

// GetDuckDBSchema returns the schema of a DuckDB table.
func GetDuckDBSchema(tableName string) ([]ColumnSchema, error) {
	duckdbPath := getDuckDBPath()
	db, err := sql.Open("duckdb", duckdbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	rows, err := db.Query(fmt.Sprintf("DESCRIBE \"%s\"", tableName))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var columns []ColumnSchema
	for rows.Next() {
		var col ColumnSchema
		if err := rows.Scan(&col.Name, &col.Type, &col.Null, &col.Key, &col.Default, &col.Extra); err != nil {
			return nil, err
		}
		columns = append(columns, col)
	}
	return columns, rows.Err()
}

// ColumnSchema represents a DuckDB column schema.
type ColumnSchema struct {
	Name    string
	Type    string
	Null    string
	Key     string
	Default sql.NullString
	Extra   string
}

// ListDuckDBTables returns all tables in the DuckDB database.
func ListDuckDBTables() ([]string, error) {
	duckdbPath := getDuckDBPath()
	if _, err := os.Stat(duckdbPath); os.IsNotExist(err) {
		return nil, nil
	}

	db, err := sql.Open("duckdb", duckdbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	rows, err := db.Query("SHOW TABLES")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tables []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			return nil, err
		}
		tables = append(tables, table)
	}
	return tables, rows.Err()
}

// Ensure data/duckdb directory exists

// getDuckDBPath returns the absolute path to the DuckDB database file.
func getDuckDBPath() string {
	// Try to get the project root directory
	if cwd, err := os.Getwd(); err == nil {
		// Check if we're in the project root
		if _, err := os.Stat(filepath.Join(cwd, "data", "duckdb")); err == nil {
			return filepath.Join(cwd, "data", "duckdb", "weknora.db")
		}
	}
	// Fallback to relative path
	return "data/duckdb/weknora.db"
}

func init() {
	os.MkdirAll(filepath.Dir("data/duckdb/weknora.db"), 0755)
}
