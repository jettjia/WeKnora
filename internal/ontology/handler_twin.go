package ontology

// AI 数字孪生 HTTP 层:场景库 CRUD / 生成 / 发布 / 删除 / Skill 目录。
// 读=viewer;生成=contributor;发布/删除=admin;全部操作落审计。

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// ListTwinSkills 返回受控 Skill 目录(前端勾选用)。
func (h *Handler) ListTwinSkills(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"skills": TwinSkillsCatalog(),
		"base":   RecommendSkills(""),
	})
}

// ListTwinScenes 场景库列表(不含 HTML 正文)。
func (h *Handler) ListTwinScenes(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	scenes, err := h.engine.ListTwinScenes(c.Request.Context(), tenantID, c.Query("domainId"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, scenes)
}

// GenerateTwinScene 基于真实业务域快照生成孪生场景并入库。
func (h *Handler) GenerateTwinScene(c *gin.Context) {
	tenantID, uid, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var in TwinSceneGenInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误:" + err.Error()})
		return
	}
	scene, err := h.engine.GenerateTwinScene(c.Request.Context(), tenantID, uid, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, scene)
}

// GetTwinScene 场景详情(含 HTML 产物)。
func (h *Handler) GetTwinScene(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	scene, err := h.engine.GetTwinScene(c.Request.Context(), tenantID, c.Param("id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, scene)
}

// PublishTwinScene 发布场景(状态置为 published)。
func (h *Handler) PublishTwinScene(c *gin.Context) {
	tenantID, uid, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	scene, err := h.engine.PublishTwinScene(c.Request.Context(), tenantID, uid, c.Param("id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, scene)
}

// DeleteTwinScene 删除场景。
func (h *Handler) DeleteTwinScene(c *gin.Context) {
	tenantID, uid, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteTwinScene(c.Request.Context(), tenantID, uid, c.Param("id")); err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}