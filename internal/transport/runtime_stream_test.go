package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"mini-scada/internal/collector"
	"mini-scada/internal/historian"
)

func websocketHeaders(values map[string][]string) http.Header {
	header := http.Header{}
	for key, list := range values {
		for _, value := range list {
			header.Add(key, value)
		}
	}
	return header
}

func (h viewHarness) bindPoint(screenID string) (string, string) {
	h.t.Helper()
	return h.bindPointWithID(screenID, "")
}

func (h viewHarness) bindPointWithID(screenID, pointID string) (string, string) {
	h.t.Helper()
	if pointID == "" {
		pointID = strings.Repeat("cd", 16)
	}
	if _, e := h.s.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0)`); e != nil {
		h.t.Fatal(e)
	}
	if _, e := h.s.db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,0,0)`, pointID, "c", "S", "S", "s1", "{}", "float64"); e != nil {
		h.t.Fatal(e)
	}
	var versionID string
	if e := h.s.db.QueryRow(`SELECT published_version_id FROM screens WHERE id=?`, screenID).Scan(&versionID); e != nil {
		h.t.Fatal(e)
	}
	if _, e := h.s.db.Exec(`INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES(?,?,?,?)`, versionID, "object-1", "value", pointID); e != nil {
		h.t.Fatal(e)
	}
	return pointID, versionID
}

func (h viewHarness) dialStream(path string, cookies ...string) *websocket.Conn {
	h.t.Helper()
	wsURL := "ws" + strings.TrimPrefix(h.base, "http") + path
	headers := map[string][]string{"Origin": []string{h.base}}
	for _, c := range cookies {
		headers["Cookie"] = append(headers["Cookie"], c)
	}
	conn, _, e := websocket.DefaultDialer.Dial(wsURL, websocketHeaders(headers))
	if e != nil {
		h.t.Fatalf("dial stream: %v", e)
	}
	return conn
}

