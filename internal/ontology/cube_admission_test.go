package ontology

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func cubeSecurityClaims(t *testing.T, f *cubeSecurityFixture) cubeAdmissionClaims {
	t.Helper()
	m := cubeSecurityMaterial(t, f)
	now := time.Now()
	return cubeAdmissionClaims{TenantID: publishedTestTenant, ModelVersionID: f.view.VersionID(), ArtifactID: m.Artifact.ID, PolicyRevision: m.PolicyRevision, BindingRevision: m.BindingRevision, EffectiveHash: m.EffectiveHash,
		RegisteredClaims: jwt.RegisteredClaims{Issuer: "weknora-ontology", Subject: "reader", Audience: jwt.ClaimStrings{"weknora-cube"}, IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute))}}
}
func cubeSecuritySign(t *testing.T, f *cubeSecurityFixture, claims cubeAdmissionClaims) string {
	t.Helper()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(f.e.cube.config.Secret))
	require.NoError(t, err)
	return token
}
func cubeSecurityAdmit(t *testing.T, f *cubeSecurityFixture, authorization, body string) *httptest.ResponseRecorder {
	t.Helper()
	router := gin.New()
	router.POST("/internal/ontology/cube/admission", f.e.CubeAdmission)
	req := httptest.NewRequest(http.MethodPost, "/internal/ontology/cube/admission", strings.NewReader(body))
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	return recorder
}
func cubeSecurityTokenBody(t *testing.T, token string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"token": token})
	require.NoError(t, err)
	return string(raw)
}
func cubeSecurityRequireDenied(t *testing.T, f *cubeSecurityFixture, response *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	require.JSONEq(t, `{"error":"Cube admission denied"}`, response.Body.String())
	require.NotContains(t, response.Body.String(), f.password)
	require.NotContains(t, response.Body.String(), f.hiddenPassword)
}

func TestCubeAdmissionRequiresBothServiceKeyAndQueryJWT(t *testing.T) {
	f := newCubeSecurityFixture(t)
	claims := cubeSecurityClaims(t, f)
	signed := cubeSecuritySign(t, f, claims)
	body := cubeSecurityTokenBody(t, signed)
	for _, header := range []string{"", "Bearer wrong", f.e.cube.config.AdmissionKey, "Basic " + f.e.cube.config.AdmissionKey, "bearer " + f.e.cube.config.AdmissionKey} {
		t.Run("header/"+header[:min(len(header), 10)], func(t *testing.T) { cubeSecurityRequireDenied(t, f, cubeSecurityAdmit(t, f, header, body)) })
	}
	auth := "Bearer " + f.e.cube.config.AdmissionKey
	for name, raw := range map[string]string{
		"missing token": `{}`, "null": `null`, "empty": "", "bad JSON": "{", "bad JWT": `{"token":"not-a-token"}`, "oversize": strings.Repeat("x", 16385),
		"unknown field":   strings.TrimSuffix(body, "}") + `,"path":"/etc/passwd"}`,
		"duplicate token": strings.TrimSuffix(body, "}") + `,"token":"` + signed + `"}`,
		"token alias":     strings.Replace(body, `"token"`, `"Token"`, 1),
		"trailing":        body + ` {}`,
	} {
		t.Run(name, func(t *testing.T) { cubeSecurityRequireDenied(t, f, cubeSecurityAdmit(t, f, auth, raw)) })
	}
}

