package collector

// 本文件补 F-09（测试缺口）：乱序 × 质量混合矩阵。
//
// 语义以 F1 修复后的实现为准（applyLatestLocked/latestAccepts）：
//
//  1. 无缓存 → 接受任意质量样本。
//  2. 排序只在同一时钟域内比较：双方都带可用（非零）SourceTime → 比较设备时钟
//     SourceTime；任一方没有 → 回退比较 ReceivedTime，绝不把设备时钟和主机时钟
//     交叉比较（旧实现把两时钟混用会让超前/回退的设备时钟永久冻结实时值）。
//  3. 新样本基准时间更新 → 接受；相等 → 新 ReceivedTime 不早于缓存则接受
//     （重传/同时间戳刷新）；更旧 → 判为乱序。
//  4. 质量不旁路排序：较新的 bad/uncertain 可以覆盖较新的 good（失败必须可见），
//     较旧的 good/bad 一律不得覆盖新缓存（旧 bad 不再无条件替换）。
//  5. 唯一例外：缓存已过期（Quality=stale，或 now-prev.ReceivedTime 超过
//     staleAfter；staleAfter<=0 禁用静默时退化为 orderingRebuildWindow=1min）
//     时，迟到的旧样本允许重建缓存——设备时钟回退最多冻结一个有界窗口。
//  6. 每次观察到"新样本基准时间早于缓存"都计入 diagOutOfOrder（包括最终被过期
//     例外允许重建的那一次）。
//
// 矩阵覆盖 quality ∈ {good, uncertain, bad} 的 3×3 组合 × 全部时间关系（新旧
// SourceTime/ReceivedTime 交叉、单侧缺 SourceTime、零值 SourceTime、同时间戳
// 破同），以及对过期重建例外和 publish 全链路的独立断言。

import (
	"sync/atomic"
	"testing"
	"time"

	"mini-scada/drivers/modbus"
)

// f9Base 是矩阵使用的固定 UTC 时间，所有样本时间都相对它构造。
var f9Base = time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)

// f9Clock 是原子可变时钟：publish/过期扫描读取它，测试按需推进时间。
type f9Clock struct{ ns atomic.Int64 }

func newF9Clock(start time.Time) *f9Clock {
	c := &f9Clock{}
	c.ns.Store(start.UnixNano())
	return c
}

func (c *f9Clock) now() time.Time { return time.Unix(0, c.ns.Load()).UTC() }

func (c *f9Clock) set(at time.Time) { c.ns.Store(at.UnixNano()) }

// f9Source 返回相对 f9Base 偏移 d 的 SourceTime 指针（collector.Sample 用指针，
// 指针指向零值表示驱动未提供可用源时间）。
func f9Source(d time.Duration) *time.Time {
	source := f9Base.Add(d)
	return &source
}

// f9SourceValue 返回相对 f9Base 偏移 d 的 SourceTime 值（modbus.Sample 用值，
// 零值表示驱动未提供源时间）。
func f9SourceValue(d time.Duration) time.Time { return f9Base.Add(d) }

// f9SampleAt 构造矩阵样本：quality、ReceivedTime=base+receivedOffset、可选
// SourceTime（nil 表示驱动未提供；指向零值表示"不可用源时间"）。
func f9SampleAt(quality string, receivedOffset time.Duration, source *time.Time) Sample {
	return Sample{
		PointID:      "p",
		Quality:      quality,
		Value:        1.0,
		RawQuality:   quality,
		ReceivedTime: f9Base.Add(receivedOffset),
		SourceTime:   source,
	}
}

// f9TimeRelation 描述缓存样本与新样本的时间关系（wantAccept 与质量无关：质量
// 不旁路排序，任一质量组合下都只由时间关系决定）。
type f9TimeRelation struct {
	name         string
	prevReceived time.Duration
	nextReceived time.Duration
	prevSource   *time.Time
	nextSource   *time.Time
	wantAccept   bool
}

