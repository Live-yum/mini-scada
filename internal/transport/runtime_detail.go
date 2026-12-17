package transport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

var runtimeIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
var runtimeSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
var errRuntimeSceneChanged = errors.New("runtime scene changed")
var errRuntimePointNotFound = errors.New("runtime point not found")
var errRuntimePointAmbiguous = errors.New("runtime point is ambiguous")

// queryRuntimePoint authorizes the object against the current published version
// and resolves a unique, ordinary binding. No point ID is accepted from the
// client. The publish pointer is checked again after sampling to prevent a
// stale response when a version changes while a sample is being read.
func queryRuntimePoint(ctx context.Context, db *sql.DB, slug, version, objectID string, readSample func(string) gin.H) (gin.H, error) {
	return queryRuntimePointProperty(ctx, db, slug, version, objectID, "", readSample)
}

// queryRuntimePointProperty resolves a point from one binding property. An empty
// property keeps the ordinary-binding rule; "action:popup"/"action:history"
// resolve only the explicitly published action binding for the object.
func queryRuntimePointProperty(ctx context.Context, db *sql.DB, slug, version, objectID, property string, readSample func(string) gin.H) (gin.H, error) {
	filter := `b.property NOT LIKE 'action:%'`
	args := []any{objectID, slug, version}
	if property != "" {
		filter = `b.property=?`
		args = []any{objectID, property, slug, version}
	}
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT b.point_id,p.code,p.name,p.type,p.unit FROM screens s LEFT JOIN version_bindings b ON b.version_id=s.published_version_id AND b.object_id=? AND `+filter+` LEFT JOIN points p ON p.id=b.point_id AND p.archived=0 WHERE s.slug=? AND s.published_version_id=? ORDER BY b.point_id LIMIT 2`, args...)
	if err != nil {
		return nil, err
	}
	var id, code, name, typ, unit sql.NullString
	count, found := 0, false
	for rows.Next() {
		var i, c, n, t, u sql.NullString
		if err = rows.Scan(&i, &c, &n, &t, &u); err != nil {
			rows.Close()
			return nil, err
		}
		found = true
		if i.Valid {
			count++
			id, code, name, typ, unit = i, c, n, t, u
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errRuntimeSceneChanged
	}
	if count == 0 || !runtimeIDPattern.MatchString(id.String) || !code.Valid || !name.Valid || !typ.Valid || !unit.Valid {
		return nil, errRuntimePointNotFound
	}
	if count != 1 {
		return nil, errRuntimePointAmbiguous
	}
	sample := safeRuntimeDetailSample(id.String, typ.String, readSample(id.String))
	var current int
	err = db.QueryRowContext(ctx, `SELECT 1 FROM screens WHERE slug=? AND published_version_id=?`, slug, version).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errRuntimeSceneChanged
	}
	if err != nil {
		return nil, err
	}
	return gin.H{"versionId": version, "point": gin.H{"id": id.String, "code": code.String, "name": name.String, "type": typ.String, "unit": unit.String}, "sample": sample}, nil
}

// safeRuntimeDetailSample only exposes a small scalar sample contract; raw
// driver errors, connection settings and arbitrary cache fields are excluded.
func safeRuntimeDetailSample(id, typ string, input gin.H) gin.H {
	quality, _ := input["quality"].(string)
	switch quality {
	case "good", "uncertain", "bad", "stale", "unknown":
	default:
		quality = "unknown"
	}
	var value any
	if quality == "good" || quality == "uncertain" {
		v := input["value"]
		switch x := v.(type) {
		case bool:
			if typ == "bool" {
				value = x
			}
		case string:
			if typ == "text" && len(x) <= 4096 {
				value = x
			}
			if typ == "int64" && len(x) <= 20 {
				if n, err := strconv.ParseInt(x, 10, 64); err == nil && strconv.FormatInt(n, 10) == x {
					value = x
				}
			}
		case float64:
			if !math.IsNaN(x) && !math.IsInf(x, 0) && (typ == "float32" || typ == "float64" || typ == "int32" && x == math.Trunc(x) && x >= math.MinInt32 && x <= math.MaxInt32) {
				value = x
			}
		case int32:
			if typ == "int32" {
				value = x
			}
		}
		if value == nil {
			quality = "unknown"
		}
	}
	out := gin.H{"pointId": id, "quality": quality, "value": value}
	for _, field := range []string{"receivedTime", "lastGoodTime", "sourceTime"} {
		if v, ok := input[field].(string); ok && len(v) <= 64 {
			if _, err := time.Parse(time.RFC3339Nano, v); err == nil {
				out[field] = v
			}
		}
	}
	if source, ok := input["source"].(string); ok {
		switch source {
		case "simulator", "modbus_tcp", "modbus_rtu", "mqtt", "opcua", "http", "system":
			out["source"] = source
		}
	}
	if (quality == "good" || quality == "uncertain") && out["receivedTime"] == nil {
		out["quality"] = "unknown"
		out["value"] = nil
	}
	return out
}

func (s *server) runtimeDetailSample(id string) gin.H {
	s.mu.Lock()
	sample := make(gin.H)
	for k, v := range s.values[id] {
		sample[k] = v
	}
	s.mu.Unlock()
	if len(sample) == 0 && s.collector != nil {
		items := s.collector.Latest([]string{id})
		if len(items) == 1 {
			b, _ := json.Marshal(items[0])
			_ = json.Unmarshal(b, &sample)
		}
	}
	return sample
}

func (s *server) runtimePointDetail(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	query := c.Request.URL.Query()
	version, objectID, slug := c.Query("version"), c.Query("objectId"), c.Param("slug")
	action := c.Query("action")
	expected := 2
	if action != "" {
		expected = 3
		if action != "popup" && action != "history" {
			fail(c, 400, "VALIDATION_ERROR", "图元动作无效")
			return
		}
	}
	if len(query) != expected || len(query["version"]) != 1 || len(query["objectId"]) != 1 || (action != "" && len(query["action"]) != 1) || !runtimeIDPattern.MatchString(version) || objectID == "" || len(objectID) > 256 || !utf8.ValidString(objectID) || strings.ContainsRune(objectID, '\x00') || !runtimeSlugPattern.MatchString(slug) {
		fail(c, 400, "VALIDATION_ERROR", "画面版本或图元无效")
		return
	}
	if !requireRuntimeViewVersion(c, version) {
		return
	}
	property := ""
	if action != "" {
		property = "action:" + action
	}
	result, err := queryRuntimePointProperty(c.Request.Context(), s.db, slug, version, objectID, property, s.runtimeDetailSample)
	switch {
	case errors.Is(err, errRuntimeSceneChanged):
		fail(c, 409, "SCENE_CHANGED", "画面已取消发布或版本已变化，请重新加载")
	case errors.Is(err, errRuntimePointNotFound):
		fail(c, 404, "NOT_FOUND", "图元没有可显示的测点")
	case errors.Is(err, errRuntimePointAmbiguous):
		fail(c, 409, "AMBIGUOUS_BINDING", "图元绑定多个测点，无法确定详情")
	case err != nil:
		fail(c, 500, "INTERNAL_ERROR", "读取画面测点失败")
	default:
		ok(c, result)
	}
}
