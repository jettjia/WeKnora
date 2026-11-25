package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// PublishedReadView pins one validated publication. Its model and indexes are
// private and never returned by reference. Runtime grants, domain existence,
// connection identity/target/status/credentials and stricter masks stay live.
// A view must not be copied after first use (its semantic index contains Once).
// It is safe to share the pointer between concurrent requests.
type PublishedReadView struct {
	tenantID    uint64
	versionID   string
	versionName string
	state       *elementState
	domains     map[string]Domain
	objects     map[string]Object
	attributes  map[string][]Attribute
	bindings    map[string]PublishedBinding
	cubeMapped  map[string]bool
	search      []publishedSearchElement
	semantic    publishedSemanticIndex
	// communities GraphRAG 社区层状态(community.go):懒水合/懒构建,
	// 挂视图缓存;nil 表示旧构造路径未初始化,检索钩子直接跳过。
	communities *publishedCommunityState
}

func (v *PublishedReadView) VersionID() string {
	if v == nil {
		return ""
	}
	return v.versionID
}

func (v *PublishedReadView) VersionName() string {
	if v == nil {
		return ""
	}
	return v.versionName
}

// objectName returns the display name of a published object, falling back to the
// caller's own identifier so an error message is never empty or misleading.
func (v *PublishedReadView) objectName(objectID string) string {
	if v == nil {
		return objectID
	}
	if object, ok := v.objects[objectID]; ok && object.Name != "" {
		return object.Name
	}
	return objectID
}

// objectByID resolves a published object of this view (baseline verify path).
func (v *PublishedReadView) objectByID(objectID string) (Object, bool) {
	if v == nil {
		return Object{}, false
	}
	object, ok := v.objects[objectID]
	return object, ok
}

// attrsObjectID recovers the owning object from a published attribute slice, so
// a message raised deep in binding resolution can still name the object.
func attrsObjectID(attrs []Attribute) string {
	for _, a := range attrs {
		if a.ObjectID != "" {
			return a.ObjectID
		}
	}
	return ""
}

// PublishedDomainIDs lists the domains of the current pinned publication, in a
// stable order. It exists so an "all domains" binding can follow later
// publications instead of freezing to the domains present when it was saved; it
// grants nothing by itself, and every query still rechecks the caller's grants.
func (e *Engine) PublishedDomainIDs(ctx context.Context, tenantID uint64) ([]string, error) {
	view, err := e.LoadPublishedReadView(ctx, tenantID, "")
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(view.state.Domains))
	for _, d := range view.state.Domains {
		ids = append(ids, d.ID)
	}
	sort.Strings(ids)
	return ids, nil
}

// PublishedDomainNameToID maps the published domains' names to their stable
// IDs. Bindings and request-level context may carry either form; callers that
// must compare a caller-supplied domain ID against a name-keyed binding use
// this to normalize. Names are unique within a publication; a name that is
// absent simply maps to nothing.
func (e *Engine) PublishedDomainNameToID(ctx context.Context, tenantID uint64) (map[string]string, error) {
	view, err := e.LoadPublishedReadView(ctx, tenantID, "")
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(view.state.Domains))
	for _, d := range view.state.Domains {
		if d.Name != "" {
			out[d.Name] = d.ID
		}
	}
	return out, nil
}

