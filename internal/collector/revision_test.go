package collector

// Revision 回归：实时推送用进程内单调修订号替代逐点 JSON 往返比较，因此必须证明
//   - 新样本首次写入从 1 开始、之后每次替换 +1；
//   - 质量变化（同一有效时间的坏质量替换好值）也 +1；
//   - 过期降级（good/uncertain→stale）也 +1；
//   - 被拒绝的乱序样本不改变缓存，也不改变修订号；
//   - 修订号不进 JSON 线协议（json:"-"），未知点位的修订号为 0。
// 这些不变量是 transport 端 streamItems/changed 判断“是否变化”的唯一依据。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"mini-scada/drivers/modbus"
)

func TestRevisionIncrementsOnPublishAndQualityChange(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setNow := testClock(base)
	m, _ := newQualityManager(t, now)

	// 首次写入：没有旧缓存项，修订号从 1 开始。
	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 5.0, Received: base}, qualityGood, nil)
	first := m.Latest([]string{"p"})[0]
	if first.Revision != 1 {
		t.Fatalf("首次写入 revision = %d，期望 1：%+v", first.Revision, first)
	}

	// 新样本（更新的接收时间）：每次替换 +1。
	setNow(base.Add(time.Second))
	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 6.0, Received: base.Add(time.Second)}, qualityGood, nil)
	second := m.Latest([]string{"p"})[0]
	if second.Revision != 2 || second.Value != 6.0 {
		t.Fatalf("新样本 revision = %d value=%#v，期望 2/6：%+v", second.Revision, second.Value, second)
	}

	// 质量变化（good→bad，同一有效时间的重传按“接收时间不早于旧值”被接受）：
	// 即使值被清空，也必须是新的修订号，推送端才会下发 bad/不确定变化。
	setNow(base.Add(2 * time.Second))
	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 6.0, Received: base.Add(2 * time.Second)}, qualityBad, nil)
	third := m.Latest([]string{"p"})[0]
	if third.Revision != 3 || third.Quality != qualityBad || third.Value != nil {
		t.Fatalf("质量变化 revision = %d quality=%q value=%#v，期望 3/bad/nil：%+v", third.Revision, third.Quality, third.Value, third)
	}
}

func TestRevisionIncrementsOnStaleExpiry(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setNow := testClock(base)
	m, _ := newQualityManager(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = 100 * time.Millisecond
	m.mu.Unlock()

	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 5.0, Received: base}, qualityGood, nil)
	before := m.Latest([]string{"p"})[0]
	if before.Revision != 1 || before.Quality != qualityGood {
		t.Fatalf("seed revision = %d quality=%q，期望 1/good：%+v", before.Revision, before.Quality, before)
	}

	// 越过 stale 窗口：Latest 内部用与后台 staleLoop 相同的规则把缓存改成 stale，
	// 这是真实的内容替换（value 清空），修订号必须 +1。
	setNow(base.Add(2 * time.Second))
	stale := m.Latest([]string{"p"})[0]
	if stale.Quality != qualityStale || stale.Value != nil {
		t.Fatalf("过期后 quality=%q value=%#v，期望 stale/nil：%+v", stale.Quality, stale.Value, stale)
	}
	if stale.Revision != before.Revision+1 {
		t.Fatalf("过期 revision = %d，期望 %d：%+v", stale.Revision, before.Revision+1, stale)
	}

	// stale 是稳定状态：再读一次不再改写缓存，修订号保持不变（推送端不会每 tick
	// 重复下发 stale）。
	setNow(base.Add(3 * time.Second))
	again := m.Latest([]string{"p"})[0]
	if again.Revision != stale.Revision {
		t.Fatalf("重复读取 revision 被改写：%d → %d", stale.Revision, again.Revision)
	}
}

func TestRevisionUnchangedForRejectedOutOfOrder(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setNow := testClock(base)
	m, _ := newQualityManager(t, now)

	setNow(base.Add(time.Second))
	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 9.0, Received: base.Add(time.Second)}, qualityGood, nil)
	newer := m.Latest([]string{"p"})[0]
	if newer.Revision != 1 || newer.Value != 9.0 {
		t.Fatalf("seed revision = %d value=%#v，期望 1/9：%+v", newer.Revision, newer.Value, newer)
	}

	// 更旧的样本被 live 缓存拒绝：缓存内容和修订号都不变，只累加乱序诊断计数。
	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 1.0, Received: base}, qualityGood, nil)
	after := m.Latest([]string{"p"})[0]
	if after.Revision != newer.Revision || after.Value != 9.0 {
		t.Fatalf("乱序样本改动了缓存：revision %d→%d value=%#v", newer.Revision, after.Revision, after.Value)
	}
	if _, outOfOrder := m.Diagnostics(); outOfOrder != 1 {
		t.Fatalf("out-of-order 诊断计数 = %d，期望 1", outOfOrder)
	}
}

func TestRevisionAbsentFromJSONAndUnknownIsZero(t *testing.T) {
	sample := Sample{PointID: "p", Value: 1.0, Quality: qualityGood, Revision: 42, ReceivedTime: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)}
	blob, err := json.Marshal(sample)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob), "revision") {
		t.Fatalf("Revision 泄漏到 JSON 线协议：%s", blob)
	}

	unknown := NewWithClock(func() time.Time { return time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC) })
	defer unknown.Close()
	if v := unknown.Latest([]string{"missing"})[0]; v.Quality != qualityUnknown || v.Revision != 0 {
		t.Fatalf("未知点位 = %+v，期望 quality=unknown/revision=0", v)
	}
}
