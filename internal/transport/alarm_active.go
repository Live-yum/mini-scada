package transport

import (
	"errors"
	"net/url"
	"strconv"

	"mini-scada/internal/alarm"

	"github.com/gin-gonic/gin"
)

func (s *server) listActiveAlarms(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	valid := err == nil && len(c.Request.URL.RawQuery) <= 512
	for key, values := range q {
		valid = valid && (key == "severity" || key == "ack" || key == "cursor" || key == "limit") && len(values) == 1 && values[0] != ""
	}
	limit := 25
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		valid = valid && err == nil && strconv.Itoa(n) == raw && n >= 1 && n <= 100
		limit = n
	}
	if !valid {
		fail(c, 400, "VALIDATION_ERROR", "活动报警筛选参数无效")
		return
	}
	page, err := (alarm.Store{DB: s.db}).Active(c.Request.Context(), alarm.Severity(q.Get("severity")), q.Get("ack"), q.Get("cursor"), limit)
	switch {
	case errors.Is(err, alarm.ErrAlarmInput):
		fail(c, 400, "VALIDATION_ERROR", "活动报警筛选或续页参数无效")
	case err != nil:
		fail(c, 500, "INTERNAL_ERROR", "无法读取活动报警")
	default:
		ok(c, page)
	}
}
