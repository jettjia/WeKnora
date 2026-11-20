package router

// RegisterOntologyRoutes wires the knowledge-graph ontology modeling module
// (知识图谱 · 本体建模). This is the ONLY file the module adds inside the
// router package; router.go contributes a `DB *gorm.DB` field on RouterParams
// and the call below — everything else lives in internal/ontology (see its
// README.md for the upstream conflict surface).
//
// Failure policy (same as the semantic module): a misconfigured module must
// not take the whole app down, so registration errors are logged and the app
// boots without the module.

import (
	"context"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
)

// RegisterOntologyCubeAdmission is service-authenticated, independently of user
// sessions. Resolve the engine at request time because module registration occurs
// later in router construction.
func RegisterOntologyCubeAdmission(r *gin.Engine) {
	r.POST("/internal/ontology/cube/admit", func(c *gin.Context) {
		eng := ontology.Default()
		if eng == nil {
			c.AbortWithStatus(403)
			return
		}
		eng.CubeAdmission(c)
	})
}

// RegisterOntologyRoutes mounts /api/v1/ontology/* when ONTOLOGY_ENABLE is set.
func RegisterOntologyRoutes(v1 *gin.RouterGroup, db *gorm.DB, g *rbacGuards, twinRunExecutor types.TwinRunExecutor, specGenerator ontology.CQSpecGenerator) {
	if err := ontology.Register(v1, db, g.Viewer(), g.Contributor(), g.Admin(), twinRunExecutor); err != nil {
		logger.Errorf(context.Background(), "[ontology] module disabled due to error: %v", err)
		return
	}
	// M1：CQ 验证规格批量生成的 LLM seam；nil = 端点提示未配置生成模型。
	if eng := ontology.Default(); eng != nil && specGenerator != nil {
		eng.SetCQSpecGenerator(specGenerator)
	}
}
