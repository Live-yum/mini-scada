package transport

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/audit"

	"github.com/gin-gonic/gin"
)

func (s *server) setAlarmRuleEnabled(c *gin.Context) {
	id := audit.SafeID(c.Param("id"))
	var request struct {
		Enabled         *bool  `json:"enabled"`
		ExpectedVersion string `json:"expectedVersion"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1024))
	decoder.DisallowUnknownFields()
	if id == "" || decoder.Decode(&request) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF || request.Enabled == nil {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警规则启停参数无效")
		return
	}
	version, valid := alarmSequence(request.ExpectedVersion)
	if !valid || version == 0 {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警规则配置版本无效")
		return
	}
	newVersion, err := (alarm.Store{DB: s.db}).SetEnabled(c.Request.Context(), id, version, *request.Enabled, time.Now().UTC())
	switch {
	case errors.Is(err, sql.ErrNoRows):
		fail(c, http.StatusNotFound, "NOT_FOUND", "报警规则不存在")
	case errors.Is(err, alarm.ErrRuleActive):
		fail(c, http.StatusConflict, "ALARM_ACTIVE", "报警仍激活，恢复后才能停用规则")
	case errors.Is(err, alarm.ErrRuleVersion), errors.Is(err, alarm.ErrAlarmConflict):
		fail(c, http.StatusConflict, "CONFLICT", "规则状态或配置已变化，请刷新后重试")
	case errors.Is(err, alarm.ErrRuleUnavailable):
		fail(c, http.StatusConflict, "CONFLICT", "已归档点位的规则不能启用")
	case err != nil:
		fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "无法更新报警规则")
	default:
		c.Header("Cache-Control", "private, no-store")
		ok(c, gin.H{"enabled": *request.Enabled, "configurationVersion": strconv.FormatInt(newVersion, 10)})
	}
}
