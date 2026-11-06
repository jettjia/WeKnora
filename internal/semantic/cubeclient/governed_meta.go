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
)

// GovernedMetaResponse is a sanitized compile-verification snapshot. It is not
// a query result or an authorization grant: callers must compare the exact
// generated model/member sets and types with their permitted artifact mapping.
type GovernedMetaResponse struct {
	Cubes []GovernedMetaCube `json:"cubes"`
}

// GovernedMetaCube exposes no joins, SQL, custom metadata or presentation fields.
type GovernedMetaCube struct {
	Name       string               `json:"name"`
	Dimensions []GovernedMetaMember `json:"dimensions"`
	Measures   []GovernedMetaMember `json:"measures"`
}

// GovernedMetaMember contains only a qualified name and Cube's scalar type.
type GovernedMetaMember struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

var governedMetaModelName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

const governedMetaTimeout = 10 * time.Second

// GovernedMeta fetches only /meta for publication/status verification using the
// caller's pinned governed JWT. It never calls /load or /sql, follows redirects,
// retries or exposes upstream bodies/errors. Legacy methods are unchanged.
func (c *Client) GovernedMeta(ctx context.Context) (*GovernedMetaResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	endpoint, err := url.Parse(c.endpoint)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" ||
		strings.TrimSpace(c.secret) == "" || c.http == nil {
		return nil, errors.New("governed cube client not configured")
	}
	token, err := c.signGoverned(SecurityContextFromContext(ctx))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, governedMetaTimeout)
	defer cancel()
	client := *c.http
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/meta", nil)
	if err != nil {
		return nil, errors.New("cube request failed")
	}
	req.Header.Set("Authorization", token)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, governedTransportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cube request failed: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > GovernedMaxResponseBytes {
		return nil, errors.New("cube response exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, GovernedMaxResponseBytes+1))
	if err != nil {
		return nil, governedTransportError(ctx, err)
	}
	if len(data) > GovernedMaxResponseBytes {
		return nil, errors.New("cube response exceeds size limit")
	}
	return parseGovernedMeta(data)
}

// Decode only explicit objects, rejecting duplicate fields and trailing JSON.
// Raw values permit discarding untrusted metadata without exposing it downstream.
func governedMetaObject(data []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return nil, errors.New("invalid cube metadata")
	}
	object := make(map[string]json.RawMessage)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, errors.New("invalid cube metadata")
		}
		name, ok := key.(string)
		if _, duplicate := object[name]; !ok || duplicate {
			return nil, errors.New("invalid cube metadata")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, errors.New("invalid cube metadata")
		}
		object[name] = value
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return nil, errors.New("invalid cube metadata")
	}
	if decoder.Decode(new(interface{})) != io.EOF {
		return nil, errors.New("invalid cube metadata")
	}
	return object, nil
}

func governedMetaArray(data json.RawMessage) ([]json.RawMessage, error) {
	var array []json.RawMessage
	if len(data) == 0 || json.Unmarshal(data, &array) != nil || array == nil {
		return nil, errors.New("invalid cube metadata")
	}
	return array, nil
}

func parseGovernedMeta(data []byte) (*GovernedMetaResponse, error) {
	envelope, err := governedMetaObject(data)
	if err != nil {
		return nil, err
	}
	if _, present := envelope["error"]; present {
		return nil, errors.New("cube metadata failed")
	}
	cubes, err := governedMetaArray(envelope["cubes"])
	if err != nil || len(cubes) > 256 {
		return nil, errors.New("invalid cube metadata")
	}
	result := &GovernedMetaResponse{Cubes: make([]GovernedMetaCube, 0, len(cubes))}
	modelNames := make(map[string]bool)
	totalMembers := 0
	for _, raw := range cubes {
		object, err := governedMetaObject(raw)
		if err != nil {
			return nil, err
		}
		var cube GovernedMetaCube
		if json.Unmarshal(object["name"], &cube.Name) != nil ||
			!governedMetaModelName.MatchString(cube.Name) || modelNames[cube.Name] {
			return nil, errors.New("invalid cube metadata")
		}
		modelNames[cube.Name] = true
		seen := make(map[string]bool)
		for _, kind := range []string{"dimensions", "measures"} {
			members, err := governedMetaArray(object[kind])
			if err != nil {
				return nil, err
			}
			totalMembers += len(members)
			if totalMembers > 8192 {
				return nil, errors.New("invalid cube metadata")
			}
			safe := make([]GovernedMetaMember, 0, len(members))
			for _, rawMember := range members {
				memberObject, err := governedMetaObject(rawMember)
				if err != nil {
					return nil, err
				}
				var member GovernedMetaMember
				if json.Unmarshal(memberObject["name"], &member.Name) != nil ||
					json.Unmarshal(memberObject["type"], &member.Type) != nil ||
					!governedMember.MatchString(member.Name) || !strings.HasPrefix(member.Name, cube.Name+".") ||
					seen[member.Name] {
					return nil, errors.New("invalid cube metadata")
				}
				switch member.Type {
				case "string", "number", "time", "boolean", "geo":
				default:
					return nil, errors.New("invalid cube metadata")
				}
				seen[member.Name] = true
				safe = append(safe, member)
			}
			if kind == "dimensions" {
				cube.Dimensions = safe
			} else {
				cube.Measures = safe
			}
		}
		result.Cubes = append(result.Cubes, cube)
	}
	return result, nil
}
