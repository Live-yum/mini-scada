package historian

import (
	"context"
	"database/sql"
	"math"
	"testing"

	_ "modernc.org/sqlite"
)

func TestInt64DeadbandExact(t *testing.T) {
	cases := []struct {
		name      string
		a, b      string
		threshold float64
		want      bool
	}{
		{"diff below threshold", "9007199254740992", "9007199254741001", 10, false},
		{"diff equals threshold", "9007199254740992", "9007199254741002", 10, true},
		{"diff above threshold", "9007199254740992", "9007199254741003", 10, true},
		{"equal values zero deadband", "9007199254740992", "9007199254740992", 0, false},
		{"different values zero deadband", "9007199254740992", "9007199254740993", 0, true},
		{"equal values unit deadband", "9007199254740992", "9007199254740992", 1, false},
		{"diff one equals unit deadband", "9007199254740992", "9007199254740993", 1, true},
		{"negative equals threshold", "-9007199254740992", "-9007199254741002", 10, true},
		{"negative below threshold", "-9007199254740992", "-9007199254741001", 10, false},
		{"negative to positive equals threshold", "-5", "5", 10, true},
		{"negative to positive below threshold", "-5", "5", 10.001, false},
		{"beyond 2^53 equals threshold", "9007199254740992", "9007199254740993", 1, true},
		{"beyond 2^53 exact equal", "9007199254740993", "9007199254740993", 0, false},
		{"span past MaxInt64", "-9223372036854775808", "9223372036854775807", 1e18, true},
	}
	for _, tc := range cases {
		if got := changed(tc.a, tc.b, "int64", tc.threshold); got != tc.want {
			t.Errorf("%s: %s → %s threshold %v: got %v want %v", tc.name, tc.a, tc.b, tc.threshold, got, tc.want)
		}
	}
}

func TestFloatDeadbandThresholdBoundary(t *testing.T) {
	cases := []struct {
		name      string
		a, b      any
		threshold float64
		want      bool
	}{
		{"below threshold", 100.0, 100.5, 1, false},
		{"equals threshold", 100.0, 101.0, 1, true},
		{"above threshold", 100.0, 101.5, 1, true},
		{"equal values zero deadband", 100.0, 100.0, 0, false},
		{"different values zero deadband", 100.0, 100.5, 0, true},
		{"negative equals threshold", -10.0, -12.0, 2, true},
		{"negative below threshold", -10.0, -11.5, 2, false},
		{"cross zero equals threshold", -5.0, 5.0, 10, true},
		{"cross zero below threshold", -5.0, 4.9, 10, false},
		{"float32 equals threshold", float32(1), float32(3), 2, true},
		{"float32 below threshold", float32(1), float32(2.5), 2, false},
		{"int32 equals threshold", int32(50), int32(60), 10, true},
		{"int32 below threshold", int32(50), int32(59), 10, false},
		{"mixed equal values zero deadband", float64(7), int32(7), 0, false},
	}
	for _, tc := range cases {
		if got := changed(tc.a, tc.b, "float64", tc.threshold); got != tc.want {
			t.Errorf("%s: %v → %v threshold %v: got %v want %v", tc.name, tc.a, tc.b, tc.threshold, got, tc.want)
		}
	}
}

func TestNonNumericChangeIgnoresDeadband(t *testing.T) {
	if !changed("100", "101", "text", 10) {
		t.Fatal("text changes must not use numeric deadband")
	}
	if changed("same", "same", "text", 0) {
		t.Fatal("identical text must not count as change")
	}
	if !changed(true, false, "bool", 100) {
		t.Fatal("bool changes must not use numeric deadband")
	}
	if changed(true, true, "bool", 0) {
		t.Fatal("identical bool must not count as change")
	}
	if !changed("1", 1.0, "text", 0) {
		t.Fatal("non-matching representations must count as change")
	}
}

