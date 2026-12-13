package transport

// Phase 5 实时管线优化的回归：
//   - changed/anchor：修订号变化触发、连接状态变化（修订号不变）触发、opaque
//     fallback 内容变化触发、相同内容不触发、unknown 只下发一次；
//   - streamItems：fallback 优先级、collector 投影（真实 collector 经 simulator
//     采集）不是 opaque、无变化 tick 判定为零、空数组编码为 []；
//   - 订阅批量校验：合法/非法/混合/归档/去重/上限 1000/DB 错误；
//   - 兼容包装 streamSamples 仍保持旧的 gin.H 形状（供既有测试/基准）。
// JSON 线协议字段（pointId/value/quality/receivedTime/connectionState 等）不变。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	_ "modernc.org/sqlite"

	"mini-scada/internal/collector"
)

// streamTestItem 构造一个与生产 streamItems 相同形状的 collector 投影项。
func streamTestItem(id, quality string, revision uint64, connState string, received time.Time) streamItem {
	return streamItem{
		id:              id,
		quality:         quality,
		revision:        revision,
		connectionState: connState,
		wire:            collector.Sample{PointID: id, Quality: quality, ConnectionState: connState, Revision: revision, ReceivedTime: received},
	}
}

// streamTestFallback 构造一个管理端 fallback 缓存项（opaque，按内容签名比较）。
func streamTestFallback(id string, value any, received string) streamItem {
	return streamItem{
		id:      id,
		quality: "good",
		opaque:  true,
		wire:    gin.H{"pointId": id, "value": value, "quality": "good", "receivedTime": received},
	}
}

func TestStreamChangedRevisionAndConnectionState(t *testing.T) {
	base := time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)
	first := streamTestItem("p", "good", 1, "connected", base)
	anchor := first.anchor()

	// 相同内容：不触发（无变化 tick 必须静默）。
	same := streamTestItem("p", "good", 1, "connected", base)
	if anchor.changed(&same) {
		t.Fatal("相同修订号/连接状态被判为变化")
	}
	// 修订号变化：触发（新样本或质量变化都会推进修订号）。
	newer := streamTestItem("p", "good", 2, "connected", base.Add(time.Second))
	if !anchor.changed(&newer) {
		t.Fatal("修订号变化未触发")
	}
	// 连接状态变化但修订号不变：必须触发（连接断开/恢复不需要新样本）。
	reconnecting := streamTestItem("p", "good", 1, "reconnecting", base)
	if !anchor.changed(&reconnecting) {
		t.Fatal("连接状态变化未触发")
	}
	// 接收时间变化（worker 重启后修订号撞号的兜底）：必须触发。
	restart := streamTestItem("p", "good", 1, "connected", base.Add(2*time.Second))
	if !anchor.changed(&restart) {
		t.Fatal("接收时间变化未触发")
	}
	// 更新锚点后，同一新样本不再触发。
	newAnchor := newer.anchor()
	next := streamTestItem("p", "good", 2, "connected", base.Add(time.Second))
	if newAnchor.changed(&next) {
		t.Fatal("锚点更新后同一内容仍被判为变化")
	}
}

func TestStreamChangedOpaqueFallback(t *testing.T) {
	received := time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	first := streamTestFallback("f", 1.0, received)
	if !first.opaque {
		t.Fatal("fallback 项应为 opaque")
	}
	anchor := first.anchor()

	// 相同内容（gin.H 字段与 receivedTime 全部相同）：不触发。
	same := streamTestFallback("f", 1.0, received)
	if anchor.changed(&same) {
		t.Fatal("相同 fallback 内容被判为变化")
	}
	// 值变化：触发。
	newValue := streamTestFallback("f", 2.0, received)
	if !anchor.changed(&newValue) {
		t.Fatal("fallback 值变化未触发")
	}
	// 只有接收时间变化也触发（与旧 json.Marshal 比较语义一致）。
	newTime := streamTestFallback("f", 1.0, time.Date(2026, 12, 10, 22, 0, 1, 0, time.UTC).Format(time.RFC3339Nano))
	if !anchor.changed(&newTime) {
		t.Fatal("fallback 接收时间变化未触发")
	}
	// 签名按需计算并缓存：anchor 已计算一次，changed 复用。
	if first.opaqueness == "" {
		t.Fatal("opaque anchor 未计算内容签名")
	}
}