// f9TimeRelations 是时间关系矩阵（不含质量维度）。
func f9TimeRelations() []f9TimeRelation {
	zero := time.Time{}
	return []f9TimeRelation{
		// 双方都有可用 SourceTime：设备时钟域内部排序。
		{name: "新 SourceTime 更新", prevReceived: -2 * time.Second, nextReceived: -time.Second, prevSource: f9Source(-2 * time.Second), nextSource: f9Source(0), wantAccept: true},
		{name: "旧 SourceTime（接收更晚也不覆盖）", prevReceived: -time.Second, nextReceived: 0, prevSource: f9Source(0), nextSource: f9Source(-time.Second), wantAccept: false},
		{name: "SourceTime 相等且 ReceivedTime 更新（重传刷新）", prevReceived: -2 * time.Second, nextReceived: -time.Second, prevSource: f9Source(-2 * time.Second), nextSource: f9Source(-2 * time.Second), wantAccept: true},
		{name: "SourceTime 与 ReceivedTime 都相等（不早于接受）", prevReceived: -time.Second, nextReceived: -time.Second, prevSource: f9Source(-time.Second), nextSource: f9Source(-time.Second), wantAccept: true},
		{name: "SourceTime 相等且 ReceivedTime 更早", prevReceived: -time.Second, nextReceived: -2 * time.Second, prevSource: f9Source(-2 * time.Second), nextSource: f9Source(-2 * time.Second), wantAccept: false},
		{name: "新 SourceTime 更旧且 ReceivedTime 更早", prevReceived: -time.Second, nextReceived: -2 * time.Second, prevSource: f9Source(0), nextSource: f9Source(-time.Second), wantAccept: false},

		// 双方都无 SourceTime：比较共享的 ReceivedTime 时钟。
		{name: "双方无源时间且接收更新", prevReceived: -2 * time.Second, nextReceived: -time.Second, wantAccept: true},
		{name: "双方无源时间且接收更旧", prevReceived: -time.Second, nextReceived: -2 * time.Second, wantAccept: false},
		{name: "双方无源时间且接收相同", prevReceived: -time.Second, nextReceived: -time.Second, wantAccept: true},

		// 单侧缺 SourceTime：必须回退到共享的 ReceivedTime，不能混用时钟。
		// 反例1：缓存无源时间、新样本源时间"超前 2h"但接收更早——混用时钟会误接受。
		{name: "缓存无源/新样本源超前但接收更早（回退接收时间拒绝）", prevReceived: -time.Second, nextReceived: -2 * time.Second, nextSource: f9Source(2 * time.Hour), wantAccept: false},
		// 反例2：缓存源时间"超前 2h"、新样本无源但接收更新——混用时钟会永久拒绝（冻结）。
		{name: "缓存源超前/新样本无源且接收更新（回退接收时间接受）", prevReceived: -time.Second, nextReceived: 0, prevSource: f9Source(2 * time.Hour), wantAccept: true},
		{name: "缓存有源/新样本无源且接收更早（回退接收时间拒绝）", prevReceived: -time.Second, nextReceived: -2 * time.Second, prevSource: f9Source(0), wantAccept: false},
		{name: "缓存无源/新样本有源且接收更新（回退接收时间接受）", prevReceived: -2 * time.Second, nextReceived: -time.Second, nextSource: f9Source(0), wantAccept: true},

		// 零值 SourceTime 等价于"驱动未提供"，同样回退 ReceivedTime。
		{name: "缓存零值源时间等价无源（新有源，按接收时间接受）", prevReceived: -2 * time.Second, nextReceived: -time.Second, prevSource: &zero, nextSource: f9Source(0), wantAccept: true},
		{name: "新样本零值源时间等价无源（接收更早，按接收时间拒绝）", prevReceived: -time.Second, nextReceived: -2 * time.Second, prevSource: f9Source(0), nextSource: &zero, wantAccept: false},
	}
}

// TestF9OrderQualityTimeMatrix 是全交叉矩阵：3 种缓存质量 × 3 种新样本质量 ×
// 全部时间关系。质量不允许绕过排序，因此期望结果只由时间关系决定；同时断言
// 每次乱序判定都计入 diagOutOfOrder，接受时计数不变。
func TestF9OrderQualityTimeMatrix(t *testing.T) {
	qualities := []string{qualityGood, qualityUncertain, qualityBad}
	m := NewWithClock(func() time.Time { return f9Base })
	t.Cleanup(m.Close)

	for _, relation := range f9TimeRelations() {
		for _, prevQuality := range qualities {
			for _, nextQuality := range qualities {
				name := relation.name + "/缓存=" + prevQuality + "→新=" + nextQuality
				t.Run(name, func(t *testing.T) {
					prev := f9SampleAt(prevQuality, relation.prevReceived, relation.prevSource)
					next := f9SampleAt(nextQuality, relation.nextReceived, relation.nextSource)

					m.mu.Lock()
					m.latest["p"] = prev
					_, outOfOrderBefore := m.Diagnostics()
					accepted := m.applyLatestLocked("p", next)
					_, outOfOrderAfter := m.Diagnostics()
					delete(m.latest, "p")
					m.mu.Unlock()

					if accepted != relation.wantAccept {
						t.Fatalf("applyLatestLocked(缓存=%s,新=%s) = %v, want %v（prev=%+v next=%+v）",
							prevQuality, nextQuality, accepted, relation.wantAccept, prev, next)
					}
					wantOutOfOrder := outOfOrderBefore
					if !relation.wantAccept {
						wantOutOfOrder++
					}
					if outOfOrderAfter != wantOutOfOrder {
						t.Fatalf("diagOutOfOrder = %d, want %d（缓存=%s,新=%s,接受=%v）",
							outOfOrderAfter, wantOutOfOrder, prevQuality, nextQuality, accepted)
					}
				})
			}
		}
	}
}

