//go:build disposable_db

package disposablecube

import (
	"context"
	"database/sql"
	"encoding/json"
	mysql "github.com/go-sql-driver/mysql"
	"math/big"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"gopkg.in/yaml.v3"
)

// This gate proves the real pinned driver/model/policy behavior. It deliberately
// does not claim to exercise ontology publication/admission: a separate ontology
// bridge must feed the production policy generator's exact bytes to Start.
func TestDisposableCubeMySQLAcceptance(t *testing.T) {
	artifact, err := cubemodel.Build(syntheticSource())
	if err != nil {
		t.Fatal(err)
	}
	files := explicitTestPolicies(t, artifact)
	fixture := Start(t, files)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	db, err := fixture.Admin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range syntheticStatements {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal("synthetic schema/data setup failed (driver details withheld)")
		}
	}
	// Prove the Cube account cannot write before accepting any query evidence.
	if err = fixture.verifyResource(ctx, fixture.mysql, true); err != nil {
		t.Fatal(err)
	}
	cfg := mysql.NewConfig()
	cfg.User = "cube_reader"
	cfg.Passwd = fixture.readerPassword
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(fixture.mysql.hostPort))
	cfg.DBName = "acceptance"
	cfg.Timeout = 2 * time.Second
	reader, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal("reader open failed")
	}
	if _, err := reader.ExecContext(ctx, "INSERT INTO Customer(id,org,name) VALUES(99,'orgA','forbidden')"); err == nil {
		_ = reader.Close()
		t.Fatal("Cube reader account unexpectedly writable")
	}
	_ = reader.Close()
	if err = fixture.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	client, err := fixture.Client(ctx)
	if err != nil {
		t.Fatal(err)
	}
	member := func(object, id string, measure bool) string {
		for _, m := range artifact.Manifest.Models {
			if m.ObjectID != object {
				continue
			}
			list := m.Dimensions
			if measure {
				list = m.Measures
			}
			for _, v := range list {
				if v.ID == id {
					return v.Member
				}
			}
		}
		t.Fatalf("unknown fixture member %s/%s", object, id)
		return ""
	}
	ordersTotal := member("orders", "total", true)
	ordersCount := member("orders", "count", true)
	linesTotal := member("lines", "total", true)
	receiptsTotal := member("receipts", "total", true)
	identity := func(org string) context.Context {
		return cubeclient.WithSecurityContext(ctx, cubeclient.SecurityContext{Sub: "acceptance-" + org, TenantID: 42, Groups: []string{"ontology_reader_" + org}, ModelVersionID: "synthetic-version", ArtifactID: artifact.ID, PolicyRevision: "synthetic-policy", BindingRevision: "synthetic-binding", EffectiveHash: "synthetic-effective"})
	}
	t.Run("aggregation_and_fanout", func(t *testing.T) {
		result, err := client.GovernedLoad(identity("orgA"), cubeclient.GovernedQuery{Measures: []string{ordersTotal, ordersCount, linesTotal, receiptsTotal}})
		if err != nil {
			diagnoseSyntheticQuery(t, fixture, identity("orgA"), ordersTotal)
			t.Fatalf("real Cube aggregate/fanout failed: %v", err)
		}
		if len(result.Data) != 1 {
			t.Fatalf("aggregate rows=%d", len(result.Data))
		}
		for _, m := range []string{ordersTotal, linesTotal, receiptsTotal} {
			assertDecimal(t, result.Data[0][m], "30.30")
		}
		assertDecimal(t, result.Data[0][ordersCount], "2")
	})
	t.Run("orgB_RLS", func(t *testing.T) {
		result, err := client.GovernedLoad(identity("orgB"), cubeclient.GovernedQuery{Measures: []string{ordersTotal, ordersCount}})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Data) != 1 {
			t.Fatal("wrong orgB result")
		}
		assertDecimal(t, result.Data[0][ordersTotal], "900.99")
		assertDecimal(t, result.Data[0][ordersCount], "1")
	})
	t.Run("ungrouped_duplicate_decimal_rows", func(t *testing.T) {
		id := member("lines", "id", false)
		amount := member("lines", "amount", false)
		org := member("lines", "org", false)
		result, err := client.GovernedLoad(identity("orgA"), cubeclient.GovernedQuery{Dimensions: []string{id, amount, org}, Ungrouped: true, Order: []cubeclient.GovernedOrder{{Member: id, Direction: "asc"}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Data) != 3 {
			t.Fatalf("ungrouped rows=%d; duplicate values must survive", len(result.Data))
		}
		for i, want := range []string{"5.05", "5.05", "20.20"} {
			assertDecimal(t, result.Data[i][amount], want)
			if result.Data[i][org] != "orgA" {
				t.Fatal("cross-org row leaked")
			}
		}
	})
	t.Run("denied_group", func(t *testing.T) {
		result, err := client.GovernedLoad(identity("no_grant"), cubeclient.GovernedQuery{Measures: []string{ordersTotal}})
		if err == nil && len(result.Data) > 0 {
			t.Fatal("ungranted group obtained rows")
		}
	})
	if !t.Failed() {
		t.Log("real Cube 1.8.18 + MySQL 8.4.6: aggregation, fanout, decimal duplicates, ungrouped and org RLS accepted")
	}
}
func assertDecimal(t *testing.T, value any, want string) {
	t.Helper()
	var text string
	switch v := value.(type) {
	case json.Number:
		text = v.String()
	case string:
		text = v
	default:
		t.Fatalf("numeric value has unexpected type %T", value)
	}
	actual, ok := new(big.Rat).SetString(text)
	expected, _ := new(big.Rat).SetString(want)
	if !ok || actual.Cmp(expected) != 0 {
		t.Fatalf("decimal %q != %q", text, want)
	}
}
func syntheticSource() cubemodel.SourceSpec {
	attr := func(id, kind string) cubemodel.AttributeSpec {
		return cubemodel.AttributeSpec{ID: id, Column: id, Type: kind}
	}
	object := func(id, table string, attrs []cubemodel.AttributeSpec) cubemodel.ObjectSpec {
		return cubemodel.ObjectSpec{ID: id, Name: table, DatasourceID: "synthetic", Table: table, Dialect: "mysql", Attributes: attrs, PrimaryKeyIDs: []string{"id"}}
	}
	customer := object("customers", "Customer", []cubemodel.AttributeSpec{attr("id", "number"), attr("org", "string"), attr("name", "string")})
	orders := object("orders", "Order", []cubemodel.AttributeSpec{attr("id", "number"), attr("org", "string"), attr("customer_id", "number"), attr("amount", "number")})
	lines := object("lines", "OrderLine", []cubemodel.AttributeSpec{attr("id", "number"), attr("org", "string"), attr("order_id", "number"), attr("amount", "number")})
	receipts := object("receipts", "Receipt", []cubemodel.AttributeSpec{attr("id", "number"), attr("org", "string"), attr("order_id", "number"), attr("amount", "number")})
	orders.Joins = []cubemodel.JoinSpec{{ID: "customer", ToObjectID: "customers", FromAttributeID: "customer_id", ToAttributeID: "id", Relationship: "many_to_one"}, {ID: "lines", ToObjectID: "lines", FromAttributeID: "id", ToAttributeID: "order_id", Relationship: "one_to_many"}, {ID: "receipts", ToObjectID: "receipts", FromAttributeID: "id", ToAttributeID: "order_id", Relationship: "one_to_many"}}
	for _, o := range []*cubemodel.ObjectSpec{&orders, &lines, &receipts} {
		o.Metrics = []cubemodel.MetricSpec{{ID: "total", Type: "sum", AttributeID: "amount"}, {ID: "count", Type: "count"}}
	}
	return cubemodel.SourceSpec{TenantID: 42, Datasources: []cubemodel.DatasourceSpec{{ID: "synthetic", TargetHash: strings.Repeat("a", 64)}}, Objects: []cubemodel.ObjectSpec{customer, orders, lines, receipts}}
}
func explicitTestPolicies(t *testing.T, a *cubemodel.Artifact) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	for _, m := range a.Manifest.Models {
		var doc map[string]any
		if yaml.Unmarshal(a.Files[m.File], &doc) != nil {
			t.Fatal("base model decode")
		}
		cube := doc["cubes"].([]any)[0].(map[string]any)
		cube["public"] = true
		includes := []string{}
		orgMember := ""
		for _, list := range []string{"dimensions", "measures"} {
			if members, ok := cube[list].([]any); ok {
				for _, raw := range members {
					member := raw.(map[string]any)
					member["public"] = true
					includes = append(includes, member["name"].(string))
				}
			}
		}
		for _, d := range m.Dimensions {
			if d.ID == "org" {
				orgMember = d.Name
			}
		}
		policies := []any{}
		for _, org := range []string{"orgA", "orgB"} {
			policies = append(policies, map[string]any{"group": "ontology_reader_" + org, "member_level": map[string]any{"includes": includes}, "row_level": map[string]any{"filters": []any{map[string]any{"member": orgMember, "operator": "equals", "values": []string{org}}}}})
		}
		cube["access_policy"] = policies
		content, err := yaml.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		files[m.File] = content
	}
	return files
}

