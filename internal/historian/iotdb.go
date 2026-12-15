package historian

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/apache/iotdb-client-go/v2/client"
)

var pointID = regexp.MustCompile(`^[0-9a-f]{32}$`)

var errStoreRetired = errors.New("history store retired")

// storeLifecycle makes a store safe to retire while requests are in flight.
// Operations hold a reference for their whole duration; Close refuses new
// operations, waits for in-flight ones to drain, releases the pool exactly once
// and only then lets Close return. A caller that resolved the store just before
// a hot swap therefore either completes its operation or gets errStoreRetired,
// never a touch of a closed pool.
type storeLifecycle struct {
	mu      sync.Mutex
	active  int
	closing bool
	finish  chan struct{} // closed when closing and no operations remain
	closed  chan struct{} // closed after the pool was released
	once    sync.Once
}

func (l *storeLifecycle) initLocked() {
	if l.finish == nil {
		l.finish = make(chan struct{})
	}
	if l.closed == nil {
		l.closed = make(chan struct{})
	}
}

func (l *storeLifecycle) begin() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.initLocked()
	if l.closing {
		return errStoreRetired
	}
	l.active++
	return nil
}

func (l *storeLifecycle) end() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.active--
	if l.active == 0 && l.closing {
		select {
		case <-l.finish:
		default:
			close(l.finish)
		}
	}
}

type IoTDB struct {
	pool             *client.SessionPool
	host, port, user string
	lifecycle        storeLifecycle
	schemas          schemaMemo
	schemaChecks     atomic.Uint64
	schemaCreates    atomic.Uint64
	schemaReused     atomic.Uint64
	tabletAttempts   atomic.Uint64
	// releasePool is the seam that physically releases the session pool. It is
	// the real pool in production and an injectable hook in tests so the
	// exactly-once release contract of CloseContext can be asserted without a
	// live IoTDB server.
	releasePool func()
}

// Endpoint returns the configured address/username without exposing the secret.
func (d *IoTDB) Endpoint() (string, string, string) {
	if d == nil {
		return "", "", ""
	}
	return d.host, d.port, d.user
}

type Config struct {
	Host, Port, Username, Password string
	PoolSize, TimeoutMS            int
}

func NewIoTDB(c Config) (*IoTDB, error) {
	if c.Host == "" || c.Port == "" || c.Username == "" || c.Password == "" {
		return nil, errors.New("IoTDB credentials and address required")
	}
	if c.PoolSize < 1 || c.PoolSize > 32 || c.TimeoutMS < 1 || c.TimeoutMS > 30000 {
		return nil, errors.New("invalid IoTDB pool configuration")
	}
	p := client.NewSessionPool(&client.PoolConfig{Host: c.Host, Port: c.Port, UserName: c.Username, Password: c.Password, TimeZone: "UTC"}, c.PoolSize, c.TimeoutMS, c.TimeoutMS, false)
	d := &IoTDB{pool: &p, host: c.Host, port: c.Port, user: c.Username}
	d.releasePool = func() { p.Close() }
	return d, nil
}

// defaultCloseGrace bounds Close when its caller supplies no deadline of its
// own. A hung IoTDB must not hang a settings change or process shutdown.
const defaultCloseGrace = 5 * time.Second

// errCloseTimeout is the fixed, non-leaking error CloseContext returns when the
// in-flight operations did not drain before the caller's deadline. It never
// carries an endpoint, credential or SDK error text.
var errCloseTimeout = errors.New("history store close timed out")

// Close retires the store with the default grace. It is kept for callers that
// have no useful deadline (startup rollback, shutdown); CloseContext is the
// bounded variant used by hot swaps. Close never blocks longer than the grace:
// on timeout it force-releases the pool exactly once and returns.
func (d *IoTDB) Close() {
	if d == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultCloseGrace)
	defer cancel()
	_ = d.CloseContext(ctx)
}

// CloseContext retires the store with a bounded drain. It rejects new
// operations, waits for the operations that already started until ctx expires,
// releases the session pool exactly once and only then returns. When the
// deadline is reached while operations are still in flight it force-releases
// the pool (the caller chose a bounded shutdown over waiting forever), logs a
// warning and returns the fixed errCloseTimeout so a hot swap can record the
// degradation and keep serving instead of hanging. A hot swap calls it only
// after its write barrier drained, so a retired pool cannot normally be
// released under an in-flight write or query; the forced release covers the
// IoTDB-side hang that the barrier cannot see.
func (d *IoTDB) CloseContext(ctx context.Context) error {
	if d == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	l := &d.lifecycle
	l.mu.Lock()
	l.initLocked()
	if !l.closing {
		l.closing = true
		if l.active == 0 {
			close(l.finish)
		}
	}
	finish, closed := l.finish, l.closed
	l.mu.Unlock()

	drained := true
	select {
	case <-finish:
	default:
		select {
		case <-finish:
		case <-ctx.Done():
			// Prefer a drain that completed exactly at the deadline so a healthy
			// store is not reported as timed out.
			select {
			case <-finish:
			default:
				drained = false
			}
		}
	}

	l.once.Do(func() {
		if !drained {
			slog.Warn("history store close grace elapsed; force-releasing session pool")
		}
		if d.releasePool != nil {
			d.releasePool()
		} else if d.pool != nil {
			d.pool.Close()
		}
		close(closed)
	})
	<-closed
	if !drained {
		return errCloseTimeout
	}
	return nil
}