// LoadPublishedReadView loads exactly the requested publication, or resolves
// latest once. It never repairs legacy/incomplete snapshots from the workspace.
func (e *Engine) LoadPublishedReadView(ctx context.Context, tenantID uint64, versionID string) (*PublishedReadView, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e == nil || e.repo == nil {
		return nil, invalidInput("本体引擎不可用")
	}
	if versionID == "" {
		latest, err := e.repo.latestVersionMetadata(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		if latest == nil {
			return nil, fmt.Errorf("无可用发布版本，请先发布本体: %w", ErrNotFound)
		}
		versionID = latest.ID
	}
	version, err := e.repo.GetVersion(ctx, tenantID, versionID)
	if err != nil {
		return nil, err
	}
	// Serving a cached view skips snapshot decoding and, more importantly, keeps
	// the semantic index that took 29 embedding batches to build. The content
	// hash identifies the snapshot itself, so a version rewritten under the same
	// ID never hits a stale entry.
	//
	// A view whose semantic build already failed is not reused: the caller would
	// inherit that error for the life of the process. Dropping it here and
	// reloading gives the next request a fresh Once and a fresh attempt, which is
	// the behaviour every request had before this cache existed.
	if cached := e.publishedViews.get(tenantID, versionID, version.ContentHash); cached != nil {
		if err := cached.validate(tenantID); err == nil && !cached.semantic.failed() {
			return cached, nil
		}
		e.publishedViews.drop(tenantID, versionID, cached)
	}
	state, err := decodePublishedSnapshot(version.Snapshot, tenantID)
	if err != nil {
		return nil, err
	}
	hash, err := snapshotContentHash(version.Snapshot)
	if err != nil {
		return nil, err
	}
	if version.ContentHash == "" || hash != version.ContentHash {
		return nil, invalidInput("发布快照内容校验失败，请重新发布")
	}
	v := &PublishedReadView{
		tenantID: tenantID, versionID: version.ID, versionName: version.Version, state: state,
		domains: make(map[string]Domain, len(state.Domains)), objects: make(map[string]Object, len(state.Objects)),
		attributes: make(map[string][]Attribute), bindings: make(map[string]PublishedBinding, len(state.Bindings)),
	}
	for _, d := range state.Domains {
		v.domains[d.ID] = d
	}
	for _, o := range state.Objects {
		v.objects[o.ID] = o
	}
	for _, a := range state.Attributes {
		v.attributes[a.ObjectID] = append(v.attributes[a.ObjectID], a)
	}
	for id := range v.attributes {
		sort.SliceStable(v.attributes[id], func(i, j int) bool {
			a, b := v.attributes[id][i], v.attributes[id][j]
			if a.SortOrder != b.SortOrder {
				return a.SortOrder < b.SortOrder
			}
			if !a.CreatedAt.Equal(b.CreatedAt) {
				return a.CreatedAt.Before(b.CreatedAt)
			}
			return a.ID < b.ID
		})
	}
	for _, b := range state.Bindings {
		v.bindings[b.AttributeID] = b
	}
	v.cubeMapped = map[string]bool{}
	if state.Cube != nil {
		v.cubeMapped = make(map[string]bool, len(state.Cube.Mappings))
		for _, m := range state.Cube.Mappings {
			v.cubeMapped[m.ObjectID] = true
		}
	}
	v.search = v.searchElements()
	v.communities = &publishedCommunityState{}
	e.publishedViews.put(tenantID, versionID, version.ContentHash, v)
	return v, nil
}

func (v *PublishedReadView) validate(tenantID uint64) error {
	if v == nil || v.state == nil || v.versionID == "" {
		return invalidInput("缺少有效的发布读视图")
	}
	if v.tenantID != tenantID {
		return forbidden("发布读视图不属于当前租户")
	}
	return nil
}

// PublishedDomainScope resolves names/IDs ONLY against the pinned model, then
// intersects stable domain IDs with current existence and viewer grants. Empty
// bindings are rejected when enforcement is enabled, as in AuthorizedDomainScope.
// A failed/empty intersection is an error, never an empty slice meaning all.
func (e *Engine) PublishedDomainScope(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, domains []string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := view.validate(tenantID); err != nil {
		return nil, err
	}
	if e == nil || e.repo == nil {
		return nil, invalidInput("本体引擎不可用")
	}
	if e.cfg.EnforceDomainGrants {
		if len(domains) == 0 {
			return nil, forbidden("智能体未绑定业务域,已拒绝访问")
		}
		if strings.TrimSpace(userID) == "" {
			return nil, forbidden("无法确定当前用户,已拒绝访问")
		}
	}
	want := make(map[string]bool, len(domains))
	for _, d := range domains {
		want[d] = true
	}
	current, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	exists := make(map[string]bool, len(current))
	for _, d := range current {
		exists[d.ID] = true
	}
	allowed := make([]string, 0, len(view.state.Domains))
	for _, d := range view.state.Domains {
		if !exists[d.ID] || (len(domains) != 0 && !want[d.ID] && !want[d.Name]) {
			continue
		}
		if e.cfg.EnforceDomainGrants {
			role, err := e.domainRoleFor(ctx, tenantID, userID, callerBypassesDomainGrants(ctx), d.ID)
			if err != nil {
				return nil, err
			}
			if domainRoleRank(role) < domainRoleRank(GrantViewer) {
				continue
			}
		}
		allowed = append(allowed, d.ID)
	}
	if len(allowed) == 0 {
		return nil, forbidden("发布版本中的业务域不存在或当前用户无权限访问")
	}
	return allowed, nil
}

// No-userID model APIs recheck the authenticated caller on every invocation,
// including when handed a scope obtained before a grant was revoked.
func (e *Engine) publishedAllowedDomains(ctx context.Context, tenantID uint64, view *PublishedReadView, scope []string) (map[string]bool, error) {
	ids, err := e.PublishedDomainScope(ctx, tenantID, types.CallerFromContext(ctx).UserID, view, scope)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]bool, len(ids))
	for _, id := range ids {
		allowed[id] = true
	}
	return allowed, nil
}