func TestRuntimeStreamAdminSessionAndScope(t *testing.T) {
	h := newViewHarness(t)
	screenID, _ := h.publishTestScreen("流画面", "stream-screen")
	pointID, versionID := h.bindPoint(screenID)
	conn := h.dialStream("/api/v1/runtime/stream-screen/stream?version="+versionID, "session=token")
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	readOp := func(want string) map[string]any {
		t.Helper()
		for i := 0; i < 40; i++ {
			var message map[string]any
			if e := conn.ReadJSON(&message); e != nil {
				t.Fatalf("read %s: %v", want, e)
			}
			if message["op"] == want {
				return message
			}
		}
		t.Fatalf("no %s message", want)
		return nil
	}
	snapshot := readOp("snapshot")
	if snapshot["version"] != versionID || snapshot["seq"].(float64) <= 0 {
		t.Fatalf("snapshot: %v", snapshot)
	}
	if e := conn.WriteJSON(map[string]any{"op": "subscribe", "pointIds": []string{pointID}, "requestId": "r1"}); e != nil {
		t.Fatal(e)
	}
	if errMsg := readOp("error"); errMsg["code"] != "UNSUPPORTED" {
		t.Fatalf("subscribe scope: %v", errMsg)
	}
	h.s.mu.Lock()
	h.s.values[pointID] = gin.H{"pointId": pointID, "value": 7.5, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
	h.s.mu.Unlock()
	delta := readOp("delta")
	if delta["seq"].(float64) <= snapshot["seq"].(float64) {
		t.Fatalf("delta seq: %v", delta)
	}
	// 缓存条目被删除或连接被禁用时，旧值必须立即失效，不能等浏览器周期性 resync。
	h.s.mu.Lock()
	delete(h.s.values, pointID)
	h.s.mu.Unlock()
	unknown := readOp("delta")
	items, ok := unknown["samples"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("unknown delta: %v", unknown)
	}
	item, ok := items[0].(map[string]any)
	if !ok || item["pointId"] != pointID || item["quality"] != "unknown" || item["value"] != nil {
		t.Fatalf("unknown sample: %v", items[0])
	}
	if e := conn.WriteJSON(map[string]any{"op": "resync", "requestId": "r2"}); e != nil {
		t.Fatal(e)
	}
	if resync := readOp("snapshot"); resync["version"] != versionID {
		t.Fatalf("resync: %v", resync)
	}
	if e := conn.WriteJSON(map[string]any{"op": "ping", "requestId": "r3"}); e != nil {
		t.Fatal(e)
	}
	if pong := readOp("pong"); pong["requestId"] != "r3" {
		t.Fatalf("pong: %v", pong)
	}
	badURL := "ws" + strings.TrimPrefix(h.base, "http") + "/api/v1/runtime/stream-screen/stream?version=" + strings.Repeat("0", 32)
	if _, response, e := websocket.DefaultDialer.Dial(badURL, websocketHeaders(map[string][]string{"Origin": []string{h.base}, "Cookie": []string{"session=token"}})); e == nil || response == nil || response.StatusCode != 409 {
		t.Fatalf("stale version stream: %v %v", response, e)
	}
}

func TestRuntimeStreamRequiresViewSessionAndStopsOnRevoke(t *testing.T) {
	h := newViewHarness(t)
	screenID, _ := h.publishTestScreen("撤销流", "revoke-stream")
	_, versionID := h.bindPoint(screenID)
	issued := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true)
	var token struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	h.data(issued, &token)
	exchange := h.do("POST", "/api/v1/runtime/revoke-stream/exchange", map[string]any{"token": token.Token}, false)
	if exchange.Code != 200 {
		t.Fatalf("exchange: %d %s", exchange.Code, exchange.Body)
	}
	viewCookie := exchange.Result().Cookies()[0]
	wsURL := "ws" + strings.TrimPrefix(h.base, "http") + "/api/v1/runtime/revoke-stream/stream?version=" + versionID
	if _, response, e := websocket.DefaultDialer.Dial(wsURL, websocketHeaders(map[string][]string{"Origin": []string{h.base}})); e == nil || response == nil || response.StatusCode != 401 {
		t.Fatalf("unauthenticated stream: %v %v", response, e)
	}
	conn := h.dialStream("/api/v1/runtime/revoke-stream/stream?version="+versionID, viewCookie.String())
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var first map[string]any
	if e := conn.ReadJSON(&first); e != nil || first["op"] != "snapshot" {
		t.Fatalf("view snapshot: %v %v", first, e)
	}
	if res := h.do("DELETE", "/api/v1/screens/"+screenID+"/tokens/"+token.ID, nil, true); res.Code != 200 {
		t.Fatalf("revoke: %d %s", res.Code, res.Body)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	closed := false
	for i := 0; i < 10; i++ {
		var message map[string]any
		if e := conn.ReadJSON(&message); e != nil {
			closed = true
			break
		}
	}
	if !closed {
		t.Fatal("stream stayed open after token revoke")
	}
}

// collectorQualitySink is the history projection for the app-level quality
// consistency test; it records events without a database.
type collectorQualitySink struct {
	mu     sync.Mutex
	events []historian.Sample
}

func (s *collectorQualitySink) InstallContext(context.Context, string, uint64, map[string]historian.Policy) error {
	return nil
}
func (s *collectorQualitySink) Publish(event historian.Event) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event.Sample)
	return true
}
func (s *collectorQualitySink) Barrier(context.Context) error { return nil }

func (s *collectorQualitySink) lastFor(pointID string) (historian.Sample, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.events) - 1; i >= 0; i-- {
		if s.events[i].PointID == pointID {
			return s.events[i], true
		}
	}
	return historian.Sample{}, false
}

func (s *collectorQualitySink) waitFor(t *testing.T, pointID, quality string, timeout time.Duration) historian.Sample {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if event, ok := s.lastFor(pointID); ok && event.Quality == quality {
			return event
		}
		time.Sleep(10 * time.Millisecond)
	}
	event, _ := s.lastFor(pointID)
	t.Fatalf("history for %s never reached %q: %+v", pointID, quality, event)
	return historian.Sample{}
}

type runtimeQualityView struct {
	PointID      string
	Value        any
	Quality      string
	LastGoodTime string
}

func runtimeQualityFromMap(item map[string]any) runtimeQualityView {
	view := runtimeQualityView{PointID: fmt.Sprint(item["pointId"]), Value: item["value"]}
	if quality, ok := item["quality"].(string); ok {
		view.Quality = quality
	}
	if last, ok := item["lastGoodTime"].(string); ok {
		view.LastGoodTime = last
	}
	return view
}