func TestCubeAdmissionRejectsInvalidJWTClaims(t *testing.T) {
	f := newCubeSecurityFixture(t)
	valid := cubeSecurityClaims(t, f)
	auth := "Bearer " + f.e.cube.config.AdmissionKey
	cases := []struct {
		name   string
		mutate func(*cubeAdmissionClaims)
	}{
		{"expired", func(c *cubeAdmissionClaims) {
			c.IssuedAt = jwt.NewNumericDate(time.Now().Add(-2 * time.Minute))
			c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
		}},
		{"future issued", func(c *cubeAdmissionClaims) {
			c.IssuedAt = jwt.NewNumericDate(time.Now().Add(time.Minute))
			c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(2 * time.Minute))
		}},
		{"future not before", func(c *cubeAdmissionClaims) { c.NotBefore = jwt.NewNumericDate(time.Now().Add(time.Minute)) }},
		{"missing expiry", func(c *cubeAdmissionClaims) { c.ExpiresAt = nil }},
		{"missing issued", func(c *cubeAdmissionClaims) { c.IssuedAt = nil }},
		{"long lifetime", func(c *cubeAdmissionClaims) { c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(3 * time.Minute)) }},
		{"wrong issuer", func(c *cubeAdmissionClaims) { c.Issuer = "legacy-cube" }},
		{"wrong audience", func(c *cubeAdmissionClaims) { c.Audience = jwt.ClaimStrings{"other"} }},
		{"empty subject", func(c *cubeAdmissionClaims) { c.Subject = "" }},
		{"other principal", func(c *cubeAdmissionClaims) { c.Subject = "stranger" }},
		{"zero tenant", func(c *cubeAdmissionClaims) { c.TenantID = 0 }},
		{"cross tenant", func(c *cubeAdmissionClaims) { c.TenantID++ }},
		{"missing version", func(c *cubeAdmissionClaims) { c.ModelVersionID = "" }},
		{"unknown version", func(c *cubeAdmissionClaims) { c.ModelVersionID = "missing-version" }},
		{"artifact mismatch", func(c *cubeAdmissionClaims) { c.ArtifactID = strings.Repeat("f", 64) }},
		{"policy mismatch", func(c *cubeAdmissionClaims) { c.PolicyRevision = strings.Repeat("f", 64) }},
		{"binding mismatch", func(c *cubeAdmissionClaims) { c.BindingRevision = strings.Repeat("f", 64) }},
		{"effective mismatch", func(c *cubeAdmissionClaims) { c.EffectiveHash = strings.Repeat("f", 64) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claims := valid
			tc.mutate(&claims)
			cubeSecurityRequireDenied(t, f, cubeSecurityAdmit(t, f, auth, cubeSecurityTokenBody(t, cubeSecuritySign(t, f, claims))))
		})
	}
	for _, method := range []jwt.SigningMethod{jwt.SigningMethodHS384, jwt.SigningMethodHS512} {
		token, err := jwt.NewWithClaims(method, valid).SignedString([]byte(f.e.cube.config.Secret))
		require.NoError(t, err)
		cubeSecurityRequireDenied(t, f, cubeSecurityAdmit(t, f, auth, cubeSecurityTokenBody(t, token)))
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, valid).SignedString([]byte(cubeSecuritySecret(t)))
	require.NoError(t, err)
	cubeSecurityRequireDenied(t, f, cubeSecurityAdmit(t, f, auth, cubeSecurityTokenBody(t, token)))
}

