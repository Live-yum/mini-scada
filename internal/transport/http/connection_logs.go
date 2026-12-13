package transport

import (
	"database/sql"
	"net/http"
	"strconv"

	"mini-scada/internal/connectionlog"

	"github.com/gin-gonic/gin"
)

// ConnectionLogs returns the GET /api/v1/logs handler. Query parameter
// validation and the historical wire shape stay in the transport boundary; the
// fixed vocabulary, time parsing, row selection and pagination cursors are
// owned by internal/connectionlog.
//
// Authentication, CSRF and the security headers stay in the transport
// composition root's middleware chain; this handler only runs inside the
// authenticated group.
func ConnectionLogs(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := 50
		if raw := c.Query("limit"); raw != "" {
			v, err := strconv.Atoi(raw)
			if err != nil || v < 1 || v > 100 {
				FailFields(c, http.StatusBadRequest, "VALIDATION_ERROR", "limit 须为 1 至 100", [2]string{"limit", "invalid"})
				return
			}
			limit = v
		}
		var before int64
		if raw := c.Query("before"); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 1 {
				FailFields(c, http.StatusBadRequest, "VALIDATION_ERROR", "before 无效", [2]string{"before", "invalid"})
				return
			}
			before = v
		}
		connFilter, connOK := c.GetQuery("connectionId")
		if connOK && !connectionlog.ValidConnectionID(connFilter) {
			FailFields(c, http.StatusBadRequest, "VALIDATION_ERROR", "connectionId 无效", [2]string{"connectionId", "invalid"})
			return
		}
		stateFilter, stateOK := c.GetQuery("state")
		if stateOK && !connectionlog.States[stateFilter] {
			FailFields(c, http.StatusBadRequest, "VALIDATION_ERROR", "state 无效", [2]string{"state", "invalid"})
			return
		}
		var from, to int64
		var err error
		if raw := c.Query("from"); raw != "" {
			if from, err = connectionlog.ParseTime(raw); err != nil {
				FailFields(c, http.StatusBadRequest, "VALIDATION_ERROR", "from 无效", [2]string{"from", "invalid"})
				return
			}
		}
		if raw := c.Query("to"); raw != "" {
			if to, err = connectionlog.ParseTime(raw); err != nil {
				FailFields(c, http.StatusBadRequest, "VALIDATION_ERROR", "to 无效", [2]string{"to", "invalid"})
				return
			}
		}
		if from != 0 && to != 0 && to < from {
			FailFields(c, http.StatusBadRequest, "VALIDATION_ERROR", "时间范围无效", [2]string{"to", "before_from"})
			return
		}
		items, more, err := connectionlog.List(c.Request.Context(), db, connectionlog.Query{
			ConnectionID: connFilter,
			State:        stateFilter,
			From:         from,
			To:           to,
			Before:       before,
			Limit:        limit,
		})
		if err != nil {
			Fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "读取连接日志失败")
			return
		}
		// Keep the historical wire shape byte-for-byte: one JSON object per row
		// with a string row ID, newest first, and a null cursor on the last page.
		rows := make([]gin.H, 0, len(items))
		for _, item := range items {
			rows = append(rows, gin.H{
				"id":           item.ID,
				"connectionId": item.ConnectionID,
				"timeMs":       item.TimeMs,
				"state":        item.State,
				"reason":       item.Reason,
			})
		}
		var next any
		if more && len(rows) > 0 {
			next = rows[len(rows)-1]["id"]
		}
		OK(c, gin.H{"items": rows, "nextBefore": next})
	}
}
