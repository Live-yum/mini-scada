package transport

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func (s *server) createSimulatedPoints(c *gin.Context) {
	var req struct {
		Prefix     string   `json:"prefix"`
		Count      int      `json:"count"`
		Kind       string   `json:"kind"`
		Min        *float64 `json:"min"`
		Max        *float64 `json:"max"`
		Step       float64  `json:"step"`
		IntervalMS int      `json:"intervalMs"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if c.ShouldBindJSON(&req) != nil || req.Count < 1 || req.Count > 5000 || req.IntervalMS < 100 || req.IntervalMS > 3600000 || req.Min == nil || req.Max == nil || *req.Min >= *req.Max || (req.Kind != "increment" && req.Kind != "decrement" && req.Kind != "random") {
		fail(c, 400, "VALIDATION_ERROR", "请检查数量、变化方式、数值范围和周期")
		return
	}
	req.Prefix = strings.TrimSpace(req.Prefix)
	if req.Prefix == "" || len(req.Prefix) > 80 || strings.ContainsAny(req.Prefix, "\x00\r\n") {
		fail(c, 400, "VALIDATION_ERROR", "名称前缀应为 1–80 字节")
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		queryError(c, err)
		return
	}
	defer tx.Rollback()
	var protocol string
	if err = tx.QueryRowContext(ctx, "SELECT protocol FROM connections WHERE id=?", id).Scan(&protocol); err != nil {
		queryError(c, err)
		return
	}
	if protocol != "simulator" {
		fail(c, 400, "VALIDATION_ERROR", "仅仿真通道可批量创建模拟点")
		return
	}
	var n int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM points WHERE connection_id=?", id).Scan(&n); err != nil {
		queryError(c, err)
		return
	}
	insert, err := tx.PrepareContext(ctx, `INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,history_mode,created_ms,updated_ms) VALUES(?,?,?,?,?,?,'float64',?,'off',?,?)`)
	if err != nil {
		queryError(c, err)
		return
	}
	defer insert.Close()
	epoch := now()
	src := map[string]any{"kind": req.Kind, "min": *req.Min, "max": *req.Max, "intervalMs": req.IntervalMS, "epochMs": epoch}
	batch := random(6)
	for i := 1; i <= req.Count; i++ {
		if req.Kind == "random" {
			src["seed"] = (epoch%1000000000000)*8192 + int64(i)
		} else {
			src["step"] = req.Step
		}
		raw, err := json.Marshal(src)
		if err != nil {
			fail(c, 400, "VALIDATION_ERROR", "仿真参数无效")
			return
		}
		source, _, err := canonicalSource(protocol, "float64", raw)
		if err != nil {
			fail(c, 400, "VALIDATION_ERROR", "请检查仿真数值范围和步长")
			return
		}
		code := fmt.Sprintf("SIM_%s_%04d", batch, i)
		name := fmt.Sprintf("%s%03d", req.Prefix, n+i)
		if _, err = insert.ExecContext(ctx, random(16), id, code, name, code, source, req.IntervalMS, epoch, epoch); err != nil {
			writeError(c, err)
			return
		}
	}
	if err = tx.Commit(); err != nil {
		writeError(c, err)
		return
	}
	if s.collector != nil {
		if err = s.syncCollector(); err != nil {
			collectorApplyFailed(c, "模拟点已创建，采集器同步失败，请刷新点位列表")
			return
		}
	}
	ok(c, gin.H{"created": req.Count})
}
