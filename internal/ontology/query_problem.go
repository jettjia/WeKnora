package ontology

import (
	"errors"
)

// Query problem classes. They partition query rejections by who can fix them
// and how a caller should react:
//   - shape          the request is malformed on its own terms (fields, budget,
//                    types); reshaping the request fixes it
//   - masked_field   a masked member was used where its hidden order/grouping
//                    would leak; the field itself is caller-visible
//   - not_in_policy  a member the caller can see is outside its own read policy
//   - invalid_member a referenced ID is not in the caller's readable material
//                    (unknown, foreign object or unauthorized — indistinguishable by design)
//   - authorization  object-level authority; opaque by design, no existence oracle
//   - channel        the object's read channel cannot serve the request
//   - mapping        the publication's Cube mapping cannot serve the request;
//                    an author must fix and republish
//   - upstream       platform or source fault, not the caller's request
const (
	ProblemShape         = "shape"
	ProblemMaskedField   = "masked_field"
	ProblemNotInPolicy   = "not_in_policy"
	ProblemInvalidMember = "invalid_member"
	ProblemAuthorization = "authorization"
	ProblemChannel       = "channel"
	ProblemMapping       = "mapping"
	ProblemUpstream      = "upstream"
)

// QueryProblem is a structured, caller-correctable query rejection. The message
// stays the single human-readable text; Class/Code/Remedy travel with it so a
// model can act on the failure instead of trial-and-error, and Terminal tells
// it to stop retrying and explain the boundary to the user.
//
// The oracle rule that governs what may be named here is unchanged: a problem
// may name a field or object only when the caller already sees it in its own
// readable material or kg_catalog. Scope/authorization problems stay opaque —
// identical message whether the ID does not exist or the caller lacks grants.
type QueryProblem struct {
	Class    string   `json:"error_class"`
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Remedy   []string `json:"remedy,omitempty"`
	Terminal bool     `json:"terminal,omitempty"`
	// Field names the member at issue, and is only filled when that member is
	// already visible to this caller (its own material or the catalog).
	Field string `json:"field,omitempty"`
}

func (p *QueryProblem) Error() string { return p.Message }

// problemError carries a QueryProblem while preserving the legacy error text
// ("ontology: invalid input: <message>") and both error behaviours the HTTP
// and tool layers rely on: errors.Is(err, ErrInvalid) → 400 mapping, and
// errors.As(err, **QueryProblem) → structured extraction.
type problemError struct{ p *QueryProblem }

func (e *problemError) Error() string { return ErrInvalid.Error() + ": " + e.p.Message }
func (e *problemError) Is(target error) bool {
	return target == ErrInvalid || target == error(e.p)
}
func (e *problemError) As(target any) bool {
	if p, ok := target.(**QueryProblem); ok {
		*p = e.p
		return true
	}
	return false
}
func (e *problemError) Unwrap() error { return e.p }

// problem wraps a QueryProblem as a validation error so HTTP mapping (ErrInvalid
// → 400) and structured extraction both keep working.
func problem(p *QueryProblem) error {
	if p == nil {
		return ErrInvalid
	}
	return &problemError{p: p}
}

// ProblemOf extracts the structured problem carried by err, if any.
func ProblemOf(err error) (*QueryProblem, bool) {
	var p *QueryProblem
	if errors.As(err, &p) && p != nil {
		return p, true
	}
	return nil, false
}