// TestF9OrderNoCacheAcceptsAnyQuality 覆盖"无缓存 → 接受"：任意质量的首个样本都
// 必须进入缓存（包括 bad/uncertain），且不计乱序。
func TestF9OrderNoCacheAcceptsAnyQuality(t *testing.T) {
	m := NewWithClock(func() time.Time { return f9Base })
	t.Cleanup(m.Close)
	for _, quality := range []string{qualityGood, qualityUncertain, qualityBad} {
		t.Run(quality, func(t *testing.T) {
			sample := f9SampleAt(quality, 0, nil)
			m.mu.Lock()
			_, before := m.Diagnostics()
			accepted := m.applyLatestLocked("p", sample)
			_, after := m.Diagnostics()
			delete(m.latest, "p")
			m.mu.Unlock()
			if !accepted {
				t.Fatalf("无缓存时首个 %s 样本应被接受", quality)
			}
			if after != before {
				t.Fatalf("无缓存接受不应计入乱序，diagOutOfOrder %d→%d", before, after)
			}
		})
	}
}

// TestF9OrderExpiredCacheRebuild 覆盖唯一的排序例外：缓存过期后迟到旧样本允许
// 重建。过期判定 = 缓存已 stale，或 now-prev.ReceivedTime 超过 staleAfter；
// staleAfter<=0（禁用静默）时使用 orderingRebuildWindow=1min 兜底。
func TestF9OrderExpiredCacheRebuild(t *testing.T) {
	m := NewWithClock(func() time.Time { return f9Base })
	t.Cleanup(m.Close)

	cases := []struct {
		name         string
		prevQuality  string
		prevReceived time.Duration
		staleAfter   time.Duration
		setStale     bool
		wantAccept   bool
	}{
		{name: "缓存已判定 stale：迟到样本允许重建", prevQuality: qualityStale, prevReceived: -time.Second, wantAccept: true},
		{name: "缓存已判定 stale：即使阈值很大也允许重建", prevQuality: qualityStale, prevReceived: -time.Second, staleAfter: time.Hour, setStale: true, wantAccept: true},
		{name: "阈值内缓存未过期：迟到样本拒绝", prevQuality: qualityGood, prevReceived: -30 * time.Second, staleAfter: time.Minute, setStale: true, wantAccept: false},
		{name: "超过阈值缓存已过期：迟到样本重建", prevQuality: qualityGood, prevReceived: -2 * time.Second, staleAfter: time.Second, setStale: true, wantAccept: true},
		{name: "uncertain 缓存过期后同样允许重建", prevQuality: qualityUncertain, prevReceived: -2 * time.Second, staleAfter: time.Second, setStale: true, wantAccept: true},
		{name: "bad 缓存过期后同样允许重建", prevQuality: qualityBad, prevReceived: -2 * time.Second, staleAfter: time.Second, setStale: true, wantAccept: true},
		{name: "禁用静默（staleAfter=0）：1min 兜底窗口内拒绝", prevQuality: qualityGood, prevReceived: -30 * time.Second, setStale: true, wantAccept: false},
		{name: "禁用静默（staleAfter=0）：1min 兜底窗口外重建（有界冻结）", prevQuality: qualityGood, prevReceived: -2 * time.Minute, setStale: true, wantAccept: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 新样本比缓存更旧（时间关系已由前面的矩阵覆盖），这里只验证过期例外。
			prev := f9SampleAt(tc.prevQuality, tc.prevReceived, nil)
			next := f9SampleAt(qualityGood, tc.prevReceived-time.Second, nil)

			m.mu.Lock()
			m.latest["p"] = prev
			if tc.setStale {
				m.staleAfter["p"] = tc.staleAfter
			} else {
				delete(m.staleAfter, "p")
			}
			_, before := m.Diagnostics()
			accepted := m.applyLatestLocked("p", next)
			_, after := m.Diagnostics()
			delete(m.latest, "p")
			delete(m.staleAfter, "p")
			m.mu.Unlock()

			if accepted != tc.wantAccept {
				t.Fatalf("过期缓存重建判定 = %v, want %v（prev=%+v next=%+v）", accepted, tc.wantAccept, prev, next)
			}
			// 无论最终是否重建，观测到的旧样本都计入乱序诊断。
			if after != before+1 {
				t.Fatalf("迟到样本应计入一次乱序诊断，diagOutOfOrder %d→%d", before, after)
			}
		})
	}
}

