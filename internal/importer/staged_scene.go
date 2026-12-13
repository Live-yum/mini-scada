package importer

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/scada"
	"mini-scada/internal/storage/staging"
)

var stagedSceneLimiter = stagedAssetGate{worker: make(chan struct{}, 1), waiters: make(chan struct{}, 8), wait: 5 * time.Second}

func registerStagedScenes(group *gin.RouterGroup, db *sql.DB, dataDir string) {
	registerStagedScenesWithReader(group, db, dataDir, readStagedScene)
}

func registerStagedScenesWithReader(group *gin.RouterGroup, db *sql.DB, dataDir string, read func(string, string, string, string) ([]byte, *scada.Scene, error)) {
	group.GET("/imports/:id/screens/:screen/scene", func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		batch, screen := c.Param("id"), c.Param("screen")
		if !staging.ValidID(batch) || !staging.ValidID(screen) {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存画面不可用")
			return
		}
		release, err := stagedSceneLimiter.acquire(c.Request.Context())
		if err != nil {
			if c.Request.Context().Err() != nil {
				return
			}
			stageErr(c, http.StatusTooManyRequests, "IMPORT_BUSY", "暂存画面读取繁忙")
			return
		}
		defer release()
		key, version, err := stagedAssetState(c.Request.Context(), db, batch, screen)
		if err != nil {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存画面不可用")
			return
		}
		root, err := staging.Root(dataDir)
		if err != nil {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存画面不可用")
			return
		}
		raw, _, err := read(root, batch, screen, key)
		if err != nil {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存画面不可用")
			return
		}
		currentKey, currentVersion, err := stagedAssetState(c.Request.Context(), db, batch, screen)
		if err != nil || currentKey != key || currentVersion != version || c.Request.Context().Err() != nil {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存画面不可用")
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"scene": json.RawMessage(raw)}, "requestId": c.GetString("requestId")})
	})
}