func (v *PublishedReadView) findObject(name string, allowed map[string]bool) (Object, bool, error) {
	// IDs win over names/aliases. Names must resolve uniquely within this scope.
	if o, ok := v.objects[name]; ok && o.Status == ObjectPublished && allowed[o.DomainID] {
		return o, true, nil
	}
	var found Object
	matched := false
	for _, o := range v.state.Objects {
		if o.Status != ObjectPublished || !allowed[o.DomainID] || (!strings.EqualFold(o.Name, name) && !aliasEquals(o.Alias, name)) {
			continue
		}
		if matched && found.ID != o.ID {
			return Object{}, false, invalidInput("对象名称或别名存在歧义，请使用对象ID")
		}
		found, matched = o, true
	}
	return found, matched, nil
}

func (v *PublishedReadView) visibleRelation(r Relation, allowed map[string]bool) bool {
	from, fromOK := v.objects[r.FromObjectID]
	to, toOK := v.objects[r.ToObjectID]
	return r.Status == ObjectPublished && allowed[r.DomainID] && fromOK && toOK &&
		from.Status == ObjectPublished && to.Status == ObjectPublished && allowed[from.DomainID] && allowed[to.DomainID]
}

func (v *PublishedReadView) hitAttributes(objectID string) []HitAttr {
	attrs := v.attributes[objectID]
	out := make([]HitAttr, 0, len(attrs))
	for _, a := range attrs {
		out = append(out, HitAttr{ID: a.ID, Name: a.Name, Type: a.Type, Required: a.Required, Bind: a.Bind, Mask: a.Mask, Note: a.Note})
	}
	return out
}

// QueryPublishedView retains the publication's object/attribute/binding model,
// while applying current authorization, masks and stable connection resolution.
func (e *Engine) QueryPublishedView(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, object string, filters map[string]string, limit int, scope []string) (*QueryResult, error) {
	return e.queryPublishedView(ctx, tenantID, userID, view, object, filters, limit, scope, false)
}

// CountPublishedView answers "how many rows does this object have" against the
// pinned publication. It reuses every authorization, mask and connection check
// of QueryPublishedView: a count over rows the same caller cannot read would
// still disclose their number. Objects without a Cube mapping fall back to a
// synthesized COUNT(*); Cube-mapped objects use their published count metric, so
// no path bypasses the publication's own query contract.
func (e *Engine) CountPublishedView(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, object string, filters map[string]string, scope []string) (*QueryResult, error) {
	return e.queryPublishedView(ctx, tenantID, userID, view, object, filters, 0, scope, true)
}

