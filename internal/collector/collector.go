// Package collector runs read-only Modbus TCP collection workers.
package collector

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	httpdriver "mini-scada/drivers/httpjson"
	"mini-scada/drivers/modbus"
	mqttdriver "mini-scada/drivers/mqtt"
	opcdriver "mini-scada/drivers/opcua"
	"mini-scada/drivers/simulator"
	"mini-scada/internal/historian"
	"mini-scada/internal/secret"
)

// Sample represents the most recent result. A failed read never retains a good value.
// ConnectionState is the owning connection's state at read time, so consumers
// can tell a good value on a reconnecting link from a healthy one.
type Sample struct {
	PointID          string     `json:"pointId"`
	Value            any        `json:"value"`
	Quality          string     `json:"quality"`
	Source           string     `json:"source"`
	ConnectionState  string     `json:"connectionState,omitempty"`
	ReceivedTime     time.Time  `json:"receivedTime"`
	SourceTime       *time.Time `json:"sourceTime,omitempty"`
	RawQuality       string     `json:"rawQuality,omitempty"`
	LastGoodTime     *time.Time `json:"lastGoodTime,omitempty"`
	FreshnessExpired bool       `json:"-"` // set only by the collector timeout verdict
	duplicate        bool
	// Revision 是进程内的单调修订号，只在 live 缓存（latest）里维护：每次用新生
	// 样本替换缓存项（含质量/连接状态变化与过期降级）都取 prev.Revision+1，被拒绝
	// 的乱序样本不改动它。实时推送按修订号判断“是否变化”，从而去掉每个 tick 对
	// 每个点的 json.Marshal/Unmarshal 与字符串比较。它不属于 JSON 线协议，
	// 因此标记 json:"-"；对外响应与历史事件都不含该字段。
	Revision uint64 `json:"-"`
}

type Options struct {
	Host          string `json:"host"`
	Port          int    `json:"port"`
	TimeoutMS     int    `json:"timeoutMs"`
	Endpoint      string `json:"endpoint,omitempty"`
	AllowInsecure bool   `json:"allowInsecure,omitempty"`
	// SampleMode is "poll" (default) or "subscription" for OPC UA.
	SampleMode string `json:"sampleMode,omitempty"`
	// SubscriptionVerifyMS overrides the period of the read-only node
	// verification that keeps an OPC UA change subscription fresh. Zero derives
	// the period from the fastest point scan. It is a subscription option only.
	SubscriptionVerifyMS int    `json:"subscriptionVerifyMs,omitempty"`
	Broker               string `json:"broker,omitempty"`
	CAPEM                string `json:"caPem,omitempty"`
	QoS                  byte   `json:"qos,omitempty"`
	MaxPoints            int    `json:"maxPoints,omitempty"`
	MaxMessagesPerSecond int    `json:"maxMessagesPerSecond,omitempty"`
	// ClientID is the materialized MQTT client identifier. runMQTT derives the
	// deterministic default from the immutable connection id only for a pre-D14
	// row that still has no explicit identity.
	ClientID                 string              `json:"clientId,omitempty"`
	KeepaliveSec             int                 `json:"keepaliveSec,omitempty"`
	CleanSession             *bool               `json:"cleanSession,omitempty"`
	URL                      string              `json:"url,omitempty"`
	Method                   string              `json:"method,omitempty"`
	Body                     string              `json:"body,omitempty"`
	Headers                  []httpdriver.Header `json:"headers,omitempty"`
	AllowedCIDRs             []string            `json:"allowedCidrs,omitempty"`
	AllowUnencryptedPassword bool                `json:"allowUnencryptedPassword,omitempty"`
	AuthMode                 string              `json:"authMode,omitempty"`
	SecurityMode             string              `json:"securityMode,omitempty"`
	SecurityPolicy           string              `json:"securityPolicy,omitempty"`
	ServerCertFingerprint    string              `json:"serverCertFingerprint,omitempty"`
	ClientCertPEM            string              `json:"clientCertPem,omitempty"`
	ServerCRLPEM             string              `json:"serverCrlPem,omitempty"`
	ServerCACertPEM          string              `json:"serverCaCertPem,omitempty"`
	SerialPort               string              `json:"serialPort,omitempty"`
	BaudRate                 int                 `json:"baudRate,omitempty"`
	DataBits                 int                 `json:"dataBits,omitempty"`
	Parity                   string              `json:"parity,omitempty"`
	StopBits                 int                 `json:"stopBits,omitempty"`
	FrameDelayMS             int                 `json:"frameDelayMs,omitempty"`
}
type point struct {
	ID              string
	Source          modbus.Point
	OPCSource       opcdriver.Source
	MQTTSource      mqttdriver.Source
	HTTPSource      httpdriver.Source
	ScanMS          int64
	Scale           string
	Offset          string
	Invert          bool
	Type            string
	Limits          string
	SimulatorSource json.RawMessage
	simulator       *simulator.Config
	History         historian.Policy
}
type config struct {
	ID          string
	Protocol    string
	Options     Options
	Points      []point
	fingerprint string
	secretBlob  []byte
	hasSecret   bool
	httpCreds   *httpdriver.Credentials `json:"-"`
	opcuaCreds  *opcdriver.Credentials  `json:"-"`
}
type worker struct {
	cancel       context.CancelFunc
	fingerprint  string
	generation   uint64
	sequence     map[string]uint64
	points       []point
	historyTypes map[string]string
	historyModes map[string]string
}

// 逐连接配置隔离使用的固定原因码。它们只描述"这一代为什么没有采集"，绝不包含
// 配置内容或凭据；连接状态日志与历史终态样本共用同一套原因码。
const (
	// reasonConfigurationInvalid 表示该连接的 options 或某个点的 source 无法
	// 解析。整条连接无效时停止该连接；单个点无效时只跳过该点。
	reasonConfigurationInvalid = "configuration_invalid"
	// reasonCredentialsUnavailable 表示该连接存储的凭据无法解密（主密钥缺失、
	// 密钥不匹配或密文损坏）。该连接整体停止采集，其余连接不受影响。
	reasonCredentialsUnavailable = "credentials_unavailable"
)

// invalidConfig 是一处被隔离的配置错误。pointID 为空表示整条连接无效；否则
// 表示只有该连接下的这一个点被跳过，连接其余点照常采集。err 是脱敏的解析错误，
// 只用于日志与诊断，不携带凭据或配置明文。
type invalidConfig struct {
	connID  string
	pointID string
	reason  string
	err     error
}

type HistorySink interface {
	InstallContext(context.Context, string, uint64, map[string]historian.Policy) error
	Publish(historian.Event) bool
	Barrier(context.Context) error
}

// StateRecorder receives connection state transitions with a fixed reason code.
// Implementations must be best-effort and non-blocking; a dropped record never
// stalls collection.
type StateRecorder interface {
	RecordConnectionState(connectionID, state, reason string)
}

type Manager struct {
	syncMu          sync.Mutex
	mu              sync.Mutex
	workers         map[string]worker
	latest          map[string]Sample
	pointConnection map[string]string
	staleAfter      map[string]time.Duration
	// subscriptionVerified stores the last successful read-only node
	// verification per OPC UA change-subscription point. It is an internal
	// freshness anchor only: it never rewrites a sample's source or receive time,
	// so an unchanged value stays good without pretending a sample arrived.
	subscriptionVerified map[string]time.Time
	connState            map[string]string
	restart              map[string]bool
	// invalidLogged 记录上一次 Sync 已告警的配置错误签名（连接级/点级），避免
	// 周期 reconcile 每 10 秒重复刷同一批脱敏告警；错误消失后签名清空，下次再坏
	// 会重新告警。它只在 Sync（syncMu 保护）内读写，不参与采集语义。
	invalidLogged      map[string]string
	generation         uint64
	closed             bool
	wg                 sync.WaitGroup
	history            HistorySink
	stateRecorder      StateRecorder
	alarmObservation   func(Sample)
	mqttAlarmLink      func(string, time.Time, bool)
	modbusTCPAlarmLink func(string, time.Time, bool)
	opcuaAlarmLink     func(string, time.Time, bool)
	stop               chan struct{}
	secretBox          *secret.Box
	// now is the clock used for time-based quality transitions. It is time.Now
	// for production managers and injectable only through NewWithClock/newManager
	// so staleness tests stay deterministic.
	now               func() time.Time
	diagAnomalousTime atomic.Uint64
	diagOutOfOrder    atomic.Uint64
	diagMQTTRateDrop  atomic.Uint64
	diagMQTTPointOver atomic.Uint64
}

// Diagnostics reports sample-time anomalies observed since startup. These
// counters are the durable evidence for contract-required timestamp diagnostics.
func (m *Manager) Diagnostics() (anomalousTime, outOfOrder uint64) {
	return m.diagAnomalousTime.Load(), m.diagOutOfOrder.Load()
}

// MQTTDiagnostics reports the MQTT rate-limit drops and over-limit point
// rejections observed since startup. They are kept separate from the timestamp
// diagnostics so callers can surface them without changing that signature.
func (m *Manager) MQTTDiagnostics() (rateDropped, pointsOverLimit uint64) {
	return m.diagMQTTRateDrop.Load(), m.diagMQTTPointOver.Load()
}

func New() *Manager { return newManager(time.Now) }

// NewWithClock returns a manager that decides time-based quality transitions
// against the supplied clock. It exists for deterministic long-term tests of
// staleness; production callers must use New.
func NewWithClock(now func() time.Time) *Manager { return newManager(now) }

func newManager(now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	box, _ := secret.FromBase64(os.Getenv("MINISCADA_MASTER_KEY"))
	m := &Manager{workers: map[string]worker{}, latest: map[string]Sample{}, pointConnection: map[string]string{}, staleAfter: map[string]time.Duration{}, subscriptionVerified: map[string]time.Time{}, connState: map[string]string{}, restart: map[string]bool{}, invalidLogged: map[string]string{}, stop: make(chan struct{}), secretBox: box, now: now}
	m.wg.Add(1)
	go m.staleLoop()
	return m
}

// AttachStateRecorder registers the connection state log sink. Call it before
// the first Sync so no transition is missed.
func (m *Manager) AttachStateRecorder(r StateRecorder) {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	m.stateRecorder = r
}