// beginOp/endOp bracket one pool operation so Close can drain it safely. A
// retired store returns errStoreRetired instead of touching a closed pool.
func (d *IoTDB) beginOp() error { return d.lifecycle.begin() }
func (d *IoTDB) endOp()         { d.lifecycle.end() }
func path(id string) (string, error) {
	if !pointID.MatchString(id) {
		return "", errors.New("invalid point ID")
	}
	return "root.miniscada.p_" + id, nil
}
func dataType(t string) (client.TSDataType, error) {
	switch t {
	case "bool":
		return client.BOOLEAN, nil
	case "int32":
		return client.INT32, nil
	case "int64":
		return client.INT64, nil
	case "float32":
		return client.FLOAT, nil
	case "float64":
		return client.DOUBLE, nil
	case "text":
		return client.TEXT, nil
	}
	return 0, errors.New("unsupported point type")
}
func typed(v any, t string) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch t {
	case "bool":
		if x, ok := v.(bool); ok {
			return x, nil
		}
	case "text":
		if x, ok := v.(string); ok {
			return x, nil
		}
	case "int64":
		if x, ok := v.(string); ok {
			return strconv.ParseInt(x, 10, 64)
		}
	case "int32":
		var f float64
		switch x := v.(type) {
		case float64:
			f = x
		case int32:
			return x, nil
		case json.Number:
			n, e := x.Int64()
			if e == nil && n >= math.MinInt32 && n <= math.MaxInt32 {
				return int32(n), nil
			}
			return nil, errors.New("invalid int32")
		default:
			return nil, errors.New("invalid int32")
		}
		if f >= math.MinInt32 && f <= math.MaxInt32 && math.Trunc(f) == f {
			return int32(f), nil
		}
	case "float32", "float64":
		var f float64
		switch x := v.(type) {
		case float64:
			f = x
		case float32:
			f = float64(x)
		default:
			return nil, errors.New("invalid float")
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, errors.New("non-finite float")
		}
		if t == "float32" {
			if math.Abs(f) > math.MaxFloat32 {
				return nil, errors.New("float overflow")
			}
			return float32(f), nil
		}
		return f, nil
	}
	return nil, errors.New("value does not match point type")
}
func quality(q string) (int32, error) {
	switch q {
	case "unknown":
		return 0, nil
	case "good":
		return 1, nil
	case "uncertain":
		return 2, nil
	case "bad":
		return 3, nil
	case "stale":
		return 4, nil
	}
	return 0, errors.New("invalid quality")
}

// IoTDBWriteStats contains local counters, not acknowledgements. A confirmed
// output record is still governed by the existing SQLite outbox contract.
type IoTDBWriteStats struct {
	SchemaQueryAttempts  uint64
	SchemaCreateAttempts uint64
	SchemaReused         uint64
	TabletAttempts       uint64
}

func (d *IoTDB) WriteStats() IoTDBWriteStats {
	if d == nil {
		return IoTDBWriteStats{}
	}
	return IoTDBWriteStats{SchemaQueryAttempts: d.schemaChecks.Load(), SchemaCreateAttempts: d.schemaCreates.Load(), SchemaReused: d.schemaReused.Load(), TabletAttempts: d.tabletAttempts.Load()}
}

func (d *IoTDB) ensure(ctx context.Context, session *client.Session, key schemaMemoKey, t client.TSDataType) error {
	reused, err := d.schemas.confirm(ctx, key, func() error {
		d.schemaChecks.Add(1)
		return d.confirmRemoteSchema(session, key.path, t)
	})
	if reused {
		d.schemaReused.Add(1)
	}
	return err
}

