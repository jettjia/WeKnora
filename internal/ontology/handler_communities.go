package ontology

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
)

// ListDomainCommunities 返回当前发布版本下单域的社区摘要(读,viewer)。
// 只水合不构建:构建发生在发布后与本域重建端点;无行时返回空列表并附
// built=false,前端据此提示"随下次发布生成或点重建"。
func (h *Handler) ListDomainCommunities(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	domainID := pathID(c)
	if !h.requireDomainViewer(c, tenantID, userID, domainID) {
		return
	}
	ctx := c.Request.Context()
	view, err := h.engine.LoadPublishedReadView(ctx, tenantID, "")
	if err != nil {
		h.fail(c, err)
		return
	}
	// 只读水合:无写入(发布读路径零写入纪律)。
	h.engine.ensureCommunityState(ctx, tenantID, view)
	rows, err := h.engine.repo.ListCommunitySummariesByDomain(ctx, tenantID, view.VersionID(), domainID)
	if err != nil {
		h.fail(c, err)
		return
	}
	type communityView struct {
		CommunityID string               `json:"communityId"`
		MemberCount int                  `json:"memberCount"`
		Members     []CommunityMemberRef `json:"members"`
		Summary     string               `json:"summary"`
		Model       string               `json:"model"`
		BuiltAt     string               `json:"builtAt"`
	}
	out := make([]communityView, 0, len(rows))
	for _, row := range rows {
		v := communityView{
			CommunityID: row.CommunityID,
			MemberCount: row.MemberCount,
			Summary:     row.Summary,
			Model:       row.Model,
			BuiltAt:     row.BuiltAt.Format("2006-01-02T15:04:05Z07:00"),
		}
		var refs []CommunityMemberRef
		if json.Unmarshal(row.MemberRefs, &refs) == nil {
			v.Members = refs
		}
		out = append(out, v)
	}
	c.JSON(http.StatusOK, gin.H{"versionId": view.VersionID(), "built": len(out) > 0, "communities": out})
}

// RebuildDomainCommunities 显式重建当前发布版本的社区摘要(写,contributor)。
// 抽取式同步返回;LLM 升级后台进行,不阻塞响应。
func (h *Handler) RebuildDomainCommunities(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if pathID(c) == "" {
		writeError(c, http.StatusBadRequest, gin.H{"error": "domain id required"})
		return
	}
	n, err := h.engine.RebuildCommunitySummaries(c.Request.Context(), tenantID, "")
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "communities": n})
}
