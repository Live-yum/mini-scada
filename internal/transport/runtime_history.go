package transport

import (
	"context"
	"database/sql"
	"errors"
	"mini-scada/internal/historian"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

const runtimeHistoryLimit = 200
const runtimeHistoryWindow = time.Hour

type runtimeHistoryReader interface {
	Query(context.Context, string, string, int64, int64, int) ([]historian.Sample, bool, error)
}

var errRuntimeHistoryUnavailable = errors.New("runtime history unavailable")

// The caller supplies no point ID. Authorization is derived from the same
// published-object binding used by the detail endpoint and checked again after
// the historian returns. The screen revision also detects a switch away/back.
func queryRuntimeHistory(ctx context.Context, db *sql.DB, store runtimeHistoryReader, slug, version, objectID string, end time.Time) (gin.H, error) {
	point, err := queryRuntimePoint(ctx, db, slug, version, objectID, func(string) gin.H { return nil })
	if err != nil {
		return nil, err
	}
	metadata := point["point"].(gin.H)
	id, typ := metadata["id"].(string), metadata["type"].(string)
	var pointRevision int64
	var pointType string
	if err = db.QueryRowContext(ctx, `SELECT version,type FROM points WHERE id=? AND archived=0`, id).Scan(&pointRevision, &pointType); errors.Is(err, sql.ErrNoRows) {
		return nil, errRuntimePointNotFound
	} else if err != nil {
		return nil, err
	}
	if pointType != typ {
		return nil, errRuntimeSceneChanged
	}
	var revision int64
	if err = db.QueryRowContext(ctx, `SELECT version FROM screens WHERE slug=? AND published_version_id=?`, slug, version).Scan(&revision); errors.Is(err, sql.ErrNoRows) {
		return nil, errRuntimeSceneChanged
	} else if err != nil {
		return nil, err
	}
	if store == nil {
		return nil, errRuntimeHistoryUnavailable
	}
	endMS := end.UnixMilli()
	startMS := endMS - runtimeHistoryWindow.Milliseconds()
	samples, truncated, err := store.Query(ctx, id, typ, startMS, endMS, runtimeHistoryLimit)
	if err != nil {
		return nil, errRuntimeHistoryUnavailable
	}
	if len(samples) > runtimeHistoryLimit || truncated && len(samples) != runtimeHistoryLimit {
		return nil, errRuntimeHistoryUnavailable
	}
	checked, err := queryRuntimePoint(ctx, db, slug, version, objectID, func(string) gin.H { return nil })
	if err != nil {
		return nil, err
	}
	currentPoint := checked["point"].(gin.H)
	var currentRevision int64
	if err = db.QueryRowContext(ctx, `SELECT version FROM screens WHERE slug=? AND published_version_id=?`, slug, version).Scan(&currentRevision); errors.Is(err, sql.ErrNoRows) {
		return nil, errRuntimeSceneChanged
	} else if err != nil {
		return nil, err
	}
	if currentRevision != revision || currentPoint["id"] != id || currentPoint["type"] != typ {
		return nil, errRuntimeSceneChanged
	}
	var currentPointRevision int64
	if err = db.QueryRowContext(ctx, `SELECT version,type FROM points WHERE id=? AND archived=0`, id).Scan(&currentPointRevision, &pointType); errors.Is(err, sql.ErrNoRows) {
		return nil, errRuntimePointNotFound
	} else if err != nil {
		return nil, err
	}
	if currentPointRevision != pointRevision || pointType != typ {
		return nil, errRuntimeSceneChanged
	}
	items := make([]gin.H, 0, len(samples))
	previous := startMS - 1
	for _, sample := range samples {
		if sample.PointID != id || sample.Type != typ || sample.TimeMS < startMS || sample.TimeMS >= endMS || sample.TimeMS <= previous {
			return nil, errRuntimeHistoryUnavailable
		}
		previous = sample.TimeMS
		quality := sample.Quality
		switch quality {
		case "good", "uncertain", "bad", "stale", "unknown":
		default:
			quality = "unknown"
		}
		var value any
		// uncertain samples carry the last reading in the live path, so history
		// must expose the same value; safeRuntimeDetailSample applies the shared
		// scalar/quality contract and clears it when it is not displayable.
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
	return gin.H{"versionId": version, "pointId": id, "startMs": startMS, "endMs": endMS, "samples": items, "truncated": truncated}, nil
}

func (s *server) runtimePointHistory(c *gin.Context) {
	var store runtimeHistoryReader
	if s.history != nil && s.history.activeStore() != nil {
		store = s.history.activeStore()
	}
	serveRuntimeHistory(c, s.db, store)
}

func serveRuntimeHistory(c *gin.Context, db *sql.DB, store runtimeHistoryReader) {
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
	result, err := queryRuntimeHistory(ctx, db, store, slug, version, objectID, time.Now())
	switch {
	case errors.Is(err, errRuntimeSceneChanged), errors.Is(err, errRuntimePointAmbiguous):
		fail(c, 409, "SCENE_CHANGED", "画面已变化或图元绑定不唯一，请重新加载")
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
