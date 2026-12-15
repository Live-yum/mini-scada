package historian

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/gin-gonic/gin"
)

type historyRequest struct {
	PointIDs    []string  `json:"pointIds"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	Mode        string    `json:"mode"`
	Limit       int       `json:"limit"`
	Cursor      string    `json:"cursor"`
	BucketMS    int64     `json:"bucketMs"`
	Aggregation string    `json:"aggregation"`
}
type historyCursor struct {
	IDs          []string `json:"ids"`
	Start, End   int64
	Limit, Index int
	Next         int64
}

// StoreProvider resolves the history store for one request. A runtime that can
// hot swap its IoTDB connection must register a provider instead of a store:
// the provider is evaluated on every request, so queries follow the active store
// instead of a pointer captured once at startup. A provider may return nil when
// no history store is configured.
type StoreProvider func() *IoTDB

// RegisterHistory registers the history API against a fixed store and must be
// called on the authenticated and CSRF-protected group.
func RegisterHistory(r *gin.RouterGroup, db *sql.DB, store *IoTDB) {
	RegisterHistoryProvider(r, db, func() *IoTDB { return store })
}

// RegisterHistoryProvider is RegisterHistory for a store that may be swapped at
// runtime; every request resolves the then-active store through provider.
func RegisterHistoryProvider(r *gin.RouterGroup, db *sql.DB, provider StoreProvider) {
	registerHistoryReadEndpoints(r, db, func() historyReader {
		// Resolve once per request. A typed nil *IoTDB inside a non-nil
		// interface would bypass the handler's unavailable-store check.
		if provider != nil {
			if store := provider(); store != nil {
				return store
			}
		}
		return nil
	})
}

// Raw, aggregate and export use the same read-only interface. The caller
// supplies the authenticated, CSRF-protected group as before.
func registerHistoryReadEndpoints(r *gin.RouterGroup, db *sql.DB, provider func() historyReader) {
	registerHistoryExport(r, db, provider)
	r.POST("/values/history", func(c *gin.Context) {
		fail := func(status int, code, msg string) {
			c.JSON(status, gin.H{"error": gin.H{"code": code, "message": msg, "details": []any{}}, "requestId": c.GetString("requestId")})
		}
		var req historyRequest
		if c.ShouldBindJSON(&req) != nil || len(req.PointIDs) == 0 || len(req.PointIDs) > 20 || req.Start.IsZero() || !req.End.After(req.Start) || req.Limit < 1 || req.Limit > 10000 || (req.Mode != "" && req.Mode != "raw" && req.Mode != "aggregate") {
			fail(400, "VALIDATION_ERROR", "历史查询参数无效")
			return
		}
		store := provider()
		if store == nil {
			fail(503, "HISTORIAN_UNAVAILABLE", "历史库不可用")
			return
		}
		if req.Mode == "aggregate" {
			items, e := aggregateHistory(c.Request.Context(), db, store, req)
			if e != nil {
				switch {
				case errors.Is(e, errAggregateInvalid):
					fail(400, "VALIDATION_ERROR", "聚合条件或数据类型无效")
				case errors.Is(e, errAggregateLimit):
					fail(413, "QUERY_LIMIT", "聚合样本或时间桶超限，请缩小时间范围")
				case errors.Is(e, errExportPoint):
					fail(404, "NOT_FOUND", "点位不存在")
				default:
					fail(503, "HISTORIAN_UNAVAILABLE", "历史库查询失败")
				}
				return
			}
			c.JSON(200, gin.H{"data": gin.H{"items": items, "nextCursor": "", "truncated": false}, "requestId": c.GetString("requestId")})
			return
		}
		start, end := req.Start.UnixMilli(), req.End.UnixMilli()
		var cur historyCursor
		if req.Cursor == "" {
			cur = historyCursor{IDs: req.PointIDs, Start: start, End: end, Limit: req.Limit, Next: start}
		} else {
			// Decode into independent storage: JSON may reuse a slice's backing
			// array, so seeding cur.IDs with req.PointIDs would change the
			// very point selection we need to compare against the cursor.
			raw, e := base64.RawURLEncoding.DecodeString(req.Cursor)
			if e != nil || len(raw) > 8192 || json.Unmarshal(raw, &cur) != nil || !reflect.DeepEqual(cur.IDs, req.PointIDs) || cur.Start != start || cur.End != end || cur.Limit != req.Limit || cur.Index < 0 || cur.Index >= len(req.PointIDs) || cur.Next < start || cur.Next >= end {
				fail(400, "VALIDATION_ERROR", "历史游标与查询条件不匹配")
				return
			}
		}
		items := make([]gin.H, 0)
		remaining := req.Limit
		next := ""
		for i := cur.Index; i < len(req.PointIDs); i++ {
			id := req.PointIDs[i]
			if _, e := path(id); e != nil {
				fail(400, "VALIDATION_ERROR", "点位 ID 无效")
				return
			}
			var typ string
			e := db.QueryRowContext(c.Request.Context(), "SELECT type FROM points WHERE id=?", id).Scan(&typ)
			if errors.Is(e, sql.ErrNoRows) {
				fail(404, "NOT_FOUND", "点位不存在")
				return
			}
			if e != nil {
				fail(500, "INTERNAL_ERROR", "读取点位失败")
				return
			}
			from := start
			if i == cur.Index {
				from = cur.Next
			}
			samples, truncated, e := store.Query(c.Request.Context(), id, typ, from, end, remaining)
			if e != nil {
				fail(503, "HISTORIAN_UNAVAILABLE", "历史库查询失败")
				return
			}
			formatted := make([]gin.H, 0, len(samples))
			for _, sample := range samples {
				formatted = append(formatted, gin.H{"time": time.UnixMilli(sample.TimeMS).UTC().Format(time.RFC3339Nano), "sourceTime": time.UnixMilli(sample.SourceMS).UTC().Format(time.RFC3339Nano), "receivedTime": time.UnixMilli(sample.ReceivedMS).UTC().Format(time.RFC3339Nano), "quality": sample.Quality, "rawQuality": sample.RawQuality, "sourceKind": sample.SourceKind, "value": sample.Value})
			}
			items = append(items, gin.H{"pointId": id, "samples": formatted})
			remaining -= len(samples)
			if truncated {
				cur.Index = i
				cur.Next = samples[len(samples)-1].TimeMS + 1
			} else if remaining == 0 && i+1 < len(req.PointIDs) {
				cur.Index = i + 1
				cur.Next = start
			} else {
				continue
			}
			b, _ := json.Marshal(cur)
			next = base64.RawURLEncoding.EncodeToString(b)
			break
		}
		c.JSON(200, gin.H{"data": gin.H{"items": items, "nextCursor": next, "truncated": next != ""}, "requestId": c.GetString("requestId")})
	})
}
