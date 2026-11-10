package ontology

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"gopkg.in/yaml.v3"
)

// CubeConfig is separate from the independently authored semantic-model module.
// No deployment configuration or credential file is read while constructing it.
type CubeConfig struct {
	Enabled      bool
	URL          string
	Secret       string `json:"-"`
	AdmissionKey string `json:"-"`
	ArtifactDir  string
}

func loadCubeConfig() CubeConfig {
	url, secret := os.Getenv("ONTOLOGY_CUBE_API_URL"), os.Getenv("ONTOLOGY_CUBE_API_SECRET")
	if url == "" {
		url = os.Getenv("CUBE_API_URL")
	}
	if secret == "" {
		secret = os.Getenv("CUBEJS_API_SECRET")
	}
	return CubeConfig{Enabled: envBool("ONTOLOGY_CUBE_ENABLE", false), URL: url, Secret: secret, AdmissionKey: os.Getenv("CUBE_ONTOLOGY_ADMISSION_KEY"), ArtifactDir: os.Getenv("ONTOLOGY_CUBE_ARTIFACT_DIR")}
}

type cubeLoader interface {
	GovernedLoad(context.Context, cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error)
}
type cubeRuntime struct {
	config CubeConfig
	loader cubeLoader
}

func newCubeRuntime(config CubeConfig) *cubeRuntime {
	if !config.Enabled {
		return nil
	}
	return &cubeRuntime{config: config, loader: cubeclient.New(config.URL, config.Secret, 15*time.Second)}
}

// GovernedCubeLoader is the governed load surface the engine calls. Callers
// outside this package (an in-test Cube fixture, or a deployment that resolves
// its endpoint dynamically) can substitute it; the engine still signs the same
// security context and rechecks policy/material before and after the call.
type GovernedCubeLoader interface {
	GovernedLoad(context.Context, cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error)
}

// SetGovernedCubeLoader replaces the governed loader only when Cube execution is
// already configured. It cannot enable Cube on an engine built with Cube
// disabled, so a misconfiguration cannot become reachable through this setter.
func (e *Engine) SetGovernedCubeLoader(loader GovernedCubeLoader) error {
	if e == nil || e.cube == nil || !e.cube.config.Enabled {
		return invalidInput("Cube governed execution is not configured")
	}
	if loader == nil {
		return invalidInput("Cube governed loader is required")
	}
	e.cube.loader = loader
	return nil
}
func cubePolicyAllowsAttribute(model *cubeEffectiveModel, id string) bool {
	if model == nil || model.Attributes[id].ID == "" || model.Attributes[id].Mask != "" {
		return false
	}
	for _, allowed := range model.Policy.AttributeIDs {
		if allowed == id {
			return true
		}
	}
	return false
}

// Cube compiles YAML values as Python f-strings. Encode policy literals at the
// generated boundary; stored values and query parameters remain unchanged.
func cubePolicyLiterals(values []string) []string {
	out := make([]string, len(values))
	replace := strings.NewReplacer("\\", "\\\\", "{", "{{", "}", "}}")
	for i, value := range values {
		out[i] = replace.Replace(value)
	}
	return out
}

