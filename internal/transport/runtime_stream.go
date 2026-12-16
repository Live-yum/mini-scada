package transport

import (
	"compress/flate"
	"database/sql"
	"fmt"
	"net/http"
	"time"

	"mini-scada/internal/scada"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// streamVersionCheck bounds how often a runtime stream re-checks the published
// version so an old scene stops receiving data after republish/unpublish.
const streamVersionCheck = time.Second

// runtimeStream is the published-screen stream. Unlike the admin value stream it
// accepts no client subscription: the point set is always the published version
// bindings, so a view token cannot widen its scope. Authentication is the same
// viewAuth used by the other runtime routes (admin session or scoped cookie).
func (s *server) runtimeStream(c *gin.Context) {
	if c.GetHeader("Origin") == "" || !sameOrigin(c) {
		fail(c, http.StatusForbidden, "FORBIDDEN", "WebSocket 来源无效")
		return
	}
	slug := c.Param("slug")
	version := c.Query("version")
	if len(version) != 32 || !streamPointID.MatchString(version) {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "画面版本无效")
		return
	}
	// The binding cap is owned by scada (internal/scada/limits.go), matching the
	// publish gate and the runtime values endpoint: one extra row detects overflow.
	rows, err := s.db.QueryContext(c.Request.Context(), fmt.Sprintf(`SELECT DISTINCT s.id,b.point_id FROM screens s LEFT JOIN version_bindings b ON b.version_id=s.published_version_id AND b.property NOT LIKE 'action:%%' WHERE s.slug=? AND s.published_version_id=? ORDER BY b.point_id LIMIT %d`, scada.MaxRuntimeBindings+1), slug, version)
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取画面绑定失败")
		return
	}
	ids := make([]string, 0)
	found := false
	var screenID string
	for rows.Next() {
		var id sql.NullString
		if err = rows.Scan(&screenID, &id); err != nil {
			rows.Close()
			fail(c, 500, "INTERNAL_ERROR", "读取画面绑定失败")
			return
		}
		found = true
		if id.Valid {
			ids = append(ids, id.String)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取画面绑定失败")
		return
	}
	if !found {
		fail(c, http.StatusConflict, "SCENE_CHANGED", "画面已取消发布或版本已变化，请重新加载")
		return
	}
	if len(ids) > scada.MaxRuntimeBindings {
		fail(c, http.StatusBadRequest, "TOO_MANY_BINDINGS", fmt.Sprintf("画面绑定点位超过 %d，无法加载实时值", scada.MaxRuntimeBindings))
		return
	}

	// A view session is identified by its cookie secret; an admin session by its
	// token. Revoking a token closes the streams registered under the hashes of
	// that token's sessions.
	streamHash := hash(c.GetString("token"))
	viewSecret, _ := c.Cookie(viewCookieName)
	if c.GetString("token") == "" {
		streamHash = hash(viewSecret)
	}
	// Remember the earliest credential deadline so a live stream cannot send
	// data until the next (15s) database heartbeat after its session expires.
	// Checking this timestamp on writes is independent of update frequency and
	// avoids a database query for every 100ms collector tick.
	var authorizationExpires int64
	alive := func() bool {
		checkedAt := now()
		var expires int64
		if c.GetString("token") != "" {
			if s.db.QueryRow(`SELECT ss.expires_ms FROM sessions ss JOIN screens sc ON sc.id=? WHERE ss.token_hash=? AND ss.expires_ms>? AND sc.slug=? AND sc.published_version_id=?`, screenID, streamHash, checkedAt, slug, version).Scan(&expires) != nil {
				return false
			}
		} else {
			// Re-check the same screen/version scope as viewAuth, including a
			// publication that changed while the WebSocket was being opened.
			if s.db.QueryRow(`SELECT MIN(vs.expires_ms,COALESCE(vt.expires_ms,vs.expires_ms)) FROM view_sessions vs JOIN view_tokens vt ON vt.id=vs.view_token_id JOIN screens sc ON sc.id=vt.screen_id WHERE vs.token_hash=? AND vs.expires_ms>? AND vt.revoked_ms IS NULL AND (vt.expires_ms IS NULL OR vt.expires_ms>?) AND sc.slug=? AND sc.published_version_id=? AND vt.version_id=?`, streamHash, checkedAt, checkedAt, slug, version, version).Scan(&expires) != nil {
				return false
			}
		}
		if c.GetString("viewTokenID") != "" || authorizationExpires == 0 || expires < authorizationExpires {
			authorizationExpires = expires
		}
		return now() < authorizationExpires
	}
	// Negotiate compression only for dense published scopes. Authorization,
	// input limits, credential deadlines and the bounded write timeout remain
	// identical, including for viewers that do not negotiate compression.
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }, ReadBufferSize: 4096, WriteBufferSize: 4096, EnableCompression: len(ids) > 1000}
	conn, e := upgrader.Upgrade(c.Writer, c.Request, nil)
	if e != nil {
		return
	}
	defer conn.Close()
	if len(ids) > 1000 {
		_ = conn.SetCompressionLevel(flate.BestSpeed)
	}
	key := random(16)
	s.streams.Store(key, activeStream{tokenHash: streamHash, conn: conn, runtimeScreenID: screenID})
	defer s.streams.Delete(key)
	// Register first, then authenticate again: a revoke either finds this
	// connection in the registry or is observed here before the first snapshot.
	// The request middleware alone leaves a gap before the registration above.
	if !alive() {
		return
	}
	expires := time.NewTimer(time.Until(time.UnixMilli(authorizationExpires)))
	defer expires.Stop()

	conn.SetReadLimit(65536)
	_ = conn.SetReadDeadline(time.Now().Add(45 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(45 * time.Second)) })
	commands := make(chan streamCommand, 4)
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
	streamID := random(16)
	diagnostic := newPixelWireDiagnostic(c, ids, streamID, conn.PrivateUpgradeBytes())
	defer diagnostic.flush()
	var seq uint64
	var watermark int64
	previous := map[string]streamPrev{}
	var scratch streamScratch
	wire := runtimeSampleWire{compact: len(ids) > 1000 && c.Query("samples") == runtimeCompactEncoding}
	var indexed *indexedRuntimeWire
	if len(ids) > 0 && c.Query("samples") == runtimeIndexedEncoding {
		indexed = newIndexedRuntimeWire(ids)
	}
	var changed []streamItem
	prepareWrite := func() bool {
		if now() >= authorizationExpires {
			return false
		}
		// A blocked write must not outlive the credential either. The existing
		// slow-consumer timeout remains the earlier limit for longer sessions.
		deadline := time.Now().Add(streamWriteTimeout)
		if authDeadline := time.UnixMilli(authorizationExpires); authDeadline.Before(deadline) {
			deadline = authDeadline
		}
		return conn.SetWriteDeadline(deadline) == nil
	}
	write := func(message any, items []streamItem) bool {
		if !prepareWrite() {
			return false
		}
		if diagnostic == nil {
			return conn.WriteJSON(message) == nil
		}
		phase, writeErr := writeWithTickPhases(conn, message)
		diagnostic.note(message, seq, items, writeErr == nil, phase)
		return writeErr == nil
	}
	send := func(message any) bool { return write(message, nil) }
	sendSamples := func(message gin.H, items []streamItem) bool {
		if indexed != nil {
			message["samples"] = indexed.project(items, message["op"] == "snapshot")
			message["sampleEncoding"] = runtimeIndexedEncoding
			return write(message, items)
		}
		message["samples"] = wire.project(items)
		if wire.compact {
			message["sampleEncoding"] = runtimeCompactEncoding
		}
		return write(message, items)
	}
	snapshot := func() bool {
		items := s.projectStreamItems(ids, &scratch)
		previous = map[string]streamPrev{}
		for i := range items {
			// runtime 流的 snapshot 保留 unknown 样本（B02：unknown 是一次性
			// 下发且随后保持静默），因此这里为每个项建锚点，包括 unknown 常量。
			previous[items[i].id] = items[i].anchor()
		}
		watermark = itemsWatermark(items)
		seq++
		return sendSamples(gin.H{"op": "snapshot", "streamId": streamID, "seq": seq, "watermark": watermark, "version": version}, items)
	}
	if !snapshot() {
		return
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	heartbeat := time.NewTicker(streamSessionCheck)
	defer heartbeat.Stop()
	versionCheck := time.NewTicker(streamVersionCheck)
	defer versionCheck.Stop()
	for {
		select {
		case <-expires.C:
			return
		case <-done:
			return
		case cmd := <-commands:
			switch cmd.Op {
			case "ping":
				if !send(gin.H{"op": "pong", "requestId": cmd.RequestID, "seq": seq, "watermark": watermark}) {
					return
				}
			case "resync":
				if !snapshot() {
					return
				}
			default:
				// Subscribe/unsubscribe are refused: the binding set is fixed by the
				// published version and a view token must not widen it.
				if !send(gin.H{"op": "error", "code": "UNSUPPORTED", "requestId": cmd.RequestID}) {
					return
				}
			}
		case <-heartbeat.C:
			if !alive() {
				return
			}
			// A scoped display can renew via HTTP. Use its verified deadline
			// while keeping the original upper bound for admin connections.
			if !expires.Stop() {
				select {
				case <-expires.C:
				default:
				}
			}
			expires.Reset(time.Until(time.UnixMilli(authorizationExpires)))
			if !send(gin.H{"op": "heartbeat", "seq": seq, "watermark": watermark, "time": time.Now().UTC().Format(time.RFC3339Nano)}) {
				return
			}
			if !prepareWrite() || conn.WriteMessage(websocket.PingMessage, nil) != nil {
				return
			}
		case <-versionCheck.C:
			var current sql.NullString
			err := s.db.QueryRow(`SELECT published_version_id FROM screens WHERE slug=?`, slug).Scan(&current)
			if err != nil || !current.Valid || current.String != version {
				_ = send(gin.H{"op": "version-changed", "code": "SCENE_CHANGED", "version": version, "time": time.Now().UTC().Format(time.RFC3339Nano)})
				deadline := time.Now().Add(time.Second)
				if authDeadline := time.UnixMilli(authorizationExpires); authDeadline.Before(deadline) {
					deadline = authDeadline
				}
				_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4001, "scene changed"), deadline)
				return
			}
		case deliveredTick := <-tick.C:
			var phase tickPhase
			if diagnostic != nil {
				phase.TickUS = deliveredTick.UnixMicro()
				phase.SelectedUS = time.Now().UnixMicro()
				phase.ProjectStartUS = time.Now().UnixMicro()
			}
			items := s.projectStreamItems(ids, &scratch)
			if diagnostic != nil {
				phase.ProjectEndUS = time.Now().UnixMicro()
			}
			clear(changed)
			changed = changed[:0]
			for i := range items {
				item := &items[i]
				// 类型化比较替代逐点 json.Marshal + 字符串比较：unknown 常量
				// 稳定不重复推送（B02），collector 投影按修订号/连接状态判断，
				// 管理端 fallback 按惰性内容签名判断。
				if previous[item.id].changed(item) {
					previous[item.id] = item.anchor()
					changed = append(changed, *item)
				}
			}
			if diagnostic != nil {
				phase.CompareEndUS = time.Now().UnixMicro()
				phase.Changed = len(changed)
				diagnostic.saveTick(phase)
			}
			if len(changed) == 0 {
				continue
			}
			seq++
			for i := range changed {
				if w := itemWatermark(&changed[i]); w > watermark {
					watermark = w
				}
			}
			if !sendSamples(gin.H{"op": "delta", "seq": seq, "watermark": watermark}, changed) {
				return
			}
		}
	}
}

// closeStreamsForHashes closes every tracked stream whose session hash matches.
func (s *server) closeStreamsForHashes(hashes []string) {
	if len(hashes) == 0 {
		return
	}
	set := make(map[string]bool, len(hashes))
	for _, h := range hashes {
		set[h] = true
	}
	s.streams.Range(func(_, value any) bool {
		stream := value.(activeStream)
		if set[stream.tokenHash] {
			_ = stream.conn.Close()
		}
		return true
	})
}

// revoked stream sessions are closed by closeStreamsForHashes

// closeRuntimeScreenStreams is invoked after a successful HTTP publication
// transaction and before its success response. The connection registry closes
// existing viewers synchronously; runtimeStream's post-registration check
// catches a connection that was still being upgraded during this scan. The
// periodic version check remains a fallback for non-HTTP database changes.
func (s *server) closeRuntimeScreenStreams(screenID string) {
	if screenID == "" {
		return
	}
	s.streams.Range(func(_, value any) bool {
		stream := value.(activeStream)
		if stream.runtimeScreenID == screenID {
			_ = stream.conn.Close()
		}
		return true
	})
}
