package ontology

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

type cubeAdmissionClaims struct {
	TenantID        uint64 `json:"tenant_id"`
	ModelVersionID  string `json:"model_version_id"`
	ArtifactID      string `json:"artifact_id"`
	PolicyRevision  string `json:"policy_revision"`
	BindingRevision string `json:"binding_revision"`
	EffectiveHash   string `json:"effective_hash"`
	jwt.RegisteredClaims
}

type cubeAdmissionDatasource struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	User     string `json:"user"`
	Password string `json:"password"`
}
type cubeAdmissionReply struct {
	ArtifactID        string                    `json:"artifactId"`
	PolicyRevision    string                    `json:"policyRevision"`
	BindingRevision   string                    `json:"bindingRevision"`
	EffectiveHash     string                    `json:"effectiveHash"`
	RuntimeVersion    string                    `json:"runtimeVersion"`
	Files             []cubeEffectiveFile       `json:"files"`
	Datasources       []cubeAdmissionDatasource `json:"datasources"`
	DefaultDatasource string                    `json:"defaultDatasource,omitempty"`
}

// CubeAdmission is mounted outside user authentication. Both a dedicated service
// key and the backend-signed short-lived query identity are mandatory. It never
// returns another principal's sources or a caller-selected filesystem path.
func (e *Engine) CubeAdmission(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	deny := func(stage string) {
		logger.Warnf(c.Request.Context(), "[ontology] cube admission denied: %s", stage)
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Cube admission denied"})
	}
	if e.cube == nil || e.cube.config.AdmissionKey == "" || e.cube.config.Secret == "" {
		deny("config")
		return
	}
	authorization := c.GetHeader("Authorization")
	if !strings.HasPrefix(authorization, "Bearer ") {
		deny("missing bearer")
		return
	}
	key := strings.TrimPrefix(authorization, "Bearer ")
	if subtle.ConstantTimeCompare([]byte(key), []byte(e.cube.config.AdmissionKey)) != 1 {
		deny("service key mismatch")
		return
	}
	data, err := io.ReadAll(io.LimitReader(c.Request.Body, 16385))
	if err != nil || len(data) > 16384 {
		deny("unknown")
		return
	}
	var input struct {
		Token string `json:"token"`
	}
	tokens := json.NewDecoder(bytes.NewReader(data))
	if checkCQJSONValue(tokens) != nil {
		deny("body not json")
		return
	}
	var fields map[string]json.RawMessage
	if _, err := tokens.Token(); err != io.EOF {
		deny("body trailing json")
		return
	}
	if json.Unmarshal(data, &fields) != nil || cqJSONFields(fields, []string{"token"}, nil) != nil || json.Unmarshal(data, &input) != nil || input.Token == "" {
		deny("token field missing")
		return
	}
	claims := &cubeAdmissionClaims{}
	token, err := jwt.ParseWithClaims(input.Token, claims, func(token *jwt.Token) (any, error) { return []byte(e.cube.config.Secret), nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("weknora-ontology"), jwt.WithAudience("weknora-cube"), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || !token.Valid || claims.Subject == "" || claims.TenantID == 0 || claims.ModelVersionID == "" {
		deny("query jwt invalid")
		return
	}
	if claims.ExpiresAt == nil || claims.IssuedAt == nil || claims.ExpiresAt.Sub(claims.IssuedAt.Time) > 125*time.Second {
		deny("query jwt window")
		return
	}
	view, err := e.LoadPublishedReadView(c.Request.Context(), claims.TenantID, claims.ModelVersionID)
	if err != nil {
		deny("read view load")
		return
	}
	material, err := e.cubeMaterialFor(c.Request.Context(), claims.TenantID, claims.Subject, view)
	if err != nil || material.Artifact.ID != claims.ArtifactID || material.PolicyRevision != claims.PolicyRevision || material.BindingRevision != claims.BindingRevision || material.EffectiveHash != claims.EffectiveHash {
		deny("material load/mismatch")
		return
	}
	reply := cubeAdmissionReply{ArtifactID: claims.ArtifactID, PolicyRevision: claims.PolicyRevision, BindingRevision: claims.BindingRevision, EffectiveHash: claims.EffectiveHash, RuntimeVersion: "1.8.18", Files: material.Files, Datasources: []cubeAdmissionDatasource{}}
	for _, binding := range material.Artifact.Manifest.Datasources {
		conn, ok := material.Connections[binding.ID]
		if !ok {
			continue
		}
		driver := conn.DBType
		switch driver {
		case "mysql", "postgres":
		case "mariadb", "tidb", "oceanbase", "doris":
			driver = "mysql"
		default:
			deny("datasource driver")
			return
		}
		cfg, err := e.connectionConfig(conn)
		if err != nil {
			deny("connection config")
			return
		}
		port := cfg.Port
		if port == 0 {
			if driver == "mysql" {
				port = 3306
			} else {
				port = 5432
			}
		}
		reply.Datasources = append(reply.Datasources, cubeAdmissionDatasource{ID: binding.CubeName, Type: driver, Host: cfg.Host, Port: port, Database: cfg.Database, User: cfg.Username, Password: cfg.Password})
	}
	sort.Slice(reply.Datasources, func(i, j int) bool { return reply.Datasources[i].ID < reply.Datasources[j].ID })
	if len(reply.Datasources) == 1 {
		reply.DefaultDatasource = reply.Datasources[0].ID
	}
	raw, err := json.Marshal(reply)
	if err != nil || len(raw) > cubeclient.GovernedMaxResponseBytes {
		deny("reply marshal/size")
		return
	}
	c.Data(http.StatusOK, "application/json", raw)
}
