package ontology

// 提问者权限边界。
//
// 智能体配置里的 KgDomains 只回答"这个智能体可以碰哪些域"——它是能力边界,
// 不是人的权限边界。同一智能体被多个用户使用时,必须再按提问者本人在目标域
// 的授权裁剪;否则任何能使用该智能体的人都能拿到绑定域的全部数据。
//
// 本文件的检查用于两层:
//  1. agent 工具层:先按用户授权裁剪 KgDomains,再调用引擎;
//  2. 引擎数据入口(ExecuteObjectQueryScoped/RunAction):即使绕过工具层,
//     仍然在目标域上再检查一次。
//
// 域授权是 user / role 主体;group 主体目前没有成员解析,不计入有效角色
// (与治理页现有 domainRoleFor 语义一致),需要在产品上明确为暂不支持。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// AuthorizedDomainScope 把智能体绑定的域解析成"当前用户有权访问的域 ID"。
// 开启强制后,未授权域会被剪掉;全部未授权则返回 ErrForbidden。
func (e *Engine) AuthorizedDomainScope(
	ctx context.Context, tenantID uint64, userID string, domains []string, requiredRole string,
) ([]string, error) {
	if e == nil || !e.cfg.EnforceDomainGrants {
		return domains, nil
	}
	if domainRoleRank(requiredRole) == 0 {
		return nil, invalidInput("未知域角色: %s", requiredRole)
	}
	if len(domains) == 0 {
		return nil, forbidden("智能体未绑定业务域,已拒绝访问")
	}
	if strings.TrimSpace(userID) == "" {
		return nil, forbidden("无法确定当前用户,已拒绝访问")
	}
	all, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	matched := filterDomainsByNameOrID(all, domains)
	if len(matched) == 0 {
		return nil, forbidden("智能体绑定的业务域不存在或无权限访问")
	}
	isAdmin := callerBypassesDomainGrants(ctx)
	allowed := make([]string, 0, len(matched))
	for i := range matched {
		role, err := e.domainRoleFor(ctx, tenantID, userID, isAdmin, matched[i].ID)
		if err != nil {
			return nil, err
		}
		if domainRoleRank(role) >= domainRoleRank(requiredRole) {
			allowed = append(allowed, matched[i].ID)
		}
	}
	if len(allowed) == 0 {
		return nil, forbidden("当前用户无权访问该智能体绑定的业务域(需要 " + domainRoleLabel(requiredRole) + " 及以上域授权)")
	}
	return allowed, nil
}

// AuthorizeDomainAccess 在单个域上校验提问者角色。用于引擎数据入口的
// defense-in-depth:工具层已裁剪过,这里仍不信任调用方。
func (e *Engine) AuthorizeDomainAccess(
	ctx context.Context, tenantID uint64, userID, domainID, requiredRole string,
) error {
	if e == nil || !e.cfg.EnforceDomainGrants {
		return nil
	}
	if domainRoleRank(requiredRole) == 0 {
		return invalidInput("未知域角色: %s", requiredRole)
	}
	if strings.TrimSpace(domainID) == "" {
		return forbidden("缺少业务域,已拒绝访问")
	}
	if strings.TrimSpace(userID) == "" {
		return forbidden("无法确定当前用户,已拒绝访问")
	}
	isAdmin := callerBypassesDomainGrants(ctx)
	role, err := e.domainRoleFor(ctx, tenantID, userID, isAdmin, domainID)
	if err != nil {
		return err
	}
	if domainRoleRank(role) < domainRoleRank(requiredRole) {
		return forbidden("当前用户无权访问该业务域(需要 " + domainRoleLabel(requiredRole) + " 及以上域授权)")
	}
	return nil
}

