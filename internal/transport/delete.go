package transport

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"

	"github.com/gin-gonic/gin"
)

// deleteBody carries the optimistic-concurrency token required by the API
// contract for every mutating configuration request, including DELETE.
type deleteBody struct {
	ExpectedVersion int `json:"expectedVersion"`
}

func bindExpectedVersion(c *gin.Context) (deleteBody, bool) {
	raw, e := io.ReadAll(c.Request.Body)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取请求失败")
		return deleteBody{}, false
	}
	var body deleteBody
	if json.Unmarshal(raw, &body) != nil {
		failFields(c, 400, "VALIDATION_ERROR", "请求体无效", [2]string{"body", "invalid_json"})
		return deleteBody{}, false
	}
	if body.ExpectedVersion < 1 {
		failFields(c, 400, "VALIDATION_ERROR", "expectedVersion 必填", [2]string{"expectedVersion", "required"})
		return deleteBody{}, false
	}
	return body, true
}

// deleteConnection preserves points and their historical identity by refusing
// to delete any connection that still has associated points.
func (s *server) deleteConnection(c *gin.Context) {
	body, valid := bindExpectedVersion(c)
	if !valid {
		return
	}
	tx, e := s.db.BeginTx(c.Request.Context(), nil)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "删除失败")
		return
	}
	defer tx.Rollback()
	var version, n int
	e = tx.QueryRow("SELECT version FROM connections WHERE id=?", c.Param("id")).Scan(&version)
	if errors.Is(e, sql.ErrNoRows) {
		fail(c, 404, "NOT_FOUND", "连接不存在")
		return
	}
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "删除失败")
		return
	}
	if version != body.ExpectedVersion {
		fail(c, 409, "CONFLICT", "版本不匹配")
		return
	}
	if e = tx.QueryRow("SELECT count(*) FROM points WHERE connection_id=?", c.Param("id")).Scan(&n); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "检查引用失败")
		return
	}
	if n > 0 {
		fail(c, 409, "CONFLICT", "连接仍有关联测点，不能删除")
		return
	}
	r, e := tx.Exec("DELETE FROM connections WHERE id=? AND version=?", c.Param("id"), body.ExpectedVersion)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "删除失败")
		return
	}
	n64, _ := r.RowsAffected()
	if n64 == 0 {
		fail(c, 409, "CONFLICT", "版本不匹配")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "删除失败")
		return
	}
	if s.collector != nil {
		if e = s.syncCollector(); e != nil {
			collectorApplyFailed(c, "连接已删除，但采集器同步失败")
			return
		}
	}
	s.captureHistoryTransition()
	ok(c, gin.H{})
}
func (s *server) archivePoint(c *gin.Context) {
	body, valid := bindExpectedVersion(c)
	if !valid {
		return
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	tx, e := s.db.BeginTx(c.Request.Context(), nil)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "归档失败")
		return
	}
	defer tx.Rollback()
	var version, n int
	e = tx.QueryRow("SELECT version FROM points WHERE id=? AND archived=0", c.Param("id")).Scan(&version)
	if errors.Is(e, sql.ErrNoRows) {
		fail(c, 404, "NOT_FOUND", "测点不存在或已归档")
		return
	}
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "归档失败")
		return
	}
	if version != body.ExpectedVersion {
		fail(c, 409, "CONFLICT", "版本不匹配")
		return
	}
	if e = tx.QueryRow("SELECT (SELECT count(*) FROM version_bindings WHERE point_id=?) + (SELECT count(*) FROM forwarder_points WHERE point_id=?)", c.Param("id"), c.Param("id")).Scan(&n); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "检查引用失败")
		return
	}
	if n > 0 {
		fail(c, 409, "CONFLICT", "测点仍被画面引用，不能归档")
		return
	}
	r, e := tx.Exec("UPDATE points SET archived=1,enabled=0,version=version+1,updated_ms=? WHERE id=? AND version=? AND archived=0", now(), c.Param("id"), body.ExpectedVersion)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "归档失败")
		return
	}
	count, _ := r.RowsAffected()
	if count == 0 {
		fail(c, 409, "CONFLICT", "版本不匹配")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "归档失败")
		return
	}
	s.collect()
	s.captureHistoryTransition()
	if s.collector != nil {
		if e = s.syncCollector(); e != nil {
			collectorApplyFailed(c, "测点已归档，但采集器同步失败")
			return
		}
	}
	ok(c, gin.H{})
}