func (d *IoTDB) confirmRemoteSchema(session *client.Session, p string, t client.TSDataType) error {
	timeout := int64(5000)
	ds, e := session.ExecuteQueryStatement("SHOW TIMESERIES "+p+".v", &timeout)
	if e != nil {
		return e
	}
	exists, e := ds.Next()
	closeErr := ds.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if exists {
		return nil
	}
	names := []string{"v", "q", "raw_q", "received_ms", "source_kind", "source_ms"}
	types := []client.TSDataType{t, client.INT32, client.TEXT, client.INT64, client.INT32, client.INT64}
	enc := make([]client.TSEncoding, len(names))
	comp := make([]client.TSCompressionType, len(names))
	for i := range names {
		enc[i] = client.PLAIN
		comp[i] = client.SNAPPY
	}
	d.schemaCreates.Add(1)
	return session.CreateAlignedTimeseries(p, names, types, enc, comp, nil)
}

// validateWriteSample checks only properties intrinsic to a record. A schema
// mismatch reported by the remote server is not evidence of record corruption.
func validateWriteSample(s Sample) error {
	if _, err := path(s.PointID); err != nil {
		return err
	}
	if _, err := dataType(s.Type); err != nil {
		return err
	}
	if _, err := quality(s.Quality); err != nil {
		return err
	}
	_, err := typed(s.Value, s.Type)
	return err
}

// groupWriteRecords 把一批记录按“测点 → 毫秒”分组，并完成写入前的全部校验。
//
// 同一测点同一毫秒只保留最后一条记录：真实 IoTDB 的同一时间戳也只会保留最后
// 写入值，分组阶段提前按相同语义收敛，保证 tablet 行数与写入意图一致。
// collapsed 返回因同毫秒覆盖而丢弃的记录数，用于测试与后续观测。
func groupWriteRecords(records []Record) (map[string]map[int64]Sample, map[string]string, int, error) {
	groups := map[string]map[int64]Sample{}
	types := map[string]string{}
	collapsed := 0
	// Report all definitely invalid rows together, before any remote write.
	// Otherwise an invalid row's type could be mistaken for a cross-row conflict.
	var rejected map[int64]error
	typeConflict := false
	for _, r := range records {
		s := r.Sample
		if err := validateWriteSample(s); err != nil {
			if rejected == nil {
				rejected = make(map[int64]error)
			}
			rejected[r.ID] = err
			continue
		}
		if previous, ok := types[s.PointID]; ok && previous != s.Type {
			typeConflict = true
			continue
		}
		types[s.PointID] = s.Type
		if groups[s.PointID] == nil {
			groups[s.PointID] = map[int64]Sample{}
		}
		if _, exists := groups[s.PointID][s.TimeMS]; exists {
			collapsed++
		}
		groups[s.PointID][s.TimeMS] = s
	}
	if len(rejected) != 0 {
		return nil, nil, 0, &invalidWriteRecords{reasons: rejected}
	}
	if typeConflict {
		// Neither row is inherently invalid. Do not guess which type owns
		// the point, or quarantine records on an ambiguous error.
		return nil, nil, 0, errors.New("point type changed in batch")
	}
	return groups, types, collapsed, nil
}