func TestStreamChangedUnknownOnce(t *testing.T) {
	base := time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)
	unknown := streamItem{id: "p", quality: "unknown", wire: gin.H{"pointId": "p", "value": nil, "quality": "unknown"}}
	// snapshot 已下发 unknown：随后的 tick 不再重复。
	unknownAnchor := unknown.anchor()
	if unknownAnchor.changed(&unknown) {
		t.Fatal("unknown 常量在 snapshot 后重复触发")
	}
	// good→unknown：立即下发一次（旧值失效）。
	good := streamTestItem("p", "good", 3, "connected", base)
	goodAnchor := good.anchor()
	if !goodAnchor.changed(&unknown) {
		t.Fatal("good→unknown 未触发")
	}
	// unknown 落锚后保持静默（一次性语义）。
	if unknown.anchor().changed(&unknown) {
		t.Fatal("unknown 落锚后仍重复触发")
	}
	// unknown→good：恢复时下发一次。
	if !unknownAnchor.changed(&good) {
		t.Fatal("unknown→good 未触发")
	}
}

func TestStreamItemsFallbackPriorityAndUnknown(t *testing.T) {
	ids := []string{"00000000000000000000000000000001", "00000000000000000000000000000002"}
	received := time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	s := &server{values: map[string]gin.H{ids[0]: {"pointId": ids[0], "value": 42.0, "quality": "good", "receivedTime": received}}}
	items := s.streamItems(ids)
	if len(items) != 2 {
		t.Fatalf("items = %d，期望 2", len(items))
	}
	if !items[0].opaque {
		t.Fatal("fallback 命中项应为 opaque")
	}
	if fallback, ok := items[0].wire.(gin.H); !ok || fallback["value"] != 42.0 {
		t.Fatalf("fallback wire = %#v", items[0].wire)
	}
	if items[1].quality != "unknown" || items[1].opaque || items[1].revision != 0 {
		t.Fatalf("缺失项应为 unknown 常量：%+v", items[1])
	}
	if wire, ok := items[1].wire.(gin.H); !ok || wire["quality"] != "unknown" || wire["value"] != nil || wire["pointId"] != ids[1] {
		t.Fatalf("缺失项 wire = %#v", items[1].wire)
	}

	// nil gin.H 值按旧实现视为无缓存。
	s2 := &server{values: map[string]gin.H{ids[0]: nil}}
	if got := s2.streamItems(ids[:1])[0]; got.quality != "unknown" {
		t.Fatalf("nil fallback 值应为 unknown：%+v", got)
	}

	// 空数组编码保持 []（不是 null），与旧实现一致。
	blob, err := json.Marshal(gin.H{"samples": streamWires(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if string(blob) != "{\"samples\":[]}" {
		t.Fatalf("空 samples 编码 = %s", blob)
	}
}

// streamCollectorTestServer 建立真实 collector（simulator 常量点位）与最小 server，
// 用于验证 streamItems 的 collector 投影与修订号来源。点位 scan_ms 很大，测试期间
// 只会读到首个样本，因此“无变化”是确定的。
func streamCollectorTestServer(t testing.TB, count int) (*server, []string) {
	t.Helper()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	b, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(b), "\uFEFF")); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('c','c','simulator',1,'{}',0,0)"); e != nil {
		t.Fatal(e)
	}
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("%032x", i+1)
		ids = append(ids, id)
		source := fmt.Sprintf("{\"kind\":\"constant\",\"value\":%d}", i+1)
		if _, e = db.Exec("INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,created_ms,updated_ms) VALUES(?,'c',?,?,?,?,'float64',60000,0,0)", id, id, id, id, source); e != nil {
			t.Fatal(e)
		}
	}
	m := collector.New()
	t.Cleanup(func() { m.Close(); _ = db.Close() })
	if e = m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		latest := m.Latest(ids)
		ready := true
		for _, sample := range latest {
			if sample.Quality != "good" {
				ready = false
				break
			}
		}
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("collector 未在超时内产出样本：%+v", latest)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return &server{db: db, values: map[string]gin.H{}, collector: m}, ids
}