// AttachAlarmObservation installs an optional, non-blocking sink for accepted
// quality and value changes. The callback runs under the collector lock and
// must not call the collector or perform I/O. Configure it before first Sync.
func (m *Manager) AttachAlarmObservation(observe func(Sample)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.alarmObservation = observe
}

// State reports the current runtime state of one connection. The second return
// value is false when the connection has no active worker (disabled, or not
// reconciled yet).
func (m *Manager) State(id string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.connState[id]
	return state, ok
}

// States returns a copy of the runtime state map so callers can annotate list
// responses without holding the collector lock.
func (m *Manager) States() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]string, len(m.connState))
	for id, state := range m.connState {
		out[id] = state
	}
	return out
}

// RequestRestart forces the next Sync to tear down and recreate the worker for
// one connection even when its configuration fingerprint is unchanged. It does
// not touch the database; callers must run Sync afterwards.
func (m *Manager) RequestRestart(id string) {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	m.mu.Lock()
	m.restart[id] = true
	m.mu.Unlock()
}

// transition records a connection state change. It is called only when the
// state actually changes; the recorder must not block.
// AttachModbusTCPAlarmLink is installed before workers start. The callback
// consumes only completed protocol results and must not block.
func (m *Manager) AttachModbusTCPAlarmLink(observe func(string, time.Time, bool)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.modbusTCPAlarmLink = observe
}

// AttachOPCUAAlarmLink installs a non-blocking observer for actual session
// evidence before any workers start.
func (m *Manager) AttachOPCUAAlarmLink(observe func(string, time.Time, bool)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opcuaAlarmLink = observe
}

// AttachMQTTAlarmLink installs a non-blocking observer before workers start.
func (m *Manager) AttachMQTTAlarmLink(observe func(string, time.Time, bool)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mqttAlarmLink = observe
}

func (m *Manager) offerMQTTAlarmLink(id string, generation uint64, up bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	worker, ok := m.workers[id]
	if !ok || worker.generation != generation {
		return
	}
	state, reason := "reconnecting", "mqtt_subscription_unavailable"
	if up {
		state, reason = "connected", "mqtt_subscription_ready"
	}
	if m.connState[id] != state {
		m.connState[id] = state
		m.transition(id, state, reason)
	}
	if m.mqttAlarmLink != nil {
		m.mqttAlarmLink(id, m.nowUTC(), up)
	}
}

func (m *Manager) transition(conn, state, reason string) {
	if m.stateRecorder != nil {
		m.stateRecorder.RecordConnectionState(conn, state, reason)
	}
}

// AttachHistory must be called before the first Sync starts any workers.
func (m *Manager) AttachHistory(sink HistorySink) error {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || len(m.workers) != 0 {
		return fmt.Errorf("history sink must be attached before collection starts")
	}
	m.history = sink
	return nil
}

// Sync reconciles enabled Modbus TCP connections and point configurations from
// SQLite. Call after each configuration change and once at startup. Database
// rows are completely read before any network operation is started.
func (m *Manager) Sync(ctx context.Context, db *sql.DB) error {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	configs, invalid, err := loadIsolated(ctx, db)
	if err != nil { // A failed refresh cannot safely leave a worker using stale configuration.
		m.mu.Lock()
		for id, w := range m.workers {
			w.cancel()
			m.transition(id, "error", "sync_failed")
			delete(m.connState, id)
			for _, p := range w.points {
				if previous, ok := m.latest[p.ID]; ok && previous.Quality != qualityBad {
					v := Sample{PointID: p.ID, Quality: qualityBad, Source: "system", RawQuality: "collector_sync_failed", ReceivedTime: m.nowUTC()}
					m.emitHistoryLocked(id, p.ID, w, v)
				}
			}
		}
		m.workers = map[string]worker{}
		m.latest = map[string]Sample{}
		m.pointConnection = map[string]string{}
		m.staleAfter = map[string]time.Duration{}
		m.subscriptionVerified = map[string]time.Time{}
		m.mu.Unlock()
		m.invalidLogged = map[string]string{}
		return err
	}
	// 凭据按连接解密：单条连接解密失败只把该连接标记为 invalid
	// （reason=credentials_unavailable），不再让一条坏凭据中止整次 reconcile。
	// 明文始终只在内存中；错误文本与日志都不包含凭据。
	configs, credentialInvalid := m.decryptCredentials(configs)
	invalid = append(invalid, credentialInvalid...)
	// 连接级 invalid 按连接聚合原因码；pointID 非空的记录只表示该点被跳过，
	// 连接仍会带着其余点继续参与 reconcile。
	invalidReason := map[string]string{}
	// 点位级 invalid 只跳过该点：记录点位原因码用于终态历史样本，并统计每条连接
	// 被跳过的点位数量——若某连接因此没有任何可采集点位，其状态应如实报 error，
	// 而不是让上层永远看到 connecting。
	pointInvalidReason := map[string]string{}
	connInvalidPoints := map[string]int{}
	for _, issue := range invalid {
		if issue.pointID == "" {
			if _, ok := invalidReason[issue.connID]; !ok {
				invalidReason[issue.connID] = issue.reason
			}
			continue
		}
		pointInvalidReason[issue.pointID] = issue.reason
		connInvalidPoints[issue.connID]++
	}
	m.warnInvalid(invalid)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return fmt.Errorf("collector closed")
	}
	wanted := map[string]config{}
	for _, c := range configs {
		wanted[c.ID] = c
	}
	type stoppedWorker struct {
		id       string
		worker   worker
		terminal []historian.Event
		invalid  bool
		reason   string
	}
	stopped := []stoppedWorker{}
	stoppedInvalid := map[string]bool{}
	for id, w := range m.workers {
		c, ok := wanted[id]
		restart := m.restart[id]
		if !ok || w.fingerprint != c.fingerprint || restart {
			delete(m.restart, id)
			w.cancel()
			delete(m.workers, id)
			// 无效连接的终态样本使用该连接的具体原因码，与禁用/配置变更的
			// configuration_changed 区分开；历史 generation 语义保持不变。
			reason := "configuration_changed"
			invalidReasonCode, connInvalid := invalidReason[id]
			if connInvalid {
				reason = invalidReasonCode
			}
			stoppedOne := stoppedWorker{id: id, worker: w, invalid: connInvalid, reason: reason}
			for _, p := range w.points {
				if previous, ok := m.latest[p.ID]; ok && previous.Quality != qualityBad && p.History.Mode != "off" {
					// 被跳过的点位把它自己的原因码写进终态样本；连接整体无效时
					// 所有点位共用连接原因码。
					pointReason := reason
					if pr, ok := pointInvalidReason[p.ID]; ok {
						pointReason = pr
					}
					w.sequence[p.ID]++
					t := m.nowUTC().UnixMilli()
					stoppedOne.terminal = append(stoppedOne.terminal, historian.Event{ConnectionID: id, Generation: w.generation, Sequence: w.sequence[p.ID], Sample: historian.Sample{PointID: p.ID, Type: p.Type, Quality: qualityBad, RawQuality: pointReason, TimeMS: t, ReceivedMS: t}})
				}
			}
			stopped = append(stopped, stoppedOne)
			if connInvalid {
				// 无效连接保留 connState=error 作为诊断：上层（连接列表/overview/
				// readiness）能看到该启用连接出错，但这不伪造任何采集或样本状态。
				stoppedInvalid[id] = true
				m.connState[id] = "error"
			} else {
				delete(m.connState, id) // 与其它 connState 变更一样，必须在 m.mu 内执行。
			}
			for pid, owner := range m.pointConnection {
				if owner == id {
					if _, observed := m.latest[pid]; observed && m.alarmObservation != nil {
						m.alarmObservation(Sample{PointID: pid, Quality: qualityBad, ReceivedTime: m.nowUTC()})
					}
					delete(m.latest, pid)
					delete(m.pointConnection, pid)
					delete(m.staleAfter, pid)
					delete(m.subscriptionVerified, pid)
				}
			}
		}
	}
	// 无效且原本没有 worker 的连接不会经过上面的停止路径，同样要暴露 error 状态。
	type invalidTransition struct{ id, reason string }
	invalidTransitions := []invalidTransition{}
	for id, reasonCode := range invalidReason {
		if stoppedInvalid[id] {
			continue
		}
		if previous, ok := m.connState[id]; ok && previous == "error" {
			continue // 状态未变化，不重复记录连接事件
		}
		m.connState[id] = "error"
		invalidTransitions = append(invalidTransitions, invalidTransition{id: id, reason: reasonCode})
	}
	// 禁用或删除的连接不再出现在 wanted/invalidReason 中：上一代遗留的 error 诊断
	// 必须清掉，保持"禁用/删除后 State 无运行态"的既有语义。
	for id := range m.connState {
		if _, ok := wanted[id]; ok {
			continue
		}
		if _, ok := invalidReason[id]; ok {
			continue
		}
		delete(m.connState, id)
	}
	// A restart requested for a connection that is disabled, deleted or currently
	// invalid must not survive to restart a future worker unexpectedly.
	for id := range m.restart {
		if _, ok := wanted[id]; !ok {
			delete(m.restart, id)
		}
	}
	m.mu.Unlock()
	for _, old := range stopped {
		if old.invalid {
			// 单连接错误不返回 error：通过连接状态与连接日志暴露，避免周期
			// reconcile 反复告警，也避免前端把一条坏配置误判为全局采集故障。
			m.transition(old.id, "error", old.reason)
			continue
		}
		state, reason := "disconnected", "configuration_changed"
		var enabled int
		if db.QueryRowContext(ctx, "SELECT enabled FROM connections WHERE id=?", old.id).Scan(&enabled) == nil && enabled == 0 {
			state = "disabled"
		}
		m.transition(old.id, state, reason)
	}
	for _, ev := range invalidTransitions {
		m.transition(ev.id, "error", ev.reason)
	}
	// No network callback can publish for a removed worker. Drain already
	// accepted events before its terminal quality and next generation.
	if m.history != nil {
		for _, old := range stopped {
			for _, ev := range old.terminal {
				for !m.history.Publish(ev) {
					if err := m.history.Barrier(ctx); err != nil {
						return fmt.Errorf("history transition: %w", err)
					}
				}
			}
			if err := m.history.Barrier(ctx); err != nil {
				return fmt.Errorf("history transition: %w", err)
			}
			m.mu.Lock()
			m.generation++
			next := m.generation
			m.mu.Unlock()
			if err := m.history.InstallContext(ctx, old.id, next, nil); err != nil {
				return fmt.Errorf("history generation: %w", err)
			}
		}
	}
	for _, c := range configs {
		m.mu.Lock()
		if _, ok := m.workers[c.ID]; ok {
			m.mu.Unlock()
			continue
		}
		m.generation++
		generation := m.generation
		m.mu.Unlock()
		if m.history != nil {
			// A previous reconciliation may have failed after stopping workers.
			// Drain its terminal and accepted events before installing a new epoch.
			if err := m.history.Barrier(ctx); err != nil {
				return fmt.Errorf("history recovery drain: %w", err)
			}
			policies := make(map[string]historian.Policy)
			for _, p := range c.Points {
				if p.History.Mode != "off" {
					policies[p.ID] = p.History
				}
			}
			if err := m.history.InstallContext(ctx, c.ID, generation, policies); err != nil {
				return fmt.Errorf("history generation: %w", err)
			}
		}
		runCtx, cancel := context.WithCancel(context.Background())
		m.mu.Lock()
		w := worker{cancel: cancel, fingerprint: c.fingerprint, generation: generation, sequence: make(map[string]uint64), points: c.Points, historyTypes: make(map[string]string), historyModes: make(map[string]string)}
		for _, p := range c.Points {
			w.historyTypes[p.ID] = p.Type
			w.historyModes[p.ID] = p.History.Mode
		}
		m.workers[c.ID] = w
		// 只有"配置了点位但全部因 invalid 被跳过"时才报 error：此时 worker 没有
		// 任何可采集点位，报 connecting 会让上层误以为还在连接中。没有任何点位的
		// 连接保持既有语义（connecting），不在此改变。
		initialState, initialReason := "connecting", "worker_started"
		if len(c.Points) == 0 && connInvalidPoints[c.ID] > 0 {
			initialState, initialReason = "error", reasonConfigurationInvalid
		}
		m.connState[c.ID] = initialState
		m.transition(c.ID, initialState, initialReason)
		for _, p := range c.Points {
			m.pointConnection[p.ID] = c.ID
			m.staleAfter[p.ID] = pointStaleThreshold(c, p)
			// A previous worker for the same point must not leave a newer freshness
			// anchor behind: the new generation starts unverified until its own
			// read-only verification succeeds.
			delete(m.subscriptionVerified, p.ID)
		}
		m.wg.Add(1)
		go m.run(runCtx, c, generation)
		m.mu.Unlock()
	}
	return nil
}