func (h viewHarness) runtimeQualityValues(slug, version string) map[string]runtimeQualityView {
	h.t.Helper()
	res := h.do("GET", "/api/v1/runtime/"+slug+"/values?version="+version, nil, true)
	if res.Code != 200 {
		h.t.Fatalf("runtime values: %d %s", res.Code, res.Body)
	}
	var body struct {
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		h.t.Fatalf("decode runtime values: %v", err)
	}
	out := make(map[string]runtimeQualityView, len(body.Data.Items))
	for _, item := range body.Data.Items {
		view := runtimeQualityFromMap(item)
		out[view.PointID] = view
	}
	return out
}

func requireQualityView(t *testing.T, label string, view runtimeQualityView, quality string, value any) {
	t.Helper()
	if view.Quality != quality || !reflect.DeepEqual(view.Value, value) {
		t.Fatalf("%s: quality=%q value=%#v, want %q/%#v", label, view.Quality, view.Value, quality, value)
	}
}

func readStreamSnapshot(t *testing.T, conn *websocket.Conn) map[string]runtimeQualityView {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var message map[string]any
		if err := conn.ReadJSON(&message); err != nil {
			t.Fatalf("read stream snapshot: %v", err)
		}
		if message["op"] != "snapshot" {
			continue
		}
		samples, _ := message["samples"].([]any)
		out := make(map[string]runtimeQualityView, len(samples))
		for _, raw := range samples {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			view := runtimeQualityFromMap(item)
			out[view.PointID] = view
		}
		return out
	}
}

func waitStreamViews(t *testing.T, conn *websocket.Conn, want map[string]func(runtimeQualityView) bool, timeout time.Duration) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	for len(want) > 0 {
		var message map[string]any
		if err := conn.ReadJSON(&message); err != nil {
			t.Fatalf("read stream while waiting for %d samples: %v", len(want), err)
		}
		samples, _ := message["samples"].([]any)
		for _, raw := range samples {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			view := runtimeQualityFromMap(item)
			if check, ok := want[view.PointID]; ok && check(view) {
				delete(want, view.PointID)
			}
		}
	}
}

func qualityIs(quality string, value any) func(runtimeQualityView) bool {
	return func(view runtimeQualityView) bool {
		return view.Quality == quality && reflect.DeepEqual(view.Value, value)
	}
}

