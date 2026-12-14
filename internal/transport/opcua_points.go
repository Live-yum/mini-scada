package transport

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

// Each batch commits atomically and triggers only one collector refresh.
func (s *server) importOPCUAPoints(c *gin.Context) {
	ctx := c.Request.Context()
	connection := c.Param("id")
	var req struct {
		Items []struct {
			Code   string          `json:"code"`
			Name   string          `json:"name"`
			Type   string          `json:"type"`
			Source json.RawMessage `json:"source"`
		} `json:"items"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	if c.ShouldBindJSON(&req) != nil || len(req.Items) == 0 || len(req.Items) > 100 {
		fail(c, 400, "VALIDATION_ERROR", "每批可导入 1 至 100 个点位")
		return
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		queryError(c, err)
		return
	}
	defer tx.Rollback()
	var protocol string
	if err = tx.QueryRowContext(ctx, "SELECT protocol FROM connections WHERE id=?", connection).Scan(&protocol); err != nil {
		queryError(c, err)
		return
	}
	if protocol != "opcua" {
		fail(c, 400, "VALIDATION_ERROR", "仅支持 OPC UA 通道")
		return
	}
	created := 0
	next := map[string]int{}
	for _, item := range req.Items {
		code := strings.TrimSpace(item.Code)
		name := strings.TrimSpace(item.Name)
		source, key, e := canonicalSource(protocol, item.Type, item.Source)
		switch item.Type {
		case "bool", "int32", "int64", "float32", "float64", "text":
		default:
			fail(c, 400, "VALIDATION_ERROR", "不支持的点位类型")
			return
		}
		if e != nil || len(code) == 0 || len(code) > 100 || len(name) == 0 || len(name) > 120 {
			fail(c, 400, "VALIDATION_ERROR", "点位名称、编码或地址无效")
			return
		}
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM points WHERE connection_id=? AND source_key=? AND archived=0)", connection, key).Scan(&exists); err != nil {
			queryError(c, err)
			return
		}
		if exists {
			continue
		}
		base := code
		for {
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM points WHERE code=?)", code).Scan(&exists); err != nil {
				queryError(c, err)
				return
			}
			if !exists {
				break
			}
			next[base]++
			suffix := "_" + strconv.Itoa(next[base]+1)
			prefix := base
			for len(prefix)+len(suffix) > 100 {
				_, size := utf8.DecodeLastRuneInString(prefix)
				prefix = prefix[:len(prefix)-size]
			}
			code = prefix + suffix
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,history_mode,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,'off',?,?)`, random(16), connection, code, name, key, source, item.Type, now(), now())
		if err != nil {
			writeError(c, err)
			return
		}
		created++
	}
	if err = tx.Commit(); err != nil {
		writeError(c, err)
		return
	}
	if created > 0 && s.collector != nil {
		if err = s.syncCollector(); err != nil {
			collectorApplyFailed(c, "点位已导入，但采集器同步失败")
			return
		}
	}
	ok(c, gin.H{"created": created, "skipped": len(req.Items) - created})
}
