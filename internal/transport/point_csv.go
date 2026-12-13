package transport

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

var pointCSVHeader = []string{"connection", "device", "code", "name", "address", "type", "unit", "aliases", "scan_ms", "history_mode", "history_ms", "deadband", "scale", "offset", "invert", "enabled", "protocol_options_json"}

func csvSafe(s string) string {
	if strings.ContainsAny(s, "\r\n\t") {
		return "'" + s
	}
	t := strings.TrimLeft(s, " \t")
	if len(t) > 0 && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
		return "'" + s
	}
	return s
}
func csvHeaders(c *gin.Context, name string) {
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Header("Content-Type", "text/csv; charset=utf-8")
}
func (s *server) pointTemplate(c *gin.Context) {
	csvHeaders(c, "points-template.csv")
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write([]byte{0xef, 0xbb, 0xbf})
	w := csv.NewWriter(c.Writer)
	_ = w.Write(pointCSVHeader)
	w.Flush()
}
func (s *server) exportPoints(c *gin.Context) {
	records, e := s.pointExportRows(c.Request.Context())
	if e != nil {
		if errors.Is(e, errExportTooLarge) {
			fail(c, 413, "LIMIT_EXCEEDED", "测点数据超过导出上限")
			return
		}
		fail(c, 500, "INTERNAL_ERROR", "导出测点失败")
		return
	}
	csvHeaders(c, "points.csv")
	c.Status(200)
	_, _ = c.Writer.Write([]byte{0xef, 0xbb, 0xbf})
	w := csv.NewWriter(c.Writer)
	_ = w.Write(pointCSVHeader)
	for _, r := range records {
		for i := range r {
			r[i] = csvSafe(r[i])
		}
		_ = w.Write(r)
	}
	w.Flush()
}

var errExportTooLarge = errors.New("point export exceeds size limit")

func (s *server) pointExportRows(ctx context.Context) ([][]string, error) {
	rows, e := s.db.QueryContext(ctx, `SELECT c.name,p.device_label,p.code,p.name,p.source_key,p.type,p.unit,COALESCE((SELECT json_group_array(alias) FROM point_aliases pa WHERE pa.point_id=p.id),'[]'),p.scan_ms,p.history_mode,p.history_ms,p.deadband,p.scale,p.offset,p.invert,p.enabled,p.source_json FROM points p JOIN connections c ON c.id=p.connection_id WHERE p.archived=0 ORDER BY p.code LIMIT 20001`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	records := [][]string{}
	totalBytes := 0
	for rows.Next() {
		var conn, device, code, name, address, typ, unit, aliases, mode, scale, offset, source string
		var scan, hist, invert, enabled int64
		var dead float64
		if e = rows.Scan(&conn, &device, &code, &name, &address, &typ, &unit, &aliases, &scan, &mode, &hist, &dead, &scale, &offset, &invert, &enabled, &source); e != nil {
			return nil, e
		}
		record := []string{conn, device, code, name, address, typ, unit, aliases, strconv.FormatInt(scan, 10), mode, strconv.FormatInt(hist, 10), strconv.FormatFloat(dead, 'g', -1, 64), scale, offset, strconv.FormatBool(invert != 0), strconv.FormatBool(enabled != 0), source}
		for _, v := range record {
			if len(v) > 65536 {
				return nil, errExportTooLarge
			}
			totalBytes += len(v)
		}
		if totalBytes > 32<<20 {
			return nil, errExportTooLarge
		}
		records = append(records, record)
		if len(records) > 20000 {
			return nil, errExportTooLarge
		}
	}
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	return records, nil
}