func TestCubeAdmissionReturnsOnlyCurrentAuthorizedDatasource(t *testing.T) {
	f := newCubeSecurityFixture(t)
	claims := cubeSecurityClaims(t, f)
	body := cubeSecurityTokenBody(t, cubeSecuritySign(t, f, claims))
	response := cubeSecurityAdmit(t, f, "Bearer "+f.e.cube.config.AdmissionKey, body)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var reply cubeAdmissionReply
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &reply))
	require.Equal(t, claims.ArtifactID, reply.ArtifactID)
	require.Equal(t, claims.EffectiveHash, reply.EffectiveHash)
	require.Equal(t, "1.8.18", reply.RuntimeVersion)
	require.Len(t, reply.Datasources, 1)
	source := reply.Datasources[0]
	require.Equal(t, "postgres", source.Type)
	require.Equal(t, "business.invalid", source.Host)
	require.Equal(t, 5432, source.Port)
	require.Equal(t, "business", source.Database)
	require.Equal(t, "reader-only", source.User)
	require.Equal(t, f.password, source.Password)
	require.Equal(t, source.ID, reply.DefaultDatasource)
	require.Len(t, reply.Files, 2)
	material := cubeSecurityMaterial(t, f)
	for _, mapping := range material.Artifact.Manifest.Models {
		if mapping.ObjectID == "hidden" {
			for _, file := range reply.Files {
				require.NotEqual(t, mapping.File, file.FileName)
			}
		}
	}
	// CompilerApi scans every effective model's data_source. Exactly those
	// source IDs, and no credential-bearing extras, may be admitted.
	fileSources := map[string]bool{}
	for _, file := range reply.Files {
		var document map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(file.Content), &document))
		for _, raw := range document["cubes"].([]any) {
			model := raw.(map[string]any)
			fileSources[model["data_source"].(string)] = true
		}
	}
	admittedSources := map[string]bool{}
	for _, datasource := range reply.Datasources {
		admittedSources[datasource.ID] = true
	}
	require.Equal(t, fileSources, admittedSources)
	require.NotContains(t, response.Body.String(), f.hiddenPassword)
	require.NotContains(t, response.Body.String(), "hidden.invalid")
	require.NotContains(t, response.Body.String(), "hidden-user")
	require.NotContains(t, response.Body.String(), f.e.cfg.SecretKey)
	require.NotContains(t, response.Body.String(), f.e.cube.config.Secret)
	require.NotContains(t, response.Body.String(), f.e.cube.config.AdmissionKey)
}

func TestCubeAdmissionRechecksLivePolicyTargetAndMask(t *testing.T) {
	for _, change := range []string{"policy revision", "policy removed", "grant removed", "target changed", "source disabled", "password rotated", "mask tightened", "alias mask tightened", "domain deleted", "version deleted", "version corrupt"} {
		t.Run(change, func(t *testing.T) {
			f := newCubeSecurityFixture(t)
			claims := cubeSecurityClaims(t, f)
			body := cubeSecurityTokenBody(t, cubeSecuritySign(t, f, claims))
			auth := "Bearer " + f.e.cube.config.AdmissionKey
			switch change {
			case "policy revision":
				cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title"}, AllowAll: true})
			case "policy removed":
				require.NoError(t, f.r.DB().Where("user_id = ?", "reader").Delete(&CubeReadPolicy{}).Error)
			case "grant removed":
				require.NoError(t, f.r.DB().Where("subject_id = ?", "reader").Delete(&Grant{}).Error)
			case "target changed":
				require.NoError(t, f.r.DB().Model(&Connection{}).Where("id = ?", "security-source").Update("database", "different").Error)
			case "source disabled":
				require.NoError(t, f.r.DB().Model(&Connection{}).Where("id = ?", "security-source").Update("status", ConnOff).Error)
			case "password rotated":
				enc, err := encryptSecret(f.e.cfg.SecretKey, cubeSecuritySecret(t))
				require.NoError(t, err)
				require.NoError(t, f.r.DB().Model(&Connection{}).Where("id = ?", "security-source").Update("password_enc", enc).Error)
			case "mask tightened":
				cubeSecurityMask(t, f, "amount", "source.records.amount", MaskHash)
			case "alias mask tightened":
				cubeSecurityMask(t, f, "new-alias", "renamed.records.amount", MaskMask)
			case "domain deleted":
				require.NoError(t, f.r.DB().Where("id = ?", "sales").Delete(&Domain{}).Error)
			case "version deleted":
				require.NoError(t, f.r.DB().Where("id = ?", f.view.VersionID()).Delete(&Version{}).Error)
			case "version corrupt":
				require.NoError(t, f.r.DB().Model(&Version{}).Where("id = ?", f.view.VersionID()).Update("content_hash", "corrupt").Error)
			}
			cubeSecurityRequireDenied(t, f, cubeSecurityAdmit(t, f, auth, body))
		})
	}
}

