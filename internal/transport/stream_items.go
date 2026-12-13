package transport

// Phase 5 实时管线优化（方案 §10.1 低风险第一步）：实时推送不再对每个点位做
// json.Marshal/Unmarshal 与字符串比较，而是把一次 tick 的读取投影成类型化
// streamItem：collector 投影携带进程内单调修订号（collector.Sample.Revision）
// 与连接状态，管理端 fallback 缓存则退化为“内容签名”比较。JSON 线协议、seq/
// watermark/heartbeat/unknown/removed 语义保持不变。
//
// 本文件只包含投影、比较与订阅校验的辅助函数；valueStream/runtimeStream 两个
// handler 仍留在 stream.go / runtime_stream.go。

import (
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"

	"mini-scada/internal/collector"
)

// streamItem 是一个订阅点位在一次 tick 里的推送投影。
//
//   - wire 是最终编码进 samples 数组的值：fallback 缓存命中时是原来的 gin.H；
//     collector 投影命中时直接是 collector.Sample（含 revision/connState，
//     Revision 为 json:"-" 不进入线协议）；缺失/未知时是常量 unknown gin.H。
//   - revision/connectionState 来自 collector 投影，供 changed 做类型化比较。
//   - opaque 表示该 wire 没有单调修订号，只能按内容签名比较：管理端 fallback
//     缓存每个 tick 都可能被整体替换，签名在第一次比较时惰性计算并缓存在
//     opaqueness（与旧实现 previous[id] 的 json.Marshal 字节串一致）。
type streamItem struct {
	id              string
	quality         string
	revision        uint64
	connectionState string
	wire            any
	opaque          bool
	opaqueness      string
}

// streamPrev 是一个已下发点位的比较锚点。变更判定只看锚点里的类型化字段：
// 非 opaque 项比较修订号/连接状态（连接状态变化必须触发，即使修订号未变），
// opaque 项比较内容签名。
type streamPrev struct {
	revision        uint64
	connectionState string
	opaque          bool
	opaqueness      string
	// received 是 collector 投影的接收时间（纳秒）。worker 重启后修订号从 1
	// 重新计数，可能与重启前的锚点撞号；接收时间保证重启后的首个新样本仍被识别
	// 为变化，严格保留旧实现“接收时间/内容变化即下发”的语义。
	received int64
	// exists 区分“从未下发”的零值锚点：不存在时首个项一律算变化。
	exists bool
}

// streamFallbackQuality 取 fallback gin.H 的质量串；旧实现用
// sample["quality"] == "unknown" 判断未知，非字符串一律不算 unknown。
func streamFallbackQuality(sample gin.H) string {
	quality, _ := sample["quality"].(string)
	return quality
}

// streamItems 按与旧 streamSamples 相同的优先级把 ids 投影成一次 tick 的项：
// 先取管理端 fallback 缓存（s.values，opaque），再用 collector.Latest 补非
// unknown 的采集投影，最后缺失项补常量 unknown。collector.Latest 仍按全部
// ids 调用一次，保持其过期降级/历史发布的既有副作用。
// streamScratch is owned by one WebSocket writer. A projection and every wire
// value derived from it must be consumed before the next projection; WriteJSON
// is synchronous and the persisted comparison anchors contain no pointers into it.
type streamScratch struct {
	items  []streamItem
	latest []collector.Sample
}

func (s *server) streamItems(ids []string) []streamItem {
	var scratch streamScratch
	return s.projectStreamItems(ids, &scratch)
}

func (s *server) projectStreamItems(ids []string, scratch *streamScratch) []streamItem {
	// Clear old items before reslicing, including the tail after unsubscribe.
	clear(scratch.items)
	if cap(scratch.items) < len(ids) {
		scratch.items = make([]streamItem, len(ids))
	}
	scratch.items = scratch.items[:len(ids)]
	items := scratch.items
	s.mu.Lock()
	for i, id := range ids {
		items[i].id = id
		// 与旧实现一致：nil gin.H 值视为无缓存（后面会被 unknown 覆盖）。
		if v, ok := s.values[id]; ok && v != nil {
			items[i].wire = v
			items[i].opaque = true
			items[i].quality = streamFallbackQuality(v)
		}
	}
	s.mu.Unlock()
	if s.collector != nil {
		if cap(scratch.latest) < len(ids) {
			scratch.latest = make([]collector.Sample, 0, len(ids))
		}
		scratch.latest = s.collector.LatestInto(ids, scratch.latest)
		latest := scratch.latest
		for i := range items {
			if items[i].wire != nil {
				continue // fallback 缓存优先
			}
			if i < len(latest) && latest[i].Quality != "unknown" {
				// wire 用 *collector.Sample 指向 Latest 返回切片中的元素：把大结构
				// 体装进 interface{} 会为每个点位产生一次堆分配（1000 点≈1000 次
				// alloc），指针不改变 JSON 编码结果又不产生分配。
				sample := &latest[i]
				items[i].wire = sample
				items[i].quality = sample.Quality
				items[i].revision = sample.Revision
				items[i].connectionState = sample.ConnectionState
			}
		}
	}
	for i := range ids {
		if items[i].wire == nil {
			items[i].wire = gin.H{"pointId": ids[i], "value": nil, "quality": "unknown"}
			items[i].quality = "unknown"
			items[i].revision = 0
			items[i].connectionState = ""
		}
	}
	return items
}