// decryptCredentials 解密 HTTP/OPC UA 连接写入时封存的凭据。解密按连接隔离：
// 某条连接失败只把该连接加入 invalid（reason=credentials_unavailable），其余
// 连接照常返回；主密钥缺失、密钥不匹配和密文损坏都按同一原因码处理。返回的
// 错误信息与凭据明文无关，可以安全地进入日志。
func (m *Manager) decryptCredentials(configs []config) ([]config, []invalidConfig) {
	valid := make([]config, 0, len(configs))
	invalid := []invalidConfig{}
	for _, c := range configs {
		switch c.Protocol {
		case "http":
			if !c.hasSecret {
				break
			}
			if m.secretBox == nil {
				invalid = append(invalid, invalidConfig{connID: c.ID, reason: reasonCredentialsUnavailable, err: secret.ErrHTTPUnavailable})
				continue
			}
			bundle, e := m.secretBox.OpenHTTPBundle(c.ID, c.secretBlob)
			if e != nil {
				invalid = append(invalid, invalidConfig{connID: c.ID, reason: reasonCredentialsUnavailable, err: e})
				continue
			}
			credentials := &httpdriver.Credentials{Mode: bundle.Credentials.Mode, Token: bundle.Credentials.Token, Username: bundle.Credentials.Username, Password: bundle.Credentials.Password}
			for _, h := range bundle.Headers {
				credentials.Headers = append(credentials.Headers, httpdriver.Header{Name: h.Name, Value: h.Value})
			}
			c.httpCreds = credentials
		case "opcua":
			if !c.hasSecret {
				break
			}
			if m.secretBox == nil {
				invalid = append(invalid, invalidConfig{connID: c.ID, reason: reasonCredentialsUnavailable, err: secret.ErrOPCUAUnavailable})
				continue
			}
			plain, e := m.secretBox.OpenOPCUA(c.ID, c.secretBlob)
			if e != nil {
				invalid = append(invalid, invalidConfig{connID: c.ID, reason: reasonCredentialsUnavailable, err: e})
				continue
			}
			c.opcuaCreds = &opcdriver.Credentials{Username: plain.Username, Password: plain.Password, ClientKeyPEM: plain.ClientKey}
		}
		valid = append(valid, c)
	}
	return valid, invalid
}

// warnInvalid 记录本代被隔离的配置/凭据错误。日志只含连接/点位标识、固定原因码
// 和脱敏错误文本，绝不含凭据明文或配置原文；同一错误签名只在首次出现时告警，
// 避免周期 reconcile 重复刷同一批日志。
func (m *Manager) warnInvalid(invalid []invalidConfig) {
	seen := make(map[string]string, len(invalid))
	for _, issue := range invalid {
		key := "connection:" + issue.connID
		if issue.pointID != "" {
			key = "point:" + issue.pointID
		}
		signature := issue.reason
		if issue.err != nil {
			signature += ": " + issue.err.Error()
		}
		if previous, ok := m.invalidLogged[key]; ok && previous == signature {
			seen[key] = signature
			continue
		}
		seen[key] = signature
		if issue.pointID != "" {
			slog.Warn("采集器跳过无效点位配置", "connection", issue.connID, "point", issue.pointID, "reason", issue.reason, "error", issue.err)
			continue
		}
		slog.Warn("采集器隔离无效连接配置", "connection", issue.connID, "reason", issue.reason, "error", issue.err)
	}
	m.invalidLogged = seen
}

// ValidateOptions validates the non-secret Modbus TCP connection options.
func ValidateOptions(o Options) error {
	if strings.TrimSpace(o.Host) == "" || len(o.Host) > 253 || strings.ContainsAny(o.Host, "/\\?#@ \t\r\n") {
		return fmt.Errorf("invalid host")
	}
	if o.Port < 1 || o.Port > 65535 {
		return fmt.Errorf("invalid port")
	}
	if o.TimeoutMS < 1 || o.TimeoutMS > 30000 {
		return fmt.Errorf("timeoutMs must be 1..30000")
	}
	return nil
}

// ValidatePoint rejects malformed addresses without contacting the device.
func ValidatePoint(p modbus.Point) error { return modbus.ValidatePoint(p) }

// load 保留既有的 fail-fast 契约：任一连接或点位配置无法解析就返回错误。它服务
// 需要"配置非法即整体失败"语义的既有调用方（含 MQTT 凭据指纹回归测试）；采集
// 运行时使用 loadIsolated 做逐连接隔离，因此不再由 load 决定 Sync 的错误语义。
func load(ctx context.Context, db *sql.DB) ([]config, error) {
	configs, invalid, err := loadIsolated(ctx, db)
	if err != nil {
		return nil, err
	}
	if len(invalid) > 0 {
		issue := invalid[0]
		if issue.pointID != "" {
			return nil, fmt.Errorf("point %s: invalid source: %w", issue.pointID, issue.err)
		}
		return nil, fmt.Errorf("connection %s: invalid options: %w", issue.connID, issue.err)
	}
	return configs, nil
}

