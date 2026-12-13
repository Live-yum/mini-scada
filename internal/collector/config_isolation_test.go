package collector

// 本文件覆盖 B05/B06 正式回归（方案 6.6）：单连接的坏 options/source/凭据只影响
// 该连接，DB 整体读失败仍 fail-closed，健康连接继续采集，修复后恢复。
//
//  1. TestSyncIsolatesInvalidConnectionOptions：B 的 options 解析失败只让 B 整体
//     无效，A 照常采集；B 即使原本没有 worker 也以 error 状态暴露；修复后恢复。
//  2. TestSyncSkipsInvalidPointSource：单点 source 解析失败只跳过该点，同连接其余
//     点继续采集；修复后该点恢复。
//  3. TestSyncIsolatesBadCredentials：B 的加密凭据损坏只停 B、清空最新值并发布
//     reason=credentials_unavailable 的 qualityBad 历史终态；A 不受影响（generation
//     不变），恢复密文后 B 重新采集。
//  4. TestSyncDatabaseFailureStopsAllWorkers：DB 整体不可读仍全量停止并返回 error。
//  5. TestLoadIsolatedReportsConnectionAndPointIssues：直接锁住加载层的返回契约。

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"mini-scada/internal/historian"
	"mini-scada/internal/secret"
)

// isolationTestConnection 在 connectionTestDB 夹具上新增一条启用连接。options
// 由调用方给出：合法 JSON 但字段类型不匹配时，加载层会把它判为连接级 invalid。
func isolationTestConnection(t *testing.T, db *sql.DB, id, name, protocol, options string) {
	t.Helper()
	if _, e := db.Exec(`INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES(?,?,?,1,?,0,0)`, id, name, protocol, options); e != nil {
		t.Fatal(e)
	}
}