// AuthorizeObjectAccess 解析对象所属域后做 viewer/editor 校验。
// 供 REST 的 object 路由(实例浏览/下推预览/实例图)使用;未能解析对象
// 时返回 ErrNotFound,不把"对象不存在"和"无域授权"混成同一个响应。
func (e *Engine) AuthorizeObjectAccess(
	ctx context.Context, tenantID uint64, userID, objectID, requiredRole string,
) error {
	if e == nil || !e.cfg.EnforceDomainGrants {
		return nil
	}
	o, err := e.repo.GetObject(ctx, tenantID, objectID)
	if err != nil {
		return ErrNotFound
	}
	return e.AuthorizeDomainAccess(ctx, tenantID, userID, o.DomainID, requiredRole)
}

func forbidden(msg string) error {
	return fmt.Errorf("%w: %s", ErrForbidden, msg)
}

// AuthorizeVersionAccess gates a whole-publication read (version snapshot, version
// diff, package export). A version is tenant-wide and contains every domain, so
// there is no single domain to check. The rule is: the caller must be able to
// see at least one domain in the publication. That keeps the studio usable for a
// viewer who was granted one domain, while a caller with no grants at all — the
// account that must not download the whole model — is refused.
func (e *Engine) AuthorizeVersionAccess(
	ctx context.Context, tenantID uint64, userID, versionID, requiredRole string,
) error {
	if e == nil || !e.cfg.EnforceDomainGrants {
		return nil
	}
	if domainRoleRank(requiredRole) == 0 {
		return invalidInput("未知域角色: %s", requiredRole)
	}
	if strings.TrimSpace(userID) == "" {
		return forbidden("无法确定当前用户,已拒绝访问")
	}
	// Resolve the domains the *version* actually contains, so a caller cannot
	// satisfy the check with a grant on a domain the version never mentions.
	domains, err := e.versionDomainIDs(ctx, tenantID, versionID)
	if err != nil {
		return err
	}
	if len(domains) == 0 {
		return forbidden("该版本不包含任何业务域,已拒绝访问")
	}
	if callerBypassesDomainGrants(ctx) {
		return nil
	}
	for _, domainID := range domains {
		role, err := e.domainRoleFor(ctx, tenantID, userID, false, domainID)
		if err != nil {
			return err
		}
		if domainRoleRank(role) >= domainRoleRank(requiredRole) {
			return nil
		}
	}
	return forbidden("当前用户在该发布版本的所有业务域上都没有授权,已拒绝访问")
}

// versionDomainIDs lists the distinct domain IDs a version snapshot carries.
func (e *Engine) versionDomainIDs(ctx context.Context, tenantID uint64, versionID string) ([]string, error) {
	if strings.TrimSpace(versionID) == "" {
		return nil, invalidInput("缺少版本标识")
	}
	v, err := e.repo.GetVersion(ctx, tenantID, versionID)
	if err != nil {
		return nil, ErrNotFound
	}
	var state elementState
	if err := json.Unmarshal(v.Snapshot, &state); err != nil {
		return nil, invalidInput("版本快照解析失败")
	}
	seen := make(map[string]bool, len(state.Domains))
	out := make([]string, 0, len(state.Domains))
	for _, d := range state.Domains {
		if d.ID != "" && !seen[d.ID] {
			seen[d.ID] = true
			out = append(out, d.ID)
		}
	}
	return out, nil
}

// callerBypassesDomainGrants:空间管理员与系统管理员不受域 grant 限制。
func callerBypassesDomainGrants(ctx context.Context) bool {
	return types.CallerFromContext(ctx).Role.HasPermission(types.TenantRoleAdmin) ||
		types.IsSystemAdminFromContext(ctx)
}

func domainRoleRank(role string) int {
	switch role {
	case "admin":
		return 4
	case GrantOwner:
		return 3
	case GrantEditor:
		return 2
	case GrantViewer:
		return 1
	default:
		return 0
	}
}

func domainRoleLabel(role string) string {
	switch role {
	case GrantOwner:
		return "owner"
	case GrantEditor:
		return "editor"
	case GrantViewer:
		return "viewer"
	default:
		return role
	}
}
