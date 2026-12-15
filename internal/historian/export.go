package historian

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
)

var errExportLimit = errors.New("export limit exceeded")
var errExportInvalid = errors.New("invalid export request")
var errExportPoint = errors.New("point not found")
var errExportHistory = errors.New("historian unavailable")

type historyReader interface {
	Query(context.Context, string, string, int64, int64, int) ([]Sample, bool, error)
}

// protectText prevents a spreadsheet from interpreting untrusted text as a formula.
func protectText(s string) string {
	trimmed := strings.TrimLeftFunc(s, unicode.IsSpace)
	if len(s) > 0 && (strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\r") || strings.HasPrefix(s, "\n") || len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0]))) {
		return "'" + s
	}
	return s
}
func exportValue(v any) string {
	if v == nil {
		return ""
	}
	if x, ok := v.(string); ok {
		return protectText(x)
	}
	return fmt.Sprint(v)
}
func exportCSV(ctx context.Context, db *sql.DB, reader historyReader, req historyRequest) ([]byte, error) {
	if len(req.PointIDs) == 0 || len(req.PointIDs) > 20 || req.Start.IsZero() || !req.End.After(req.Start) || (req.Mode != "" && req.Mode != "raw") || req.Cursor != "" || req.Limit < 1 || req.Limit > 10000 {
		return nil, errExportInvalid
	}
	var out bytes.Buffer
	out.Write([]byte{0xef, 0xbb, 0xbf})
	w := csv.NewWriter(&out)
	if e := w.Write([]string{"point_id", "name", "unit", "type", "time_utc", "source_time_utc", "received_time_utc", "quality", "raw_quality", "value"}); e != nil {
		return nil, e
	}
	remaining := req.Limit
	for _, id := range req.PointIDs {
		if _, e := path(id); e != nil {
			return nil, errExportInvalid
		}
		var name, unit, typ string
		e := db.QueryRowContext(ctx, "SELECT name,unit,type FROM points WHERE id=?", id).Scan(&name, &unit, &typ)
		if errors.Is(e, sql.ErrNoRows) {
			return nil, errExportPoint
		}
		if e != nil {
			return nil, e
		}
		if len(name) > 65536 || len(unit) > 65536 {
			return nil, errExportLimit
		}
		queryLimit := remaining
		if queryLimit == 0 {
			queryLimit = 1
		}
		samples, truncated, e := reader.Query(ctx, id, typ, req.Start.UnixMilli(), req.End.UnixMilli(), queryLimit)
		if e != nil {
			return nil, fmt.Errorf("%w: %v", errExportHistory, e)
		}
		if truncated || len(samples) > remaining {
			return nil, errExportLimit
		}
		for _, sample := range samples {
			value := exportValue(sample.Value)
			if len(value) > 65536 || len(sample.RawQuality) > 65536 {
				return nil, errExportLimit
			}
			fields := []string{id, protectText(name), protectText(unit), typ, time.UnixMilli(sample.TimeMS).UTC().Format(time.RFC3339Nano), time.UnixMilli(sample.SourceMS).UTC().Format(time.RFC3339Nano), time.UnixMilli(sample.ReceivedMS).UTC().Format(time.RFC3339Nano), sample.Quality, protectText(sample.RawQuality), value}
			if e = w.Write(fields); e != nil {
				return nil, e
			}
			w.Flush()
			if e = w.Error(); e != nil {
				return nil, e
			}
			if out.Len() > 16<<20 {
				return nil, errExportLimit
			}
		}
		remaining -= len(samples)
	}
	w.Flush()
	if e := w.Error(); e != nil {
		return nil, e
	}
	return out.Bytes(), nil
}
func registerHistoryExport(r *gin.RouterGroup, db *sql.DB, provider func() historyReader) {
	r.POST("/values/history/export", func(c *gin.Context) {
		fail := func(status int, code, msg string) {
			c.JSON(status, gin.H{"error": gin.H{"code": code, "message": msg, "details": []any{}}, "requestId": c.GetString("requestId")})
		}
		var req historyRequest
		if c.ShouldBindJSON(&req) != nil {
			fail(400, "VALIDATION_ERROR", "历史导出参数无效")
			return
		}
		store := provider()
		if store == nil {
			fail(503, "HISTORIAN_UNAVAILABLE", "历史库不可用")
			return
		}
		data, e := exportCSV(c.Request.Context(), db, store, req)
		if e != nil {
			switch {
			case errors.Is(e, errExportInvalid):
				fail(400, "VALIDATION_ERROR", "历史导出参数无效")
			case errors.Is(e, errExportPoint):
				fail(404, "NOT_FOUND", "点位不存在")
			case errors.Is(e, errExportLimit):
				fail(413, "EXPORT_LIMIT", "历史记录或导出文件超限，请缩小时间范围")
			case errors.Is(e, errExportHistory):
				fail(503, "HISTORIAN_UNAVAILABLE", "历史库查询失败")
			default:
				fail(500, "INTERNAL_ERROR", "导出失败")
			}
			return
		}
		c.Header("Content-Disposition", `attachment; filename="history.csv"`)
		c.Data(200, "text/csv; charset=utf-8", data)
	})
}
