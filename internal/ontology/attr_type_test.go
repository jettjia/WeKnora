package ontology

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The published projection renders only canonical attribute types; physical
// spellings written by CSV import and connection sampling degraded the whole
// release ("不支持的发布属性类型 number"), so the contract lives in one place.
func TestCanonicalAttrTypeAcceptsPhysicalSpellings(t *testing.T) {
	cases := map[string]string{
		"string": AttrString, "text": AttrString, "varchar": AttrString, "json": AttrString,
		"enum": AttrEnum,
		"number": AttrDecimal, "decimal": AttrDecimal, "double": AttrDecimal,
		"float": AttrDecimal, "numeric": AttrDecimal, "money": AttrDecimal,
		"integer": AttrInteger, "int": AttrInteger, "bigint": AttrInteger, "serial": AttrInteger,
		"date": AttrDate, "datetime": AttrDate, "timestamp": AttrDate, "time": AttrDate,
		"boolean": AttrBoolean, "bool": AttrBoolean,
	}
	for in, want := range cases {
		got, ok := CanonicalAttrType(in)
		require.True(t, ok, "input %q must be accepted", in)
		require.Equal(t, want, got, "input %q", in)
	}
	// Case and surrounding space are physical noise, not a different type.
	got, ok := CanonicalAttrType("  NUMBER  ")
	require.True(t, ok)
	require.Equal(t, AttrDecimal, got)
}

func TestCanonicalAttrTypeRejectsUnknown(t *testing.T) {
	for _, in := range []string{"", "   ", "objectRef", "array", "blob", "nonsense"} {
		if _, ok := CanonicalAttrType(in); ok {
			t.Fatalf("input %q must be rejected", in)
		}
	}
}

// Every canonical type must render a legal xsd datatype for the projection;
// accepting a spelling upstream but failing to render it here would recreate
// the original defect one layer down.
func TestPublishedDatatypeRendersEveryAcceptedType(t *testing.T) {
	for in := range map[string]string{
		"string": "", "enum": "", "decimal": "", "number": "",
		"integer": "", "date": "", "datetime": "", "boolean": "",
	} {
		dt, err := publishedDatatype(in)
		require.NoError(t, err, "type %q must render", in)
		require.NotEmpty(t, dt, "type %q produced an empty datatype", in)
	}
	if _, err := publishedDatatype("objectRef"); err == nil {
		t.Fatal("unknown types must still fail closed")
	}
	// An unset type in an already-published immutable snapshot renders as string
	// instead of degrading the entire projection.
	dt, err := publishedDatatype("")
	require.NoError(t, err)
	require.Equal(t, xsdFor(AttrString), dt)
	dt, err = publishedDatatype("   ")
	require.NoError(t, err)
	require.Equal(t, xsdFor(AttrString), dt)
}

// Canonicalization happens at the write boundary so unrenderable values never
// reach ontology state again.
func TestCanonicalizeAttributeTypeAtWriteBoundary(t *testing.T) {
	a := &Attribute{Type: "number"}
	require.NoError(t, canonicalizeAttributeType(a))
	require.Equal(t, AttrDecimal, a.Type)

	empty := &Attribute{Type: "  "}
	require.NoError(t, canonicalizeAttributeType(empty))
	require.Equal(t, AttrString, empty.Type)

	bad := &Attribute{Type: "objectRef"}
	err := canonicalizeAttributeType(bad)
	require.Error(t, err)
	require.Equal(t, "objectRef", bad.Type, "a rejected type must not be rewritten")
	require.Error(t, canonicalizeAttributeType(nil), "a nil attribute is a caller error")
}