// TestRuntimeQualityRulesEndToEnd proves the collector quality merge (bad never
// promoted), value clearing (bad/unknown -> nil) and stale expiry reach the HTTP
// runtime values endpoint, the runtime WebSocket stream and history with the same
// verdicts (F-01/F-02).
func TestRuntimeQualityRulesEndToEnd(t *testing.T) {
	h := newViewHarness(t)
	const slug = "quality-rules"
	screenID, _ := h.publishTestScreen("质量一致性", slug)
	var versionID string
	if err := h.s.db.QueryRow("SELECT published_version_id FROM screens WHERE id=?", screenID).Scan(&versionID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.db.Exec("INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('qc','qc','simulator',1,'{}',0,0)"); err != nil {
		t.Fatal(err)
	}
	goodID := strings.Repeat("a1", 16)
	uncertainID := strings.Repeat("b2", 16)
	badID := strings.Repeat("c3", 16)
	insertPoint := func(id, code, source, limits string) {
		t.Helper()
		if _, err := h.s.db.Exec("INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,limits_json,history_mode,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?,?,?,0,0)", id, "qc", code, code, code, source, "float64", 60000, limits, "all"); err != nil {
			t.Fatal(err)
		}
	}
	// A silent connection: one read at worker start, then nothing for 60s, so the
	// stale verdict can be observed deterministically by advancing the clock.
	insertPoint(goodID, "Q1", `{"kind":"constant","value":5}`, "{}")
	insertPoint(uncertainID, "Q2", `{"kind":"constant","value":42}`, `{"max":10}`)
	// Invalid limits make the conversion fail on every read: bad with nil value.
	insertPoint(badID, "Q3", `{"kind":"constant","value":42}`, `{"min":10,"max":1}`)
	for i, id := range []string{goodID, uncertainID, badID} {
		if _, err := h.s.db.Exec("INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES(?,?,?,?)", versionID, fmt.Sprintf("obj-%d", i), "value", id); err != nil {
			t.Fatal(err)
		}
	}

	var clockNS atomic.Int64
	clockNS.Store(time.Now().UnixNano())
	nowFn := func() time.Time { return time.Unix(0, clockNS.Load()).UTC() }
	m := collector.NewWithClock(nowFn)
	t.Cleanup(m.Close)
	sink := &collectorQualitySink{}
	if err := m.AttachHistory(sink); err != nil {
		t.Fatal(err)
	}
	h.s.collector = m
	if err := m.Sync(context.Background(), h.s.db); err != nil {
		t.Fatal(err)
	}

	waitLatest := func(id, quality string) collector.Sample {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if sample := m.Latest([]string{id})[0]; sample.Quality == quality {
				return sample
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("latest %s never reached %q: %+v", id, quality, m.Latest([]string{id})[0])
		return collector.Sample{}
	}

	// Current-value phase: good value, uncertain out-of-limits value, and a
	// conversion failure must all agree across latest, history, HTTP and WS.
	if sample := waitLatest(goodID, "good"); sample.Value != 5.0 {
		t.Fatalf("good sample: %+v", sample)
	}
	if sample := waitLatest(uncertainID, "uncertain"); sample.Value != 42.0 {
		t.Fatalf("uncertain sample: %+v", sample)
	}
	if sample := waitLatest(badID, "bad"); sample.Value != nil {
		t.Fatalf("bad sample kept a value: %+v", sample)
	}
	if event := sink.waitFor(t, goodID, "good", 3*time.Second); event.Value != 5.0 {
		t.Fatalf("good history: %+v", event)
	}
	if event := sink.waitFor(t, uncertainID, "uncertain", 3*time.Second); event.Value != 42.0 {
		t.Fatalf("uncertain history: %+v", event)
	}
	if event := sink.waitFor(t, badID, "bad", 3*time.Second); event.Value != nil {
		t.Fatalf("bad history kept a value: %+v", event)
	}
	values := h.runtimeQualityValues(slug, versionID)
	requireQualityView(t, "values good", values[goodID], "good", 5.0)
	requireQualityView(t, "values uncertain", values[uncertainID], "uncertain", 42.0)
	requireQualityView(t, "values bad", values[badID], "bad", nil)
	conn := h.dialStream("/api/v1/runtime/"+slug+"/stream?version="+versionID, "session=token")
	defer conn.Close()
	snapshot := readStreamSnapshot(t, conn)
	requireQualityView(t, "stream good", snapshot[goodID], "good", 5.0)
	requireQualityView(t, "stream uncertain", snapshot[uncertainID], "uncertain", 42.0)
	requireQualityView(t, "stream bad", snapshot[badID], "bad", nil)

	// Silence past staleAfter: good and uncertain expire to stale/null while bad
	// stays bad; lastGoodTime survives and the change is recorded once.
	clockNS.Store(time.Now().Add(4 * time.Minute).UnixNano())
	if sample := waitLatest(goodID, "stale"); sample.Value != nil || sample.LastGoodTime == nil {
		t.Fatalf("stale good sample: %+v", sample)
	}
	if sample := waitLatest(uncertainID, "stale"); sample.Value != nil {
		t.Fatalf("stale uncertain sample: %+v", sample)
	}
	if sample := m.Latest([]string{badID})[0]; sample.Quality != "bad" || sample.Value != nil {
		t.Fatalf("bad quality was rewritten: %+v", sample)
	}
	if event := sink.waitFor(t, goodID, "stale", 3*time.Second); event.Value != nil {
		t.Fatalf("stale history kept a value: %+v", event)
	}
	if event := sink.waitFor(t, uncertainID, "stale", 3*time.Second); event.Value != nil {
		t.Fatalf("stale uncertain history kept a value: %+v", event)
	}
	values = h.runtimeQualityValues(slug, versionID)
	requireQualityView(t, "values stale good", values[goodID], "stale", nil)
	requireQualityView(t, "values stale uncertain", values[uncertainID], "stale", nil)
	requireQualityView(t, "values still bad", values[badID], "bad", nil)
	if values[goodID].LastGoodTime == "" {
		t.Fatal("stale runtime value lost lastGoodTime")
	}
	waitStreamViews(t, conn, map[string]func(runtimeQualityView) bool{
		goodID:      qualityIs("stale", nil),
		uncertainID: qualityIs("stale", nil),
	}, 5*time.Second)

	// Recovery: restore the clock, restart the silent workers and prove fresh
	// samples win again on every channel.
	clockNS.Store(time.Now().UnixNano())
	m.RequestRestart("qc")
	if err := m.Sync(context.Background(), h.s.db); err != nil {
		t.Fatal(err)
	}
	if sample := waitLatest(goodID, "good"); sample.Value != 5.0 {
		t.Fatalf("recovered good sample: %+v", sample)
	}
	if sample := waitLatest(uncertainID, "uncertain"); sample.Value != 42.0 {
		t.Fatalf("recovered uncertain sample: %+v", sample)
	}
	if event := sink.waitFor(t, goodID, "good", 3*time.Second); event.Value != 5.0 {
		t.Fatalf("recovered good history: %+v", event)
	}
	values = h.runtimeQualityValues(slug, versionID)
	requireQualityView(t, "values recovered good", values[goodID], "good", 5.0)
	requireQualityView(t, "values recovered uncertain", values[uncertainID], "uncertain", 42.0)
	waitStreamViews(t, conn, map[string]func(runtimeQualityView) bool{
		goodID:      qualityIs("good", 5.0),
		uncertainID: qualityIs("uncertain", 42.0),
	}, 5*time.Second)
}

// runtimeStreamInbox 持续读取一条实时流连接，把消息交给主测试按需消费。
// 静默期断言不能直接给连接设读超时：gorilla 的读错误是粘滞的，一次超时后
// 同一条连接无法继续验证恢复流程，因此用独立读协程 + channel 收集消息。
type runtimeStreamInbox struct {
	messages chan map[string]any
	closed   chan struct{}
}

func newRuntimeStreamInbox(conn *websocket.Conn) *runtimeStreamInbox {
	inbox := &runtimeStreamInbox{messages: make(chan map[string]any, 64), closed: make(chan struct{})}
	go func() {
		defer close(inbox.closed)
		for {
			var message map[string]any
			if err := conn.ReadJSON(&message); err != nil {
				return
			}
			inbox.messages <- message
		}
	}()
	return inbox
}

// next 等待指定 op 的消息；其间的 heartbeat 等其它消息忽略。
func (inbox *runtimeStreamInbox) next(t *testing.T, op string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case message := <-inbox.messages:
			if message["op"] == op {
				return message
			}
		case <-inbox.closed:
			t.Fatalf("stream closed while waiting for %s", op)
		case <-deadline:
			t.Fatalf("no %s message within %v", op, timeout)
		}
	}
}