func TestStreamItemsCollectorProjectionAndNoChangeTick(t *testing.T) {
	s, ids := streamCollectorTestServer(t, 3)
	items := s.streamItems(ids)
	previous := make(map[string]streamPrev, len(items))
	for i := range items {
		if items[i].opaque {
			t.Fatalf("collector 投影不应是 opaque：%+v", items[i])
		}
		sample, ok := items[i].wire.(*collector.Sample)
		if !ok {
			t.Fatalf("collector wire 类型 = %T，期望 *collector.Sample", items[i].wire)
		}
		if sample.Revision == 0 {
			t.Fatalf("collector 投影缺少修订号：%+v", sample)
		}
		if items[i].revision != sample.Revision || items[i].connectionState != sample.ConnectionState {
			t.Fatalf("项元数据与 wire 不一致：item=%+v sample=%+v", items[i], sample)
		}
		if items[i].connectionState != "connected" {
			t.Fatalf("connectionState = %q，期望 connected", items[i].connectionState)
		}
		previous[items[i].id] = items[i].anchor()
	}
	// 无变化 tick：类型化比较判定全部未变化（旧实现此时也会 marshal 后判等）。
	next := s.streamItems(ids)
	for i := range next {
		if previous[next[i].id].changed(&next[i]) {
			t.Fatalf("无变化 tick 被判为变化：%+v", next[i])
		}
	}
	// 管理端 fallback 优先于 collector 投影。
	s.mu.Lock()
	s.values[ids[0]] = gin.H{"pointId": ids[0], "value": 1.0, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
	s.mu.Unlock()
	overridden := s.streamItems(ids[:1])[0]
	if !overridden.opaque {
		t.Fatalf("fallback 未优先于 collector 投影：%+v", overridden)
	}
}

func TestStreamValidateSubscriptionBatch(t *testing.T) {
	s, _, ids := streamTestServer(t, 1001)

	// 合法：600 个点位跨 2 个 IN 批次。
	proposed, ok := s.validateStreamSubscription(nil, ids[:600])
	if !ok || len(proposed) != 600 {
		t.Fatalf("600 个合法点位校验失败：ok=%v n=%d", ok, len(proposed))
	}
	// 上限内 1000 个合法。
	if proposed, ok = s.validateStreamSubscription(nil, ids[:1000]); !ok || len(proposed) != 1000 {
		t.Fatalf("1000 个合法点位校验失败：ok=%v n=%d", ok, len(proposed))
	}
	// 超过 1000：拒绝（与旧上限语义一致）。
	if _, ok = s.validateStreamSubscription(nil, ids[:1001]); ok {
		t.Fatal("1001 个点位未被上限拒绝")
	}
	// 去重：同一 ID 重复出现只保留一个，且重复不影响合法性。
	duplicated := []string{ids[0], ids[0], ids[1], ids[1], ids[2]}
	proposed, ok = s.validateStreamSubscription(nil, duplicated)
	if !ok || len(proposed) != 3 {
		t.Fatalf("去重失败：ok=%v proposed=%v", ok, proposed)
	}
	// 非法格式：立即拒绝，不做数据库查询。
	if _, ok = s.validateStreamSubscription(nil, []string{"not-a-point-id"}); ok {
		t.Fatal("非法格式 ID 未被拒绝")
	}
	// 不存在（格式合法）：拒绝。
	missing := fmt.Sprintf("%032x", 0xffffff)
	if _, ok = s.validateStreamSubscription(nil, []string{missing}); ok {
		t.Fatal("不存在的点位未被拒绝")
	}
	// 混合：一个合法 + 一个不存在 → 整批拒绝（与旧逐点语义一致）。
	if _, ok = s.validateStreamSubscription(nil, []string{ids[0], missing}); ok {
		t.Fatal("混合非法请求未被拒绝")
	}
	// 已归档：拒绝。
	if _, e := s.db.Exec("UPDATE points SET archived=1 WHERE id=?", ids[5]); e != nil {
		t.Fatal(e)
	}
	if _, ok = s.validateStreamSubscription(nil, []string{ids[5]}); ok {
		t.Fatal("已归档点位未被拒绝")
	}
	// 已有订阅达到 1000 上限：追加 1 个合法点 → 拒绝（proposed 上限仍是 1000）。
	existing := make(map[string]bool, 1000)
	for _, id := range ids[:1000] {
		existing[id] = true
	}
	if _, ok = s.validateStreamSubscription(existing, []string{ids[1000]}); ok {
		t.Fatal("超过 1000 的合并订阅未被拒绝")
	}
	// 已有订阅未达上限：追加合法点成功。
	existing = make(map[string]bool, 999)
	for _, id := range ids[:999] {
		existing[id] = true
	}
	if proposed, ok = s.validateStreamSubscription(existing, []string{ids[1000]}); !ok || len(proposed) != 1000 {
		t.Fatalf("合并订阅失败：ok=%v n=%d", ok, len(proposed))
	}
	// 空请求：返回原订阅集合。
	if proposed, ok = s.validateStreamSubscription(existing, nil); !ok || len(proposed) != 999 {
		t.Fatalf("空请求失败：ok=%v n=%d", ok, len(proposed))
	}
}

func TestStreamValidateSubscriptionDBError(t *testing.T) {
	s, _, ids := streamTestServer(t, 2)
	// 故障注入：points 表不可读 → 与旧逐点查询一样按校验失败处理（VALIDATION_ERROR）。
	if _, e := s.db.Exec("DROP TABLE points"); e != nil {
		t.Fatal(e)
	}
	if _, ok := s.validateStreamSubscription(nil, ids[:1]); ok {
		t.Fatal("数据库错误未被映射为校验失败")
	}
}

func TestStreamSamplesCompatibilityWrapper(t *testing.T) {
	s, ids := streamCollectorTestServer(t, 2)
	samples := s.streamSamples(ids)
	if len(samples) != 2 {
		t.Fatalf("samples = %d，期望 2", len(samples))
	}
	for i, sample := range samples {
		if sample == nil {
			t.Fatalf("兼容包装第 %d 项为 nil", i)
		}
		if sample["pointId"] != ids[i] || sample["quality"] != "good" {
			t.Fatalf("兼容包装第 %d 项 = %#v", i, sample)
		}
		// 旧实现通过 json 往返把 ReceivedTime 变成字符串；兼容包装必须保持。
		if _, ok := sample["receivedTime"].(string); !ok {
			t.Fatalf("兼容包装 receivedTime 类型 = %T，期望 string", sample["receivedTime"])
		}
		if _, leaked := sample["revision"]; leaked {
			t.Fatalf("兼容包装泄漏 revision：%#v", sample)
		}
	}
}

// TestStreamWireJSONEquivalentToLegacy 证明优化后的 wire（collector.Sample /
// *collector.Sample 直接编码）与旧实现（json.Marshal→Unmarshal 成 gin.H 再编码）
// 的 JSON 语义完全一致：字段集合、omitempty 行为、时间字符串格式、revision 不泄漏。
// 比较前先各自解码成 any，避免 map/struct 的键顺序差异（JSON 对象无序）。
func TestStreamWireJSONEquivalentToLegacy(t *testing.T) {
	base := time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)
	sourceTime := base.Add(-time.Second)
	lastGood := base.Add(-2 * time.Second)
	collectorSamples := []collector.Sample{
		{PointID: "p1", Value: 7.5, Quality: "good", Source: "opcua", ConnectionState: "connected", ReceivedTime: base, SourceTime: &sourceTime, LastGoodTime: &lastGood, Revision: 9, RawQuality: "Good"},
		{PointID: "p2", Value: nil, Quality: "bad", Source: "mqtt", ReceivedTime: base, RawQuality: "read_error", Revision: 3},
		{PointID: "p3", Quality: "stale", Source: "modbus_tcp", ReceivedTime: base, RawQuality: "sample_timeout", Revision: 5},
	}
	legacySamples := make([]gin.H, 0, len(collectorSamples)+2)
	newItems := make([]streamItem, 0, len(collectorSamples)+2)
	for _, sample := range collectorSamples {
		// 旧实现：collector 投影先序列化再反序列化成 gin.H 后编码。
		blob, err := json.Marshal(sample)
		if err != nil {
			t.Fatal(err)
		}
		var legacy gin.H
		if err = json.Unmarshal(blob, &legacy); err != nil {
			t.Fatal(err)
		}
		legacySamples = append(legacySamples, legacy)
		// 新实现：wire 直接是 *collector.Sample（生产 streamItems 的形状）。
		copy := sample
		newItems = append(newItems, streamItem{id: sample.PointID, quality: sample.Quality, revision: sample.Revision, connectionState: sample.ConnectionState, wire: &copy})
	}
	// fallback gin.H 与 unknown 常量在两条路径上都原样编码，也必须一致。
	received := base.Format(time.RFC3339Nano)
	legacySamples = append(legacySamples, gin.H{"pointId": "p4", "value": 1.0, "quality": "good", "receivedTime": received})
	newItems = append(newItems, streamTestFallback("p4", 1.0, received))
	legacySamples = append(legacySamples, gin.H{"pointId": "p5", "value": nil, "quality": "unknown"})
	newItems = append(newItems, streamItem{id: "p5", quality: "unknown", wire: gin.H{"pointId": "p5", "value": nil, "quality": "unknown"}})

	legacyJSON, err := json.Marshal(legacySamples)
	if err != nil {
		t.Fatal(err)
	}
	newJSON, err := json.Marshal(streamWires(newItems))
	if err != nil {
		t.Fatal(err)
	}
	var legacy, optimized any
	if err = json.Unmarshal(legacyJSON, &legacy); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(newJSON, &optimized); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(legacy, optimized) {
		t.Fatalf("JSON 线协议语义变化：\n旧：%s\n新：%s", legacyJSON, newJSON)
	}
	if strings.Contains(string(newJSON), "revision") {
		t.Fatalf("wire JSON 泄漏进程内 revision：%s", newJSON)
	}
}

