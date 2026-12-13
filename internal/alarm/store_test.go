package alarm

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"mini-scada/internal/storage"
)

const ruleID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const pointID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func alarmStore(t *testing.T) (Store, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('sim','fixture','simulator','{}',0,0);
		INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'sim','pv','PV','key','{}','float64',0,0)`, pointID); err != nil {
		t.Fatal(err)
	}
	return Store{DB: db}, dir
}
func eventRows(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM alarm_events`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func observed(t *testing.T, s Store, at time.Time, quality string, value float64) (Event, bool) {
	t.Helper()
	e, emitted, err := s.Observe(context.Background(), ruleID, Sample{At: at, Quality: quality, Number: &value})
	if err != nil {
		t.Fatal(err)
	}
	return e, emitted
}

func TestAlarmLedgerRestartKeepsObservationAndAcknowledgementSeparate(t *testing.T) {
	ctx := context.Background()
	store, dir := alarmStore(t)
	conf := Config{Comparator: High, Threshold: 10, Deadband: 1, Duration: time.Second, MaxGap: 2 * time.Second}
	if err := store.CreateRule(ctx, ruleID, pointID, conf); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 7, time.UTC)
	if _, emitted := observed(t, store, at, "good", 12); emitted {
		t.Fatal("pending observation emitted an event")
	}
	if err := store.DB.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store.DB = db
	if _, emitted := observed(t, store, at, "good", 0); emitted {
		t.Fatal("replayed observation emitted an event")
	}
	active, emitted := observed(t, store, at.Add(time.Second), "good", 12)
	if !emitted || active.Kind != EventActivated || active.Sequence != 1 || !active.At.Equal(at.Add(time.Second)) {
		t.Fatalf("activation: %+v", active)
	}
	ack, created, err := store.Acknowledge(ctx, ruleID, active.Sequence, "operator-1")
	if err != nil || !created || ack.Kind != EventAcknowledged || ack.Sequence != 2 || ack.ActivationSequence != 1 || ack.Actor != "operator-1" {
		t.Fatalf("acknowledgement: %+v %t %v", ack, created, err)
	}
	var phase string
	var activeID, last int64
	if err = db.QueryRow(`SELECT phase,active_sequence,last_observed_ns FROM alarm_rules WHERE id=?`, ruleID).Scan(&phase, &activeID, &last); err != nil || phase != "active" || activeID != 1 || last != active.At.UnixNano() {
		t.Fatalf("ack changed alarm condition: %s %d %d %v", phase, activeID, last, err)
	}

	if _, emitted = observed(t, store, at.Add(2*time.Second), "bad", 0); emitted {
		t.Fatal("bad data fabricated recovery")
	}
	if _, emitted = observed(t, store, at.Add(time.Second), "good", 0); emitted {
		t.Fatal("old sample fabricated recovery")
	}
	recovery, emitted := observed(t, store, at.Add(3*time.Second), "good", 8)
	if !emitted || recovery.Kind != EventRecovered || recovery.Sequence != 3 || recovery.ActivationSequence != 1 {
		t.Fatalf("recovery: %+v", recovery)
	}
	replayed, created, err := store.Acknowledge(ctx, ruleID, active.Sequence, "operator-2")
	if err != nil || created || replayed != ack {
		t.Fatalf("ack retry overwrote history: %+v %t %v", replayed, created, err)
	}
	if _, _, err = store.Acknowledge(ctx, ruleID, recovery.Sequence, "operator-2"); !errors.Is(err, ErrActivationGone) {
		t.Fatalf("accepted recovery sequence as an activation: %v", err)
	}

	observed(t, store, at.Add(4*time.Second), "good", 12)
	active2, _ := observed(t, store, at.Add(5*time.Second), "good", 12)
	recovered2, _ := observed(t, store, at.Add(6*time.Second), "good", 8)
	ack2, created, err := store.Acknowledge(ctx, ruleID, active2.Sequence, "operator-2")
	if err != nil || !created || active2.Sequence != 4 || recovered2.Sequence != 5 || ack2.Sequence != 6 || ack2.ActivationSequence != 4 || eventRows(t, db) != 6 {
		t.Fatalf("late ack did not identify its own occurrence: %+v %+v %+v %t %v", active2, recovered2, ack2, created, err)
	}
}

func TestAlarmEventWriteFailureRollsBackSequenceAndCondition(t *testing.T) {
	ctx := context.Background()
	store, _ := alarmStore(t)
	if err := store.CreateRule(ctx, ruleID, pointID, Config{Comparator: High, Threshold: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(`CREATE TRIGGER reject_event BEFORE INSERT ON alarm_events BEGIN SELECT RAISE(ABORT,'test event failure'); END`); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	value := 11.0
	if _, emitted, err := store.Observe(ctx, ruleID, Sample{At: at, Quality: "good", Number: &value}); err == nil || emitted {
		t.Fatalf("accepted observation without event: %t %v", emitted, err)
	}
	if _, err := store.DB.Exec(`DROP TRIGGER reject_event`); err != nil {
		t.Fatal(err)
	}
	e, emitted := observed(t, store, at, "good", value)
	if !emitted || e.Sequence != 1 || eventRows(t, store.DB) != 1 {
		t.Fatalf("failed tx consumed observation or sequence: %+v %t", e, emitted)
	}
}

func TestConcurrentAlarmAcknowledgementsCreateOneLedgerEvent(t *testing.T) {
	ctx := context.Background()
	store, _ := alarmStore(t)
	if err := store.CreateRule(ctx, ruleID, pointID, Config{Comparator: High, Threshold: 10}); err != nil {
		t.Fatal(err)
	}
	active, emitted := observed(t, store, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), "good", 11)
	if !emitted {
		t.Fatal("fixture did not activate")
	}
	type result struct {
		event   Event
		created bool
		err     error
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan result, 12)
	for i := 0; i < cap(results); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			e, created, err := store.Acknowledge(ctx, ruleID, active.Sequence, "operator")
			results <- result{e, created, err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	n := 0
	for r := range results {
		if r.err != nil || r.event.Sequence != 2 || r.event.ActivationSequence != 1 {
			t.Fatalf("concurrent acknowledgement: %+v", r)
		}
		if r.created {
			n++
		}
	}
	if n != 1 || eventRows(t, store.DB) != 2 {
		t.Fatalf("duplicate ledger events: created=%d", n)
	}
}

func TestAlarmStoreRejectsIncompatibleAndArchivedPoints(t *testing.T) {
	ctx := context.Background()
	store, _ := alarmStore(t)
	if err := store.CreateRule(ctx, ruleID, pointID, Config{Comparator: Boolean, Target: true}); !errors.Is(err, ErrRuleUnavailable) {
		t.Fatalf("incompatible point accepted: %v", err)
	}
	if err := store.CreateRule(ctx, ruleID, pointID, Config{Comparator: High, Threshold: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(`UPDATE points SET archived=1 WHERE id=?`, pointID); err != nil {
		t.Fatal(err)
	}
	value := 12.0
	if _, emitted, err := store.Observe(ctx, ruleID, Sample{At: time.Now(), Quality: "good", Number: &value}); !errors.Is(err, sql.ErrNoRows) || emitted {
		t.Fatalf("observed archived point: %t %v", emitted, err)
	}
}
