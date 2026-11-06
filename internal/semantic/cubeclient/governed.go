package cubeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// GovernedMaxRows is both the default query limit and the maximum result size.
	GovernedMaxRows = 100
	// GovernedMaxOffset bounds pagination independently of the row limit.
	GovernedMaxOffset = 10000
	// GovernedMaxResponseBytes caps the entire upstream response body.
	GovernedMaxResponseBytes = 2 << 20
	governedMaxMembers       = 32
	governedMaxValues        = 100
	governedMaxValueBytes    = 1024
	governedMaxRequestBytes  = 64 << 10
	governedMaxPolls         = 3
	governedPollDelay        = 50 * time.Millisecond
)

// GovernedQuery is the deliberately restricted load-only Cube query surface.
// Member names must be generated identifiers of the form Cube.member. No SQL,
// expressions, segments, recursive filters, or arbitrary query keys are accepted.
// Limit zero defaults to GovernedMaxRows; Offset must be 0..GovernedMaxOffset.
// Callers remain responsible for authorizing members against the pinned artifact;
// syntactic validation here is not an authorization policy.
type GovernedQuery struct {
	Measures       []string                `json:"measures,omitempty"`
	Dimensions     []string                `json:"dimensions,omitempty"`
	Filters        []GovernedFilter        `json:"filters,omitempty"`
	Order          []GovernedOrder         `json:"order,omitempty"`
	TimeDimensions []GovernedTimeDimension `json:"timeDimensions,omitempty"`
	Ungrouped      bool                    `json:"ungrouped,omitempty"`
	Limit          int                     `json:"limit,omitempty"`
	Offset         int                     `json:"offset,omitempty"`
}

// GovernedFilter is a single member predicate. Values are bounded strings;
// set/notSet take no values, comparisons take one, inDateRange takes two, and
// equals/notEquals/contains take one to 100 values.
type GovernedFilter struct {
	Member   string   `json:"member"`
	Operator string   `json:"operator"`
	Values   []string `json:"values,omitempty"`
}

// GovernedOrder specifies a selected member and an asc/desc direction.
// The slice order is preserved when encoded as Cube's ordered pairs.
type GovernedOrder struct {
	Member    string `json:"member"`
	Direction string `json:"direction"`
}

// GovernedTimeDimension accepts explicit YYYY-MM-DD or RFC3339 date bounds,
// not relative natural-language date expressions. Granularity may be omitted.
type GovernedTimeDimension struct {
	Dimension   string   `json:"dimension"`
	Granularity string   `json:"granularity,omitempty"`
	DateRange   []string `json:"dateRange,omitempty"`
}

// GovernedLoadResponse exposes rows only, never upstream errors, SQL, annotation,
// or unverified metadata. Numeric cell values are json.Number, not float64.
type GovernedLoadResponse struct {
	Data []map[string]interface{} `json:"data"`
}

