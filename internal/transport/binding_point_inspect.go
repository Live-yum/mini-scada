package transport

import (
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

const maxBindingPointInspect = 200

var bindingPointID = regexp.MustCompile("^[0-9a-f]{32}$")

// inspectBindingPoints is a metadata-only lookup for drawing diagnostics.
// Missing/archived IDs are omitted. Sample quality is queried independently
// from /values/latest, because a valid point can have no collected data yet.
func (s *server) inspectBindingPoints(c *gin.Context) {
	var v struct {
		PointIDs []string `json:"pointIds"`
	}
	if c.ShouldBindJSON(&v) != nil || len(v.PointIDs) == 0 || len(v.PointIDs) > maxBindingPointInspect {
		fail(c, 400, "VALIDATION_ERROR", "核对测点数量无效")
		return
	}
	seen := make(map[string]bool, len(v.PointIDs))
	args := make([]any, 0, len(v.PointIDs))
	for _, id := range v.PointIDs {
		if !bindingPointID.MatchString(id) {
			fail(c, 400, "VALIDATION_ERROR", "核对测点标识无效")
			return
		}
		if !seen[id] {
			seen[id] = true
			args = append(args, id)
		}
	}
	q := "SELECT id,name,code,enabled FROM points WHERE archived=0 AND id IN (" + strings.Repeat("?,", len(args)-1) + "?)"
	rows, e := s.db.QueryContext(c.Request.Context(), q, args...)
	if e != nil {
		queryError(c, e)
		return
	}
	defer rows.Close()
	items := make([]gin.H, 0, len(args))
	for rows.Next() {
		var id, name, code string
		var enabled int
		if e = rows.Scan(&id, &name, &code, &enabled); e != nil {
			queryError(c, e)
			return
		}
		items = append(items, gin.H{"id": id, "name": name, "code": code, "enabled": enabled != 0})
	}
	if e = rows.Err(); e != nil {
		queryError(c, e)
		return
	}
	ok(c, gin.H{"items": items})
}
