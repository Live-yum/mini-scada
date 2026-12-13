package connectionlog

import (
	"context"
	"database/sql"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// connA and connB are the 32-character hex connection IDs seeded by testDB.
const (
	connA = "0123456789abcdef0123456789abcdef"
	connB = "ffffffffffffffffffffffffffffffff"
)

// testDB opens a private in-memory database migrated with the real schema and
// seeds the two connections referenced by the event rows.
func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	ddl, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(ddl), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for i, id := range []string{connA, connB} {
		if _, err = db.Exec("INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?,'simulator','{}',0,0)", id, "demo-"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func insertEvent(t *testing.T, db *sql.DB, id, timeMs int64, connectionID, state, reason string) {
	t.Helper()
	if _, err := db.Exec("INSERT INTO connection_events(id,connection_id,time_ms,state,reason) VALUES(?,?,?,?,?)", id, connectionID, timeMs, state, reason); err != nil {
		t.Fatal(err)
	}
}

func eventIDs(items []Item) string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return strings.Join(ids, ",")
}

func TestSanitize(t *testing.T) {
	for _, state := range []string{"disabled", "disconnected", "connecting", "connected", "reconnecting", "error"} {
		if got, _ := Sanitize(state, "sample_ok"); got != state {
			t.Fatalf("known state %q became %q", state, got)
		}
	}
	for _, reason := range []string{"worker_started", "sample_ok", "read_error", "configuration_changed", "server_shutdown", "sync_failed", "mqtt_point_limit", "configuration_invalid", "credentials_unavailable", "modbus_tcp_reply", "modbus_tcp_no_reply", "opcua_session_reply", "opcua_transport_unavailable", "mqtt_subscription_ready", "mqtt_subscription_unavailable"} {
		if _, got := Sanitize("connected", reason); got != reason {
			t.Fatalf("known reason %q became %q", reason, got)
		}
	}
	cases := []struct {
		state, reason, wantState, wantReason string
	}{
		{"", "", "unknown", "other"},
		{"weird", "password=secret", "unknown", "other"},
		{"Connected", "sample_ok", "unknown", "sample_ok"},
		{"connected", "Sample_ok", "connected", "other"},
		{"unknown", "other", "unknown", "other"},
	}
	for _, tc := range cases {
		state, reason := Sanitize(tc.state, tc.reason)
		if state != tc.wantState || reason != tc.wantReason {
			t.Fatalf("Sanitize(%q,%q) = %q,%q want %q,%q", tc.state, tc.reason, state, reason, tc.wantState, tc.wantReason)
		}
	}
}

func TestValidConnectionID(t *testing.T) {
	if !ValidConnectionID(connA) {
		t.Fatal("valid id rejected")
	}
	for _, invalid := range []string{"", "0123456789ABCDEF0123456789abcdef", "0123456789abcdef0123456789abcde", "0123456789abcdef0123456789abcdef0", "gggggggggggggggggggggggggggggggg", " 123456789abcdef0123456789abcdef"} {
		if ValidConnectionID(invalid) {
			t.Fatalf("invalid id accepted: %q", invalid)
		}
	}
}

func TestParseTime(t *testing.T) {
	rfc := "2026-12-10T00:00:00Z"
	rfcMs := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC).UnixMilli()
	offset := "2026-12-10T08:00:00+08:00"
	cases := []struct {
		raw  string
		want int64
	}{
		{"0", 0},
		{"2500", 2500},
		{" 2500 ", 2500},
		{"1796860800123", 1796860800123},
		{rfc, rfcMs},
		{offset, rfcMs},
		{"2026-12-10T00:00:00.500Z", rfcMs + 500},
	}
	for _, tc := range cases {
		got, err := ParseTime(tc.raw)
		if err != nil || got != tc.want {
			t.Fatalf("ParseTime(%q) = %d,%v want %d", tc.raw, got, err, tc.want)
		}
	}
	for _, invalid := range []string{"", "bad", "-1", "2026-12-10", "2026-12-10T00:00:00", "  "} {
		if got, err := ParseTime(invalid); err == nil {
			t.Fatalf("ParseTime(%q) accepted as %d", invalid, got)
		}
	}
}

func TestList(t *testing.T) {
	db := testDB(t)
	insertEvent(t, db, 1, 1000, connA, "connecting", "sample_ok")
	insertEvent(t, db, 2, 2000, connA, "connected", "sample_ok")
	insertEvent(t, db, 3, 3000, connB, "connected", "weird-reason")
	insertEvent(t, db, 4, 4000, connB, "disconnected", "server_shutdown")
	insertEvent(t, db, 5, 5000, connA, "weird", "password=secret")
	ctx := context.Background()

	items, more, err := List(ctx, db, Query{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := eventIDs(items); got != "5,4" || !more {
		t.Fatalf("first page: ids=%s more=%v", got, more)
	}
	if items[0].State != "unknown" || items[0].Reason != "other" || items[0].ConnectionID != connA || items[0].TimeMs != 5000 {
		t.Fatalf("corrupted row not sanitized: %+v", items[0])
	}
	if items[1].State != "disconnected" || items[1].Reason != "server_shutdown" {
		t.Fatalf("known row changed: %+v", items[1])
	}

	items, more, err = List(ctx, db, Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if got := eventIDs(items); got != "5,4,3,2,1" || more {
		t.Fatalf("full list: ids=%s more=%v", got, more)
	}
	if items[2].State != "connected" || items[2].Reason != "other" {
		t.Fatalf("unknown reason not sanitized: %+v", items[2])
	}

	page := func(q Query) (string, bool) {
		t.Helper()
		items, more, err := List(ctx, db, q)
		if err != nil {
			t.Fatal(err)
		}
		return eventIDs(items), more
	}
	filters := []struct {
		name string
		q    Query
		want string
	}{
		{"before cursor", Query{Before: 4, Limit: 100}, "3,2,1"},
		{"before on oldest", Query{Before: 1, Limit: 100}, ""},
		{"connection", Query{ConnectionID: connA, Limit: 100}, "5,2,1"},
		{"state", Query{State: "connected", Limit: 100}, "3,2"},
		{"from", Query{From: 2500, Limit: 100}, "5,4,3"},
		{"to", Query{To: 3000, Limit: 100}, "2,1"},
		{"range", Query{From: 2000, To: 4000, Limit: 100}, "3,2"},
		{"no match", Query{State: "error", Limit: 100}, ""},
	}
	for _, f := range filters {
		if got, _ := page(f.q); got != f.want {
			t.Fatalf("%s: ids=%q want %q", f.name, got, f.want)
		}
	}
	if items, _, err := List(ctx, db, Query{State: "error", Limit: 100}); err != nil || items == nil {
		t.Fatalf("empty page must be a non-nil slice: %+v %v", items, err)
	}

	// The cursor walks the table one row at a time, newest first.
	cursor := int64(0)
	var walked []string
	for {
		items, more, err := List(ctx, db, Query{Before: cursor, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 1 {
			t.Fatalf("cursor page: %+v", items)
		}
		walked = append(walked, items[0].ID)
		if !more {
			break
		}
		cursor, _ = strconv.ParseInt(items[0].ID, 10, 64)
	}
	if got := strings.Join(walked, ","); got != "5,4,3,2,1" {
		t.Fatalf("walked ids=%s", got)
	}
}

func TestListDatabaseError(t *testing.T) {
	db := testDB(t)
	db.Close()
	if _, _, err := List(context.Background(), db, Query{Limit: 10}); err == nil {
		t.Fatal("closed database accepted")
	}
}

func TestAppendSanitizesAndRotates(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	before := time.Now().UTC().UnixMilli()
	if err := Append(ctx, db, connA, "connecting", "worker_started"); err != nil {
		t.Fatal(err)
	}
	after := time.Now().UTC().UnixMilli()

	var connectionID, state, reason string
	var stamp int64
	if err := db.QueryRow("SELECT connection_id,time_ms,state,reason FROM connection_events ORDER BY id DESC LIMIT 1").Scan(&connectionID, &stamp, &state, &reason); err != nil {
		t.Fatal(err)
	}
	if connectionID != connA || state != "connecting" || reason != "worker_started" {
		t.Fatalf("appended row = %s %s %s", connectionID, state, reason)
	}
	if stamp < before || stamp > after {
		t.Fatalf("appended time_ms %d outside [%d,%d]", stamp, before, after)
	}

	// Duplicates are still stored, and raw values never reach the table.
	if err := Append(ctx, db, connA, "connected", "sample_ok"); err != nil {
		t.Fatal(err)
	}
	if err := Append(ctx, db, connA, "connected", "sample_ok"); err != nil {
		t.Fatal(err)
	}
	if err := Append(ctx, db, connA, "weird", "password=secret"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM connection_events").Scan(&n); err != nil || n != 4 {
		t.Fatalf("rows after appends: %d %v", n, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM connection_events WHERE state='weird' OR reason='password=secret'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("raw values stored: %d %v", n, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM connection_events WHERE state='unknown' AND reason='other'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("sanitized row: %d %v", n, err)
	}

	// Rotation keeps only the newest Rows rows.
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < Rows+20; i++ {
		if _, err = tx.Exec("INSERT INTO connection_events(connection_id,time_ms,state,reason) VALUES(?,?,'connected','sample_ok')", connA, 1000+i); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = Append(ctx, db, connA, "disconnected", "server_shutdown"); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT count(*) FROM connection_events").Scan(&n); err != nil || n != Rows {
		t.Fatalf("rows after rotation: %d %v", n, err)
	}
	if err = db.QueryRow("SELECT state,reason FROM connection_events ORDER BY id DESC LIMIT 1").Scan(&state, &reason); err != nil || state != "disconnected" || reason != "server_shutdown" {
		t.Fatalf("newest row after rotation: %s %s %v", state, reason, err)
	}
}

func TestAppendDatabaseError(t *testing.T) {
	db := testDB(t)
	db.Close()
	if err := Append(context.Background(), db, connA, "connected", "sample_ok"); err == nil {
		t.Fatal("closed database accepted")
	}
}
