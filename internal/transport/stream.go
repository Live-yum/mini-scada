package transport

import (
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

var streamPointID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// streamSessionCheck periodically rechecks persisted session state as a
// fallback. Tests shorten it; production uses 15 seconds.
var streamSessionCheck = 15 * time.Second

// streamWriteTimeout bounds one WebSocket write. A client that stops reading
// is disconnected after this long instead of retaining a handler forever.
// This is immutable: live handlers must never race with another connection or
// a test changing a process-wide deadline policy.
const streamWriteTimeout = 5 * time.Second

// An established stream cannot keep writing beyond its verified session
// deadline, nor wait longer than the ordinary per-write allowance.
func adminStreamWriteDeadline(at, expiry time.Time) (time.Time, bool) {
	if !at.Before(expiry) {
		return time.Time{}, false
	}
	deadline := at.Add(streamWriteTimeout)
	if expiry.Before(deadline) {
		deadline = expiry
	}
	return deadline, true
}

type streamCommand struct {
	Op        string   `json:"op"`
	PointIDs  []string `json:"pointIds"`
	RequestID string   `json:"requestId"`
}
type activeStream struct {
	tokenHash string
	conn      *websocket.Conn
	// Only published-screen streams set this stable ID. Publication changes
	// must not interrupt an administrator's unrelated value subscriptions.
	runtimeScreenID string
}

func (s *server) closeStreams(tokenHash string) {
	s.streams.Range(func(_, value any) bool {
		stream := value.(activeStream)
		if tokenHash == "" || stream.tokenHash == tokenHash {
			_ = stream.conn.Close()
		}
		return true
	})
}

// valueStream uses bounded periodic snapshots of the latest cache. Network IO
// runs only in the handler, never on a collector worker.
func (s *server) valueStream(c *gin.Context) {
	if c.GetHeader("Origin") == "" || !sameOrigin(c) {
		fail(c, http.StatusForbidden, "FORBIDDEN", "WebSocket 来源无效")
		return
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }, ReadBufferSize: 4096, WriteBufferSize: 4096}
	conn, e := upgrader.Upgrade(c.Writer, c.Request, nil)
	if e != nil {
		return
	}
	defer conn.Close()
	streamKey := random(16)
	tokenHash := hash(c.GetString("token"))
	s.streams.Store(streamKey, activeStream{tokenHash: tokenHash, conn: conn})
	defer s.streams.Delete(streamKey)
	var expiresMS int64
	const activeSession = "SELECT expires_ms FROM sessions WHERE token_hash=? AND expires_ms>?"
	if s.db.QueryRowContext(c.Request.Context(), activeSession, tokenHash, now()).Scan(&expiresMS) != nil {
		return
	}
	authorizationExpiry := time.UnixMilli(expiresMS)
	expires := time.NewTimer(time.Until(authorizationExpiry))
	defer expires.Stop()
	conn.SetReadLimit(65536)
	_ = conn.SetReadDeadline(time.Now().Add(45 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(45 * time.Second)) })
	commands := make(chan streamCommand, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			var cmd streamCommand
			if conn.ReadJSON(&cmd) != nil {
				return
			}
			select {
			case commands <- cmd:
			case <-done:
				return
			default:
				return
			}
		}
	}()
	subscribed := map[string]bool{}
	var ids []string // rebuild only after a subscription command
	var scratch streamScratch
	previous := map[string]streamPrev{}
	known := map[string]bool{}
	streamID := random(16)
	var seq uint64
	var watermark int64
	prepareWrite := func() bool {
		deadline, valid := adminStreamWriteDeadline(time.Now(), authorizationExpiry)
		return valid && conn.SetWriteDeadline(deadline) == nil
	}
	send := func(message any) bool {
		return prepareWrite() && conn.WriteJSON(message) == nil
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	heartbeat := time.NewTicker(streamSessionCheck)
	defer heartbeat.Stop()
	for {
		select {
		case <-done:
			return
		case <-expires.C:
			return
		case <-heartbeat.C:
			if s.db.QueryRowContext(c.Request.Context(), activeSession, tokenHash, now()).Scan(&expiresMS) != nil {
				return
			}
			// A fresh connection is required to acquire a later deadline.
			if latest := time.UnixMilli(expiresMS); latest.Before(authorizationExpiry) {
				authorizationExpiry = latest
				expires.Reset(time.Until(authorizationExpiry))
			}
			// Application-level heartbeat carries the last delivered sequence
			// and watermark so a client can detect a gap and resync; the
			// WebSocket ping below keeps intermediaries from idling us out.
			if !send(gin.H{"op": "heartbeat", "seq": seq, "watermark": watermark, "time": time.Now().UTC().Format(time.RFC3339Nano)}) {
				return
			}
			if !prepareWrite() || conn.WriteMessage(websocket.PingMessage, nil) != nil {
				return
			}
		case cmd := <-commands:
			if cmd.Op == "ping" {
				if !send(gin.H{"op": "pong", "requestId": cmd.RequestID, "seq": seq, "watermark": watermark}) {
					return
				}
				continue
			}
			if cmd.Op == "resync" {
				items := s.projectStreamItems(ids, &scratch)
				previous = map[string]streamPrev{}
				known = map[string]bool{}
				for i := range items {
					if items[i].quality == "unknown" {
						continue
					}
					previous[items[i].id] = items[i].anchor()
					known[items[i].id] = true
				}
				watermark = itemsWatermark(items)
				seq++
				if !send(gin.H{"op": "snapshot", "samples": streamWires(items), "streamId": streamID, "seq": seq, "watermark": watermark, "reset": true, "requestId": cmd.RequestID}) {
					return
				}
				continue
			}
			if cmd.Op != "subscribe" && cmd.Op != "unsubscribe" || len(cmd.PointIDs) > 1000 {
				if !send(gin.H{"op": "error", "code": "VALIDATION_ERROR", "requestId": cmd.RequestID}) {
					return
				}
				continue
			}
			if cmd.Op == "unsubscribe" {
				for _, id := range cmd.PointIDs {
					removeStreamSubscription(subscribed, previous, known, id)
				}
				ids = streamIDs(subscribed)
				if len(ids) == 0 {
					scratch = streamScratch{}
				}
				continue
			}
			// 订阅校验：格式校验 + 去重后按批 IN 查库（≤500/批），错误语义与
			// 上限 1000/VALIDATION_ERROR 与旧逐点查询实现保持一致。
			proposed, valid := s.validateStreamSubscription(subscribed, cmd.PointIDs)
			if !valid {
				if !send(gin.H{"op": "error", "code": "VALIDATION_ERROR", "requestId": cmd.RequestID}) {
					return
				}
				continue
			}
			subscribed = proposed
			ids = streamIDs(subscribed)
			items := s.projectStreamItems(ids, &scratch)
			previous = map[string]streamPrev{}
			known = map[string]bool{}
			for i := range items {
				if items[i].quality == "unknown" {
					continue
				}
				previous[items[i].id] = items[i].anchor()
				known[items[i].id] = true
			}
			watermark = itemsWatermark(items)
			seq++
			if !send(gin.H{"op": "snapshot", "samples": streamWires(items), "streamId": streamID, "seq": seq, "watermark": watermark, "reset": true, "requestId": cmd.RequestID}) {
				return
			}
		case <-tick.C:
			if len(ids) == 0 {
				continue
			}
			items := s.projectStreamItems(ids, &scratch)
			// 增量通常很小：不再按全部点位预分配 changed（1000 点会多分配整块
			// streamItem 缓冲），无变化 tick 保持零 delta。
			changed := make([]streamItem, 0, 8)
			removed := []string{}
			for i := range items {
				item := &items[i]
				if item.quality == "unknown" {
					// A point archived or deleted after subscription is
					// announced once instead of being silently retained.
					if known[item.id] {
						removed = append(removed, item.id)
						delete(known, item.id)
						delete(previous, item.id)
					}
					continue
				}
				// 类型化比较替代逐点 json.Marshal + 字符串比较：collector 投影
				// 只看修订号/连接状态（接收时间兜底重启撞号），management
				// fallback 才按惰性内容签名比较。
				if previous[item.id].changed(item) {
					previous[item.id] = item.anchor()
					known[item.id] = true
					changed = append(changed, *item)
				}
			}
			if len(changed) > 0 || len(removed) > 0 {
				seq++
				for i := range changed {
					if w := itemWatermark(&changed[i]); w > watermark {
						watermark = w
					}
				}
				message := gin.H{"op": "delta", "samples": streamWires(changed), "streamId": streamID, "seq": seq, "watermark": watermark}
				if len(removed) > 0 {
					message["removed"] = removed
				}
				if !send(message) {
					return
				}
			}
		}
	}
}