// TestF9OrderNewerSampleAcceptedRegardlessOfExpiry 对照：缓存未过期时更新的样本
// 直接接受，不受过期例外影响，也不计乱序。
func TestF9OrderNewerSampleAcceptedRegardlessOfExpiry(t *testing.T) {
	m := NewWithClock(func() time.Time { return f9Base })
	t.Cleanup(m.Close)
	prev := f9SampleAt(qualityGood, -30*time.Second, nil)
	next := f9SampleAt(qualityGood, 0, nil)
	m.mu.Lock()
	m.latest["p"] = prev
	m.staleAfter["p"] = time.Minute
	_, before := m.Diagnostics()
	accepted := m.applyLatestLocked("p", next)
	_, after := m.Diagnostics()
	delete(m.latest, "p")
	delete(m.staleAfter, "p")
	m.mu.Unlock()
	if !accepted {
		t.Fatal("更新的样本应被接受")
	}
	if after != before {
		t.Fatalf("正常接受不应计入乱序，diagOutOfOrder %d→%d", before, after)
	}
}

// f9PublishManager 构造带一个 worker/测点的 publish 管理器。
func f9PublishManager(t *testing.T, clock *f9Clock) *Manager {
	t.Helper()
	m := NewWithClock(clock.now)
	t.Cleanup(m.Close)
	m.mu.Lock()
	m.workers["c"] = worker{
		generation:   1,
		cancel:       func() {},
		sequence:     map[string]uint64{},
		historyTypes: map[string]string{"p": "float64"},
		historyModes: map[string]string{"p": "all"},
	}
	m.mu.Unlock()
	return m
}

// TestF9PublishQualityOrderingIntegration 通过真实 publish 路径验证质量与乱序
// 的端到端语义：新 bad/uncertain 覆盖旧 good（bad 清空值、保留 lastGoodTime），
// 旧 good/bad 不覆盖新缓存；双方的 SourceTime 都可用时按设备时钟排序，单侧
// 缺失时回退接收时钟。
func TestF9PublishQualityOrderingIntegration(t *testing.T) {
	clock := newF9Clock(f9Base)
	m := f9PublishManager(t, clock)
	at := func(offset time.Duration) time.Time { return f9Base.Add(offset) }
	publish := func(value float64, received time.Duration, source time.Time, sourceQuality, verdict string) {
		m.publish("c", 1, "p", "opcua", modbus.Sample{Value: value, Received: at(received), SourceTime: source, Quality: sourceQuality, RawQuality: sourceQuality}, verdict, nil)
	}
	latest := func() Sample { return m.Latest([]string{"p"})[0] }

	// 1) 初始 good。
	publish(1.5, 0, time.Time{}, qualityGood, qualityGood)
	if v := latest(); v.Quality != qualityGood || v.Value != 1.5 || v.LastGoodTime == nil {
		t.Fatalf("初始 good 样本: %+v", v)
	}
	// 2) 较新的 bad 覆盖较新的 good：质量 bad、值清空、保留原始质量和 lastGoodTime。
	publish(42.0, time.Second, time.Time{}, qualityBad, qualityBad)
	if v := latest(); v.Quality != qualityBad || v.Value != nil || v.RawQuality != qualityBad {
		t.Fatalf("较新 bad 应覆盖 good 并清空值: %+v", v)
	} else if v.LastGoodTime == nil || !v.LastGoodTime.Equal(at(0)) {
		t.Fatalf("较新 bad 不应丢失 lastGoodTime: %+v", v)
	}
	// 3) 较旧的 good 不得覆盖较新的 bad（旧实现会无条件接受 bad 方向的重置）。
	publish(7.0, 500*time.Millisecond, time.Time{}, qualityGood, qualityGood)
	if v := latest(); v.Quality != qualityBad || v.Value != nil {
		t.Fatalf("较旧 good 不应覆盖较新 bad: %+v", v)
	}
	// 4) 较新的 uncertain 覆盖 bad 并保留值。
	publish(9.0, 2*time.Second, time.Time{}, qualityUncertain, qualityUncertain)
	if v := latest(); v.Quality != qualityUncertain || v.Value != 9.0 {
		t.Fatalf("较新 uncertain 应覆盖 bad: %+v", v)
	}
	// 5) 较新的 good 恢复：刷新 lastGoodTime。
	publish(11.0, 3*time.Second, time.Time{}, qualityGood, qualityGood)
	if v := latest(); v.Quality != qualityGood || v.Value != 11.0 || v.LastGoodTime == nil || !v.LastGoodTime.Equal(at(3*time.Second)) {
		t.Fatalf("恢复 good 应刷新 lastGoodTime: %+v", v)
	}
	// 6) 较旧的 bad 不得覆盖较新的 good。
	publish(13.0, 2500*time.Millisecond, time.Time{}, qualityBad, qualityBad)
	if v := latest(); v.Quality != qualityGood || v.Value != 11.0 {
		t.Fatalf("较旧 bad 不应覆盖较新 good: %+v", v)
	}
	// 7) 双方带 SourceTime：更旧的设备时间即使接收更晚也不覆盖。
	publish(12.0, 4*time.Second, f9SourceValue(10*time.Second), qualityGood, qualityGood)
	if v := latest(); v.Value != 12.0 {
		t.Fatalf("更新设备时间应覆盖: %+v", v)
	}
	publish(13.0, 5*time.Second, f9SourceValue(5*time.Second), qualityGood, qualityGood)
	if v := latest(); v.Value != 12.0 {
		t.Fatalf("更旧设备时间不应覆盖（接收更晚也不行）: %+v", v)
	}
	// 8) 缓存有源时间、新样本无源时间但接收更新：回退接收时钟接受（修复冻结）。
	publish(14.0, 6*time.Second, time.Time{}, qualityGood, qualityGood)
	if v := latest(); v.Value != 14.0 {
		t.Fatalf("单侧缺源时间应回退接收时钟接受: %+v", v)
	}
}