func (e *Engine) queryPublishedView(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, object string, filters map[string]string, limit int, scope []string, count bool) (*QueryResult, error) {
	ids, err := e.PublishedDomainScope(ctx, tenantID, userID, view, scope)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]bool, len(ids))
	for _, id := range ids {
		allowed[id] = true
	}
	target, ok, err := view.findObject(object, allowed)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("发布版本中没有可访问的对象「%s」: %w", object, ErrNotFound)
	}
	if cubeMappedObject(view, target.ID) {
		if count {
			return e.countCubeObject(ctx, tenantID, userID, view, target, filters, scope)
		}
		return e.queryCubeObject(ctx, tenantID, userID, view, target, filters, limit, scope)
	}
	attrs, err := e.publishedQueryAttributes(ctx, tenantID, view, target.ID)
	if err != nil {
		return nil, err
	}
	// Attribute copies from the snapshot do not carry ObjectID. Stamp it so a
	// binding error raised inside the resolver can still name the object.
	for i := range attrs {
		if attrs[i].ObjectID == "" {
			attrs[i].ObjectID = target.ID
		}
	}
	if err := e.guardPublishedStructureDrift(ctx, tenantID, view, []string{target.ID}); err != nil {
		return nil, err
	}
	if attr, blocked := unmaskedPIIAttribute(attrs); blocked {
		return nil, invalidInput("对象「%s」包含未脱敏敏感属性「%s」：请先在治理页设置掩码/哈希并重新发布后再查询；受治理问数不会返回明文敏感值", target.Name, attr.Name)
	}
	resolver := func(ctx context.Context, tenantID uint64, _ string, attrs []Attribute) (*resolvedObjectQueryConnection, error) {
		return e.publishedQueryConnectionFor(ctx, tenantID, view, target.Name, attrs)
	}
	var result *QueryResult
	var queryErr error
	if count {
		result, queryErr = e.executeResolvedObjectCount(ctx, tenantID, object, attrs, filters, resolver)
	} else {
		result, queryErr = e.executeResolvedObjectQuery(ctx, tenantID, object, attrs, filters, limit, resolver)
	}

	// A source call can be slow. Revalidate live controls before returning any
	// data (or a source error which may contain data). The actual target domain
	// must still be present and authorized; another domain in the original
	// scope, or even one named like this domain's ID, cannot satisfy this check.
	ids, err = e.PublishedDomainScope(ctx, tenantID, userID, view, []string{target.DomainID})
	if err != nil {
		return nil, err
	}
	targetAllowed := false
	for _, id := range ids {
		if id == target.DomainID {
			targetAllowed = true
			break
		}
	}
	if !targetAllowed {
		return nil, forbidden("查询期间目标业务域已删除或访问权限已撤销，结果已丢弃")
	}
	// Resolve by the same immutable ID/target contract again, never by name.
	// Credentials are deliberately not compared: rotation alone remains valid.
	if _, err := e.publishedQueryConnectionFor(ctx, tenantID, view, target.Name, attrs); err != nil {
		return nil, err
	}
	currentAttrs, err := e.publishedQueryAttributes(ctx, tenantID, view, target.ID)
	if err != nil {
		return nil, err
	}
	// Both slices follow the frozen snapshot's attribute order. Re-masking the
	// old result cannot undo filters evaluated before a rule was tightened, and
	// reissuing the query would be an unrequested second external operation.
	for i, a := range currentAttrs {
		before, err := publishedMaskRank(attrs[i].Mask)
		if err != nil {
			return nil, err
		}
		after, err := publishedMaskRank(a.Mask)
		if err != nil {
			return nil, err
		}
		if after > before {
			return nil, invalidInput("查询期间脱敏规则已收紧，结果已丢弃，请重试")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if queryErr != nil {
		return nil, queryErr
	}
	return result, nil
}

// Prefer masking over hashing on conflict: hashes remain linkable across rows.
func publishedMaskRank(mask string) (int, error) {
	switch mask {
	case MaskNone:
		return 0, nil
	case MaskHash:
		return 1, nil
	case MaskMask:
		return 2, nil
	default:
		return 0, invalidInput("属性脱敏策略无效,已拒绝取数")
	}
}

func (e *Engine) publishedQueryAttributes(ctx context.Context, tenantID uint64, view *PublishedReadView, objectID string) ([]Attribute, error) {
	attrs := append([]Attribute(nil), view.attributes[objectID]...)
	// Missing workspace objects/attributes are allowed. A query failure is not
	// treated as absence, since that would silently discard stricter restrictions.
	current, err := e.repo.ListAttributesByObjectIDs(ctx, tenantID, []string{objectID})
	if err != nil {
		return nil, err
	}
	// Include all snapshot aliases of the column too, so their order cannot
	// cause a weaker mask to overwrite a stronger one in the common executor.
	rules := append(append([]Attribute(nil), attrs...), current...)
	for i := range attrs {
		rank, err := publishedMaskRank(attrs[i].Mask)
		if err != nil {
			return nil, err
		}
		for _, a := range rules {
			// The same physical column may be represented by a replacement
			// workspace attribute or by a renamed connection. Never let either
			// operation discard a stricter current mask on this object.
			sameColumn := bindColumnOf(a.Bind) != "" && strings.EqualFold(bindColumnOf(a.Bind), bindColumnOf(attrs[i].Bind))
			if a.ID != attrs[i].ID && !sameColumn && (a.Bind == "" || a.Bind != attrs[i].Bind) {
				continue
			}
			next, err := publishedMaskRank(a.Mask)
			if err != nil {
				return nil, err
			}
			if next > rank {
				attrs[i].Mask, rank = a.Mask, next
			}
		}
	}
	return attrs, nil
}

// publishedQueryConnection extends stable connection identity with the optional
// DB-only publication contract. Legacy DB snapshots require republication; live
// structure must never be used to manufacture a target for them.
func (e *Engine) publishedQueryConnection(ctx context.Context, tenantID uint64, view *PublishedReadView, attrs []Attribute) (*resolvedObjectQueryConnection, error) {
	return e.publishedQueryConnectionFor(ctx, tenantID, view, "", attrs)
}

// publishedQueryConnectionFor is publishedQueryConnection with the owning object
// name, so a resolution failure names the object instead of reporting "对象「」".
// Attribute copies in a snapshot do not carry ObjectID, so the ID cannot be
// recovered reliably from attrs alone.
func (e *Engine) publishedQueryConnectionFor(ctx context.Context, tenantID uint64, view *PublishedReadView, objectName string, attrs []Attribute) (*resolvedObjectQueryConnection, error) {
	conn, err := e.publishedConnectionFor(ctx, tenantID, view, objectName, attrs)
	if err != nil {
		return nil, err
	}
	resolved := &resolvedObjectQueryConnection{Connection: conn}
	if conn.Kind != ConnKindDB {
		return resolved, nil
	}
	for _, a := range attrs {
		if a.Bind == "" {
			continue
		}
		binding := view.bindings[a.ID]
		if binding.DBReadError != "" || binding.DBReadTarget == nil {
			// Say which attribute and why. The bare message told an agent only
			// "republish", so it retried the same call across rounds instead of
			// reporting the one broken binding to the user.
			reason := binding.DBReadError
			if reason == "" {
				reason = "缺少固定取数目标"
			}
			return nil, invalidInput("属性「%s」在发布版本中的取数绑定无效（%s）：请在业务建模中重新校验该属性的数据连接绑定，修复后重新发布", a.Name, reason)
		}
		if resolved.DBReadTarget == nil {
			copy := *binding.DBReadTarget
			resolved.DBReadTarget = &copy
		} else if *resolved.DBReadTarget != *binding.DBReadTarget {
			return nil, invalidInput("对象发布绑定跨越多个固定取数目标，请重新发布")
		}
	}
	if _, err := validateDBReadTarget(conn, resolved.DBReadTarget, attrs); err != nil {
		return nil, err
	}
	return resolved, nil
}

func (e *Engine) publishedConnection(ctx context.Context, tenantID uint64, view *PublishedReadView, attrs []Attribute) (*Connection, error) {
	return e.publishedConnectionFor(ctx, tenantID, view, "", attrs)
}

func (e *Engine) publishedConnectionFor(ctx context.Context, tenantID uint64, view *PublishedReadView, objectName string, attrs []Attribute) (*Connection, error) {
	subject := objectName
	if subject == "" {
		subject = attrsObjectID(attrs)
	}
	var conn *Connection
	for _, a := range attrs {
		if a.Bind == "" {
			continue
		}
		binding, ok := view.bindings[a.ID]
		if !ok || binding.Error != "" || binding.ConnectionID == "" || binding.TargetHash == "" {
			return nil, invalidInput("对象「%s」的属性「%s」发布绑定不可执行：请在业务建模中修复该属性的连接绑定后重新发布", subject, a.Name)
		}
		parts := strings.SplitN(a.Bind, ".", 3)
		if len(parts) != 3 || binding.ConnectionName != parts[0] {
			return nil, invalidInput("对象「%s」的属性「%s」发布绑定不完整：连接名与物理绑定不一致，请重新发布", subject, a.Name)
		}
		if conn == nil {
			var err error
			conn, err = e.repo.GetConnection(ctx, tenantID, binding.ConnectionID)
			if err != nil {
				return nil, fmt.Errorf("对象「%s」的发布绑定连接不可用: %w", subject, err)
			}
		}
		if conn.ID != binding.ConnectionID {
			return nil, invalidInput("对象「%s」的发布绑定跨越多个连接（属性「%s」属于另一个连接），暂不支持跨连接查询", subject, a.Name)
		}
		if conn.Status == ConnOff {
			return nil, forbidden(fmt.Sprintf("对象「%s」的发布绑定连接「%s」已停用：请在数据连接中启用后重试", subject, conn.Name))
		}
		if connectionTargetHash(conn) != binding.TargetHash {
			return nil, invalidInput("对象「%s」的发布绑定连接「%s」目标已变化（主机/库/结构或凭据被修改）：请在数据连接中重新测试并重新发布", subject, conn.Name)
		}
	}
	if conn == nil {
		return nil, invalidInput("对象「%s」在发布版本中没有可执行的物理字段绑定：该对象无法下推查询，请在业务建模中为其属性绑定数据源表字段并重新发布", subject)
	}
	return conn, nil
}

// TracePublishedView finds the shortest path between two published objects over
// the snapshot's relations, in both directions. Both endpoints and the
// relation's own domain must be currently visible; names are output only.
//
// Traversal is undirected on purpose. A relation is stored one way — 订单客户:
// 订单 → 客户 — but "how are customers and orders connected" is the same
// question whichever end you start from. Traversing only forwards made
// kg_trace_path("客户","订单") answer count=0 while kg_trace_path("订单","客户")
// found the edge, so a model asking about customer revenue concluded the two
// objects were unrelated and joined them by hand. A reverse step is labelled
// with the relation name so the direction stays visible in the answer.
func (e *Engine) TracePublishedView(ctx context.Context, tenantID uint64, view *PublishedReadView, from, to string, scope []string) ([][]string, error) {
	allowed, err := e.publishedAllowedDomains(ctx, tenantID, view, scope)
	if err != nil {
		return nil, err
	}
	start, ok, err := view.findObject(from, allowed)
	if err != nil {
		return nil, err
	}
	if !ok {
		return [][]string{}, nil
	}
	end, ok, err := view.findObject(to, allowed)
	if err != nil {
		return nil, err
	}
	if !ok {
		return [][]string{}, nil
	}
	adj := make(map[string][]Relation)
	for _, rel := range view.state.Relations {
		if !view.visibleRelation(rel, allowed) {
			continue
		}
		adj[rel.FromObjectID] = append(adj[rel.FromObjectID], rel)
		if rel.FromObjectID != rel.ToObjectID {
			adj[rel.ToObjectID] = append(adj[rel.ToObjectID], rel)
		}
	}
	type step struct {
		id   string
		path []string
	}
	queue := []step{{start.ID, []string{start.Name}}}
	visited := map[string]bool{start.ID: true}
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cur := queue[0]
		queue = queue[1:]
		if cur.id == end.ID {
			return [][]string{cur.path}, nil
		}
		if len(cur.path) > 12 {
			continue
		}
		for _, rel := range adj[cur.id] {
			// The edge is traversable from whichever end we are standing on.
			next := rel.ToObjectID
			if next == cur.id {
				next = rel.FromObjectID
			}
			if next == "" || visited[next] {
				continue
			}
			visited[next] = true
			path := append(append([]string(nil), cur.path...), rel.Name, view.objects[next].Name)
			queue = append(queue, step{next, path})
		}
	}
	return [][]string{}, nil
}