// signature 惰性计算 opaque wire 的内容签名：json.Marshal 字节串，与旧实现
// previous[id] 保存的字符串完全一致。只在真正需要比较/落锚点时调用；非 opaque
// 项从不序列化。签名缓存在 item 上，一次 tick 内不会重复序列化。
func (item *streamItem) signature() string {
	if item.opaqueness == "" {
		blob, _ := json.Marshal(item.wire)
		item.opaqueness = string(blob)
	}
	return item.opaqueness
}

// receivedNS 取 collector 投影的接收时间纳秒值。fallback 的接收时间已包含在
// 内容签名里，无需单独比较，返回 0。
func receivedNS(item *streamItem) int64 {
	switch sample := item.wire.(type) {
	case collector.Sample:
		return sample.ReceivedTime.UnixNano()
	case *collector.Sample:
		if sample != nil {
			return sample.ReceivedTime.UnixNano()
		}
	}
	return 0
}

// anchor 把当前项固化成比较锚点。opaque 项在此计算一次内容签名并缓存复用。
func (item *streamItem) anchor() streamPrev {
	prev := streamPrev{revision: item.revision, connectionState: item.connectionState, opaque: item.opaque, received: receivedNS(item), exists: true}
	if item.opaque {
		prev.opaqueness = item.signature()
	}
	return prev
}

// changed 判断 item 相对锚点是否变化。零值锚点（从未下发）一律算变化，保证
// snapshot 未覆盖到的点位首次出现时下发一次。
func (p streamPrev) changed(item *streamItem) bool {
	if !p.exists || p.opaque != item.opaque {
		return true
	}
	if item.opaque {
		return p.opaqueness != item.signature()
	}
	return p.revision != item.revision || p.connectionState != item.connectionState || p.received != receivedNS(item)
}

// streamWires 把项投影成 JSON 编码输入：元素是 gin.H 或 collector.Sample，
// 编码后的字段与旧实现逐字段一致。保持非 nil，使空数组编码成 [] 而不是 null。
func streamWires(items []streamItem) []any {
	wires := make([]any, len(items))
	for i := range items {
		wires[i] = items[i].wire
	}
	return wires
}

// itemWatermark 取单个项的接收时间水位（毫秒）：fallback gin.H 走既有
// sampleWatermark（字符串/时间两种形状），collector 投影用 ReceivedTime。
func itemWatermark(item *streamItem) int64 {
	switch wire := item.wire.(type) {
	case gin.H:
		return sampleWatermark(wire)
	case collector.Sample:
		return wire.ReceivedTime.UnixMilli()
	case *collector.Sample:
		if wire != nil {
			return wire.ReceivedTime.UnixMilli()
		}
	}
	return 0
}

// itemsWatermark 返回一批项的最大接收时间，语义等同旧 samplesWatermark。
func itemsWatermark(items []streamItem) int64 {
	var watermark int64
	for i := range items {
		if w := itemWatermark(&items[i]); w > watermark {
			watermark = w
		}
	}
	return watermark
}

// streamValidateBatch 是订阅校验每批 IN 查询的最大点位数量：远低于 SQLite 的
// 绑定变量上限，又避免一条语句过长。
const streamValidateBatch = 500

// validStreamPointIDs 用分批 SELECT id FROM points WHERE archived=0 AND id IN (...)
// 建立有效点位集合，替代逐点一次 SELECT 的 N 次数据库往返。DB 错误原样返回，
// 由调用方映射成既有的 VALIDATION_ERROR 语义（与旧实现一致）。
func validStreamPointIDs(db *sql.DB, ids []string) (map[string]bool, error) {
	valid := make(map[string]bool, len(ids))
	for start := 0; start < len(ids); start += streamValidateBatch {
		end := start + streamValidateBatch
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[start:end]
		args := make([]any, len(batch))
		var placeholders strings.Builder
		for i, id := range batch {
			if i > 0 {
				placeholders.WriteByte(',')
			}
			placeholders.WriteByte('?')
			args[i] = id
		}
		rows, err := db.Query("SELECT id FROM points WHERE archived=0 AND id IN ("+placeholders.String()+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			valid[id] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return valid, nil
}

// validateStreamSubscription 校验一次 subscribe 并返回新订阅集合：
// 先做格式校验（非法 ID 立即拒绝，不再逐点查库），再按请求顺序去重，然后用
// 分批 IN 查询建立有效集合（缺失/已归档点位拒绝），最后应用 1000 点上限。
// ok=false 对应既有 VALIDATION_ERROR 响应。
//
// existing 中不在本次请求里的原有订阅项直接并入 proposed、不再重复查库；本次
// 请求去重后的候选（即使已经订阅）仍统一做格式/存在性校验，因此重复订阅一个
// 已归档点位同样返回 VALIDATION_ERROR，与旧逐点校验实现的错误语义一致。
func (s *server) validateStreamSubscription(existing map[string]bool, requested []string) (map[string]bool, bool) {
	seen := make(map[string]bool, len(requested))
	candidates := make([]string, 0, len(requested))
	for _, id := range requested {
		if !streamPointID.MatchString(id) {
			return nil, false
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		candidates = append(candidates, id)
	}
	proposed := make(map[string]bool, len(existing)+len(candidates))
	for id := range existing {
		proposed[id] = true
	}
	if len(candidates) > 0 {
		valid, err := validStreamPointIDs(s.db, candidates)
		if err != nil {
			return nil, false
		}
		for _, id := range candidates {
			if !valid[id] {
				return nil, false
			}
			proposed[id] = true
		}
	}
	if len(proposed) > 1000 {
		return nil, false
	}
	return proposed, true
}