func TestCubeAdmissionVersionAndReadinessFailClosed(t *testing.T) {
	f := newCubeSecurityFixture(t)
	claims := cubeSecurityClaims(t, f)
	otherState := *f.view.state
	otherState.Cube = nil
	other := publishedTestVersion(t, f.r, &otherState, "without-cube")
	claims.ModelVersionID = other.ID
	body := cubeSecurityTokenBody(t, cubeSecuritySign(t, f, claims))
	auth := "Bearer " + f.e.cube.config.AdmissionKey
	cubeSecurityRequireDenied(t, f, cubeSecurityAdmit(t, f, auth, body))
	for _, missing := range []string{"secret", "admission key", "runtime"} {
		t.Run(missing, func(t *testing.T) {
			fresh := newCubeSecurityFixture(t)
			token := cubeSecuritySign(t, fresh, cubeSecurityClaims(t, fresh))
			key := fresh.e.cube.config.AdmissionKey
			switch missing {
			case "secret":
				fresh.e.cube.config.Secret = ""
			case "admission key":
				fresh.e.cube.config.AdmissionKey = ""
			case "runtime":
				fresh.e.cube = nil
			}
			cubeSecurityRequireDenied(t, fresh, cubeSecurityAdmit(t, fresh, "Bearer "+key, cubeSecurityTokenBody(t, token)))
		})
	}
}

func TestCubeAdmissionCredentialDecryptFailureNeverLeaks(t *testing.T) {
	f := newCubeSecurityFixture(t)
	require.NoError(t, f.r.DB().Model(&Connection{}).Where("id = ?", "security-source").Update("password_enc", "malformed-password-canary").Error)
	claims := cubeSecurityClaims(t, f)
	response := cubeSecurityAdmit(t, f, "Bearer "+f.e.cube.config.AdmissionKey, cubeSecurityTokenBody(t, cubeSecuritySign(t, f, claims)))
	cubeSecurityRequireDenied(t, f, response)
	require.NotContains(t, response.Body.String(), "malformed-password-canary")
}

func TestCubeAdmissionFreshIdentityAfterCredentialRotation(t *testing.T) {
	f := newCubeSecurityFixture(t)
	before := cubeSecurityClaims(t, f)
	password := cubeSecuritySecret(t)
	sealed, err := encryptSecret(f.e.cfg.SecretKey, password)
	require.NoError(t, err)
	require.NoError(t, f.r.DB().Model(&Connection{}).Where("id = ?", "security-source").Update("password_enc", sealed).Error)
	after := cubeSecurityClaims(t, f)
	require.Equal(t, before.ArtifactID, after.ArtifactID, "credential rotation must not leak into public artifact")
	require.Equal(t, before.PolicyRevision, after.PolicyRevision)
	require.NotEqual(t, before.BindingRevision, after.BindingRevision)
	require.NotEqual(t, before.EffectiveHash, after.EffectiveHash)
	response := cubeSecurityAdmit(t, f, "Bearer "+f.e.cube.config.AdmissionKey, cubeSecurityTokenBody(t, cubeSecuritySign(t, f, after)))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var reply cubeAdmissionReply
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &reply))
	require.Len(t, reply.Datasources, 1)
	require.Equal(t, password, reply.Datasources[0].Password)
	require.NotContains(t, response.Body.String(), f.password)
	require.NotContains(t, response.Body.String(), f.hiddenPassword)
}

func TestCubeAdmissionRootUnauthenticatedRequestsFailClosed(t *testing.T) {
	f := newCubeSecurityFixture(t)
	// The route deliberately has no user-auth middleware. No principal is inferred
	// from a request context or from a service key alone.
	body := bytes.NewBufferString(`{}`)
	req := httptest.NewRequest(http.MethodPost, "/", body)
	req = req.WithContext(context.Background())
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = req
	f.e.CubeAdmission(c)
	cubeSecurityRequireDenied(t, f, response)
}
