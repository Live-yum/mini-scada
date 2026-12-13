package transport

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// Pinger is the database dependency required by the readiness probe.
// *sql.DB satisfies it; tests can substitute a stub.
type Pinger interface {
	Ping() error
}

// Check is one optional dependency reported by the readiness probe. Status must
// return one of "ok", "degraded", "unavailable", "unknown" or "not-configured".
// Optional dependencies never turn readiness into a failure: they degrade the
// reported status so an orchestrator restarts the process only for a broken
// core dependency (the database).
type Check struct {
	Name   string
	Status func(context.Context) (status string, detail string)
}

// Live is the liveness probe: the process can serve HTTP.
func Live(c *gin.Context) {
	OK(c, gin.H{"status": "live"})
}

// Ready is the readiness probe. The database is required: an unreachable
// database returns 503 and keeps the historical error envelope. Optional
// dependencies passed as checks are probed with a bounded timeout and reported
// individually so "ready", "degraded" and "unavailable" are distinguishable
// instead of a fixed "degraded".
func Ready(db Pinger, checks ...Check) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db.Ping() != nil {
			Fail(c, http.StatusServiceUnavailable, "UNAVAILABLE", "数据库不可用")
			return
		}
		probeCtx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		results := gin.H{}
		degraded := false
		for _, check := range checks {
			status, detail := "unknown", ""
			if check.Status != nil {
				status, detail = check.Status(probeCtx)
			}
			item := gin.H{"status": status}
			if detail != "" {
				item["detail"] = detail
			}
			results[check.Name] = item
			switch status {
			case "ok", "not-configured":
			default:
				degraded = true
			}
		}
		payload := gin.H{"status": "ready", "checkedAt": time.Now().UTC().UnixMilli()}
		if degraded {
			payload["status"] = "degraded"
		}
		if len(results) > 0 {
			payload["checks"] = results
		}
		OK(c, payload)
	}
}
