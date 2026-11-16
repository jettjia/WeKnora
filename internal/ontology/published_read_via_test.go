package ontology

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// Discovery used to tell an agent that an object existed but not how its rows// could be read. Every non-Cube object looked the same, so the only way to learn
// whether to call kg_query or kg_query_sql was to fail first. readVia is the
// coarse channel label that closes that gap without exposing a physical binding.
func TestCatalogAndSearchExposeReadVia(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	conn := &Connection{ID: "conn-api", Name: "source", Kind: ConnKindAPI}
	st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: conn.ID, ConnectionName: conn.Name,
		ConnectionKind: ConnKindAPI, TargetHash: connectionTargetHash(conn)}}
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	detail := view.catalogObjectDetail(st.Objects[0], nil)
	require.Equal(t, ReadViaAPI, detail.ReadVia)

	hit := view.searchHit(publishedSearchElement{id: "order", kind: "对象", domainID: "sales", name: "订单", objectID: "order"})
	require.Equal(t, ReadViaAPI, hit.ReadVia, "kg_search must carry the same channel as kg_catalog")

	attributeHit := view.searchHit(publishedSearchElement{id: "title", kind: "属性", domainID: "sales", name: "订单.标题", objectID: "order"})
	require.Equal(t, ReadViaAPI, attributeHit.ReadVia)
}

func TestObjectReadViaClassifiesChannels(t *testing.T) {
	bound := []Attribute{
		{ID: "a", ObjectID: "o", Bind: "source.records.one"},
		{ID: "b", ObjectID: "o", Bind: "source.records.two"},
	}
	for _, tc := range []struct {
		name       string
		attributes []Attribute
		bindings   map[string]PublishedBinding
		cube       bool
		want       string
	}{
		{name: "cube wins", attributes: bound[:1], bindings: map[string]PublishedBinding{"a": {AttributeID: "a", ConnectionKind: ConnKindDB}}, cube: true, want: ReadViaCube},
		{name: "db", attributes: bound[:1], bindings: map[string]PublishedBinding{"a": {AttributeID: "a", ConnectionKind: ConnKindDB}}, want: ReadViaDB},
		{name: "api", attributes: bound[:1], bindings: map[string]PublishedBinding{"a": {AttributeID: "a", ConnectionKind: ConnKindAPI}}, want: ReadViaAPI},
		{name: "kb", attributes: bound[:1], bindings: map[string]PublishedBinding{"a": {AttributeID: "a", ConnectionKind: ConnKindKB}}, want: ReadViaKB},
		{name: "duckdb", attributes: bound[:1], bindings: map[string]PublishedBinding{"a": {AttributeID: "a", ConnectionKind: ConnKindDuckDB}}, want: ReadViaDuckDB},
		{name: "file", attributes: bound[:1], bindings: map[string]PublishedBinding{"a": {AttributeID: "a", ConnectionKind: ConnKindFile}}, want: ReadViaFile},
		{name: "no bind", attributes: []Attribute{{ID: "a", ObjectID: "o"}}, bindings: map[string]PublishedBinding{}, want: ReadViaNone},
		{name: "missing binding", attributes: bound[:1], bindings: map[string]PublishedBinding{}, want: ReadViaNone},
		{name: "binding error", attributes: bound[:1], bindings: map[string]PublishedBinding{"a": {AttributeID: "a", Error: "连接不存在", ConnectionKind: ConnKindDB}}, want: ReadViaNone},
		{name: "mixed", attributes: bound, bindings: map[string]PublishedBinding{
			"a": {AttributeID: "a", ConnectionKind: ConnKindDB},
			"b": {AttributeID: "b", ConnectionKind: ConnKindAPI},
		}, want: ReadViaMixed},
		{name: "old snapshot without kind", attributes: bound[:1], bindings: map[string]PublishedBinding{"a": {AttributeID: "a"}}, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := &PublishedReadView{
				attributes: map[string][]Attribute{"o": tc.attributes},
				bindings:   tc.bindings,
				cubeMapped: map[string]bool{"o": tc.cube},
			}
			require.Equal(t, tc.want, view.objectReadVia("o"))
		})
	}
}

// The channel has to be frozen at publish time: a read view cannot consult live
// connection rows, and a publication must keep its meaning after a connection is
// renamed or replaced.
func TestPublishedSnapshotFreezesConnectionKind(t *testing.T) {
	_, r, st := publishedTestEngine(t)
	conn := &Connection{ID: newID(), TenantID: publishedTestTenant, Name: "source", Kind: ConnKindAPI, Status: ConnUnverified}
	require.NoError(t, r.CreateConnection(context.Background(), conn))
	st.Bindings = nil

	require.NoError(t, r.extendPublishedSnapshot(context.Background(), publishedTestTenant, st))
	require.Len(t, st.Bindings, 1)
	require.Equal(t, ConnKindAPI, st.Bindings[0].ConnectionKind,
		"the published binding must carry the connection kind so discovery can name the read channel")
}
