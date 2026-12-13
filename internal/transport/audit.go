package transport

import (
	"context"
	"database/sql"
	"log/slog"
	"mini-scada/internal/audit"
	"time"

	"github.com/gin-gonic/gin"
)

// The audit vocabulary, storage queries and CSV encoding live in internal/audit.
// This file keeps only what is coupled to the gin router: the middleware that
// records audited operations from literal route templates, plus the small
// aliases in-package callers and tests already use.

// auditAction and auditActions are the historical in-package names for the
// fixed vocabulary now owned by internal/audit.
type auditAction = audit.Action

var auditActions = audit.Actions

// auditRows is the audit retention window, owned by the audit domain package.
const auditRows = audit.Rows

// auditExportSlot is the process-wide single-audit-export guard. The handler
// itself is transport.AuditExport; it receives this gate from the composition
// root so a concurrent export can answer 429 without blocking.
var auditExportSlot = make(chan struct{}, 1)

// This is deliberately best-effort and separate from the operation transaction:
// a missing audit row does not imply the operation did not occur.
func (s *server) auditActions(c *gin.Context) {
	c.Next()
	action, ok := auditActions[c.Request.Method+" "+c.FullPath()]
	if !ok {
		return
	}
	outcome := "success"
	if c.Writer.Status() >= 400 {
		outcome = "failed"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	id := c.Param("id")
	if action.Action == "alarm_rule_create" {
		id = c.GetString(alarmCreatedAuditID)
	}
	if action.Action == "component_template_create" {
		id = c.GetString(componentTemplateAuditID)
	}
	if err := saveAudit(ctx, s.db, action, audit.SafeID(id), outcome); err != nil {
		slog.Warn("audit event could not be recorded")
	}
}

// saveAudit is the in-package write seam used by the middleware and existing
// transport tests; the insert plus 10,000-row retention transaction lives in
// internal/audit.Append.
func saveAudit(ctx context.Context, db *sql.DB, action auditAction, id, outcome string) error {
	return audit.Append(ctx, db, action, id, outcome)
}