var syntheticStatements = []string{
	"CREATE TABLE Customer(id BIGINT PRIMARY KEY,org VARCHAR(16) NOT NULL,name VARCHAR(64) NOT NULL)",
	"CREATE TABLE `Order`(id BIGINT PRIMARY KEY,org VARCHAR(16) NOT NULL,customer_id BIGINT NOT NULL,amount DECIMAL(18,2) NOT NULL)",
	"CREATE TABLE OrderLine(id BIGINT PRIMARY KEY,org VARCHAR(16) NOT NULL,order_id BIGINT NOT NULL,amount DECIMAL(18,2) NOT NULL)",
	"CREATE TABLE Receipt(id BIGINT PRIMARY KEY,org VARCHAR(16) NOT NULL,order_id BIGINT NOT NULL,amount DECIMAL(18,2) NOT NULL)",
	"INSERT INTO Customer VALUES(1,'orgA','Duplicate'),(2,'orgB','Duplicate')",
	"INSERT INTO `Order` VALUES(1,'orgA',1,10.10),(2,'orgA',1,20.20),(3,'orgB',2,900.99)",
	"INSERT INTO OrderLine VALUES(11,'orgA',1,5.05),(12,'orgA',1,5.05),(21,'orgA',2,20.20),(31,'orgB',3,900.99)",
	"INSERT INTO Receipt VALUES(101,'orgA',1,4.00),(102,'orgA',1,6.10),(201,'orgA',2,20.20),(301,'orgB',3,900.99)",
}
