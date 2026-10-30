package ontology

// 场景分享链接:租户内能力型链接。
//
// 安全边界(与 ACL 一致):
//   - 分享不绕过登录:访问者必须已认证,且仍需要该业务域的查看权限。
//   - 分享只绕过“场景可见范围”,用于把私有/指定成员场景发给已有数据权限的同事。
//   - 链接绑定发布版本,创建时冻结;令牌只存 SHA-256,明文只返回一次。
//   - 链接可撤销、必过期;创建者若失去域权限,其非管理员链接自动失效。

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"
)

const (
	twinShareTokenPrefix   = "tw_"
	twinShareDefaultExpiry = 7 * 24 * time.Hour
	twinShareMaxExpiry     = 90 * 24 * time.Hour
	twinShareMinExpiry     = time.Hour
)

// TwinShareTokenHeader carries the capability token on API calls. The raw
// token must never travel in a URL path: the access logger records paths, and
// a leaked log line would defeat hash-only storage.
const TwinShareTokenHeader = "X-Twin-Share-Token"

func twinNewShareToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token := twinShareTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	return token, twinShareTokenHash(token), nil
}

func twinShareTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func twinShareView(s *TwinSceneShare) TwinSceneShareView {
	status := TwinShareActive
	switch {
	case s.RevokedAt != nil:
		status = TwinShareRevoked
	case !s.ExpiresAt.After(time.Now()):
		status = TwinShareExpired
	}
	prefix := s.TokenPrefix
	if len(prefix) > 10 {
		prefix = prefix[:10]
	}
	return TwinSceneShareView{
		ID: s.ID, SceneID: s.SceneID, VersionID: s.VersionID,
		TokenPrefix: prefix, Status: status, ExpiresAt: s.ExpiresAt,
		RevokedAt: s.RevokedAt, LastAccessAt: s.LastAccessAt,
		AccessCount: s.AccessCount, CreatedBy: s.CreatedBy, CreatedAt: s.CreatedAt,
	}
}

// twinCanAccessSceneData is the data boundary without the scene-visibility
// narrowing. Share links use it so they never widen data access.
func (e *Engine) twinCanAccessSceneData(ctx context.Context, tenantID uint64, userID string, isAdmin bool, scene *TwinScene) bool {
	if scene == nil || userID == "" {
		return false
	}
	if isAdmin || scene.CreatedBy == userID {
		return true
	}
	role, err := e.twinRole(ctx, tenantID, userID, false, scene.DomainID)
	return err == nil && twinRoleAtLeastViewer(role)
}

func (e *Engine) CreateTwinSceneShare(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string, in TwinShareCreateInput) (*TwinSceneShareCreated, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权分享该场景")
	}

	versionID := strings.TrimSpace(in.VersionID)
	if versionID == "" {
		if scene.Status != TwinScenePublished || scene.CurrentVersionID == "" {
			return nil, twinConflict("场景尚未发布,发布后才能创建分享链接")
		}
		versionID = scene.CurrentVersionID
	}
	version, err := e.repo.GetTwinVersion(ctx, tenantID, versionID)
	if err != nil {
		return nil, err
	}
	if version.SceneID != scene.ID {
		return nil, twinInvalid("版本不属于该场景")
	}
	if version.PublishedAt == nil {
		return nil, twinConflict("只能分享已发布过的版本")
	}

	expiry := time.Duration(in.ExpiresInHours) * time.Hour
	if in.ExpiresInHours == 0 {
		expiry = twinShareDefaultExpiry
	}
	if expiry < twinShareMinExpiry || expiry > twinShareMaxExpiry {
		return nil, twinInvalid("分享有效期需在 1 小时到 90 天之间")
	}

	token, hash, err := twinNewShareToken()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	share := &TwinSceneShare{
		ID: newID(), TenantID: tenantID, SceneID: scene.ID,
		TokenHash: hash, TokenPrefix: token[:10], VersionID: version.ID,
		ExpiresAt: now.Add(expiry), CreatedBy: userID,
		CreatedIsAdmin: isAdmin, CreatedAt: now,
	}
	if err := e.repo.CreateTwinSceneShare(ctx, share); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinShareCreate, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "versionId": version.ID,
		"tokenPrefix": share.TokenPrefix, "expiresAt": share.ExpiresAt,
	})
	return &TwinSceneShareCreated{TwinSceneShareView: twinShareView(share), Token: token}, nil
}