// isolationTestPoint 在 connectionTestDB 夹具上新增一个启用点位。sourceJSON 必须
// 通过数据库的 json_valid 检查；解析器（simulator.Parse / json.Unmarshal）仍可能
// 拒绝它，这正是点位级隔离要覆盖的输入。
func isolationTestPoint(t *testing.T, db *sql.DB, id, connID, sourceJSON, typ, historyMode string) {
	t.Helper()
	if _, e := db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,history_mode,history_ms,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,100,?,1000,0,0)`, id, connID, id, id, "source:"+id, sourceJSON, typ, historyMode); e != nil {
		t.Fatal(e)
	}
}

// isolationGeneration 读取一条连接当前 worker 的 generation，用来证明健康连接没有
// 被其它连接的故障重启。
func isolationGeneration(t *testing.T, m *Manager, connID string) uint64 {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.workers[connID].generation
}

// isolationHistorySink 记录历史事件，用于断言无效连接发布的 qualityBad 终态样本。
// 它不经过数据库，也不会阻塞采集。
type isolationHistorySink struct {
	mu     sync.Mutex
	events []historian.Event
}

func (s *isolationHistorySink) InstallContext(context.Context, string, uint64, map[string]historian.Policy) error {
	return nil
}

func (s *isolationHistorySink) Publish(e historian.Event) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
	return true
}

func (s *isolationHistorySink) Barrier(context.Context) error { return nil }

// sampleFor 返回该连接/点位最后一条历史事件样本。
func (s *isolationHistorySink) sampleFor(connID, pointID string) (historian.Sample, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.events) - 1; i >= 0; i-- {
		e := s.events[i]
		if e.ConnectionID == connID && e.Sample.PointID == pointID {
			return e.Sample, true
		}
	}
	return historian.Sample{}, false
}

// TestSyncIsolatesInvalidConnectionOptions 覆盖 B06 的连接级隔离：B 的 options_json
// 是合法 JSON 但无法解码为 Options，只为 B 记录 invalid；A 照常采集；B 即使从未有
// worker 也必须以 error 状态让上层看到；修复后再次 Sync，B 恢复采集。
func TestSyncIsolatesInvalidConnectionOptions(t *testing.T) {
	db := connectionTestDB(t, "isolation-options")
	defer db.Close()
	const badConn = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	// A 是 connectionTestDB 自带的 simulator 连接 c/p；B 的 port 是字符串，JSON 合法
	// 但结构体解码失败，因此整条连接在加载阶段就被隔离（其点位一并跳过）。
	isolationTestConnection(t, db, badConn, "Bad options", "simulator", `{"port":"not-a-number"}`)
	isolationTestPoint(t, db, "bad-options-point", badConn, `{"kind":"constant","value":7}`, "float64", "interval")

	m := New()
	defer m.Close()
	sink := &isolationHistorySink{}
	if e := m.AttachHistory(sink); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatalf("单连接坏配置不得返回全局错误: %v", e)
	}
	// A 不受影响：正常产出样本且连接 connected。
	waitForSample(t, m, "p")
	if state, ok := m.State("c"); !ok || state != "connected" {
		t.Fatalf("健康连接状态 = %q,%v, want connected", state, ok)
	}
	// B 原本没有 worker，但启用连接配置无效必须可见，不能停留在 connecting。
	if state, ok := m.State(badConn); !ok || state != "error" {
		t.Fatalf("无效连接状态 = %q,%v, want error", state, ok)
	}
	if v := m.Latest([]string{"bad-options-point"})[0]; v.Quality != "unknown" || v.Value != nil {
		t.Fatalf("无效连接的样本 = %+v, want unknown/nil", v)
	}
	aGeneration := isolationGeneration(t, m, "c")

	// 无效连接被禁用后回到既有语义：不再暴露运行态（error 诊断不得残留）。
	if _, e := db.Exec(`UPDATE connections SET enabled=0 WHERE id=?`, badConn); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	if state, ok := m.State(badConn); ok {
		t.Fatalf("禁用后的无效连接仍暴露运行态 %q", state)
	}

	// 重新启用并修复 B 的 options：下一次 Sync 必须为它创建 worker 并恢复采集。
	if _, e := db.Exec(`UPDATE connections SET enabled=1, options_json='{}' WHERE id=?`, badConn); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	if v := waitForSample(t, m, "bad-options-point"); v.Value != 7.0 || v.Source != "simulator" {
		t.Fatalf("修复后的样本 = %+v", v)
	}
	if state, ok := m.State(badConn); !ok || state != "connected" {
		t.Fatalf("修复后连接状态 = %q,%v, want connected", state, ok)
	}
	// A 没有被无关连接的故障/恢复重启。
	if g := isolationGeneration(t, m, "c"); g != aGeneration {
		t.Fatalf("健康连接被重启: generation %d -> %d", aGeneration, g)
	}

	// 反向：已运行的 B 配置变坏时，只停 B、清空其最新值并发布
	// reason=configuration_invalid 的 qualityBad 历史终态；A 继续采集。
	if _, e := db.Exec(`UPDATE connections SET options_json='{"port":"oops"}' WHERE id=?`, badConn); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatalf("运行中连接坏配置不得返回全局错误: %v", e)
	}
	if state, ok := m.State(badConn); !ok || state != "error" {
		t.Fatalf("坏配置连接状态 = %q,%v, want error", state, ok)
	}
	if v := m.Latest([]string{"bad-options-point"})[0]; v.Quality != "unknown" || v.Value != nil {
		t.Fatalf("坏配置连接的最新值 = %+v, want unknown/nil", v)
	}
	if sample, ok := sink.sampleFor(badConn, "bad-options-point"); !ok || sample.Quality != "bad" || sample.RawQuality != reasonConfigurationInvalid {
		t.Fatalf("坏配置历史终态 = %+v,%v, want bad/%s", sample, ok, reasonConfigurationInvalid)
	}
	waitForSample(t, m, "p")
	if g := isolationGeneration(t, m, "c"); g != aGeneration {
		t.Fatalf("健康连接被重启: generation %d -> %d", aGeneration, g)
	}
}

// TestSyncSkipsInvalidPointSource 覆盖 B06 的点位级隔离：单点 source_json 无法解析
// 时只跳过该点，同连接的其它点继续采集，连接状态不受影响；修复后该点恢复。
func TestSyncSkipsInvalidPointSource(t *testing.T) {
	db := connectionTestDB(t, "isolation-point")
	defer db.Close()
	// 合法 JSON 但 simulator.Parse 拒绝：constant 缺少 value。
	isolationTestPoint(t, db, "bad-point", "c", `{"kind":"constant"}`, "float64", "off")

	m := New()
	defer m.Close()
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatalf("单点坏 source 不得返回全局错误: %v", e)
	}
	// 同连接的健康点继续采集，连接保持 connected。
	waitForSample(t, m, "p")
	if state, ok := m.State("c"); !ok || state != "connected" {
		t.Fatalf("连接状态 = %q,%v, want connected", state, ok)
	}
	// 被跳过的点没有样本，也不伪造采集状态。
	if v := m.Latest([]string{"bad-point"})[0]; v.Quality != "unknown" || v.Value != nil {
		t.Fatalf("坏点位样本 = %+v, want unknown/nil", v)
	}
	if gen := isolationGeneration(t, m, "c"); gen == 0 {
		t.Fatal("连接没有运行中的 worker")
	}

	// 修复该点：重新 Sync 后新点位加入连接并被采集。
	if _, e := db.Exec(`UPDATE points SET source_json='{"kind":"constant","value":2.5}' WHERE id='bad-point'`); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	if v := waitForSample(t, m, "bad-point"); v.Value != 2.5 {
		t.Fatalf("修复后的点位样本 = %+v", v)
	}
}

// TestSyncReportsErrorWhenAllPointsInvalid 覆盖"配置了点位但全部被隔离"的诊断：
// 连接状态如实报 error（不再永远 connecting），被跳过点位的 qualityBad 终态历史
// 样本带 reason=configuration_invalid；修复后恢复采集。
func TestSyncReportsErrorWhenAllPointsInvalid(t *testing.T) {
	db := connectionTestDB(t, "isolation-all-points")
	defer db.Close()
	// 禁用夹具自带的健康点 p，使连接只剩下面这个将被隔离的点。
	if _, e := db.Exec(`UPDATE points SET enabled=0 WHERE id='p'`); e != nil {
		t.Fatal(e)
	}
	isolationTestPoint(t, db, "only-point", "c", `{"kind":"constant","value":4}`, "float64", "interval")
	m := New()
	defer m.Close()
	sink := &isolationHistorySink{}
	if e := m.AttachHistory(sink); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	if v := waitForSample(t, m, "only-point"); v.Value != 4.0 {
		t.Fatalf("初始样本 = %+v", v)
	}

	// 唯一点位 source 变坏：跳过该点后连接没有可采集点位，状态必须为 error。
	if _, e := db.Exec(`UPDATE points SET source_json='{"kind":"invalid"}' WHERE id='only-point'`); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatalf("单点坏 source 不得返回全局错误: %v", e)
	}
	if state, ok := m.State("c"); !ok || state != "error" {
		t.Fatalf("全部点位无效的连接状态 = %q,%v, want error", state, ok)
	}
	if v := m.Latest([]string{"only-point"})[0]; v.Quality != "unknown" || v.Value != nil {
		t.Fatalf("坏点位最新值 = %+v, want unknown/nil", v)
	}
	if sample, ok := sink.sampleFor("c", "only-point"); !ok || sample.Quality != "bad" || sample.RawQuality != reasonConfigurationInvalid {
		t.Fatalf("坏点位历史终态 = %+v,%v, want bad/%s", sample, ok, reasonConfigurationInvalid)
	}

	// 修复后恢复采集。
	if _, e := db.Exec(`UPDATE points SET source_json='{"kind":"constant","value":6}' WHERE id='only-point'`); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	if v := waitForSample(t, m, "only-point"); v.Value != 6.0 {
		t.Fatalf("修复后的样本 = %+v", v)
	}
	if state, ok := m.State("c"); !ok || state != "connected" {
		t.Fatalf("修复后连接状态 = %q,%v, want connected", state, ok)
	}
}

// TestSyncIsolatesBadCredentials 覆盖 B05：B 的加密凭据损坏只停 B 并清空其最新值，
// 同时发布 reason=credentials_unavailable 的 qualityBad 历史终态；A 继续采集且不被
// 重启；恢复密文后 Sync 让 B 重新采集。
func TestSyncIsolatesBadCredentials(t *testing.T) {
	key := []byte(strings.Repeat("K", 32))
	t.Setenv("MINISCADA_MASTER_KEY", base64.StdEncoding.EncodeToString(key))

	const httpConn = "dddddddddddddddddddddddddddddddd"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"v":7}`))
	}))
	defer srv.Close()
	var certPEM strings.Builder
	if e := pem.Encode(&certPEM, &pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}); e != nil {
		t.Fatal(e)
	}
	db := connectionTestDB(t, "isolation-credentials")
	defer db.Close()
	// HTTP 凭据只允许 HTTPS，因此用 httptest TLS 服务器并显式信任它的自签证书。
	options := fmt.Sprintf(`{"url":%q,"timeoutMs":2000,"allowedCidrs":["127.0.0.1/32"],"authMode":"bearer","caPem":%q}`, srv.URL, certPEM.String())
	isolationTestConnection(t, db, httpConn, "HTTP", "http", options)
	isolationTestPoint(t, db, "http-point", httpConn, `{"jsonPath":"v"}`, "int32", "interval")
	box, e := secret.New(key)
	if e != nil {
		t.Fatal(e)
	}
	blob, e := box.SealHTTPBundle(httpConn, secret.HTTPBundle{Credentials: secret.HTTPCredentials{Mode: "bearer", Token: "isolation-token"}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`UPDATE connections SET secret_blob=? WHERE id=?`, blob, httpConn); e != nil {
		t.Fatal(e)
	}

	m := New()
	defer m.Close()
	sink := &isolationHistorySink{}
	if e = m.AttachHistory(sink); e != nil {
		t.Fatal(e)
	}
	if e = m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	if v := waitForSample(t, m, "http-point"); v.Value != int32(7) {
		t.Fatalf("HTTP 点位样本 = %+v", v)
	}
	waitForSample(t, m, "p")
	aGeneration := isolationGeneration(t, m, "c")

	// 损坏密文末尾一个字节：AES-GCM 认证失败 → 仅 B 进入 credentials_unavailable。
	corrupt := append([]byte(nil), blob...)
	corrupt[len(corrupt)-1] ^= 0x01
	if _, e = db.Exec(`UPDATE connections SET secret_blob=? WHERE id=?`, corrupt, httpConn); e != nil {
		t.Fatal(e)
	}
	if e = m.Sync(context.Background(), db); e != nil {
		t.Fatalf("单连接坏凭据不得返回全局错误: %v", e)
	}
	if state, ok := m.State(httpConn); !ok || state != "error" {
		t.Fatalf("坏凭据连接状态 = %q,%v, want error", state, ok)
	}
	if v := m.Latest([]string{"http-point"})[0]; v.Quality != "unknown" || v.Value != nil {
		t.Fatalf("坏凭据连接的最新值 = %+v, want unknown/nil", v)
	}
	// 历史终态事件带固定原因码；日志/事件都不含凭据明文。
	if sample, ok := sink.sampleFor(httpConn, "http-point"); !ok || sample.Quality != "bad" || sample.RawQuality != reasonCredentialsUnavailable {
		t.Fatalf("坏凭据历史终态 = %+v,%v, want bad/%s", sample, ok, reasonCredentialsUnavailable)
	}
	// A 继续采集且没有被无关故障重启。
	waitForSample(t, m, "p")
	if g := isolationGeneration(t, m, "c"); g != aGeneration {
		t.Fatalf("健康连接被重启: generation %d -> %d", aGeneration, g)
	}

	// 恢复原密文：下一次 Sync 让 B 重建 worker 并恢复采集。
	if _, e = db.Exec(`UPDATE connections SET secret_blob=? WHERE id=?`, blob, httpConn); e != nil {
		t.Fatal(e)
	}
	if e = m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	if v := waitForSample(t, m, "http-point"); v.Value != int32(7) {
		t.Fatalf("凭据修复后的样本 = %+v", v)
	}
	if state, ok := m.State(httpConn); !ok || state != "connected" {
		t.Fatalf("凭据修复后连接状态 = %q,%v, want connected", state, ok)
	}
}