var governedMember = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}\.[A-Za-z_][A-Za-z0-9_]{0,127}$`)

func invalidGovernedQuery() error { return errors.New("invalid governed cube query") }

func validDateRange(values []string) bool {
	if len(values) != 2 {
		return false
	}
	var bounds [2]time.Time
	for i, v := range values {
		parsed, err := time.Parse("2006-01-02", v)
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, v)
		}
		if err != nil {
			return false
		}
		bounds[i] = parsed
	}
	return !bounds[1].Before(bounds[0])
}

func (q GovernedQuery) requestBody() ([]byte, int, error) {
	if q.Limit == 0 {
		q.Limit = GovernedMaxRows
	}
	if q.Limit < 1 || q.Limit > GovernedMaxRows || q.Offset < 0 || q.Offset > GovernedMaxOffset ||
		len(q.Measures)+len(q.Dimensions)+len(q.TimeDimensions) == 0 ||
		len(q.Measures)+len(q.Dimensions)+len(q.TimeDimensions) > governedMaxMembers ||
		len(q.Filters) > governedMaxMembers || len(q.Order) > governedMaxMembers {
		return nil, 0, invalidGovernedQuery()
	}
	selected := make(map[string]bool)
	for _, members := range [][]string{q.Measures, q.Dimensions} {
		for _, member := range members {
			if !governedMember.MatchString(member) || selected[member] {
				return nil, 0, invalidGovernedQuery()
			}
			selected[member] = true
		}
	}
	timeMembers := make(map[string]bool)
	for _, dimension := range q.TimeDimensions {
		if !governedMember.MatchString(dimension.Dimension) || timeMembers[dimension.Dimension] {
			return nil, 0, invalidGovernedQuery()
		}
		timeMembers[dimension.Dimension] = true
		selected[dimension.Dimension] = true
		switch dimension.Granularity {
		case "", "second", "minute", "hour", "day", "week", "month", "quarter", "year":
		default:
			return nil, 0, invalidGovernedQuery()
		}
		if len(dimension.DateRange) != 0 && !validDateRange(dimension.DateRange) {
			return nil, 0, invalidGovernedQuery()
		}
	}
	for _, filter := range q.Filters {
		if !governedMember.MatchString(filter.Member) || len(filter.Values) > governedMaxValues {
			return nil, 0, invalidGovernedQuery()
		}
		for _, value := range filter.Values {
			if len(value) > governedMaxValueBytes {
				return nil, 0, invalidGovernedQuery()
			}
		}
		switch filter.Operator {
		case "equals", "notEquals", "contains":
			if len(filter.Values) == 0 {
				return nil, 0, invalidGovernedQuery()
			}
		case "gt", "gte", "lt", "lte":
			if len(filter.Values) != 1 {
				return nil, 0, invalidGovernedQuery()
			}
		case "inDateRange":
			if !validDateRange(filter.Values) {
				return nil, 0, invalidGovernedQuery()
			}
		case "set", "notSet":
			if len(filter.Values) != 0 {
				return nil, 0, invalidGovernedQuery()
			}
		default:
			return nil, 0, invalidGovernedQuery()
		}
	}
	orders := make([][2]string, 0, len(q.Order))
	ordered := make(map[string]bool)
	for _, order := range q.Order {
		if !selected[order.Member] || ordered[order.Member] || (order.Direction != "asc" && order.Direction != "desc") {
			return nil, 0, invalidGovernedQuery()
		}
		ordered[order.Member] = true
		orders = append(orders, [2]string{order.Member, order.Direction})
	}
	// Shadow Order so its public ergonomic shape cannot become arbitrary Cube JSON.
	wire := struct {
		GovernedQuery
		Order [][2]string `json:"order,omitempty"`
	}{q, orders}
	body, err := json.Marshal(struct {
		Query interface{} `json:"query"`
	}{wire})
	if err != nil || len(body) > governedMaxRequestBytes {
		return nil, 0, invalidGovernedQuery()
	}
	return body, q.Limit, nil
}

func (c *Client) signGoverned(sec SecurityContext) (string, error) {
	for _, value := range []string{sec.Sub, sec.ModelVersionID, sec.ArtifactID, sec.PolicyRevision, sec.BindingRevision, sec.EffectiveHash} {
		if strings.TrimSpace(value) == "" || len(value) > governedMaxValueBytes {
			return "", errors.New("invalid governed cube security context")
		}
	}
	if sec.TenantID == 0 || len(sec.Groups) > governedMaxValues {
		return "", errors.New("invalid governed cube security context")
	}
	for _, group := range sec.Groups {
		if len(group) > governedMaxValueBytes {
			return "", errors.New("invalid governed cube security context")
		}
	}
	now := time.Now().UTC()
	claims := jwt.MapClaims{
		"sub": sec.Sub, "tenant_id": sec.TenantID, "model_version_id": sec.ModelVersionID, "artifact_id": sec.ArtifactID,
		"policy_revision": sec.PolicyRevision, "binding_revision": sec.BindingRevision,
		"effective_hash": sec.EffectiveHash, "iss": "weknora-ontology", "aud": "weknora-cube",
		"iat": now.Unix(), "exp": now.Add(2 * time.Minute).Unix(),
	}
	if len(sec.Groups) > 0 {
		claims["groups"] = sec.Groups
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(c.secret))
	if err != nil {
		return "", errors.New("cube authentication failed")
	}
	return token, nil
}

// GovernedLoad executes only /load with a pinned governed identity from
// WithSecurityContext. It refuses redirects, caps queries and responses, and
// performs at most three additional polls for Cube's exact Continue wait signal.
// Polls reuse the identical query and token, honor cancellation, and never call
// /sql or retry transport/HTTP failures. Legacy methods retain their semantics.
func (c *Client) GovernedLoad(ctx context.Context, q GovernedQuery) (*GovernedLoadResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	endpoint, err := url.Parse(c.endpoint)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || strings.TrimSpace(c.secret) == "" {
		return nil, errors.New("governed cube client not configured")
	}
	body, limit, err := q.requestBody()
	if err != nil {
		return nil, err
	}
	token, err := c.signGoverned(SecurityContextFromContext(ctx))
	if err != nil {
		return nil, err
	}
	// Copy rather than mutate the shared client: legacy redirect/error behavior
	// and concurrent requests must not be affected by governed restrictions.
	client := *c.http
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	for poll := 0; ; poll++ {
		result, wait, err := governedLoadOnce(ctx, &client, c.endpoint+"/load", token, body, limit)
		if err != nil || !wait {
			return result, err
		}
		if poll == governedMaxPolls {
			return nil, errors.New("cube query still pending")
		}
		timer := time.NewTimer(governedPollDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func governedTransportError(ctx context.Context, err error) error {
	if contextErr := ctx.Err(); contextErr != nil {
		return contextErr
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return errors.New("cube request failed")
}

func governedLoadOnce(ctx context.Context, client *http.Client, endpoint, token string, body []byte, limit int) (*GovernedLoadResponse, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, false, errors.New("cube request failed")
	}
	req.Header.Set("Authorization", token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, governedTransportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, fmt.Errorf("cube request failed: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, GovernedMaxResponseBytes+1))
	if err != nil {
		return nil, false, governedTransportError(ctx, err)
	}
	if len(data) > GovernedMaxResponseBytes {
		return nil, false, errors.New("cube response exceeds size limit")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var envelope map[string]interface{}
	if err := decoder.Decode(&envelope); err != nil || envelope == nil {
		return nil, false, errors.New("invalid cube response")
	}
	if decoder.Decode(new(interface{})) != io.EOF {
		return nil, false, errors.New("invalid cube response")
	}
	if upstreamError, exists := envelope["error"]; exists {
		message, isString := upstreamError.(string)
		if isString && message == "Continue wait" {
			return nil, true, nil
		}
		return nil, false, errors.New("cube query failed")
	}
	rows, ok := envelope["data"].([]interface{})
	if !ok {
		return nil, false, errors.New("invalid cube response")
	}
	if len(rows) > GovernedMaxRows || len(rows) > limit {
		return nil, false, errors.New("cube response exceeds row limit")
	}
	result := &GovernedLoadResponse{Data: make([]map[string]interface{}, 0, len(rows))}
	for _, row := range rows {
		object, ok := row.(map[string]interface{})
		if !ok || object == nil {
			return nil, false, errors.New("invalid cube response")
		}
		result.Data = append(result.Data, object)
	}
	return result, false, nil
}
