package alarm

import (
	"context"
	"errors"
	"testing"
	"time"

	"mini-scada/internal/storage"
)

func TestRuleLifecycleResetsPendingButNeverClearsActive(t *testing.T) {
	store, dir := alarmStore(t)
	ctx := context.Background()
	cfg := Config{Comparator: High, Threshold: 10, Duration: time.Second, MaxGap: 2 * time.Second}
	if err := store.CreateRule(ctx, ruleID, pointID, cfg); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tick := func(n int) time.Time { return base.Add(time.Duration(n) * time.Second) }
	def, err := store.Definition(ctx, ruleID)
	if err != nil || !def.Enabled || def.ConfigurationVersion != 1 {
		t.Fatalf("default definition = %+v, %v", def, err)
	}
	if _, emitted := observed(t, store, tick(0), "good", 14); emitted {
		t.Fatal("became active without duration")
	}
	if n, err := store.SetEnabled(ctx, ruleID, 1, false, tick(1)); n != 2 || err != nil {
		t.Fatalf("disable: %d %v", n, err)
	}
	if _, err := store.SetEnabled(ctx, ruleID, 1, true, tick(2)); !errors.Is(err, ErrRuleVersion) {
		t.Fatalf("stale version: %v", err)
	}
	for i := 2; i < 5; i++ {
		if _, emitted := observed(t, store, tick(i), "good", 14); emitted {
			t.Fatal("disabled rule emitted an event")
		}
	}
	if err := store.DB.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store.DB = db
	def, err = store.Definition(ctx, ruleID)
	if err != nil || def.Enabled || def.ConfigurationVersion != 2 {
		t.Fatalf("disabled definition did not persist: %+v %v", def, err)
	}
	if n, err := store.SetEnabled(ctx, ruleID, 2, true, tick(6)); n != 3 || err != nil {
		t.Fatalf("enable: %d %v", n, err)
	}
	if n, err := store.SetEnabled(ctx, ruleID, 3, true, tick(6)); n != 3 || err != nil {
		t.Fatalf("idempotent enable: %d %v", n, err)
	}
	if _, emitted := observed(t, store, tick(5), "good", 14); emitted {
		t.Fatal("backlog emitted event")
	}
	if _, emitted := observed(t, store, tick(6), "good", 14); emitted {
		t.Fatal("pre-enable timing survived restart")
	}
	active, emitted := observed(t, store, tick(7), "good", 14)
	if !emitted || active.Kind != EventActivated || active.Sequence != 1 {
		t.Fatalf("activation = %+v", active)
	}
	if _, err := store.SetEnabled(ctx, ruleID, 3, false, tick(8)); !errors.Is(err, ErrRuleActive) {
		t.Fatalf("disable active rule: %v", err)
	}
	if got := eventRows(t, store.DB); got != 1 {
		t.Fatalf("disable changed events: %d", got)
	}
	recovery, emitted := observed(t, store, tick(9), "good", 3)
	if !emitted || recovery.Kind != EventRecovered {
		t.Fatalf("genuine recovery = %+v", recovery)
	}
	if n, err := store.SetEnabled(ctx, ruleID, 3, false, tick(10)); n != 4 || err != nil {
		t.Fatalf("disable after recovery: %d %v", n, err)
	}
	ack, created, err := store.Acknowledge(ctx, ruleID, active.Sequence, "operator-1")
	if err != nil || !created || ack.Kind != EventAcknowledged || ack.Sequence != 3 {
		t.Fatalf("old activation became unacknowledgeable: %+v %v", ack, err)
	}
}

func TestDisableAndActivationNeverCommitBoth(t *testing.T) {
	store, _ := alarmStore(t)
	ctx := context.Background()
	if err := store.CreateRule(ctx, ruleID, pointID, Config{Comparator: High, Threshold: 10}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	value := 20.0
	start := make(chan struct{})
	type outcome struct {
		event   Event
		emitted bool
		err     error
	}
	observed := make(chan outcome, 1)
	toggled := make(chan error, 1)
	go func() {
		<-start
		ev, emitted, err := store.Observe(ctx, ruleID, Sample{At: at, Quality: "good", Number: &value})
		observed <- outcome{ev, emitted, err}
	}()
	go func() {
		<-start
		_, err := store.SetEnabled(ctx, ruleID, 1, false, at)
		toggled <- err
	}()
	close(start)
	a, b := <-observed, <-toggled
	if a.err != nil {
		t.Fatal(a.err)
	}
	d, err := store.Definition(ctx, ruleID)
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case b == nil:
		if a.emitted || d.Enabled || eventRows(t, store.DB) != 0 {
			t.Fatalf("disable first still emitted active event: %+v / %+v", a, d)
		}
	case errors.Is(b, ErrRuleActive):
		if !a.emitted || a.event.Kind != EventActivated || !d.Enabled || eventRows(t, store.DB) != 1 {
			t.Fatalf("activate first lost active event: %+v / %+v", a, d)
		}
	default:
		t.Fatalf("unexpected toggle error: %v", b)
	}
}