func cubeDigest(value any) string {
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type cubeEffectiveModel struct {
	Object     cubemodel.ObjectSpec
	Mapping    cubemodel.ModelMapping
	Policy     *CubePolicyDefinition
	Attributes map[string]Attribute
}
type cubeMaterial struct {
	Artifact        *cubemodel.Artifact
	Models          map[string]*cubeEffectiveModel
	PolicyRevision  string
	BindingRevision string
	EffectiveHash   string
	Files           []cubeEffectiveFile
	Connections     map[string]*Connection
}
type cubeEffectiveFile struct {
	FileName string `json:"fileName"`
	Content  string `json:"content"`
}

// cubeMaterialFor always re-authorizes an authenticated principal. Nothing in
// this material is inherited from a previous request's grants or a JWT alone.
func (e *Engine) cubeMaterialFor(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView) (*cubeMaterial, error) {
	if e.cube == nil || e.cube.config.Secret == "" || e.cube.config.AdmissionKey == "" {
		return nil, invalidInput("Cube governed execution is not configured")
	}
	if err := view.validate(tenantID); err != nil {
		return nil, err
	}
	if view.state.Cube == nil {
		return nil, invalidInput("Publication has no Cube capability")
	}
	artifact, err := cubemodel.Build(view.state.Cube.Spec)
	if err != nil || artifact.ID != view.state.Cube.ArtifactID {
		return nil, invalidInput("Cube artifact integrity check failed")
	}
	material := &cubeMaterial{Artifact: artifact, Models: map[string]*cubeEffectiveModel{}, Connections: map[string]*Connection{}}
	mappingByID := map[string]cubemodel.ModelMapping{}
	for _, m := range artifact.Manifest.Models {
		mappingByID[m.ObjectID] = m
	}
	policies := []any{}
	bindings := []any{}
	for _, o := range artifact.Manifest.Source.Objects {
		object, ok := view.objects[o.ID]
		if !ok {
			return nil, invalidInput("Cube object missing from publication")
		}
		// An inaccessible object stays private in the effective repository. It is
		// never authorized merely because a related object was granted.
		if err := e.authorizeActionPrincipal(ctx, tenantID, userID, object.DomainID, GrantViewer); err != nil {
			continue
		}
		var row CubeReadPolicy
		result := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND object_id = ? AND user_id = ?", tenantID, o.ID, userID).Find(&row)
		if result.Error != nil {
			return nil, invalidInput("Cube policy could not be resolved")
		}
		if result.RowsAffected == 0 {
			continue
		}
		p, err := decodeCubePolicy(row.Definition)
		if err != nil {
			return nil, err
		}
		attrs, err := e.publishedQueryAttributes(ctx, tenantID, view, o.ID)
		if err != nil {
			return nil, err
		}
		byID := map[string]Attribute{}
		for _, a := range attrs {
			byID[a.ID] = a
		}
		known := map[string]bool{}
		for _, a := range o.Attributes {
			known[a.ID] = true
		}
		for _, id := range p.AttributeIDs {
			if !known[id] {
				return nil, invalidInput("Cube policy member no longer exists in this publication")
			}
		}
		for _, f := range p.Filters {
			a, ok := byID[f.AttributeID]
			if !ok || a.Mask != "" {
				return nil, invalidInput("Cube policy row scope is no longer applicable")
			}
		}
		metricIDs := map[string]bool{}
		for _, m := range o.Metrics {
			metricIDs[m.ID] = true
		}
		for _, id := range p.MetricIDs {
			if !metricIDs[id] {
				return nil, invalidInput("Cube policy metric no longer exists in this publication")
			}
		}
		// Inheritance is checked against the pinned artifact, not the draft
		// mapping it was saved with: a republished join kind must not widen it.
		for _, id := range p.InheritRelationIDs {
			inheritable := false
			for _, j := range o.Joins {
				if j.ID == id {
					inheritable = j.Relationship == "many_to_one" || j.Relationship == "one_to_one"
				}
			}
			if !inheritable {
				return nil, invalidInput("Cube policy inherited relation is no longer applicable")
			}
		}
		// Resolve the exact frozen target (including credential rotation) instead
		// of admitting an unrelated connection with a recycled display name.
		conn, err := e.publishedQueryConnection(ctx, tenantID, view, attrs)
		if err != nil {
			return nil, err
		}
		if conn.Connection.ID != o.DatasourceID {
			return nil, invalidInput("Cube source binding mismatch")
		}
		material.Connections[o.DatasourceID] = conn.Connection
		model := &cubeEffectiveModel{Object: o, Mapping: mappingByID[o.ID], Policy: p, Attributes: byID}
		material.Models[o.ID] = model
		masks := []any{}
		for _, a := range o.Attributes {
			masks = append(masks, []string{a.ID, byID[a.ID].Mask})
		}
		policies = append(policies, []any{o.ID, p, masks})
		// Rotation changes the driver partition without putting credentials in the
		// public artifact. The digest is opaque and is only used internally.
		bindings = append(bindings, []any{o.DatasourceID, connectionTargetHash(conn.Connection), conn.Connection.PasswordEnc, conn.Connection.AuthEnc})
	}
	if len(material.Models) == 0 {
		return nil, forbidden("No current explicit Cube read policy permits this publication")
	}
	material.PolicyRevision = cubeDigest([]any{tenantID, userID, policies})
	material.BindingRevision = cubeDigest(bindings)
	for _, entry := range artifact.Manifest.Files {
		var document map[string]any
		if yaml.Unmarshal(artifact.Files[entry.Path], &document) != nil {
			return nil, invalidInput("Generated Cube model is invalid")
		}
		cubes, ok := document["cubes"].([]any)
		if !ok || len(cubes) != 1 {
			return nil, invalidInput("Generated Cube model shape is invalid")
		}
		cube, ok := cubes[0].(map[string]any)
		if !ok {
			return nil, invalidInput("Generated Cube model shape is invalid")
		}
		var effective *cubeEffectiveModel
		for _, m := range material.Models {
			if m.Mapping.File == entry.Path {
				effective = m
				break
			}
		}
		// Cube's compiler resolves the driver for every repository cube, even
		// public:false models. Omit unauthorized models altogether: their source
		// is deliberately not admitted, and a private model would still demand
		// its driver during compilation. The pinned artifact remains unchanged.
		if effective == nil {
			continue
		}
		cube["access_policy"] = []any{map[string]any{"group": "*", "member_level": map[string]any{"includes": []string{}}}}
		if joins, ok := cube["joins"].([]any); ok {
			permitted := []any{}
			if effective != nil {
				for i, join := range effective.Object.Joins {
					target := material.Models[join.ToObjectID]
					if target != nil && cubePolicyAllowsAttribute(effective, join.FromAttributeID) && cubePolicyAllowsAttribute(target, join.ToAttributeID) {
						permitted = append(permitted, joins[i])
					}
				}
			}
			if len(permitted) == 0 {
				delete(cube, "joins")
			} else {
				cube["joins"] = permitted
			}
		}
		if effective != nil {
			allowed := map[string]bool{}
			// Masked members are exposed to the backend only as plain dimensions:
			// the query planner allows them solely as detail output columns and
			// masks every returned value. They never become filters, sort keys,
			// groups, grain, join keys or metric inputs.
			outputOnly := map[string]bool{}
			for _, id := range effective.Policy.AttributeIDs {
				if effective.Attributes[id].Mask == "" {
					allowed[id] = true
				} else {
					outputOnly[id] = true
				}
			}
			included := []string{}
			for _, member := range effective.Mapping.Dimensions {
				if allowed[member.ID] || outputOnly[member.ID] {
					included = append(included, member.Name)
				}
			}
			grainAllowed := true
			for _, id := range effective.Object.PrimaryKeyIDs {
				if !allowed[id] {
					grainAllowed = false
				}
			}
			for _, member := range effective.Mapping.Measures {
				for _, id := range effective.Policy.MetricIDs {
					if id == member.ID {
						for _, metric := range effective.Object.Metrics {
							if grainAllowed && metric.ID == id && (metric.Type == "count" || allowed[metric.AttributeID]) {
								included = append(included, member.Name)
							}
						}
					}
				}
			}
			row := map[string]any{"allow_all": true}
			if !effective.Policy.AllowAll {
				filters := []any{}
				for _, f := range effective.Policy.Filters {
					for _, member := range effective.Mapping.Dimensions {
						if member.ID == f.AttributeID {
							filters = append(filters, map[string]any{"member": member.Name, "operator": f.Operator, "values": cubePolicyLiterals(f.Values)})
						}
					}
				}
				row = map[string]any{"filters": filters}
			}
			// Mask/hash transformation is not silently approximated by Cube NULL
			// masking: the backend applies maskValue to every returned cell.
			cube["public"] = true
			publicMembers := map[string]bool{}
			for _, name := range included {
				publicMembers[name] = true
			}
			for _, key := range []string{"dimensions", "measures"} {
				if members, ok := cube[key].([]any); ok {
					for _, raw := range members {
						if member, ok := raw.(map[string]any); ok {
							name, _ := member["name"].(string)
							member["public"] = publicMembers[name]
						}
					}
				}
			}
			cube["access_policy"] = []any{map[string]any{"group": "ontology_reader", "member_level": map[string]any{"includes": included}, "row_level": row}}
		}
		content, err := yaml.Marshal(document)
		if err != nil {
			return nil, invalidInput("Cube effective policy could not be generated")
		}
		material.Files = append(material.Files, cubeEffectiveFile{FileName: entry.Path, Content: string(content)})
	}
	sort.Slice(material.Files, func(i, j int) bool { return material.Files[i].FileName < material.Files[j].FileName })
	material.EffectiveHash = cubeDigest([]any{artifact.ID, material.PolicyRevision, material.BindingRevision, material.Files})
	return material, nil
}