// readStreamOp 读取消息直到出现期望的 op（忽略 heartbeat 等其它消息），超时即失败；
// 每次读取前重置读期限，避免上一个“静默窗口”的过期期限影响后续读取。
func readStreamOp(t *testing.T, conn *websocket.Conn, want string) map[string]any {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for i := 0; i < 100; i++ {
		var message map[string]any
		if err := conn.ReadJSON(&message); err != nil {
			t.Fatalf("读取 %s 消息: %v", want, err)
		}
		if message["op"] == want {
			return message
		}
	}
	t.Fatalf("未收到 %s 消息", want)
	return nil
}

// assertNoStreamMessage 在 window 内断言没有出现 op==want 的消息；读取超时视为
// 窗口内静默（成功），其它消息（heartbeat 等）忽略。
func assertNoStreamMessage(t *testing.T, conn *websocket.Conn, want string, window time.Duration) {
	t.Helper()
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		var message map[string]any
		if err := conn.ReadJSON(&message); err != nil {
			// 读超时表示窗口内静默（成功）；其它错误（连接被意外关闭等）必须暴露。
			if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
				return
			}
			t.Fatalf("静默窗口内连接异常: %v", err)
		}
		if message["op"] == want {
			t.Fatalf("窗口 %v 内出现不应下发的 %s 消息: %v", window, want, message)
		}
	}
}