// SubgraphPublishedView preserves the phase-A center-domain boundary: neither
// a foreign-domain relation nor a foreign-domain endpoint can enter the BFS.
func (e *Engine) SubgraphPublishedView(ctx context.Context, tenantID uint64, view *PublishedReadView, center string, depth int, scope []string) (*Subgraph, error) {
	allowed, err := e.publishedAllowedDomains(ctx, tenantID, view, scope)
	if err != nil {
		return nil, err
	}
	object, ok, err := view.findObject(center, allowed)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("未找到已发布的对象: %s: %w", center, ErrNotFound)
	}
	if depth <= 0 || depth > 5 {
		depth = 2
	}
	centerOnly := map[string]bool{object.DomainID: true}
	adj := make(map[string][]Relation)
	for _, rel := range view.state.Relations {
		if !view.visibleRelation(rel, centerOnly) {
			continue
		}
		adj[rel.FromObjectID] = append(adj[rel.FromObjectID], rel)
		if rel.FromObjectID != rel.ToObjectID {
			adj[rel.ToObjectID] = append(adj[rel.ToObjectID], rel)
		}
	}
	node := func(o Object, n int) SubgraphNode {
		return SubgraphNode{Kind: "对象", ID: o.ID, Name: o.Name, DomainID: o.DomainID, DomainName: view.domains[o.DomainID].Name, Attributes: view.hitAttributes(o.ID), Depth: n}
	}
	out := &Subgraph{Center: object.Name, Nodes: []SubgraphNode{node(object, 0)}, Edges: []SubgraphEdge{}}
	visited, seenEdges := map[string]bool{object.ID: true}, map[string]bool{}
	level := []string{object.ID}
	for n := 0; n < depth && len(level) > 0; n++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		next := []string{}
		for _, id := range level {
			for _, rel := range adj[id] {
				if seenEdges[rel.ID] {
					continue
				}
				seenEdges[rel.ID] = true
				neighbor := rel.ToObjectID
				if neighbor == id {
					neighbor = rel.FromObjectID
				}
				out.Edges = append(out.Edges, SubgraphEdge{From: id, To: neighbor, Relation: rel.Name})
				if visited[neighbor] {
					continue
				}
				visited[neighbor] = true
				out.Nodes = append(out.Nodes, node(view.objects[neighbor], n+1))
				out.Depth = n + 1
				next = append(next, neighbor)
			}
		}
		level = next
	}
	return out, nil
}