func newSamplerDB(t *testing.T) *sql.DB {
	t.Helper()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER); CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`)
	if e != nil {
		t.Fatal(e)
	}
	return db
}

func outboxCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	var count int
	if e := db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&count); e != nil {
		t.Fatal(e)
	}
	return count
}

func TestInt64DeadbandPersistsOnlyQualifiedChanges(t *testing.T) {
	db := newSamplerDB(t)
	s := Sampler{Queue: Queue{DB: db, MaxRows: 10, MaxBytes: 100000}}
	p := Policy{Mode: "change", IntervalMS: 1000, Deadband: 10}
	sample := Sample{PointID: "0123456789abcdef0123456789abcdef", Type: "int64", TimeMS: 1, ReceivedMS: 1, Value: "9007199254740992", Quality: "good"}
	for i, v := range []struct {
		value string
		want  bool
	}{
		{"9007199254740992", true},  // first sample always archives
		{"9007199254741001", false}, // diff 9 < deadband 10
		{"9007199254741002", true},  // diff 10 == deadband 10
		{"9007199254741011", false}, // diff 9 from last archived
		{"9007199254741013", true},  // diff 11 from last archived
	} {
		sample.Value = v.value
		sample.TimeMS = int64(i + 1)
		sample.ReceivedMS = int64(i + 1)
		ok, e := s.Accept(context.Background(), sample, p)
		if e != nil || ok != v.want {
			t.Fatalf("%s: %v %v want %v", v.value, ok, e, v.want)
		}
	}
	if count := outboxCount(t, db); count != 3 {
		t.Fatalf("count %d want 3", count)
	}
	p.Deadband = math.Inf(1)
	if _, e := s.Accept(context.Background(), sample, p); e == nil {
		t.Fatal("infinite deadband accepted")
	}
}

func TestFloatDeadbandPersistsThresholdEqual(t *testing.T) {
	db := newSamplerDB(t)
	s := Sampler{Queue: Queue{DB: db, MaxRows: 10, MaxBytes: 100000}}
	p := Policy{Mode: "change", IntervalMS: 1000, Deadband: 2.5}
	sample := Sample{PointID: "0123456789abcdef0123456789abcdef", Type: "float64", TimeMS: 1, ReceivedMS: 1, Value: 10.0, Quality: "good"}
	for i, v := range []struct {
		value float64
		want  bool
	}{
		{10.0, true},  // first sample
		{11.0, false}, // diff 1 < 2.5
		{12.5, true},  // diff 2.5 == deadband
		{14.9, false}, // diff 2.4 < 2.5
		{15.0, true},  // diff 2.5 == deadband
	} {
		sample.Value = v.value
		sample.TimeMS = int64(i + 1)
		sample.ReceivedMS = int64(i + 1)
		ok, e := s.Accept(context.Background(), sample, p)
		if e != nil || ok != v.want {
			t.Fatalf("%v: %v %v want %v", v.value, ok, e, v.want)
		}
	}
	if count := outboxCount(t, db); count != 3 {
		t.Fatalf("count %d want 3", count)
	}
}

func TestZeroDeadbandArchivesAnyDifference(t *testing.T) {
	db := newSamplerDB(t)
	s := Sampler{Queue: Queue{DB: db, MaxRows: 10, MaxBytes: 100000}}
	p := Policy{Mode: "change", IntervalMS: 1000, Deadband: 0}
	sample := Sample{PointID: "0123456789abcdef0123456789abcdef", Type: "float64", TimeMS: 1, ReceivedMS: 1, Value: 1.0, Quality: "good"}
	for i, v := range []struct {
		value float64
		want  bool
	}{
		{1.0, true},  // first sample
		{1.0, false}, // identical value must not archive
		{1.5, true},  // any difference archives at deadband 0
		{1.5, false}, // identical again
	} {
		sample.Value = v.value
		sample.TimeMS = int64(i + 1)
		sample.ReceivedMS = int64(i + 1)
		ok, e := s.Accept(context.Background(), sample, p)
		if e != nil || ok != v.want {
			t.Fatalf("%v: %v %v want %v", v.value, ok, e, v.want)
		}
	}
	if count := outboxCount(t, db); count != 2 {
		t.Fatalf("count %d want 2", count)
	}
}

func TestQualityChangeBypassesDeadband(t *testing.T) {
	db := newSamplerDB(t)
	s := Sampler{Queue: Queue{DB: db, MaxRows: 10, MaxBytes: 100000}}
	p := Policy{Mode: "change", IntervalMS: 1000, Deadband: 100}
	sample := Sample{PointID: "0123456789abcdef0123456789abcdef", Type: "float64", TimeMS: 1, ReceivedMS: 1, Value: 50.0, Quality: "good"}
	if ok, e := s.Accept(context.Background(), sample, p); e != nil || !ok {
		t.Fatalf("first: %v %v", ok, e)
	}
	// Same value, quality change: must archive despite deadband.
	sample.Quality = "uncertain"
	sample.TimeMS, sample.ReceivedMS = 2, 2
	if ok, e := s.Accept(context.Background(), sample, p); e != nil || !ok {
		t.Fatalf("quality change: %v %v", ok, e)
	}
	// Same value and quality: must not archive.
	sample.TimeMS, sample.ReceivedMS = 3, 3
	if ok, e := s.Accept(context.Background(), sample, p); e != nil || ok {
		t.Fatalf("steady: %v %v", ok, e)
	}
	// Value change below deadband with a quality change: must archive.
	sample.Value = 50.5
	sample.Quality = "good"
	sample.TimeMS, sample.ReceivedMS = 4, 4
	if ok, e := s.Accept(context.Background(), sample, p); e != nil || !ok {
		t.Fatalf("quality plus small change: %v %v", ok, e)
	}
	if count := outboxCount(t, db); count != 3 {
		t.Fatalf("count %d want 3", count)
	}
}
