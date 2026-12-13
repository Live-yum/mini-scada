package transport

import (
	"math"

	"github.com/gin-gonic/gin"
)

// batchPoints applies a single change atomically to explicitly versioned points.
// Any stale version rolls the whole batch back.
func (s *server) batchPoints(c *gin.Context) {
	var req struct {
		Points []struct {
			ID      string `json:"id"`
			Version int    `json:"version"`
		} `json:"points"`
		Enabled     *bool    `json:"enabled"`
		HistoryMode *string  `json:"historyMode"`
		HistoryMS   *int     `json:"historyMs"`
		Deadband    *float64 `json:"deadband"`
		ScanMS      *int     `json:"scanMs"`
		// DeviceLabel 为可选设备标签：未提供（nil）表示保持原值，空串表示清空。
		DeviceLabel *string `json:"deviceLabel"`
	}
	if !readPatch(c, &req) {
		return
	}
	empty := req.Enabled == nil && req.HistoryMode == nil && req.HistoryMS == nil && req.Deadband == nil && req.ScanMS == nil && req.DeviceLabel == nil
	if len(req.Points) == 0 || len(req.Points) > 500 || empty ||
		(req.HistoryMode != nil && *req.HistoryMode != "off" && *req.HistoryMode != "interval" && *req.HistoryMode != "change" && *req.HistoryMode != "all") ||
		(req.HistoryMS != nil && (*req.HistoryMS < 100 || *req.HistoryMS > 86400000)) ||
		(req.ScanMS != nil && (*req.ScanMS < 100 || *req.ScanMS > 3600000)) ||
		(req.Deadband != nil && (math.IsNaN(*req.Deadband) || math.IsInf(*req.Deadband, 0) || *req.Deadband < 0)) ||
		(req.DeviceLabel != nil && !validDeviceLabelText(*req.DeviceLabel)) {
		fail(c, 400, "VALIDATION_ERROR", "批量操作参数无效")
		return
	}
	seen := make(map[string]bool, len(req.Points))
	for _, p := range req.Points {
		if p.ID == "" || len(p.ID) > 128 || p.Version < 1 || seen[p.ID] {
			fail(c, 400, "VALIDATION_ERROR", "测点标识或版本无效")
			return
		}
		seen[p.ID] = true
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	tx, err := s.db.BeginTx(c.Request.Context(), nil)
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "无法开始批量更新")
		return
	}
	defer tx.Rollback()
	for _, p := range req.Points {
		// device_label 用 CASE WHEN ? IS NULL 显式区分“未提供（保持原值）”与
		// “提供空串（清空）”：*string 为 nil 时占位符绑定 NULL，空串则是普通值，
		// 该语义在 SQL 中直接可读。
		result, err := tx.ExecContext(c.Request.Context(), `UPDATE points SET enabled=COALESCE(?,enabled),history_mode=COALESCE(?,history_mode),history_ms=COALESCE(?,history_ms),deadband=COALESCE(?,deadband),scan_ms=COALESCE(?,scan_ms),device_label=CASE WHEN ? IS NULL THEN device_label ELSE ? END,version=version+1,updated_ms=? WHERE id=? AND version=? AND archived=0`, req.Enabled, req.HistoryMode, req.HistoryMS, req.Deadband, req.ScanMS, req.DeviceLabel, req.DeviceLabel, now(), p.ID, p.Version)
		if err != nil {
			fail(c, 500, "INTERNAL_ERROR", "批量更新失败")
			return
		}
		n, err := result.RowsAffected()
		if err != nil {
			fail(c, 500, "INTERNAL_ERROR", "批量更新失败")
			return
		}
		if n != 1 {
			fail(c, 409, "CONFLICT", "测点已被修改或归档，请刷新后重试")
			return
		}
	}
	if err = tx.Commit(); err != nil {
		fail(c, 500, "INTERNAL_ERROR", "批量更新提交失败")
		return
	}
	if !s.refreshCollector(c) {
		return
	}
	ok(c, gin.H{"updated": len(req.Points)})
}