// ActionsPublishedView describes actions from the snapshot; this is not an
// execution API. Approval, credentials and write execution remain separate.
func (e *Engine) ActionsPublishedView(ctx context.Context, tenantID uint64, view *PublishedReadView, scope []string) ([]PublishedActionSummary, error) {
	allowed, err := e.publishedAllowedDomains(ctx, tenantID, view, scope)
	if err != nil {
		return nil, err
	}
	out := []PublishedActionSummary{}
	for _, a := range view.state.Actions {
		if a.Status != ObjectPublished || !allowed[a.DomainID] {
			continue
		}
		target := ""
		if a.TargetObjectID != "" {
			o, ok := view.objects[a.TargetObjectID]
			if !ok || o.Status != ObjectPublished || !allowed[o.DomainID] {
				continue
			}
			target = o.Name
		}
		summary := PublishedActionSummary{ID: a.ID, Name: a.Name, DomainName: view.domains[a.DomainID].Name, TargetObject: target,
			Binding: a.Binding, Description: a.Description, Impact: ComposeActionImpact(&a)}
		// Decode per call so even nested enum maps/slices cannot mutate the view.
		if len(a.ParamsSchema) > 0 {
			var params []struct {
				Name        string `json:"name"`
				Label       string `json:"label"`
				Type        string `json:"type"`
				Required    bool   `json:"required"`
				EnumValues  []any  `json:"enumValues"`
				Description string `json:"desc"`
			}
			// Unsupported historical schemas stay readable. Capability checking
			// below rejects execution without making the whole list unavailable.
			_ = json.Unmarshal(a.ParamsSchema, &params)
			for _, p := range params {
				summary.Params = append(summary.Params, ActionParamView{Name: p.Name, Label: p.Label, Type: p.Type, Required: p.Required, EnumValues: p.EnumValues, Description: p.Description})
			}
		}
		if len(a.Conditions) > 0 {
			if err := json.Unmarshal(a.Conditions, &summary.Conditions); err != nil {
				return nil, invalidInput("发布行动条件格式无效")
			}
		}
		summary.ApprovalRequired = actionNeedsApproval(&a, nil)
		capabilityScope := make([]string, 0, len(allowed))
		for id := range allowed {
			capabilityScope = append(capabilityScope, id)
		}
		contract, capabilityErr := e.publishedActionContractDefinition(tenantID, view, a.ID, nil, capabilityScope)
		if capabilityErr == nil {
			summary.ApprovalRequired = actionNeedsApproval(&contract.Action, contract.RiskPolicy)
			_, capabilityErr = e.validateFrozenActionMode(ctx, tenantID, types.CallerFromContext(ctx).UserID, contract, false, false)
		}
		if capabilityErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			summary.ExecutionBlockReason = "行动执行能力不可用，请检查当前身份/域授权、生命周期、发布绑定与安全策略后重新发布或提交"
			if view.state.ActionCapability != publishedActionCapability {
				summary.ExecutionBlockReason = "此旧发布版本没有冻结行动执行契约，请重新发布"
			}
		} else {
			summary.Executable = true
		}
		if summary.ApprovalRequired {
			summary.ApprovalHint = "需人工审批；按此发布版本提交并冻结契约与参数，审批通过后仍复核实时授权与安全策略"
		} else {
			summary.ApprovalHint = "可执行能力不等于已执行；提交时冻结此发布契约并校验完整参数及当前授权"
		}
		out = append(out, summary)
	}
	return out, nil
}