// loadIsolated 读取全部启用连接及其点位，并把配置解析错误按连接/点位隔离：
// DB/Scan/rows 错误仍是全局错误（fail-closed）；连接 options JSON 解析失败让该
// 连接整体无效、跳过其全部点位；单点 source JSON 解析失败只跳过该点并记录，
// 连接保留其余点位。返回结果按连接 ID 与"连接→点位"稳定排序，便于日志与测试
// 断言。错误文本只来自 json 解析器，不包含凭据或配置原文。
func loadIsolated(ctx context.Context, db *sql.DB) ([]config, []invalidConfig, error) {
	rows, err := db.QueryContext(ctx, `SELECT c.id,c.protocol,c.options_json,CASE WHEN length(c.secret_blob)<=65536 THEN c.secret_blob ELSE X'' END,c.secret_blob IS NOT NULL,p.id,p.source_json,p.scan_ms,p.scale,p.offset,p.invert,p.type,p.limits_json,p.history_mode,p.history_ms,p.deadband,p.max_silence_ms FROM connections c LEFT JOIN points p ON p.connection_id=c.id AND p.enabled=1 AND p.archived=0 WHERE c.enabled=1 AND c.protocol IN ('modbus_tcp','modbus_rtu','opcua','mqtt','http','simulator') ORDER BY c.id,p.id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	configs := map[string]*config{}
	invalidConn := map[string]invalidConfig{}
	invalid := []invalidConfig{}
	for rows.Next() {
		var id, protocol, opts string
		var encrypted []byte
		var hasSecret bool
		var pid, src, scale, offset, typ, limits, mode sql.NullString
		var scan, invert, historyMS, silence sql.NullInt64
		var deadband sql.NullFloat64
		if err = rows.Scan(&id, &protocol, &opts, &encrypted, &hasSecret, &pid, &src, &scan, &scale, &offset, &invert, &typ, &limits, &mode, &historyMS, &deadband, &silence); err != nil {
			return nil, nil, err
		}
		if _, bad := invalidConn[id]; bad {
			// 该连接的 options 已解析失败：跳过它的点位，但继续扫描全部行以发现
			// 其它连接/点位的独立错误。
			continue
		}
		c := configs[id]
		if c == nil {
			c = &config{ID: id, Protocol: protocol, secretBlob: encrypted, hasSecret: hasSecret}
			if err = json.Unmarshal([]byte(opts), &c.Options); err != nil {
				issue := invalidConfig{connID: id, reason: reasonConfigurationInvalid, err: err}
				invalidConn[id] = issue
				invalid = append(invalid, issue)
				continue
			}
			configs[id] = c
		}
		if pid.Valid {
			var p point
			p.ID = pid.String
			p.ScanMS = scan.Int64
			p.Scale = scale.String
			p.Offset = offset.String
			p.Invert = invert.Int64 != 0
			p.Type = typ.String
			p.Limits = limits.String
			p.History = historian.Policy{Mode: mode.String, IntervalMS: historyMS.Int64, Deadband: deadband.Float64, MaxSilenceMS: silence.Int64}
			target := any(&p.Source)
			if protocol == "opcua" {
				target = &p.OPCSource
			}
			if protocol == "mqtt" {
				target = &p.MQTTSource
			}
			if protocol == "http" {
				target = &p.HTTPSource
			}
			if protocol == "simulator" {
				p.SimulatorSource = json.RawMessage(src.String)
				p.simulator, err = simulator.Parse(p.SimulatorSource, p.Type)
			} else {
				err = json.Unmarshal([]byte(src.String), target)
			}
			if err != nil {
				invalid = append(invalid, invalidConfig{connID: id, pointID: p.ID, reason: reasonConfigurationInvalid, err: err})
				continue
			}
			c.Points = append(c.Points, p)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	out := make([]config, 0, len(configs))
	for _, c := range configs {
		raw, err := json.Marshal(c)
		if err != nil {
			return nil, nil, err
		}
		digest := sha256.Sum256(c.secretBlob)
		c.fingerprint = fmt.Sprintf("%s|secret:%t:%x", raw, c.hasSecret, digest)
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	sort.Slice(invalid, func(i, j int) bool {
		if invalid[i].connID != invalid[j].connID {
			return invalid[i].connID < invalid[j].connID
		}
		return invalid[i].pointID < invalid[j].pointID
	})
	return out, invalid, nil
}

func (m *Manager) run(ctx context.Context, c config, generation uint64) {
	defer m.wg.Done()
	if c.Protocol == "mqtt" {
		m.runMQTT(ctx, c, generation)
		return
	}
	if c.Protocol == "opcua" && c.Options.SampleMode == "subscription" {
		m.runOPCUASubscription(ctx, c, generation)
		return
	}
	var opcPoll *opcdriver.PollSession
	var opcPollNext string
	if c.Protocol == "opcua" {
		mode := strings.ToLower(strings.TrimSpace(c.Options.SecurityMode))
		if mode == "" || mode == "none" {
			if c.opcuaCreds == nil {
				opcPoll, _ = opcdriver.NewAnonymousPollSession(opcOptions(c.Options))
			}
		} else {
			// The worker owns the pinned session and its read-time checks.
			opcPoll, _ = opcdriver.NewSecurePollSession(opcOptions(c.Options), c.opcuaCreds)
		}
		if opcPoll != nil {
			defer opcPoll.Close()
		}
	}
	var fallback modbusFallbackBudget
	next := make(map[string]time.Time, len(c.Points))
	cfg := modbus.Config{Host: c.Options.Host, Port: c.Options.Port, Timeout: time.Duration(c.Options.TimeoutMS) * time.Millisecond}
	if cfg.Timeout == 0 {
		cfg.Timeout = 3 * time.Second
	}
	for {
		if ctx.Err() != nil {
			return
		}
		earliest := time.Now().Add(time.Hour)
		due := make([]point, 0, len(c.Points))
		for _, p := range c.Points {
			if ctx.Err() != nil {
				return
			}
			now := time.Now()
			if d := next[p.ID]; d.After(now) {
				if d.Before(earliest) {
					earliest = d
				}
				continue
			}
			interval := time.Duration(p.ScanMS) * time.Millisecond
			if interval <= 0 {
				interval = time.Second
			}
			next[p.ID] = now.Add(interval)
			due = append(due, p)
			if next[p.ID].Before(earliest) {
				earliest = next[p.ID]
			}
		}
		if len(due) > 0 {
			if c.Protocol == "modbus_tcp" || c.Protocol == "modbus_rtu" {
				m.readModbusDue(ctx, c, cfg, generation, due, &fallback)
			} else if c.Protocol == "simulator" {
				m.readSimulatorDue(ctx, c, generation, due)
			} else if opcPoll != nil {
				opcPollNext = m.readOPCUADue(ctx, c, generation, due, opcPoll, opcPollNext)
			} else {
				opcEvidence := opcdriver.EndpointUnobserved
				for _, p := range due {
					if ctx.Err() != nil {
						return
					}
					var sample modbus.Sample
					var err error
					if c.Protocol == "opcua" {
						sample, err = readOPC(ctx, c.Options, c.opcuaCreds, p, func(e opcdriver.EndpointEvidence) { opcEvidence = e })
					} else if c.Protocol == "http" {
						sample, err = readHTTP(ctx, c.Options, p, c.httpCreds)
					}
					if ctx.Err() != nil {
						return
					}
					// Conversion quality (limits etc.) is handed to publish, which
					// merges it with the driver's own status worst-wins; a conversion
					// error is reported as bad regardless of the source status.
					quality := qualityGood
					if err == nil {
						sample, quality, err = convertSample(p, sample)
					}
					if c.Protocol == "opcua" {
						m.publishOPCPoint(c.ID, generation, p.ID, sample, quality, err)
					} else {
						m.publish(c.ID, generation, p.ID, c.Protocol, sample, quality, err)
					}
				}
				if c.Protocol == "opcua" && ctx.Err() == nil {
					m.applyOPCUAEvidence(c.ID, generation, opcEvidence)
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		wait := time.Until(earliest)
		if wait < 10*time.Millisecond {
			wait = 10 * time.Millisecond
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return
		case <-timer.C:
		}
	}
}

// mqttSeenEntry records the identity of a recently delivered MQTT packet so a
// DUP-flagged redelivery can be recognized. Identity is the packet identifier
// scoped to one point and one concrete topic; payload bytes are deliberately
// not part of the key so a genuine same-value sample is never mistaken for a
// retransmission.
type mqttSeenEntry struct {
	topic string
	qos   byte
	id    uint16
	at    time.Time
}

// mqttDuplicateWindow bounds how close two deliveries of the same packet
// identifier may be and still count as one redelivery.
const mqttDuplicateWindow = 500 * time.Millisecond

// mqttIsDuplicate decides whether an incoming MQTT message is a protocol-level
// redelivery for one point and records its identity in seen. QoS 0 has no packet
// identifier and no DUP bit, so it is always a distinct application event and is
// never deduplicated. For QoS 1/2 the packet identifier is the delivery identity:
// a message is a redelivery only when the DUP flag is set and the same (topic,
// QoS, identifier) was already recorded within the duplicate window. Payload bytes
// are deliberately not part of the identity, so a genuine same-value sample is
// never mistaken for a retransmission.
func mqttIsDuplicate(seen map[string]mqttSeenEntry, pointID, topic string, qos byte, dup bool, msgID uint16, now time.Time) bool {
	if qos == 0 {
		return false
	}
	key := pointID + "\x00" + topic + "\x00" + strconv.Itoa(int(qos)) + "\x00" + strconv.Itoa(int(msgID))
	if last, ok := seen[key]; ok && now.Sub(last.at) <= mqttDuplicateWindow {
		if dup {
			return true
		}
	}
	seen[key] = mqttSeenEntry{topic: topic, qos: qos, id: msgID, at: now}
	return false
}

// modbusRegisterGroup identifies points that can share one read request.
type modbusRegisterGroup struct {
	unit uint8
	area string
}

type modbusBlock struct {
	start  uint16
	count  uint16
	points []point
}

const (
	// maxBatchGap fills short holes between due registers. Modbus has no
	// multi-range read, so a gap larger than this is cheaper as a second read.
	maxBatchGap = 8
	// maxBatchRegisters stays below the protocol limit of 125 registers and
	// keeps one slow device from monopolising a cycle.
	maxBatchRegisters = 120
)

// modbusFallbackBudget is private to one worker generation. Only arm the
// bounded path after a complete scan of this exact single-unit register plan
// succeeds without retry or fallback. Two curtailed scans must be followed
// by a full probe so a device that changes capabilities cannot be starved.
type modbusFallbackBudget struct {
	verified bool
	limited  int
}

// readModbusDue batches due register points per unit/area into contiguous
// block reads. Bit areas and type-mismatched points fall back to one read each,
// and a failed block falls back to individual reads so one bad address cannot
// mark its neighbours bad.
func (m *Manager) readModbusDue(ctx context.Context, c config, cfg modbus.Config, generation uint64, due []point, budget *modbusFallbackBudget) {
	// Within one scan, any matching response proves the endpoint works,
	// even if another unit times out or rejects one of its addresses.
	evidence := modbus.TCPUnobserved
	accumulate := func(result modbus.TCPEvidence) {
		if result > evidence {
			evidence = result
		}
	}
	if c.Protocol == "modbus_tcp" {
		defer func() {
			if ctx.Err() == nil {
				m.applyModbusTCPEvidence(c.ID, generation, evidence)
			}
		}()
	}
	groups := map[modbusRegisterGroup][]point{}
	singles := make([]point, 0, len(due))
	for _, p := range due {
		if (p.Source.Area == "holding" || p.Source.Area == "input") && modbusTypeMatches(p) && modbus.RegistersForType(p.Source.Type) > 0 {
			key := modbusRegisterGroup{unit: p.Source.Unit, area: p.Source.Area}
			groups[key] = append(groups[key], p)
			continue
		}
		singles = append(singles, p)
	}
	for _, p := range singles {
		if ctx.Err() != nil {
			return
		}
		_, result := m.readModbusOne(ctx, c, cfg, generation, p)
		accumulate(result)
	}
	type pendingModbusBlock struct {
		key   modbusRegisterGroup
		block modbusBlock
	}
	var deferred []pendingModbusBlock
	complete := c.Protocol == "modbus_tcp" && len(due) == len(c.Points) && len(singles) == 0 && len(groups) == 1
	firstPassClean, limited, probeSucceeded := true, false, false
	multiTimeouts := 0
	limitFallback := false
	readBlock := func(key modbusRegisterGroup, block modbusBlock, firstPass bool) {
		if ctx.Err() != nil {
			return
		}
		regs, result, err := readModbusBlock(ctx, c, cfg, key.unit, key.area, block.start, block.count)
		accumulate(result)
		if firstPass && err != nil {
			firstPassClean = false
		}
		if firstPass && c.Protocol == "modbus_tcp" &&
			ctx.Err() == nil && modbus.IsTCPRequestTimeout(err) {
			// Probe the rest of the due blocks before spending the retry
			// and point-fallback time on this silent range.
			if len(block.points) > 1 {
				multiTimeouts++
			}
			deferred = append(deferred, pendingModbusBlock{key, block})
			return
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			// A verified device just timed out twice on this range and at
			// least two other merged ranges also timed out. We have already
			// visited every block. Bound retries without leaving old Good
			// values live; a protocol exception still gets normal fallback.
			if !firstPass && limitFallback && !probeSucceeded && modbus.IsTCPRequestTimeout(err) {
				limited = true
				for _, p := range block.points {
					if ctx.Err() != nil {
						return
					}
					m.publishConverted(c, generation, p, modbus.Sample{}, err)
				}
				return
			}
			// Fall back so one rejected address does not mark its
			// neighbours bad, but stop after a few consecutive failures:
			// a dead link must not multiply its timeout by every point.
			failures := 0
			for i, p := range block.points {
				if ctx.Err() != nil {
					return
				}
				if failures >= 3 {
					for _, rest := range block.points[i:] {
						m.publishConverted(c, generation, rest, modbus.Sample{}, fmt.Errorf("batch fallback aborted"))
					}
					break
				}
				ok, result := m.readModbusOne(ctx, c, cfg, generation, p)
				accumulate(result)
				if ok {
					probeSucceeded = true
					failures = 0
				} else {
					failures++
				}
			}
			return
		}
		for _, p := range block.points {
			if ctx.Err() != nil {
				return
			}
			offset := int(p.Source.Address) - int(block.start)
			count := int(modbus.RegistersForType(p.Source.Type))
			sample := modbus.Sample{Received: time.Now().UTC()}
			var decodeErr error
			if offset < 0 || offset+count > len(regs) {
				decodeErr = fmt.Errorf("batch slice out of range")
			} else {
				sample.Value, decodeErr = modbus.DecodeValue(regs[offset:offset+count], p.Source)
			}
			m.publishConverted(c, generation, p, sample, decodeErr)
		}
	}
	for _, key := range sortedModbusRegisterGroups(groups) {
		if ctx.Err() != nil {
			return
		}
		for _, block := range mergeRegisterBlocks(groups[key]) {
			if ctx.Err() != nil {
				return
			}
			readBlock(key, block, true)
		}
	}
	// Preserve one retry per timed-out block in original order. Never
	// curtail the per-point probe of an unverified device, a partial due
	// set, a shared gateway, or an isolated silent block.
	limitFallback = complete && budget.verified && budget.limited < 2 && multiTimeouts >= 3 && !probeSucceeded
	for _, pending := range deferred {
		if ctx.Err() != nil {
			return
		}
		if len(pending.block.points) == 1 {
			// A singleton's existing per-point fallback is itself the retry.
			// Going through readBlock again would allow a third exchange.
			_, result := m.readModbusOne(ctx, c, cfg, generation, pending.block.points[0])
			accumulate(result)
			continue
		}
		readBlock(pending.key, pending.block, false)
	}
	if ctx.Err() != nil {
		return
	}
	switch {
	case probeSucceeded:
		// Single reads are useful on this worker. Do not skip them again
		// until the whole merged plan has proved itself anew.
		*budget = modbusFallbackBudget{}
	case complete && firstPassClean:
		*budget = modbusFallbackBudget{verified: true}
	case limited:
		budget.limited++
	case complete && multiTimeouts >= 3:
		// A full probe has been allowed, including its single reads.
		budget.limited = 0
	}
}

// sortedModbusRegisterGroups makes the per-connection polling order stable.
// Go map iteration must not decide which unit/area is read first: predictable
// ordering improves reproducibility and makes slow-device isolation measurable.
func sortedModbusRegisterGroups(groups map[modbusRegisterGroup][]point) []modbusRegisterGroup {
	keys := make([]modbusRegisterGroup, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].unit != keys[j].unit {
			return keys[i].unit < keys[j].unit
		}
		return keys[i].area < keys[j].area
	})
	return keys
}

func (m *Manager) readModbusOne(ctx context.Context, c config, cfg modbus.Config, generation uint64, p point) (bool, modbus.TCPEvidence) {
	var sample modbus.Sample
	var err error
	var evidence modbus.TCPEvidence
	if c.Protocol == "modbus_rtu" {
		sample, err = readRTU(ctx, c.Options, p)
	} else if !modbusTypeMatches(p) {
		err = fmt.Errorf("point type does not match source type")
	} else {
		sample, evidence, err = modbus.ReadTCPWithEvidence(ctx, cfg, p.Source)
	}
	if ctx.Err() != nil {
		return false, modbus.TCPUnobserved
	}
	m.publishConverted(c, generation, p, sample, err)
	return err == nil, evidence
}

func (m *Manager) applyModbusTCPEvidence(id string, generation uint64, evidence modbus.TCPEvidence) {
	if evidence == modbus.TCPUnobserved {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if w, ok := m.workers[id]; !ok || w.generation != generation {
		return
	}
	state, reason := "reconnecting", "modbus_tcp_no_reply"
	if evidence == modbus.TCPResponded {
		state, reason = "connected", "modbus_tcp_reply"
	}
	if m.connState[id] != state {
		m.connState[id] = state
		m.transition(id, state, reason)
	}
	if m.modbusTCPAlarmLink != nil {
		m.modbusTCPAlarmLink(id, m.nowUTC(), evidence == modbus.TCPResponded)
	}

}

func (m *Manager) publishConverted(c config, generation uint64, p point, sample modbus.Sample, err error) {
	quality := qualityGood
	if err == nil {
		sample, quality, err = convertSample(p, sample)
	}
	if c.Protocol == "modbus_tcp" {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.publishLocked(c.ID, generation, p.ID, c.Protocol, sample, quality, err, false, false)
		return
	}
	m.publish(c.ID, generation, p.ID, c.Protocol, sample, quality, err)
}

// mergeRegisterBlocks sorts points by address and merges them while the gap and
// total span stay bounded. Overlapping points share the containing block.
func mergeRegisterBlocks(points []point) []modbusBlock {
	sorted := append([]point(nil), points...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Source.Address < sorted[j].Source.Address })
	blocks := make([]modbusBlock, 0, len(sorted))
	for _, p := range sorted {
		size := modbus.RegistersForType(p.Source.Type)
		end := int(p.Source.Address) + int(size)
		if len(blocks) == 0 {
			blocks = append(blocks, modbusBlock{start: p.Source.Address, count: size, points: []point{p}})
			continue
		}
		last := &blocks[len(blocks)-1]
		lastEnd := int(last.start) + int(last.count)
		if int(p.Source.Address) <= lastEnd+maxBatchGap && end-int(last.start) <= maxBatchRegisters {
			if end > lastEnd {
				last.count = uint16(end - int(last.start))
			}
			last.points = append(last.points, p)
			continue
		}
		blocks = append(blocks, modbusBlock{start: p.Source.Address, count: size, points: []point{p}})
	}
	return blocks
}

// expectedModbusPointType maps a wire register type to the SCADA point type.
// Keep this as a switch: it is called for every due point on every poll cycle,
// so constructing a lookup map here would create avoidable per-point allocations.
func expectedModbusPointType(sourceType string) string {
	switch sourceType {
	case "bool":
		return "bool"
	case "int16", "uint16", "int32":
		return "int32"
	case "uint32", "int64":
		return "int64"
	case "float32":
		return "float32"
	case "float64":
		return "float64"
	default:
		return ""
	}
}

func modbusTypeMatches(p point) bool {
	return expectedModbusPointType(p.Source.Type) == p.Type
}

func readModbusBlock(ctx context.Context, c config, cfg modbus.Config, unit uint8, area string, address, count uint16) ([]uint16, modbus.TCPEvidence, error) {
	if c.Protocol == "modbus_rtu" {
		regs, err := modbus.ReadRTUBlock(ctx, modbus.RTUConfig{Port: c.Options.SerialPort, BaudRate: c.Options.BaudRate, DataBits: c.Options.DataBits, Parity: c.Options.Parity, StopBits: c.Options.StopBits, TimeoutMS: c.Options.TimeoutMS, FrameDelayMS: c.Options.FrameDelayMS}, unit, area, address, count)
		return regs, modbus.TCPUnobserved, err
	}
	return modbus.ReadTCPBlockWithEvidence(ctx, cfg, unit, area, address, count)
}

// Simulator reads are entirely local. Prepare at most a handful of results
// before taking the publisher lock; real protocol I/O stays on its original
// path. Never combine values: ordering, revision, alarms and history are
// evaluated once per sample by the ordinary generation-checked publisher.
type simulatorResult struct {
	id      string
	sample  modbus.Sample
	quality string
	err     error
}

func (m *Manager) readSimulatorDue(ctx context.Context, c config, generation uint64, due []point) {
	var batch [8]simulatorResult
	for len(due) > 0 {
		n := min(len(due), len(batch))
		for i := 0; i < n; i++ {
			if ctx.Err() != nil {
				return
			}
			p := due[i]
			s, err := readSimulator(p)
			quality := qualityGood
			if err == nil {
				s, quality, err = convertSample(p, s)
			}
			batch[i] = simulatorResult{id: p.ID, sample: s, quality: quality, err: err}
		}
		m.publishSimulatorBatch(ctx, c.ID, generation, batch[:n])
		due = due[n:]
	}
}

func (m *Manager) publishSimulatorBatch(ctx context.Context, id string, generation uint64, batch []simulatorResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range batch {
		if ctx.Err() != nil {
			return
		}
		r := &batch[i]
		m.publishLocked(id, generation, r.id, "simulator", r.sample, r.quality, r.err, false, true)
	}
}

func readSimulator(p point) (modbus.Sample, error) {
	v, e := p.simulator.Read(time.Now().UTC())
	if e != nil {
		return modbus.Sample{}, e
	}
	return modbus.Sample{Value: v.Value, Received: v.ReceivedTime}, nil
}

func readRTU(ctx context.Context, o Options, p point) (modbus.Sample, error) {
	if !modbusTypeMatches(p) {
		return modbus.Sample{}, fmt.Errorf("point type does not match source type")
	}
	return modbus.ReadRTU(ctx, modbus.RTUConfig{Port: o.SerialPort, BaudRate: o.BaudRate, DataBits: o.DataBits, Parity: o.Parity, StopBits: o.StopBits, TimeoutMS: o.TimeoutMS, FrameDelayMS: o.FrameDelayMS}, p.Source)
}

func readHTTP(ctx context.Context, options Options, p point, credentials *httpdriver.Credentials) (modbus.Sample, error) {
	s, e := httpdriver.ReadWithCredentials(ctx, httpdriver.Options{URL: options.URL, Method: options.Method, Body: options.Body, Headers: options.Headers, TimeoutMS: options.TimeoutMS, AllowedCIDRs: options.AllowedCIDRs, AllowInsecure: options.AllowInsecure, AuthMode: options.AuthMode, CAPEM: options.CAPEM}, credentials, p.HTTPSource, p.Type)
	if e != nil {
		return modbus.Sample{}, e
	}
	return modbus.Sample{Value: s.Value, Received: s.Received}, nil
}

// mqttPointLimit and mqttMessageRateLimit resolve the effective limits, sharing
// the driver defaults so the API and the runtime agree on one number.
func mqttPointLimit(o Options) int {
	if o.MaxPoints > 0 {
		return o.MaxPoints
	}
	return mqttdriver.DefaultMaxPoints
}

func mqttMessageRateLimit(o Options) int {
	if o.MaxMessagesPerSecond > 0 {
		return o.MaxMessagesPerSecond
	}
	return mqttdriver.DefaultMaxMessagesPerSecond
}

// mqttRateLimiter is a token bucket that admits at most perSecond messages
// per second with a one-second burst. It is confined to one MQTT worker, so it
// needs no lock: the driver serializes callbacks per connection.
type mqttRateLimiter struct {
	perSecond float64
	tokens    float64
	last      time.Time
}

func newMQTTRateLimiter(perSecond int) *mqttRateLimiter {
	return &mqttRateLimiter{perSecond: float64(perSecond), tokens: float64(perSecond), last: time.Now()}
}

// allow reports whether one message may be processed now. A zero or negative
// rate admits everything; validation rejects those values for real options.
func (l *mqttRateLimiter) allow(now time.Time) bool {
	if l == nil || l.perSecond <= 0 {
		return true
	}
	if elapsed := now.Sub(l.last).Seconds(); elapsed > 0 {
		l.tokens += elapsed * l.perSecond
		if l.tokens > l.perSecond {
			l.tokens = l.perSecond
		}
		l.last = now
	}
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

func (m *Manager) runMQTT(ctx context.Context, c config, generation uint64) {
	byFilter := map[string][]point{}
	filters := []string{}
	seen := map[string]mqttSeenEntry{}
	pointLimit := mqttPointLimit(c.Options)
	if len(c.Points) > pointLimit {
		// Defense in depth: the API rejects over-limit points atomically, but a
		// stale or externally edited database must not silently subscribe an
		// unbounded point set. Re-check the ceiling before any subscription is
		// enabled, publish a clear bad quality for every point, then roll the
		// worker state back from "connecting" to "error" so the violation is
		// visible to operators instead of looking like a slow connect.
		err := fmt.Errorf("MQTT connection has %d points, limit %d", len(c.Points), pointLimit)
		for _, p := range c.Points {
			m.publish(c.ID, generation, p.ID, "mqtt", modbus.Sample{RawQuality: "mqtt_point_limit"}, "", err)
		}
		m.mu.Lock()
		if w, ok := m.workers[c.ID]; ok && w.generation == generation {
			m.connState[c.ID] = "error"
			m.transition(c.ID, "error", "mqtt_point_limit")
			// Publish the diagnostic last: observing this counter must not
			// race ahead of the bad samples or the terminal connection state.
			m.diagMQTTPointOver.Add(1)
		}
		m.mu.Unlock()
		return
	}
	limiter := newMQTTRateLimiter(mqttMessageRateLimit(c.Options))
	for _, p := range c.Points {
		filter := p.MQTTSource.Topic
		if _, ok := byFilter[filter]; !ok {
			filters = append(filters, filter)
		}
		byFilter[filter] = append(byFilter[filter], p)
	}
	onFailure := func(e error) {
		for _, p := range c.Points {
			m.publish(c.ID, generation, p.ID, "mqtt", modbus.Sample{}, "", e)
		}
	}
	var credentials *mqttdriver.Credentials
	if c.hasSecret {
		decrypted, err := m.secretBox.OpenMQTT(c.ID, c.secretBlob)
		if err != nil {
			onFailure(secret.ErrMQTTUnavailable)
			return
		}
		credentials = &mqttdriver.Credentials{Username: decrypted.Username, Password: decrypted.Password}
	}
	clientID := c.Options.ClientID
	if clientID == "" {
		// Pre-D14 rows get the same deterministic identity the transport
		// materializes, so a reconnect or restart never leaks a new broker session.
		clientID = mqttdriver.DefaultClientID(c.ID)
	}
	driverOptions := mqttdriver.Options{Broker: c.Options.Broker, TimeoutMS: c.Options.TimeoutMS, AllowInsecure: c.Options.AllowInsecure, QoS: c.Options.QoS, CAPEM: c.Options.CAPEM, MaxPoints: c.Options.MaxPoints, MaxMessagesPerSecond: c.Options.MaxMessagesPerSecond, ClientID: clientID, KeepaliveSec: c.Options.KeepaliveSec, CleanSession: c.Options.CleanSession}
	err := mqttdriver.SubscribeMessagesWithStatus(ctx, driverOptions, credentials, filters, func(msg mqttdriver.Message) {
		if !limiter.allow(time.Now()) {
			// Over-budget messages are dropped and counted, never queued: a
			// broker flood must not grow memory without bound. The live value
			// and history simply skip those events.
			m.diagMQTTRateDrop.Add(1)
			return
		}
		topic := msg.Topic
		payload := msg.Payload
		for _, filter := range filters {
			if !mqttdriver.MatchTopic(filter, topic) {
				continue
			}
			for _, p := range byFilter[filter] {
				now := time.Now().UTC()
				duplicate := mqttIsDuplicate(seen, p.ID, topic, msg.QoS, msg.Duplicate, msg.MessageID, now)
				value, sourceTime, extractErr := mqttdriver.ExtractWithTime(payload, p.MQTTSource, p.Type)
				sample := modbus.Sample{Value: value, Received: now}
				quality := qualityGood
				e := extractErr
				if sourceTime != nil {
					sample.SourceTime = *sourceTime
				}
				if e == nil {
					sample, quality, e = convertSample(p, sample)
				} else if p.MQTTSource.TimePath != "" {
					// A configured but missing or malformed device time is a time
					// verdict: bad quality, never the live value and never a good
					// history sample. Future/too-old ranges are classified by
					// publishFlagged through anomalousTime without touching this path.
					sample.RawQuality = "source_time_invalid"
					quality = qualityBad
				}
				m.publishFlagged(c.ID, generation, p.ID, "mqtt", sample, quality, e, duplicate)
			}
		}
	}, func() { m.offerMQTTAlarmLink(c.ID, generation, true) }, func(err error) {
		m.offerMQTTAlarmLink(c.ID, generation, false)
		onFailure(err)
	})
	if ctx.Err() == nil && err != nil {
		onFailure(err)
	}
}

func opcOptions(options Options) opcdriver.Options {
	return opcdriver.Options{Endpoint: options.Endpoint, TimeoutMS: options.TimeoutMS, AllowInsecure: options.AllowInsecure, AuthMode: options.AuthMode, AllowUnencryptedPassword: options.AllowUnencryptedPassword, SecurityMode: options.SecurityMode, SecurityPolicy: options.SecurityPolicy, ServerCertFingerprint: options.ServerCertFingerprint, ClientCertPEM: options.ClientCertPEM, ServerCRLPEM: options.ServerCRLPEM, ServerCACertPEM: options.ServerCACertPEM, SubscriptionVerifyMS: options.SubscriptionVerifyMS}
}

// runOPCUASubscription keeps one read-only monitored subscription alive and
// republishes every notification through the same conversion/quality rules as
// explicit polling. A change subscription only notifies on change, so the same
// session also performs a periodic read-only node verification: it proves a
// healthy constant value is still readable instead of letting sample silence
// expire it, and a failed verification ends the subscription so it is rebuilt
// against the server's current namespace table. Failures mark all points bad and
// retry with bounded backoff; the point scan interval is advisory because the
// server controls publishing.
func (m *Manager) runOPCUASubscription(ctx context.Context, c config, generation uint64) {
	sources := make([]opcdriver.Source, len(c.Points))
	for i := range c.Points {
		sources[i] = c.Points[i].OPCSource
	}
	driverOptions := opcOptions(c.Options)
	driverOptions.SubscriptionVerifyMS = int(subscriptionVerifyInterval(c.Options, c.Points) / time.Millisecond)
	onFailure := func(e error) {
		for _, p := range c.Points {
			m.publishOPCPoint(c.ID, generation, p.ID, modbus.Sample{}, "", e)
		}
	}
	onVerify := func(entry opcdriver.VerificationResult) {
		if entry.Index < 0 || entry.Index >= len(c.Points) {
			return
		}
		m.verifySubscriptionPoint(c.ID, generation, c.Points[entry.Index], entry)
	}
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := opcdriver.SubscribeWithEndpointEvidence(ctx, driverOptions, c.opcuaCreds, sources, func(entry opcdriver.SubscriptionSample) {
			if entry.Index < 0 || entry.Index >= len(c.Points) {
				return
			}
			p := c.Points[entry.Index]
			sample, quality, convertErr := opcSubscriptionSample(entry, p)
			m.publishOPCPoint(c.ID, generation, p.ID, sample, quality, convertErr)
		}, onVerify, func(e opcdriver.EndpointEvidence) { m.applyOPCUAEvidence(c.ID, generation, e) })
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = fmt.Errorf("OPC UA subscription closed")
		}
		onFailure(err)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

// opcSubscriptionSample converts one notification while preserving a non-good
// OPC UA status. A decodable value with Bad/Uncertain status is still delivered
// (so operators can see the value and its quality) but it is never upgraded to
// good and therefore never counts as a good history sample.
func opcSubscriptionSample(entry opcdriver.SubscriptionSample, p point) (modbus.Sample, string, error) {
	// Keep the driver status on the sample so publish can apply the same merge
	// rule as every other protocol path.
	sample := modbus.Sample{Value: entry.Sample.Value, Received: entry.Sample.Received, SourceTime: entry.Sample.SourceTime, RawQuality: entry.Sample.RawQuality, Quality: entry.Sample.Quality}
	quality := normalizeQuality(entry.Sample.Quality)
	if entry.Err != nil {
		if sample.RawQuality == "" {
			sample.RawQuality = "read_error"
		}
		return sample, qualityBad, entry.Err
	}
	if entry.Sample.ValueType != p.Type {
		return sample, qualityBad, fmt.Errorf("point type does not match OPC UA scalar")
	}
	converted, convertedQuality, err := convertSample(p, sample)
	if err != nil {
		return converted, qualityBad, err
	}
	// Worst-wins: a bad/uncertain source status is never promoted by a
	// successful conversion, and out-of-limits downgrades a good status.
	return converted, mergeQuality(quality, convertedQuality), nil
}

func (m *Manager) applyOPCUAEvidence(id string, generation uint64, evidence opcdriver.EndpointEvidence) {
	if evidence == opcdriver.EndpointUnobserved {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if worker, ok := m.workers[id]; !ok || worker.generation != generation {
		return
	}
	state, reason := "reconnecting", "opcua_transport_unavailable"
	if evidence == opcdriver.EndpointResponded {
		state, reason = "connected", "opcua_session_reply"
	}
	if m.connState[id] != state {
		m.connState[id] = state
		m.transition(id, state, reason)
	}
	if m.opcuaAlarmLink != nil {
		m.opcuaAlarmLink(id, m.nowUTC(), evidence == opcdriver.EndpointResponded)
	}
}

func (m *Manager) publishOPCPoint(id string, generation uint64, pointID string, sample modbus.Sample, quality string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.publishLocked(id, generation, pointID, "opcua", sample, quality, err, false, false)
}

func readOPC(ctx context.Context, options Options, creds *opcdriver.Credentials, p point, observe func(opcdriver.EndpointEvidence)) (modbus.Sample, error) {
	s, e := opcdriver.ReadWithEndpointEvidence(ctx, opcOptions(options), creds, p.OPCSource, observe)
	return polledOPCSample(s, e, p)
}

func (m *Manager) readOPCUADue(ctx context.Context, c config, generation uint64, due []point, session *opcdriver.PollSession, nextID string) string {
	// The source query orders points by ID and due is a subsequence of it.
	// If the continuation point is not due this time, start at its successor.
	pivot := sort.Search(len(due), func(i int) bool { return due[i].ID >= nextID })
	if pivot == len(due) {
		pivot = 0
	}
	sources := make([]opcdriver.Source, len(due))
	for i := range sources {
		sources[i] = due[(pivot+i)%len(due)].OPCSource
	}
	evidence := opcdriver.EndpointUnobserved
	next := session.ReadEachWithEndpointEvidence(ctx, sources, func(i int, result opcdriver.PollResult) {
		if ctx.Err() != nil {
			return
		}
		p := due[(pivot+i)%len(due)]
		sample, err := polledOPCSample(result.Sample, result.Err, p)
		quality := qualityGood
		if err == nil {
			sample, quality, err = convertSample(p, sample)
		}
		m.publishOPCPoint(c.ID, generation, p.ID, sample, quality, err)
	}, func(e opcdriver.EndpointEvidence) { evidence = e })
	if ctx.Err() == nil {
		m.applyOPCUAEvidence(c.ID, generation, evidence)
	}
	if next >= 0 {
		return due[(pivot+next)%len(due)].ID
	}
	if nextID != "" && due[pivot].ID != nextID {
		// A scan with only faster points must not erase the priority of a
		// slower point that has not become due since it missed its budget.
		return nextID
	}
	return ""
}

func polledOPCSample(s opcdriver.Sample, e error, p point) (modbus.Sample, error) {
	if e != nil {
		return modbus.Sample{Received: s.Received, SourceTime: s.SourceTime, RawQuality: s.RawQuality, Quality: s.Quality}, e
	}
	if s.ValueType != p.Type {
		return modbus.Sample{}, fmt.Errorf("point type does not match OPC UA scalar")
	}
	return modbus.Sample{Value: s.Value, Received: s.Received, SourceTime: s.SourceTime, RawQuality: s.RawQuality, Quality: s.Quality}, nil
}
func (m *Manager) publish(conn string, generation uint64, id, protocol string, s modbus.Sample, quality string, err error) {
	m.publishFlagged(conn, generation, id, protocol, s, quality, err, false)
}

// publishFlagged is publish with an explicit duplicate verdict. A duplicate
// MQTT delivery still refreshes the live cache (the connection is alive) but is
// never archived: replaying retained or retransmitted frames must not create
// extra history. The flag is not serialized.
func (m *Manager) publishFlagged(conn string, generation uint64, id, protocol string, s modbus.Sample, quality string, err error, duplicate bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// MQTT health is based on broker subscription state, not the payload.
	m.publishLocked(conn, generation, id, protocol, s, quality, err, duplicate, protocol != "mqtt")
}

// publishLocked is the shared live-cache and history write of every protocol
// path. linkHealth controls whether the outcome may change the connection state:
// a polled point read does, while a per-point read-only verification of a
// still-healthy subscription only proves that the link works.
func (m *Manager) publishLocked(conn string, generation uint64, id, protocol string, s modbus.Sample, quality string, err error, duplicate, linkHealth bool) {
	w, ok := m.workers[conn]
	if !ok || w.generation != generation {
		return
	}
	// One merge rule for every protocol: the driver status, conversion result
	// and limit verdict combine worst-wins. A failed read or conversion is always
	// bad, whatever the other inputs claim.
	merged := mergeQuality(s.Quality, quality)
	if err != nil {
		merged = qualityBad
	}
	v := Sample{PointID: id, Quality: merged, Source: protocol, ReceivedTime: m.nowUTC(), duplicate: duplicate}
	prev, hadPrev := m.latest[id]
	if hadPrev {
		v.LastGoodTime = prev.LastGoodTime
	}
	if err == nil {
		t := s.Received.UTC()
		if t.IsZero() {
			t = m.nowUTC()
		}
		v.ReceivedTime = t
		v.Value = s.Value
		v.RawQuality = s.RawQuality
		if !s.SourceTime.IsZero() {
			sourceTime := s.SourceTime.UTC()
			v.SourceTime = &sourceTime
		}
	} else {
		// Failed reads never retain a good value and never substitute zero.
		v.RawQuality = s.RawQuality
		if v.RawQuality == "" {
			v.RawQuality = "read_error"
		}
	}
	if v.SourceTime != nil {
		if anomalous, _ := anomalousTime(*v.SourceTime, v.ReceivedTime); anomalous {
			// An anomalous source time is a time verdict merging as uncertain: it
			// never masquerades as good, is counted, archived with receive time,
			// and never becomes the live value.
			m.diagAnomalousTime.Add(1)
			if v.Quality == qualityGood {
				v.Quality = qualityUncertain
				if v.RawQuality == "" {
					v.RawQuality = "source_time_anomalous"
				}
			}
			sanitizeSample(&v)
			if m.alarmObservation != nil {
				m.alarmObservation(v)
			}
			m.emitHistoryLocked(conn, id, w, v)
			return
		}
	}
	if v.Quality == qualityGood {
		t := v.ReceivedTime
		v.LastGoodTime = &t
	}
	// Only displayable qualities keep a current value; bad/unknown are cleared
	// here and in emitHistoryLocked so live, WS and history agree.
	sanitizeSample(&v)
	if m.applyLatestLocked(id, v) {
		// 只有真正替换 live 缓存才推进修订号：首次写入从 1 开始，之后每次
		// 替换取 prev.Revision+1。被 applyLatestLocked 拒绝的乱序样本走不到
		// 这里，因此不会产生修订号变化（实时推送也不会误报变化）。
		v.Revision = prev.Revision + 1
		m.latest[id] = v
		if m.alarmObservation != nil && (!duplicate || !hadPrev || v.Quality != prev.Quality) {
			m.alarmObservation(v)
		}
	}
	if linkHealth {
		if err == nil {
			if m.connState[conn] != "connected" {
				m.connState[conn] = "connected"
				m.transition(conn, "connected", "sample_ok")
			}
		} else if m.connState[conn] == "connected" {
			m.connState[conn] = "reconnecting"
			m.transition(conn, "reconnecting", "read_error")
		}
	}
	v.ConnectionState = m.connState[conn]
	m.emitHistoryLocked(conn, id, w, v)
}

// verifySubscriptionPoint records one periodic read-only verification of an OPC
// UA change-subscription point. A successful read proves the node is still
// readable, so it refreshes the internal freshness anchor without rewriting the
// cached sample's source or receive time (an unchanged value produces no sample
// at all). A read that carries new information - a changed value, a different
// quality, or the recovery after a bad/stale verdict - is published as a real
// snapshot read, so a reconnected subscription replaces the old snapshot.
func (m *Manager) verifySubscriptionPoint(conn string, generation uint64, p point, entry opcdriver.VerificationResult) {
	sample := modbus.Sample{Value: entry.Sample.Value, Received: entry.Sample.Received, SourceTime: entry.Sample.SourceTime, RawQuality: entry.Sample.RawQuality, Quality: entry.Sample.Quality}
	quality := normalizeQuality(entry.Sample.Quality)
	var err error
	switch {
	case entry.Err != nil:
		quality = qualityBad
		err = entry.Err
		if sample.RawQuality == "" {
			sample.RawQuality = "read_error"
		}
	case entry.Sample.ValueType != p.Type:
		quality = qualityBad
		err = fmt.Errorf("point type does not match OPC UA scalar")
		if sample.RawQuality == "" {
			sample.RawQuality = "value_type_mismatch"
		}
	default:
		sample, quality, err = convertSample(p, sample)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.workers[conn]
	if !ok || w.generation != generation {
		return
	}
	// The read round-trip succeeded, so the subscription pipeline is healthy for
	// this point even when the device status is not good. Refresh the internal
	// freshness anchor; this never touches the sample timestamps.
	m.subscriptionVerified[p.ID] = m.nowUTC()
	// A successful read is also first-hand evidence that the link works again.
	// "sample_ok" is the fixed connection-state vocabulary reason for a
	// successful point read, so a recovered worker does not stay "connecting".
	if m.connState[conn] != "connected" {
		m.connState[conn] = "connected"
		m.transition(conn, "connected", "sample_ok")
	}
	merged := mergeQuality(sample.Quality, quality)
	if err != nil {
		merged = qualityBad
	}
	displayValue := sample.Value
	if !qualityHoldsValue(merged) {
		displayValue = nil
	}
	if prev, ok := m.latest[p.ID]; ok {
		if normalizeQuality(prev.Quality) == normalizeQuality(merged) && valuesEqual(prev.Value, displayValue) {
			// The node was verified and the cached value/quality is unchanged: do
			// not fabricate a sample or duplicate a history event.
			return
		}
		received := sample.Received.UTC()
		if received.IsZero() {
			received = m.nowUTC()
		}
		candidate := Sample{PointID: p.ID, Quality: merged, ReceivedTime: received}
		if !sample.SourceTime.IsZero() {
			sourceTime := sample.SourceTime.UTC()
			candidate.SourceTime = &sourceTime
		}
		if !latestAccepts(prev, candidate) {
			// A newer real sample already won; never let a slower verification
			// read overwrite it.
			return
		}
	}
	m.publishLocked(conn, generation, p.ID, "opcua", sample, quality, err, false, false)
}

// valuesEqual compares two decoded scalar sample values. Decoded OPC UA scalars
// are comparable primitives; a strict type and value comparison is enough and
// nil equals only nil.
func valuesEqual(a, b any) bool { return reflect.DeepEqual(a, b) }

// orderingRebuildWindow bounds how long a live cache entry may keep blocking a
// late-arriving sample when the point disables the stale verdict (staleAfter<=0,
// e.g. MQTT silence detection off). Without a bound a device clock stepping
// backwards would reject every later sample forever and freeze the live value;
// one minute equals the default MQTT silence window so disabled points recover
// the same way default points do.
const orderingRebuildWindow = time.Minute

// applyLatestLocked decides whether a sample may replace the live cache entry.
// One ordering rule serves every protocol and every quality: the cache keeps the
// sample with the newest effective time. A newer verdict wins whatever its
// quality (a newer bad/uncertain replaces a good value), and a late older sample
// never overwrites a fresher cache, whether it is good or bad.
//
// The rule has one exception: once the cached entry has outlived its stale
// window it no longer represents a current value, so a late sample may rebuild
// it. Without that escape a device clock stepping backwards would reject every
// later sample and freeze the point forever; with it the freeze is bounded by
// the stale window (orderingRebuildWindow when the point disables stale).
//
// Out-of-order samples still reach history; only the live cache rejects them.
func (m *Manager) applyLatestLocked(id string, v Sample) bool {
	prev, ok := m.latest[id]
	if !ok {
		return true
	}
	if latestAccepts(prev, v) {
		return true
	}
	// Every arrival older than the live value is an observed ordering
	// violation, including the one an expired cache lets rebuild it.
	m.diagOutOfOrder.Add(1)
	return m.rebuildsExpiredLocked(id, prev, m.nowUTC())
}

// rebuildsExpiredLocked reports whether the cached sample has outlived its stale
// window, so a late sample may rebuild it. The quality-stale verdict counts
// because the stale rule already expired that entry: its receive time was
// rewritten to the expiry instant, but its value is gone. A point that disables
// the stale verdict (threshold<=0) falls back to orderingRebuildWindow so a
// device clock rollback cannot freeze the live value permanently.
func (m *Manager) rebuildsExpiredLocked(id string, prev Sample, now time.Time) bool {
	if normalizeQuality(prev.Quality) == qualityStale {
		return true
	}
	window := m.staleAfter[id]
	if window <= 0 {
		window = orderingRebuildWindow
	}
	return now.Sub(prev.ReceivedTime) > window
}

// latestAccepts implements the single ordering rule of the live cache: the
// arriving sample must be newer than the cached one, or equal with a not-earlier
// receive time (a retransmission with the same timestamp still refreshes the
// cache). Quality never bypasses this ordering, so a failed read is ordered by
// its receive time instead of unconditionally replacing a good value.
//
// Both samples are compared inside one clock domain. When both carry a device
// source time, the device clock orders them; otherwise the local receive clock -
// the only time both samples share - is used, so a sample without a source time
// falls back to receive order instead of mixing the two clocks.
func latestAccepts(prev, next Sample) bool {
	pt, nt := effectiveTime(prev), effectiveTime(next)
	if hasSourceTime(prev) != hasSourceTime(next) {
		pt, nt = prev.ReceivedTime, next.ReceivedTime
	}
	if nt.After(pt) {
		return true
	}
	if nt.Equal(pt) {
		return !next.ReceivedTime.Before(prev.ReceivedTime)
	}
	return false
}

// effectiveTime is the sample's effective time: the device source time when the
// driver supplied one, else the local receive time.
func effectiveTime(s Sample) time.Time {
	if t, ok := sourceTime(s); ok {
		return t
	}
	return s.ReceivedTime
}

// sourceTime returns the usable device source time of a sample. A nil or zero
// source time means the driver supplied none, so ordering falls back to receive
// time for that sample.
func sourceTime(s Sample) (time.Time, bool) {
	if s.SourceTime == nil || s.SourceTime.IsZero() {
		return time.Time{}, false
	}
	return s.SourceTime.UTC(), true
}

func hasSourceTime(s Sample) bool {
	_, ok := sourceTime(s)
	return ok
}

func (m *Manager) emitHistoryLocked(conn, id string, w worker, v Sample) {
	if m.history == nil || w.historyModes[id] == "off" || w.historyModes[id] == "" {
		return
	}
	if v.duplicate {
		return
	}
	// The same value/quality invariant as the live cache: a non-displayable
	// quality never archives a value, even when a caller constructed the sample
	// directly (configuration change, shutdown, stale transition).
	sanitizeSample(&v)
	w.sequence[id]++
	sample := historian.Sample{PointID: id, Type: w.historyTypes[id], Value: v.Value, Quality: v.Quality, RawQuality: v.RawQuality, TimeMS: v.ReceivedTime.UnixMilli(), ReceivedMS: v.ReceivedTime.UnixMilli()}
	if v.SourceTime != nil {
		sourceTime := v.SourceTime.UTC()
		usable := true
		if anomalous, _ := anomalousTime(sourceTime, v.ReceivedTime); anomalous {
			// Anomalous source times fall back to receive time so a wrong
			// device clock cannot poison the time index.
			usable = false
		}
		if usable {
			sample.SourceMS = sourceTime.UnixMilli()
			sample.SourceKind = 1
			if qualityHoldsValue(v.Quality) {
				sample.TimeMS = sample.SourceMS
			}
		}
	}
	m.history.Publish(historian.Event{ConnectionID: conn, Generation: w.generation, Sequence: w.sequence[id], Sample: sample})
}
func (m *Manager) staleLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			m.mu.Lock()
			now := m.nowUTC()
			// Expire every quality that can still be displayed as the current
			// value (good/uncertain and any other non-bad class), not just good.
			for id, cached := range m.latest {
				m.expireLatestLocked(id, cached, now)
			}
			m.mu.Unlock()
		}
	}
}

// Latest returns unknown for points which have not produced a sample.
func (m *Manager) Latest(ids []string) []Sample {
	return m.LatestInto(ids, make([]Sample, 0, len(ids)))
}

// LatestInto replaces dst with the latest samples in ids order. The caller may
// reuse its buffer after consuming the result; the manager never retains it.
func (m *Manager) LatestInto(ids []string, dst []Sample) []Sample {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.nowUTC()
	if len(dst) > len(ids) {
		clear(dst[len(ids):])
	}
	out := dst[:0]
	for _, id := range ids {
		if cached, ok := m.latest[id]; ok {
			// A read must not report a silently quiet good/uncertain sample as
			// current: expire with the same rule as the background loop, update
			// the cache and record the quality change for history once.
			v, _ := m.expireLatestLocked(id, cached, now)
			// Report the connection's current state, not the state captured
			// when the value was read: a link that dropped afterwards must not
			// make the cached value look live.
			if state, ok := m.connState[m.pointConnection[id]]; ok {
				v.ConnectionState = state
			}
			sanitizeSample(&v)
			out = append(out, v)
		} else {
			out = append(out, Sample{PointID: id, Quality: qualityUnknown})
		}
	}
	return out
}

// Close prevents new workers and waits for bounded in-flight requests.
func (m *Manager) Close() {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		close(m.stop)
		for id, w := range m.workers {
			w.cancel()
			m.transition(id, "disconnected", "server_shutdown")
			delete(m.connState, id)
			for _, p := range w.points {
				if previous, ok := m.latest[p.ID]; ok && previous.Quality != qualityBad {
					v := Sample{PointID: p.ID, Quality: qualityBad, Source: "system", RawQuality: "server_shutdown", ReceivedTime: m.nowUTC()}
					m.emitHistoryLocked(id, p.ID, w, v)
				}
			}
		}
		m.workers = map[string]worker{}
		m.latest = map[string]Sample{}
		m.pointConnection = map[string]string{}
		m.staleAfter = map[string]time.Duration{}
		m.subscriptionVerified = map[string]time.Time{}
	}
	m.mu.Unlock()
	m.wg.Wait()
}