// F-06 回归：退订必须同时清掉 subscribed/previous/known 三处状态。旧实现只删
// subscribed 与 previous，已退订点位会在连接生命周期内残留 known[id]=true。
func TestRemoveStreamSubscriptionClearsAllAnchors(t *testing.T) {
	base := time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)
	subscribed := map[string]bool{"a": true, "b": true}
	previous := map[string]streamPrev{
		"a": {exists: true, revision: 1, received: base.UnixNano()},
		"b": {exists: true, revision: 2, received: base.UnixNano()},
	}
	known := map[string]bool{"a": true, "b": true}

	removeStreamSubscription(subscribed, previous, known, "a")
	if _, ok := subscribed["a"]; ok {
		t.Fatal("退订后 subscribed 仍保留该点位")
	}
	if _, ok := previous["a"]; ok {
		t.Fatal("退订后 previous 仍保留比较锚点")
	}
	if known["a"] {
		t.Fatal("退订后 known 仍保留标记（F-06 修复点：会随退订次数无界残留）")
	}
	// 其它订阅点位不受影响。
	if !subscribed["b"] || !known["b"] {
		t.Fatal("退订误删了其它订阅点位")
	}
	if _, ok := previous["b"]; !ok {
		t.Fatal("退订误删了其它点位的比较锚点")
	}
	// 重复退订与未知 id 必须幂等。
	removeStreamSubscription(subscribed, previous, known, "a")
	removeStreamSubscription(subscribed, previous, known, "missing")
}