// Write preserves the last record for each point/millisecond. It returns an
// error on any unconfirmed group so the entire SQLite batch is retried.
func (d *IoTDB) Write(ctx context.Context, records []Record) error {
	if err := d.beginOp(); err != nil {
		return err
	}
	defer d.endOp()
	if err := ctx.Err(); err != nil {
		return err
	}
	groups, types, _, e := groupWriteRecords(records)
	if e != nil {
		return e
	}
	session, e := d.pool.GetSession()
	if e != nil {
		return e
	}
	defer d.pool.PutBack(session)
	for id, group := range groups {
		if e = ctx.Err(); e != nil {
			return e
		}
		p, _ := path(id)
		typ, _ := dataType(types[id])
		key := schemaMemoKey{path: p, kind: int(typ)}
		if e = d.ensure(ctx, &session, key, typ); e != nil {
			return e
		}
		keys := make([]int64, 0, len(group))
		for k := range group {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
		schemas := []*client.MeasurementSchema{{Measurement: "v", DataType: typ}, {Measurement: "q", DataType: client.INT32}, {Measurement: "raw_q", DataType: client.TEXT}, {Measurement: "received_ms", DataType: client.INT64}, {Measurement: "source_kind", DataType: client.INT32}, {Measurement: "source_ms", DataType: client.INT64}}
		tablet, err := client.NewTablet(p, schemas, len(keys))
		if err != nil {
			return err
		}
		for i, k := range keys {
			s := group[k]
			v, _ := typed(s.Value, s.Type)
			q, _ := quality(s.Quality)
			src := s.SourceMS
			if src == 0 {
				src = s.TimeMS
			}
			tablet.SetTimestamp(k, i)
			for col, val := range []any{v, q, s.RawQuality, s.ReceivedMS, s.SourceKind, src} {
				if err = tablet.SetValueAt(val, col, i); err != nil {
					return err
				}
			}
			tablet.RowSize++
		}
		d.tabletAttempts.Add(1)
		if err = session.InsertAlignedTablet(tablet, true); err != nil {
			d.schemas.invalidate(key)
			return fmt.Errorf("insert point %s: %w", id, err)
		}
	}
	return ctx.Err()
}

// Query returns at most limit samples in [start,end), plus a truncation flag.
func (d *IoTDB) Query(ctx context.Context, id, typ string, start, end int64, limit int) ([]Sample, bool, error) {
	if err := d.beginOp(); err != nil {
		return nil, false, err
	}
	defer d.endOp()
	p, e := path(id)
	if e != nil {
		return nil, false, e
	}
	if _, e = dataType(typ); e != nil {
		return nil, false, e
	}
	if start >= end || limit < 1 || limit > 10000 {
		return nil, false, errors.New("invalid query range or limit")
	}
	if e = ctx.Err(); e != nil {
		return nil, false, e
	}
	session, e := d.pool.GetSession()
	if e != nil {
		return nil, false, e
	}
	defer d.pool.PutBack(session)
	// v2.0.8 does not refresh MoreData after FetchResultsV2 (upstream #171).
	// Request the complete bounded result, including its truncation sentinel,
	// in the first fetch. Never treat a failed fetch as a successful EOF.
	// The checked-out session is exclusive; restore its default before return.
	if limit+1 > client.DefaultFetchSize {
		session.SetFetchSize(int32(limit + 1)) // validated above: at most 10,001
		defer session.SetFetchSize(client.DefaultFetchSize)
	}
	timeout := int64(5000)
	sql := fmt.Sprintf("SELECT v,q,raw_q,received_ms,source_kind,source_ms FROM %s WHERE time >= %d AND time < %d LIMIT %d", p, start, end, limit+1)
	ds, e := session.ExecuteQueryStatement(sql, &timeout)
	if e != nil {
		return nil, false, e
	}
	defer ds.Close()
	out := make([]Sample, 0)
	for {
		more, err := ds.Next()
		if err != nil {
			return nil, false, err
		}
		if !more {
			break
		}
		if len(out) == limit {
			return out, true, nil
		}
		if err = ctx.Err(); err != nil {
			return nil, false, err
		}
		sample, err := decodeStoredSample(ds, id, typ)
		if err != nil {
			return nil, false, err
		}
		out = append(out, sample)
	}
	return out, false, nil
}

// storedQualityNames maps the persisted q column onto the platform vocabulary.
var storedQualityNames = []string{"unknown", "good", "uncertain", "bad", "stale"}

// storedRow is the subset of one IoTDB result row needed to decode a sample. It
// is an interface so the quality/value decoding can be unit-tested without a
// running IoTDB server.
type storedRow interface {
	GetCurrentRowTime() time.Time
	GetIntByIndex(int32) (int32, error)
	IsNullByIndex(int32) (bool, error)
	GetObjectByIndex(int32) (any, error)
	GetStringByIndex(int32) (string, error)
	GetLongByIndex(int32) (int64, error)
}

// decodeStoredSample decodes one stored row. A value is decoded for good and
// uncertain quality only, and only when the stored value is non-null: the live
// path lets uncertain samples carry the last reading, so history must expose it
// too. bad/stale/unknown keep a nil value even if a legacy row still stores one,
// so a cleared reading can never be shown as data. int64 is stored natively but
// the API contract exposes it as a decimal string.
func decodeStoredSample(row storedRow, id, typ string) (Sample, error) {
	s := Sample{PointID: id, Type: typ, TimeMS: row.GetCurrentRowTime().UnixMilli()}
	q, err := row.GetIntByIndex(3)
	if err != nil || q < 0 || q > 4 {
		return Sample{}, errors.New("invalid stored quality")
	}
	s.Quality = storedQualityNames[q]
	null, err := row.IsNullByIndex(2)
	if err != nil {
		return Sample{}, err
	}
	if !null && (s.Quality == "good" || s.Quality == "uncertain") {
		v, err := row.GetObjectByIndex(2)
		if err != nil {
			return Sample{}, err
		}
		if typ == "int64" {
			intValue, ok := v.(int64)
			if !ok {
				return Sample{}, errors.New("stored point type mismatch")
			}
			v = strconv.FormatInt(intValue, 10)
		}
		s.Value = v
	}
	if s.RawQuality, err = row.GetStringByIndex(4); err != nil {
		return Sample{}, err
	}
	if s.ReceivedMS, err = row.GetLongByIndex(5); err != nil {
		return Sample{}, err
	}
	if s.SourceKind, err = row.GetIntByIndex(6); err != nil {
		return Sample{}, err
	}
	if s.SourceMS, err = row.GetLongByIndex(7); err != nil {
		return Sample{}, err
	}
	return s, nil
}