// quiet 断言 duration 内没有 delta/error 消息到达，用于证明 unknown 增量幂等：
// unknown 是常量样本，不会随每个 100ms tick 重复推送。
func (inbox *runtimeStreamInbox) quiet(t *testing.T, duration time.Duration) {
	t.Helper()
	deadline := time.After(duration)
	for {
		select {
		case message := <-inbox.messages:
			if message["op"] == "delta" || message["op"] == "error" {
				t.Fatalf("unexpected %s during %v quiet period: %v", message["op"], duration, message)
			}
		case <-inbox.closed:
			t.Fatal("stream closed during quiet period")
		case <-deadline:
			return
		}
	}
}

// singleStreamSample 断言 snapshot/delta 恰好携带一个指定点位的样本并返回它。
func singleStreamSample(t *testing.T, message map[string]any, pointID string) map[string]any {
	t.Helper()
	samples, ok := message["samples"].([]any)
	if !ok || len(samples) != 1 {
		t.Fatalf("%s samples = %v, want exactly one", message["op"], message["samples"])
	}
	item, ok := samples[0].(map[string]any)
	if !ok || item["pointId"] != pointID {
		t.Fatalf("%s sample = %v, want pointId %s", message["op"], samples[0], pointID)
	}
	return item
}

// TestRuntimeStreamUnknownLifecycle 是 B02 的正式回归：good→unknown 必须立即
// 以一条 unknown 增量让旧值失效且只发一次；unknown→good 能恢复；两类增量的
// seq 严格单调；resync snapshot 携带当前值。
//
// 两处 hunk（snapshot 与 delta 都保留 unknown 样本）缺一不可：只保留 delta
// hunk 时，snapshot 重建的 previous 不含 unknown，连接建立/resync 后会多推一条
// 无意义的 unknown 增量（本用例开头的静默断言覆盖该场景）；只保留 snapshot
// hunk 时 good→unknown 永远不产生增量，第 3 步会超时失败。
func TestRuntimeStreamUnknownLifecycle(t *testing.T) {
	h := newViewHarness(t)
	const slug = "unknown-lifecycle"
	screenID, _ := h.publishTestScreen("unknown 生命周期", slug)
	pointID, versionID := h.bindPoint(screenID)
	conn := h.dialStream("/api/v1/runtime/"+slug+"/stream?version="+versionID, "session=token")
	defer conn.Close()
	inbox := newRuntimeStreamInbox(conn)

	// 1. 初始未上报点：首个 snapshot 中 quality=unknown、value=nil。
	snapshot := inbox.next(t, "snapshot", 5*time.Second)
	initial := singleStreamSample(t, snapshot, pointID)
	if initial["quality"] != "unknown" || initial["value"] != nil {
		t.Fatalf("initial unknown sample: %v", initial)
	}
	snapshotSeq := snapshot["seq"].(float64)
	// snapshot 已把 unknown 记录进 previous，随后的 tick 不应再把它当变化推送。
	inbox.quiet(t, 350*time.Millisecond)

	// 2. 写入 good → 恰好一条 good 增量，seq 严格大于 snapshot。
	h.s.mu.Lock()
	h.s.values[pointID] = gin.H{"pointId": pointID, "value": 7.5, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
	h.s.mu.Unlock()
	good := inbox.next(t, "delta", 2*time.Second)
	goodSample := singleStreamSample(t, good, pointID)
	if goodSample["quality"] != "good" || goodSample["value"] != 7.5 {
		t.Fatalf("good sample: %v", goodSample)
	}
	goodSeq := good["seq"].(float64)
	if goodSeq <= snapshotSeq {
		t.Fatalf("good delta seq %v not after snapshot seq %v", goodSeq, snapshotSeq)
	}

	// 3. 删除缓存 → 恰好一条 unknown 增量（value=nil）让旧 good 立即失效；
	//    随后 350ms 保持静默（幂等，不重复推送）。
	h.s.mu.Lock()
	delete(h.s.values, pointID)
	h.s.mu.Unlock()
	unknown := inbox.next(t, "delta", 2*time.Second)
	unknownSample := singleStreamSample(t, unknown, pointID)
	if unknownSample["quality"] != "unknown" || unknownSample["value"] != nil {
		t.Fatalf("unknown sample: %v", unknownSample)
	}
	unknownSeq := unknown["seq"].(float64)
	if unknownSeq <= goodSeq {
		t.Fatalf("unknown delta seq %v not after good delta seq %v", unknownSeq, goodSeq)
	}
	inbox.quiet(t, 350*time.Millisecond)

	// 4. 再写 good → 恢复一条 good 增量（unknown→good）。
	h.s.mu.Lock()
	h.s.values[pointID] = gin.H{"pointId": pointID, "value": 8.5, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
	h.s.mu.Unlock()
	recovered := inbox.next(t, "delta", 2*time.Second)
	recoveredSample := singleStreamSample(t, recovered, pointID)
	if recoveredSample["quality"] != "good" || recoveredSample["value"] != 8.5 {
		t.Fatalf("recovered sample: %v", recoveredSample)
	}
	recoveredSeq := recovered["seq"].(float64)
	if recoveredSeq <= unknownSeq {
		t.Fatalf("recovered delta seq %v not after unknown delta seq %v", recoveredSeq, unknownSeq)
	}

	// 5. resync snapshot 携带当前值，seq 继续单调递增。
	if e := conn.WriteJSON(map[string]any{"op": "resync", "requestId": "r-unknown"}); e != nil {
		t.Fatal(e)
	}
	resync := inbox.next(t, "snapshot", 2*time.Second)
	resyncSample := singleStreamSample(t, resync, pointID)
	if resyncSample["quality"] != "good" || resyncSample["value"] != 8.5 {
		t.Fatalf("resync sample: %v", resyncSample)
	}
	if resyncSeq := resync["seq"].(float64); resyncSeq <= recoveredSeq {
		t.Fatalf("resync seq %v not after recovered delta seq %v", resyncSeq, recoveredSeq)
	}
}