// TestF9PublishDeviceClockRollbackBoundedRebuild 验证设备时钟回退不会永久冻结：
// 回退样本按乱序拒绝，但缓存超过 stale 窗口后下一个迟到样本允许重建（禁用
// 静默的点使用 orderingRebuildWindow=1min 兜底），每次乱序观测都计数。
func TestF9PublishDeviceClockRollbackBoundedRebuild(t *testing.T) {
	clock := newF9Clock(f9Base)
	m := f9PublishManager(t, clock)
	at := func(offset time.Duration) time.Time { return f9Base.Add(offset) }
	publish := func(value float64, received time.Time, source time.Time) {
		m.publish("c", 1, "p", "opcua", modbus.Sample{Value: value, Received: received, SourceTime: source}, qualityGood, nil)
	}
	latest := func() Sample { return m.Latest([]string{"p"})[0] }

	// 缓存：源时间与接收时间对齐的 good 样本（避免 futureSkewTolerance=1min 的
	// 异常源时间过滤，publish 路径的 SourceTime 必须先通过 anomalousTime 校验）。
	publish(1.0, at(0), f9SourceValue(0))
	if v := latest(); v.Value != 1.0 {
		t.Fatalf("首个样本未进入缓存: %+v", v)
	}
	// 设备时钟回退：更旧的 SourceTime 按乱序拒绝（未超过 1min 兜底窗口）。
	publish(2.0, at(time.Second), f9SourceValue(-10*time.Minute))
	if v := latest(); v.Value != 1.0 {
		t.Fatalf("回退样本在兜底窗口内不应覆盖缓存: %+v", v)
	}
	if _, outOfOrder := m.Diagnostics(); outOfOrder != 1 {
		t.Fatalf("回退样本应计一次乱序，diagOutOfOrder=%d", outOfOrder)
	}
	// 推进时钟超过 1min 兜底窗口：下一个回退样本允许重建，不永久冻结。
	clock.set(f9Base.Add(2 * time.Minute))
	publish(3.0, at(2*time.Minute), f9SourceValue(-10*time.Minute))
	if v := latest(); v.Value != 3.0 {
		t.Fatalf("超过兜底窗口后回退样本应重建缓存（有界冻结）: %+v", v)
	}
	if _, outOfOrder := m.Diagnostics(); outOfOrder != 2 {
		t.Fatalf("被重建的回退样本也应计一次乱序，diagOutOfOrder=%d", outOfOrder)
	}
}