func (e *Engine) ListTwinSceneShares(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string) ([]TwinSceneShareView, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权查看该场景的分享链接")
	}
	shares, err := e.repo.ListTwinSceneShares(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	out := make([]TwinSceneShareView, 0, len(shares))
	for i := range shares {
		out = append(out, twinShareView(&shares[i]))
	}
	return out, nil
}

func (e *Engine) RevokeTwinSceneShare(ctx context.Context, tenantID uint64, userID string, isAdmin bool, shareID string) error {
	share, err := e.repo.GetTwinSceneShare(ctx, tenantID, shareID)
	if err != nil {
		return err
	}
	scene, err := e.repo.GetTwinScene(ctx, tenantID, share.SceneID)
	if err != nil {
		return err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return twinForbidden("无权撤销该分享链接")
	}
	now := time.Now()
	if err := e.repo.RevokeTwinSceneShare(ctx, tenantID, scene.ID, shareID, now); err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, AuditTwinShareRevoke, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "shareId": share.ID, "tokenPrefix": share.TokenPrefix,
	})
	return nil
}

// resolveTwinShare validates the capability and the caller's data access. It
// intentionally has no side effects so render and open can share it.
func (e *Engine) resolveTwinShare(ctx context.Context, tenantID uint64, userID string, isAdmin bool, token string) (*TwinSceneShare, *TwinScene, *TwinSceneVersion, error) {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 128 {
		return nil, nil, nil, ErrNotFound
	}
	share, err := e.repo.GetTwinSceneShareByTokenHash(ctx, tenantID, twinShareTokenHash(token))
	if err != nil {
		return nil, nil, nil, err
	}
	now := time.Now()
	if share.RevokedAt != nil {
		return nil, nil, nil, twinGone("分享链接已撤销")
	}
	if !share.ExpiresAt.After(now) {
		return nil, nil, nil, twinGone("分享链接已过期")
	}
	scene, err := e.repo.GetTwinScene(ctx, tenantID, share.SceneID)
	if err != nil {
		return nil, nil, nil, twinGone("分享的场景已删除")
	}
	if scene.Status == TwinSceneArchived {
		return nil, nil, nil, twinGone("分享的场景已归档")
	}
	if !e.twinCanAccessSceneData(ctx, tenantID, userID, isAdmin, scene) {
		return nil, nil, nil, twinForbidden("无权查看该场景的数据,请联系场景负责人申请域权限")
	}
	// If the creator was not an admin, their access must still exist. This
	// closes the "shared once, then offboarded" hole without inventing an
	// admin lookup the ontology module does not own. A tenant admin may still
	// recover the link for incident response.
	if !isAdmin && !share.CreatedIsAdmin && share.CreatedBy != userID {
		if !e.twinCanAccessSceneData(ctx, tenantID, share.CreatedBy, false, scene) {
			return nil, nil, nil, twinGone("分享创建者已失去该场景的数据权限")
		}
	}
	version, err := e.repo.GetTwinVersion(ctx, tenantID, share.VersionID)
	if err != nil {
		return nil, nil, nil, twinGone("分享的版本已删除")
	}
	if version.SceneID != scene.ID || version.PublishedAt == nil {
		return nil, nil, nil, twinGone("分享的版本不再可用")
	}
	return share, scene, version, nil
}

func (e *Engine) OpenTwinShare(ctx context.Context, tenantID uint64, userID string, isAdmin bool, token string) (*TwinShareOpen, error) {
	share, scene, version, err := e.resolveTwinShare(ctx, tenantID, userID, isAdmin, token)
	if err != nil {
		return nil, err
	}
	// Count the landing view; the data-delivery audit is written by Render.
	_ = e.repo.TouchTwinSceneShare(ctx, tenantID, share.ID, time.Now())
	return &TwinShareOpen{
		Share:   twinShareView(share),
		Scene:   TwinSceneView{TwinScene: *scene},
		Version: twinVersionSummary(version),
	}, nil
}

func (e *Engine) RenderTwinShare(ctx context.Context, tenantID uint64, userID string, isAdmin bool, token string) (string, error) {
	share, scene, version, err := e.resolveTwinShare(ctx, tenantID, userID, isAdmin, token)
	if err != nil {
		return "", err
	}
	html, err := e.renderTwinVersion(ctx, tenantID, userID, isAdmin, scene, version.ID)
	if err != nil {
		return "", err
	}
	e.audit(ctx, tenantID, userID, AuditTwinShareAccess, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "shareId": share.ID, "tokenPrefix": share.TokenPrefix,
		"versionId": version.ID,
	})
	return html, nil
}