// TestSyncDatabaseFailureStopsAllWorkers 覆盖 B06 的 fail-closed 边界：DB 整体读取
// 失败仍是全局错误，必须停止全部 worker、清空运行态与最新值并返回 error。
func TestSyncDatabaseFailureStopsAllWorkers(t *testing.T) {
	db := connectionTestDB(t, "isolation-db")
	defer db.Close()
	m := New()
	defer m.Close()
	log := &stateLog{}
	m.AttachStateRecorder(log)
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	waitForSample(t, m, "p")

	// 删表模拟 DB 整体不可读（points 先删以满足外键约束）。
	if _, e := db.Exec(`DROP TABLE points; DROP TABLE connections;`); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e == nil {
		t.Fatal("DB 整体不可用时 Sync 必须返回 error")
	}
	if _, ok := m.State("c"); ok {
		t.Fatal("DB 故障后仍残留连接运行态")
	}
	if v := m.Latest([]string{"p"})[0]; v.Quality != "unknown" || v.Value != nil {
		t.Fatalf("DB 故障后的最新值 = %+v, want unknown/nil", v)
	}
	m.mu.Lock()
	workers := len(m.workers)
	m.mu.Unlock()
	if workers != 0 {
		t.Fatalf("DB 故障后仍残留 %d 个 worker", workers)
	}
	// 全局清场的对外诊断保持既有 reason=sync_failed。
	got := log.snapshot()
	if len(got) == 0 {
		t.Fatal("没有连接状态事件")
	}
	if last := got[len(got)-1]; last != [3]string{"c", "error", "sync_failed"} {
		t.Fatalf("DB 故障的最后一条状态 = %v (all %v)", last, got)
	}
}

