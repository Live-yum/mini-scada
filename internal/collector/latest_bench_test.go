package collector

import (
	"fmt"
	"testing"
	"time"
)

// Phase 5 性能基线（方案 §10 / §13.3 的第一步）。本文件只新增基准，不改动
// 生产代码；-run '^$' 时不会执行任何测试。
//
// 运行：
//
//	go test -run '^$' -bench . -benchmem -count=3 ./internal/transport ./internal/collector
//
// Latest 是 value-stream / runtime-stream 每 100ms tick 的缓存读取入口
// （transport.streamSamples 对已配置 collector 的 server 会调用它）。这里只计量
// Latest 本身：持锁遍历 ids、stale 判定、connState 覆盖与 sanitizeSample。
// manager 按生产方式由 New() 构造，因此其 250ms staleLoop 后台协程仍在运行；
// staleAfter 为空时每次 stale 判定立即返回，对 1000/5000 点基准的影响 <1%
// （报告中说明）。基准不启动 worker，因此不覆盖驱动读数与历史发布路径。

// benchLatestIDs 生成 32 位十六进制点位 ID，与生产 point id 形状一致。
func benchLatestIDs(n int) []string {
	ids := make([]string, n)
	for i := 0; i < n; i++ {
		ids[i] = fmt.Sprintf("%032x", i)
	}
	return ids
}

// benchLatestSink 防止编译器把计时循环中的结果消除。
var benchLatestSink int

func benchmarkLatest(b *testing.B, n int) {
	m := New()
	defer m.Close()
	ids := benchLatestIDs(n)
	received := time.Now().UTC()
	// 直接写入缓存：生产路径由 worker 在 m.mu 保护下写入同样的 Sample 形状。
	m.mu.Lock()
	for _, id := range ids {
		m.latest[id] = Sample{PointID: id, Quality: qualityGood, ReceivedTime: received}
	}
	m.mu.Unlock()
	b.ReportAllocs()
	b.ReportMetric(float64(n), "points/op")
	b.ResetTimer()
	var out int
	for i := 0; i < b.N; i++ {
		out += len(m.Latest(ids))
	}
	benchLatestSink += out
}

// BenchmarkLatest1000 测量一次 Latest(1000 ids) 的合并读成本。
func BenchmarkLatest1000(b *testing.B) { benchmarkLatest(b, 1000) }

// BenchmarkLatest5000 测量一次 Latest(5000 ids) 的合并读成本。
func BenchmarkLatest5000(b *testing.B) { benchmarkLatest(b, 5000) }