// F-06：subscribe → 点位归档 → 恰好一条 removed 增量，之后保持静默（removed 是
// 一次性语义）。旧的 known 清理缺失会让重新订阅的已归档点位漏掉/重复 removed。
func TestStreamArchiveAnnouncesRemovedOnce(t *testing.T) {
	s, httpServer, ids := streamTestServer(t, 2)
	id := ids[0]
	s.mu.Lock()
	s.values[id] = gin.H{"pointId": id, "value": 1.0, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
	s.mu.Unlock()
	conn := dialStream(t, httpServer)
	defer conn.Close()
	if err := conn.WriteJSON(streamCommand{Op: "subscribe", PointIDs: []string{id}}); err != nil {
		t.Fatal(err)
	}
	snapshot := readStreamOp(t, conn, "snapshot")
	if samples, _ := snapshot["samples"].([]any); len(samples) != 1 {
		t.Fatalf("snapshot samples = %v，期望 1 条", snapshot["samples"])
	}

	// 点位归档并清掉 fallback 缓存：下一个 tick 必须以一条 removed 增量通知一次。
	if _, err := s.db.Exec("UPDATE points SET archived=1 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	delete(s.values, id)
	s.mu.Unlock()
	delta := readStreamOp(t, conn, "delta")
	removed, _ := delta["removed"].([]any)
	if len(removed) != 1 || removed[0] != id {
		t.Fatalf("removed delta = %v，期望恰好通知 %s 一次", delta, id)
	}
	// 随后 ≥3 个 tick（300ms）不得重复下发 removed/delta。
	assertNoStreamMessage(t, conn, "delta", 300*time.Millisecond)
}

// F-06：unsubscribe → 重新 subscribe 的 known 行为一致：退订期间不产生任何 delta，
// 重新订阅时 snapshot 按当前值重建 previous/known（seq 递增、reset=true），随后
// 点位归档仍只收到一次 removed。该用例保证 known 清理没有改变既有线协议语义。
func TestStreamUnsubscribeResubscribeKeepsKnownSemantics(t *testing.T) {
	s, httpServer, ids := streamTestServer(t, 1)
	id := ids[0]
	received := func(value any) gin.H {
		return gin.H{"pointId": id, "value": value, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
	}
	s.mu.Lock()
	s.values[id] = received(1.0)
	s.mu.Unlock()
	conn := dialStream(t, httpServer)
	defer conn.Close()
	if err := conn.WriteJSON(streamCommand{Op: "subscribe", PointIDs: []string{id}}); err != nil {
		t.Fatal(err)
	}
	first := readStreamOp(t, conn, "snapshot")
	firstSeq, _ := first["seq"].(float64)

	// 退订：handler 清空订阅与锚点（F-06），退订本身不产生响应；退订期间值变化
	// 也不得再下发 delta。gorilla 的读超时后连接读侧不可复用，因此这里不阻塞
	// 等待“无消息”，改用 seq 精确校验：若退订后仍推送了 delta，重新订阅的
	// snapshot seq 会比 firstSeq+1 更大。
	if err := conn.WriteJSON(streamCommand{Op: "unsubscribe", PointIDs: []string{id}}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.values[id] = received(2.0)
	s.mu.Unlock()
	time.Sleep(250 * time.Millisecond) // 覆盖 ≥2 个 tick，给误推送留出窗口

	// 重新订阅：snapshot 必须按当前值重建 previous/known，且 seq 只递增一次。
	if err := conn.WriteJSON(streamCommand{Op: "subscribe", PointIDs: []string{id}}); err != nil {
		t.Fatal(err)
	}
	reset := readStreamOp(t, conn, "snapshot")
	if reset["reset"] != true {
		t.Fatalf("重新订阅应返回 reset snapshot: %v", reset)
	}
	resetSeq, _ := reset["seq"].(float64)
	if resetSeq != firstSeq+1 {
		t.Fatalf("重新订阅 seq = %v，期望 %v（firstSeq+1，退订期间不得有 delta 消耗序号）", resetSeq, firstSeq+1)
	}
	samples, _ := reset["samples"].([]any)
	if len(samples) != 1 {
		t.Fatalf("重新订阅 samples = %v，期望 1 条", reset["samples"])
	}
	if value := samples[0].(map[string]any)["value"]; value != float64(2) {
		t.Fatalf("重新订阅样本 value = %v，期望当前值 2", value)
	}

	// 归档后仍恰好一条 removed，随后静默：known 重建路径与首次订阅一致。
	if _, err := s.db.Exec("UPDATE points SET archived=1 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	delete(s.values, id)
	s.mu.Unlock()
	delta := readStreamOp(t, conn, "delta")
	removed, _ := delta["removed"].([]any)
	if len(removed) != 1 || removed[0] != id {
		t.Fatalf("重新订阅后 removed delta = %v，期望恰好通知 %s 一次", delta, id)
	}
	assertNoStreamMessage(t, conn, "delta", 300*time.Millisecond)
}