// TestLoadIsolatedReportsConnectionAndPointIssues 直接锁住加载层契约：连接级
// options 错误进 invalid 且该连接整体不出现在有效配置里；点位级 source 错误只记录
// 该点，连接与其余点位保留；每条错误都带固定原因码与脱敏错误。
func TestLoadIsolatedReportsConnectionAndPointIssues(t *testing.T) {
	db := connectionTestDB(t, "isolation-load")
	defer db.Close()
	const badConn = "cccccccccccccccccccccccccccccccc"
	isolationTestConnection(t, db, badConn, "Bad options", "simulator", `{"timeoutMs":"x"}`)
	isolationTestPoint(t, db, "bad-conn-point", badConn, `{"kind":"constant","value":1}`, "float64", "off")
	isolationTestPoint(t, db, "bad-source-point", "c", `{"kind":"constant"}`, "float64", "off")

	configs, invalid, err := loadIsolated(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	// 只有健康的 simulator 连接 c 有效，且只剩点位 p（坏点位已跳过）。
	if len(configs) != 1 || configs[0].ID != "c" || len(configs[0].Points) != 1 || configs[0].Points[0].ID != "p" {
		t.Fatalf("有效配置 = %+v", configs)
	}
	if len(invalid) != 2 {
		t.Fatalf("invalid = %+v, want 2 条", invalid)
	}
	var connIssue, pointIssue *invalidConfig
	for i := range invalid {
		switch {
		case invalid[i].connID == badConn && invalid[i].pointID == "":
			connIssue = &invalid[i]
		case invalid[i].connID == "c" && invalid[i].pointID == "bad-source-point":
			pointIssue = &invalid[i]
		}
	}
	if connIssue == nil || connIssue.reason != reasonConfigurationInvalid || connIssue.err == nil {
		t.Fatalf("连接级 invalid = %+v", connIssue)
	}
	if pointIssue == nil || pointIssue.reason != reasonConfigurationInvalid || pointIssue.err == nil {
		t.Fatalf("点位级 invalid = %+v", pointIssue)
	}
}
