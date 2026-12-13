package transport

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"mini-scada/internal/audit"

	"github.com/gin-gonic/gin"
)

// auditExportTimeout bounds one audit export query and encoding pass.
const auditExportTimeout = 5 * time.Second

// AuditList returns the GET /api/v1/audit handler. Query parameters and the
// response wire shape stay in the transport boundary; row selection, redaction
// and pagination cursors are owned by internal/audit.
func AuditList(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := 50
		if raw := c.Query("limit"); raw != "" {
			v, err := strconv.Atoi(raw)
			if err != nil || v < 1 || v > 100 {
				Fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "limit 须为 1 至 100")
				return
			}
			limit = v
		}
		var before int64
		if raw := c.Query("before"); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 1 {
				Fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "before 无效")
				return
			}
			before = v
		}
		id, result := c.Query("objectId"), c.Query("outcome")
		if (id != "" && audit.SafeID(id) != id) || (result != "" && result != "success" && result != "failed") {
			Fail(c, 400, "VALIDATION_ERROR", "对象标识或操作结果无效")
			return
		}
		items, more, err := audit.ListScope(c.Request.Context(), db, before, limit, id, result)
		if err != nil {
			Fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "读取审计记录失败")
			return
		}
		// Keep the historical wire shape byte-for-byte: one JSON object per row and
		// a null cursor on the last page.
		rows := make([]gin.H, 0, len(items))
		for _, item := range items {
			rows = append(rows, gin.H{
				"id":         item.ID,
				"timeMs":     item.TimeMs,
				"action":     item.Action,
				"objectType": item.ObjectType,
				"objectId":   item.ObjectID,
				"outcome":    item.Outcome,
			})
		}
		var next any
		if more && len(rows) > 0 {
			next = rows[len(rows)-1]["id"]
		}
		OK(c, gin.H{"items": rows, "nextBefore": next})
	}
}

// AuditExport returns the POST /api/v1/audit/export handler. gate is the
// process-wide single-export guard, created by the composition root
// (internal/transport) and passed in so a second concurrent export can answer 429
// without blocking. Encoding, the 2 MiB cap and the CSV contract live in
// internal/audit; this handler owns headers, status codes and errors.
func AuditExport(db *sql.DB, gate chan struct{}) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		default:
			Fail(c, http.StatusTooManyRequests, "EXPORT_BUSY", "已有操作记录导出任务")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), auditExportTimeout)
		defer cancel()
		records, truncated, err := audit.ExportRows(ctx, db)
		if err != nil {
			Fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "读取操作记录失败")
			return
		}
		data, err := audit.EncodeCSV(records)
		if errors.Is(err, audit.ErrExportSize) {
			Fail(c, http.StatusRequestEntityTooLarge, "LIMIT_EXCEEDED", "操作记录导出超过大小限制")
			return
		}
		if err != nil {
			Fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "生成操作记录失败")
			return
		}
		c.Header("X-Audit-Truncated", strconv.FormatBool(truncated))
		c.Header("Content-Disposition", `attachment; filename="audit.csv"`)
		c.Header("Content-Type", "text/csv; charset=utf-8")
		c.Data(http.StatusOK, "text/csv; charset=utf-8", data)
	}
}
