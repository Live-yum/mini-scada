package transport

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// Phase 5 性能基线（方案 §10 / §13.3 的第一步）。本文件只新增基准，不改动
// 生产代码，也不引入生产依赖；-run '^$' 时不会执行任何测试。
//
// 运行：
//
//	go test -run '^$' -bench . -benchmem -count=3 ./internal/transport ./internal/collector
//
// 说明：
//   - BenchmarkStreamSamplesFallback* 只覆盖 streamSamples 的 fallback 缓存路径
//     （collector 为 nil），即“读 s.values + 缺失补 unknown”。生产 server 配置了
//     collector 时还会追加 collector.Latest 调用；那部分成本见
//     internal/collector/latest_bench_test.go。
//   - BenchmarkStreamDeltaMarshalCompare1000 按优化前 stream.go tick 的做法
//     （逐点 json.Marshal + previous[string] 比较）同构复现“无变化”热路径，仅作为
//     历史基线保留；Phase 5 优化落地后生产 tick 不再走这条路径。
//   - BenchmarkRuntimeStreamSample1000 同构复现优化前 runtime_stream.go tick 的
//     每轮 marshal/比较工作，仅作为历史基线保留。
//   - BenchmarkStreamItemsDelta1000 直接调用优化后的生产函数
//     （streamItems + changed + streamWires + delta 信封编码），是本轮性能对比的
//     主基准。
//
// 基准只测 CPU/分配成本，不包含 WebSocket 写、DB 查询与调度间隔。

// benchStreamPointID 生成 32 位十六进制点位 ID，与生产 streamPointID 约束一致。
func benchStreamPointID(i int) string { return fmt.Sprintf("%032x", i) }

// newStreamBenchServer 构造只有 fallback 缓存的 server，并按 ids 顺序预填样本。
// 样本字段与生产 valueStream 写入的 gin.H 形状一致（pointId/value/quality/
// receivedTime），时间取固定值以免把时间格式化成本算进热路径。
func newStreamBenchServer(n int) (*server, []string) {
	ids := make([]string, n)
	values := make(map[string]gin.H, n)
	received := time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	for i := 0; i < n; i++ {
		id := benchStreamPointID(i)
		ids[i] = id
		values[id] = gin.H{"pointId": id, "value": float64(i), "quality": "good", "receivedTime": received}
	}
	return &server{values: values}, ids
}

// benchStreamSink 防止编译器把计时循环中的结果消除。
var benchStreamSink int

func benchmarkStreamSamplesFallback(b *testing.B, n int) {
	s, ids := newStreamBenchServer(n)
	b.ReportAllocs()
	b.ReportMetric(float64(n), "points/op")
	b.ResetTimer()
	var samples int
	for i := 0; i < b.N; i++ {
		samples += len(s.streamSamples(ids))
	}
	benchStreamSink += samples
}

// BenchmarkStreamSamplesFallback1000 测量 1000 个已缓存点位的 fallback 读取
// （不含 collector.Latest 与逐点 marshal）。
func BenchmarkStreamSamplesFallback1000(b *testing.B) { benchmarkStreamSamplesFallback(b, 1000) }

// BenchmarkStreamSamplesFallback5000 同 1000，点位规模取 5000。
func BenchmarkStreamSamplesFallback5000(b *testing.B) { benchmarkStreamSamplesFallback(b, 5000) }

// BenchmarkStreamDeltaMarshalCompare1000 等价复现 valueStream tick 的无变化
// 场景：streamSamples 后对 1000 个样本逐点 json.Marshal，并与 previous[id]
// 的字节串比较。无变化时 changed 为空，因此这里同时是“空 delta 也付全量
// marshal 成本”的基线证据。
func BenchmarkStreamDeltaMarshalCompare1000(b *testing.B) {
	s, ids := newStreamBenchServer(1000)
	// 快照阶段（计时外）：值与生产 tick 一致，先建立 previous。
	previous := make(map[string]string, len(ids))
	snapshot := s.streamSamples(ids)
	for _, sample := range snapshot {
		id, _ := sample["pointId"].(string)
		blob, _ := json.Marshal(sample)
		previous[id] = string(blob)
	}
	b.ReportAllocs()
	b.ReportMetric(float64(len(ids)), "points/op")
	b.ResetTimer()
	var changedTotal int
	for i := 0; i < b.N; i++ {
		samples := s.streamSamples(ids)
		changed := make([]gin.H, 0)
		for _, sample := range samples {
			id, _ := sample["pointId"].(string)
			blob, _ := json.Marshal(sample)
			if previous[id] != string(blob) {
				previous[id] = string(blob)
				changed = append(changed, sample)
			}
		}
		changedTotal += len(changed)
	}
	benchStreamSink += changedTotal
	if changedTotal != 0 {
		b.Fatalf("无变化场景出现 %d 个 delta，基准确认失效", changedTotal)
	}
}

