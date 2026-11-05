package ontology

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// A forbidden SPARQL keyword is caller input, not an engine outage. The handler
// must map it to 400 so the workbench can show "query invalid" rather than 500.
func TestPublishedSparqlRejectionIsCallerError(t *testing.T) {
	e, _, _ := publishedSparqlFixture(t)
	ctx := context.Background()
	for _, query := range []string{
		"SELECT * WHERE { SERVICE <http://example.org/sparql> { ?s ?p ?o } }",
		"DELETE WHERE { ?s ?p ?o }",
		"SELECT * WHERE { GRAPH <http://x> { ?s ?p ?o } }",
		"",
	} {
		_, err := e.DomainSparqlQuery(ctx, publishedTestTenant, "reader", "sales", query)
		require.ErrorIs(t, err, ErrInvalid, query)
	}
	// Access checks stay ahead of validation so an unauthorized caller cannot
	// probe whether a query would have been accepted.
	_, err := e.DomainSparqlQuery(ctx, publishedTestTenant, "stranger", "sales", "SELECT ?s WHERE { ?s ?p ?o }")
	require.ErrorIs(t, err, ErrForbidden)
}