// removeStreamSubscription 清掉一个退订点位在连接内的全部跟踪状态：订阅集合、
// 增量比较锚点（previous）与 known 标记。known 必须一并删除（F-06）：旧实现漏删
// 后，已退订点位会在连接的整个生命周期内残留 known[id]=true（随退订次数无界增长
// 的内存残留）；统一走本函数也保证退订后重新订阅时不再遗留任何锚点。
func removeStreamSubscription(subscribed map[string]bool, previous map[string]streamPrev, known map[string]bool, id string) {
	delete(subscribed, id)
	delete(previous, id)
	delete(known, id)
}

func streamIDs(m map[string]bool) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	// Map iteration order is intentionally unspecified. Sort only when the
	// subscription changes so snapshots and subsequent deltas have a stable
	// point order without adding work to the 100ms streaming hot path.
	sort.Strings(ids)
	return ids
}

// sampleWatermark extracts the newest sample receive time. Values may come from
// the fallback cache (string) or the collector projection (RFC3339Nano text).
func sampleWatermark(sample gin.H) int64 {
	switch v := sample["receivedTime"].(type) {
	case string:
		if t, e := time.Parse(time.RFC3339Nano, v); e == nil {
			return t.UTC().UnixMilli()
		}
	case time.Time:
		return v.UTC().UnixMilli()
	}
	return 0
}

func samplesWatermark(samples []gin.H) int64 {
	var watermark int64
	for _, sample := range samples {
		if w := sampleWatermark(sample); w > watermark {
			watermark = w
		}
	}
	return watermark
}

// streamSamples 是 items 投影的兼容包装，只供既有测试/基准使用；生产 tick 不再
// 调用它。它逐项还原旧实现的输出形状：fallback 直接返回 gin.H，collector 投影
// 先 json.Marshal 再反序列化为 gin.H（字段集合与时间字符串格式与旧实现完全一致），
// 缺失/未知返回常量 unknown。
func (s *server) streamSamples(ids []string) []gin.H {
	items := s.streamItems(ids)
	samples := make([]gin.H, len(items))
	for i := range items {
		if fallback, ok := items[i].wire.(gin.H); ok {
			samples[i] = fallback
			continue
		}
		b, _ := json.Marshal(items[i].wire)
		var decoded gin.H
		_ = json.Unmarshal(b, &decoded)
		samples[i] = decoded
	}
	for i, id := range ids {
		if samples[i] == nil {
			samples[i] = gin.H{"pointId": id, "value": nil, "quality": "unknown"}
		}
	}
	return samples
}