// BenchmarkRuntimeStreamSample1000 同构复现 runtime_stream.go tick 的每轮工作：
// streamSamples + 逐点 json.Marshal + previous 比较（runtime 流无 unknown/removed
// 分支）。快照与 previous 构建在计时外；其余与生产 tick 一致。
func BenchmarkRuntimeStreamSample1000(b *testing.B) {
	s, ids := newStreamBenchServer(1000)
	previous := make(map[string]string, len(ids))
	snapshot := s.streamSamples(ids)
	for _, sample := range snapshot {
		id, _ := sample["pointId"].(string)
		blob, _ := json.Marshal(sample)
		previous[id] = string(blob)
	}
	b.ReportAllocs()
	b.ReportMetric(float64(len(ids)), "points/op")
	b.ResetTimer()
	var changedTotal int
	for i := 0; i < b.N; i++ {
		samples := s.streamSamples(ids)
		changed := make([]gin.H, 0)
		for _, sample := range samples {
			id, _ := sample["pointId"].(string)
			blob, _ := json.Marshal(sample)
			if previous[id] != string(blob) {
				previous[id] = string(blob)
				changed = append(changed, sample)
			}
		}
		changedTotal += len(changed)
	}
	benchStreamSink += changedTotal
	if changedTotal != 0 {
		b.Fatalf("无变化场景出现 %d 个 delta，基准确认失效", changedTotal)
	}
}

// BenchmarkStreamItemsDelta1000 是优化后的生产 tick 主基准：真实 collector（1000 个
// 常量 simulator 点位）→ streamItems 投影 + changed 类型化比较 + delta 信封 JSON
// 编码，全部点位无变化。对比同规模
// 旧实现基准 BenchmarkStreamDeltaMarshalCompare1000（1.279 ms/op、422,883 B/op、
// 10,001 allocs/op）。基准直接调用生产函数，不再手写同构复现代码。
func BenchmarkStreamItemsDelta1000(b *testing.B) {
	s, ids := streamCollectorTestServer(b, 1000)
	subscribed := make(map[string]bool, len(ids))
	previous := make(map[string]streamPrev, len(ids))
	first := s.streamItems(ids)
	for i := range first {
		previous[first[i].id] = first[i].anchor()
	}
	for _, id := range ids {
		subscribed[id] = true
	}
	b.ReportAllocs()
	b.ReportMetric(float64(len(ids)), "points/op")
	b.ResetTimer()
	var changedTotal int
	var seq uint64
	var watermark int64
	for i := 0; i < b.N; i++ {
		// 与 valueStream/runtimeStream 的 tick 相同：遍历订阅 map 取 ids、投影、
		// 类型化判变、构造并编码 delta 信封（无变化时为空数组）。
		currentIDs := streamIDs(subscribed)
		items := s.streamItems(currentIDs)
		changed := make([]streamItem, 0, len(items))
		for j := range items {
			item := &items[j]
			if previous[item.id].changed(item) {
				previous[item.id] = item.anchor()
				changed = append(changed, *item)
			}
		}
		changedTotal += len(changed)
		seq++
		message := gin.H{"op": "delta", "samples": streamWires(changed), "streamId": "bench", "seq": seq, "watermark": watermark}
		blob, err := json.Marshal(message)
		if err != nil {
			b.Fatal(err)
		}
		benchStreamSink += len(blob)
	}
	if changedTotal != 0 {
		b.Fatalf("无变化场景出现 %d 个 delta，基准确认失效", changedTotal)
	}
}

// BenchmarkStreamItemsDelta1000OpaqueFallback 是“无 collector、只有管理端 fallback
// 缓存”的对照基准：fallback 项没有单调修订号，只能按内容签名（json.Marshal 字节
// 串）比较，因此该路径与旧实现成本相当。用于证明优化没有把嵌入式 fallback 路径
// 变得更差，并界定本优化的适用范围（生产环境的实时点位来自 collector）。
func BenchmarkStreamItemsDelta1000OpaqueFallback(b *testing.B) {
	s, ids := newStreamBenchServer(1000)
	previous := make(map[string]streamPrev, len(ids))
	first := s.streamItems(ids)
	for i := range first {
		previous[first[i].id] = first[i].anchor()
	}
	b.ReportAllocs()
	b.ReportMetric(float64(len(ids)), "points/op")
	b.ResetTimer()
	var changedTotal int
	var seq uint64
	for i := 0; i < b.N; i++ {
		items := s.streamItems(ids)
		changed := make([]streamItem, 0, len(items))
		for j := range items {
			item := &items[j]
			if previous[item.id].changed(item) {
				previous[item.id] = item.anchor()
				changed = append(changed, *item)
			}
		}
		changedTotal += len(changed)
		seq++
		blob, err := json.Marshal(gin.H{"op": "delta", "samples": streamWires(changed), "streamId": "bench", "seq": seq})
		if err != nil {
			b.Fatal(err)
		}
		benchStreamSink += len(blob)
	}
	if changedTotal != 0 {
		b.Fatalf("无变化场景出现 %d 个 delta，基准确认失效", changedTotal)
	}
}
