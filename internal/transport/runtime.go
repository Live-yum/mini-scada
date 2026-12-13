package transport

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"

	"mini-scada/internal/scada"

	"github.com/gin-gonic/gin"
)

// RegisterRuntime exposes published-screen values without accepting arbitrary point IDs.
func RegisterRuntime(r *gin.RouterGroup, s *server) {
	r.GET("/runtime/:slug/values", s.runtimeValues)
	r.GET("/runtime/:slug/point", s.runtimePointDetail)
	r.GET("/runtime/:slug/alarms", s.runtimeObjectAlarms)
	r.GET("/runtime/:slug/history", s.runtimePointHistory)
	r.GET("/runtime/:slug/history/multi", s.runtimePointHistoryMulti)
	r.GET("/runtime/:slug/navigation", s.runtimeNavigation)
}

func (s *server) runtimeValues(c *gin.Context) {
	version := c.Query("version")
	if len(version) != 32 {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "画面版本无效")
		return
	}
	// A single SQL statement selects the current published version and its bindings;
	// action-only references do not grant access to current values.
	// The binding cap is owned by scada (internal/scada/limits.go): fetch one
	// extra row only to detect overflow with the same number the publish gate
	// enforces, so a published screen can never hit this error.
	rows, err := s.db.QueryContext(c.Request.Context(), fmt.Sprintf(`SELECT DISTINCT b.point_id FROM screens s LEFT JOIN version_bindings b ON b.version_id=s.published_version_id AND b.property NOT LIKE 'action:%%' WHERE s.slug=? AND s.published_version_id=? ORDER BY b.point_id LIMIT %d`, scada.MaxRuntimeBindings+2), c.Param("slug"), version)
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取画面绑定失败")
		return
	}
	ids := make([]string, 0)
	found := false
	for rows.Next() {
		var id sql.NullString
		if rows.Scan(&id) != nil {
			rows.Close()
			fail(c, 500, "INTERNAL_ERROR", "读取画面绑定失败")
			return
		}
		found = true
		if id.Valid {
			ids = append(ids, id.String)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取画面绑定失败")
		return
	}
	if !found {
		fail(c, http.StatusConflict, "SCENE_CHANGED", "画面已取消发布或版本已变化，请重新加载")
		return
	}
	if len(ids) > scada.MaxRuntimeBindings {
		fail(c, http.StatusBadRequest, "TOO_MANY_BINDINGS", fmt.Sprintf("画面绑定点位超过 %d，无法加载实时值", scada.MaxRuntimeBindings))
		return
	}
	items := make([]gin.H, len(ids))
	s.mu.Lock()
	for i, id := range ids {
		if sample, found := s.values[id]; found {
			items[i] = sample
		}
	}
	s.mu.Unlock()
	if s.collector != nil {
		collected := s.collector.Latest(ids)
		for i := range ids {
			if items[i] == nil && i < len(collected) && collected[i].Quality != "unknown" {
				b, _ := json.Marshal(collected[i])
				_ = json.Unmarshal(b, &items[i])
			}
		}
	}
	for i, id := range ids {
		if items[i] == nil {
			items[i] = gin.H{"pointId": id, "value": nil, "quality": "unknown"}
		}
	}
	c.Header("Cache-Control", "private, no-store")
	ok(c, gin.H{"versionId": version, "items": items})
}
