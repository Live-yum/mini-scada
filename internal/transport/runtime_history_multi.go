package transport

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

const runtimeHistoryMaxPoints = 5

// runtimeObjectHistoryPoints resolves the authoritative point set for one object
// in the published version: ordinary bindings plus an explicit history action.
// Other action bindings stay excluded so an action cannot expose arbitrary points.
func runtimeObjectHistoryPoints(ctx context.Context, db *sql.DB, slug, version, objectID string) ([]gin.H, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT b.point_id,p.code,p.name,p.type,p.unit FROM screens s JOIN version_bindings b ON b.version_id=s.published_version_id AND b.object_id=? AND (b.property NOT LIKE 'action:%' OR b.property='action:history') JOIN points p ON p.id=b.point_id AND p.archived=0 WHERE s.slug=? AND s.published_version_id=? ORDER BY b.point_id LIMIT ?`, objectID, slug, version, runtimeHistoryMaxPoints+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := make([]gin.H, 0, runtimeHistoryMaxPoints)
	for rows.Next() {
		var id, code, name, typ, unit sql.NullString
		if err = rows.Scan(&id, &code, &name, &typ, &unit); err != nil {
			return nil, err
		}
		if !id.Valid || !code.Valid || !name.Valid || !typ.Valid || !unit.Valid || !runtimeIDPattern.MatchString(id.String) {
			continue
		}
		points = append(points, gin.H{"id": id.String, "code": code.String, "name": name.String, "type": typ.String, "unit": unit.String})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(points) == 0 {
		return nil, errRuntimePointNotFound
	}
	if len(points) > runtimeHistoryMaxPoints {
		return nil, errRuntimePointAmbiguous
	}
	return points, nil
}

// readRuntimeHistorySeries validates one point's historian output against the
// published metadata and converts it to the bounded runtime sample shape.
func readRuntimeHistorySeries(ctx context.Context, store runtimeHistoryReader, id, typ string, startMS, endMS int64) ([]gin.H, bool, error) {
	samples, truncated, err := store.Query(ctx, id, typ, startMS, endMS, runtimeHistoryLimit)
	if err != nil {
		return nil, false, errRuntimeHistoryUnavailable
	}
	if len(samples) > runtimeHistoryLimit || truncated && len(samples) != runtimeHistoryLimit {
		return nil, false, errRuntimeHistoryUnavailable
	}
	items := make([]gin.H, 0, len(samples))
	previous := startMS - 1
	for _, sample := range samples {
		if sample.PointID != id || sample.Type != typ || sample.TimeMS < startMS || sample.TimeMS >= endMS || sample.TimeMS <= previous {
			return nil, false, errRuntimeHistoryUnavailable
		}
		previous = sample.TimeMS
		quality := sample.Quality
		switch quality {
		case "good", "uncertain", "bad", "stale", "unknown":
		default:
			quality = "unknown"
		}
		var value any
		if quality == "good" || quality == "uncertain" {
			value = sample.Value
			if x, ok := value.(float32); ok {
				value = float64(x)
			}
			checked := safeRuntimeDetailSample(id, typ, gin.H{"quality": quality, "value": value, "receivedTime": time.UnixMilli(sample.TimeMS).UTC().Format(time.RFC3339Nano)})
			quality, _ = checked["quality"].(string)
			value = checked["value"]
		}
		items = append(items, gin.H{"timeMs": sample.TimeMS, "value": value, "quality": quality})
	}
	return items, truncated, nil
}

// queryRuntimeHistoryMulti is the multi-point sibling of queryRuntimeHistory. The
// caller still supplies only a version and object ID; the point set and its
// revisions are re-verified after sampling so stale or rebound data is rejected.
func queryRuntimeHistoryMulti(ctx context.Context, db *sql.DB, store runtimeHistoryReader, slug, version, objectID string, end time.Time) (gin.H, error) {
	// Screen revision is checked first so a stale version is a conflict rather
	// than a misleading not-found from the binding query.
	var revision int64
	if err := db.QueryRowContext(ctx, `SELECT version FROM screens WHERE slug=? AND published_version_id=?`, slug, version).Scan(&revision); errors.Is(err, sql.ErrNoRows) {
		return nil, errRuntimeSceneChanged
	} else if err != nil {
		return nil, err
	}
	points, err := runtimeObjectHistoryPoints(ctx, db, slug, version, objectID)
	if err != nil {
		return nil, err
	}
	if store == nil {
		return nil, errRuntimeHistoryUnavailable
	}
	type revisionState struct {
		Version int64
		Type    string
	}
	revisions := map[string]revisionState{}
	for _, point := range points {
		id, typ := point["id"].(string), point["type"].(string)
		var state revisionState
		if err = db.QueryRowContext(ctx, `SELECT version,type FROM points WHERE id=? AND archived=0`, id).Scan(&state.Version, &state.Type); errors.Is(err, sql.ErrNoRows) {
			return nil, errRuntimePointNotFound
		} else if err != nil {
			return nil, err
		}
		if state.Type != typ {
			return nil, errRuntimeSceneChanged
		}
		revisions[id] = state
	}
	endMS := end.UnixMilli()
	startMS := endMS - runtimeHistoryWindow.Milliseconds()
	series := make([]gin.H, 0, len(points))
	for _, point := range points {
		id, typ := point["id"].(string), point["type"].(string)
		items, truncated, err := readRuntimeHistorySeries(ctx, store, id, typ, startMS, endMS)
		if err != nil {
			return nil, err
		}
		series = append(series, gin.H{"point": point, "samples": items, "truncated": truncated})
	}
	var currentRevision int64
	if err = db.QueryRowContext(ctx, `SELECT version FROM screens WHERE slug=? AND published_version_id=?`, slug, version).Scan(&currentRevision); errors.Is(err, sql.ErrNoRows) {
		return nil, errRuntimeSceneChanged
	} else if err != nil {
		return nil, err
	}
	if currentRevision != revision {
		return nil, errRuntimeSceneChanged
	}
	currentPoints, err := runtimeObjectHistoryPoints(ctx, db, slug, version, objectID)
	if err != nil {
		return nil, err
	}
	if len(currentPoints) != len(points) {
		return nil, errRuntimeSceneChanged
	}
	for index, point := range points {
		current := currentPoints[index]
		id, typ := point["id"].(string), point["type"].(string)
		if current["id"] != id || current["type"] != typ || current["code"] != point["code"] || current["name"] != point["name"] || current["unit"] != point["unit"] {
			return nil, errRuntimeSceneChanged
		}
		state := revisions[id]
		var currentState revisionState
		if err = db.QueryRowContext(ctx, `SELECT version,type FROM points WHERE id=? AND archived=0`, id).Scan(&currentState.Version, &currentState.Type); errors.Is(err, sql.ErrNoRows) {
			return nil, errRuntimePointNotFound
		} else if err != nil {
			return nil, err
		}
		if currentState != state {
			return nil, errRuntimeSceneChanged
		}
	}
	return gin.H{"versionId": version, "startMs": startMS, "endMs": endMS, "points": series}, nil
}

func (s *server) runtimePointHistoryMulti(c *gin.Context) {
	var store runtimeHistoryReader
	if s.history != nil && s.history.activeStore() != nil {
		store = s.history.activeStore()
	}
	serveRuntimeHistoryMulti(c, s.db, store)
}

func serveRuntimeHistoryMulti(c *gin.Context, db *sql.DB, store runtimeHistoryReader) {
	c.Header("Cache-Control", "private, no-store")
	query := c.Request.URL.Query()
	version, objectID, slug := c.Query("version"), c.Query("objectId"), c.Param("slug")
	if len(query) != 2 || len(query["version"]) != 1 || len(query["objectId"]) != 1 || !runtimeIDPattern.MatchString(version) || objectID == "" || len(objectID) > 256 || !utf8.ValidString(objectID) || strings.ContainsRune(objectID, '\x00') || !runtimeSlugPattern.MatchString(slug) {
		fail(c, 400, "VALIDATION_ERROR", "画面版本或图元无效")
		return
	}
	if !requireRuntimeViewVersion(c, version) {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	result, err := queryRuntimeHistoryMulti(ctx, db, store, slug, version, objectID, time.Now())
	switch {
	case errors.Is(err, errRuntimeSceneChanged), errors.Is(err, errRuntimePointAmbiguous):
		fail(c, 409, "SCENE_CHANGED", "画面已变化或图元绑定不唯一/过多，请重新加载")
	case errors.Is(err, errRuntimePointNotFound):
		fail(c, 404, "NOT_FOUND", "图元没有可显示的测点")
	case errors.Is(err, errRuntimeHistoryUnavailable):
		fail(c, 503, "HISTORIAN_UNAVAILABLE", "历史库不可用或查询结果无效")
	case err != nil:
		fail(c, 500, "INTERNAL_ERROR", "读取画面历史失败")
	default:
		ok(c, result)
	}
}
