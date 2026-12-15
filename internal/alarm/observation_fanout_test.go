package alarm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestPointFanoutPreservesCutoverAndIndependentLedgers(t *testing.T) {
	s, _ := alarmStore(t)
	ctx := context.Background()
	at := time.Unix(1750000000, 0).UTC()
	id := func(n int) string { return fmt.Sprintf("%032x", n) }
	cfg := []Config{{Comparator: High, Threshold: 10}, {Comparator: Low, Threshold: 0}, {Comparator: High, Threshold: 20}, {Comparator: High, Threshold: 10}}
	for _, i := range []int{3, 1, 2, 0} {
		start := at
		if i == 2 {
			start = at.Add(2 * time.Second)
		}
		if err := s.CreateRuleAt(ctx, id(i), pointID, cfg[i], start); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetEnabled(ctx, id(3), 1, false, at); err != nil {
		t.Fatal(err)
	}
	observe := func(sec int, v float64, want ...Event) {
		t.Helper()
		ts := at.Add(time.Duration(sec) * time.Second)
		for i := range want {
			want[i].At = ts
		}
		got, err := s.ObservePoint(ctx, PointObservation{PointID: pointID, At: ts, Quality: "good", Value: v})
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("second %d: got %+v want %+v err=%v", sec, got, want, err)
		}
	}
	observe(0, 25, Event{RuleID: id(0), Sequence: 1, Kind: EventActivated})
	observe(1, 25)
	if ack, created, err := s.Acknowledge(ctx, id(0), 1, "operator"); err != nil || !created || ack.Sequence != 2 {
		t.Fatalf("ack %+v: %v", ack, err)
	}
	observe(2, 25, Event{RuleID: id(2), Sequence: 1, Kind: EventActivated})
	observe(1, -1) // late
	observe(2, -1) // equal timestamp with a different value
	observe(3, -1,
		Event{RuleID: id(0), Sequence: 3, Kind: EventRecovered, ActivationSequence: 1},
		Event{RuleID: id(1), Sequence: 1, Kind: EventActivated},
		Event{RuleID: id(2), Sequence: 2, Kind: EventRecovered, ActivationSequence: 1})
	if got := eventRows(t, s.DB); got != 6 {
		t.Fatalf("ledger rows=%d", got)
	}
}

func TestEndpointFanoutAcrossPointsUsesStableRuleOrder(t *testing.T) {
	s, _ := alarmStore(t)
	ctx := context.Background()
	const conn = "dddddddddddddddddddddddddddddddd"
	if _, err := s.DB.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,'fixture-link','mqtt','{}',0,0)`, conn); err != nil {
		t.Fatal(err)
	}
	id := func(n int) string { return fmt.Sprintf("%032x", n) }
	for p := 0; p < 3; p++ {
		code := fmt.Sprintf("probe-%d", p)
		if _, err := s.DB.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?,'{}','float64',0,0)`, id(1000+p), conn, code, code, code); err != nil {
			t.Fatal(err)
		}
	}
	for i := maxEndpointLinkRules - 1; i >= 0; i-- {
		if err := s.CreateRule(ctx, id(i), id(1000+i%2), Config{Comparator: MQTTLink}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateRule(ctx, id(maxEndpointLinkRules), id(1002), Config{Comparator: MQTTLink}); !errors.Is(err, ErrRuleUnavailable) {
		t.Fatalf("limit: %v", err)
	}
	link := EndpointLinkObservation{Protocol: EndpointMQTT, ConnectionID: conn, At: time.Unix(1750000000, 0).UTC()}
	// Connections are disabled at creation; no input may cross that boundary.
	if got, err := s.ObserveEndpointLink(ctx, link); err != nil || len(got) != 0 {
		t.Fatalf("disabled link: got %d, %v", len(got), err)
	}
	if _, err := s.DB.Exec("UPDATE connections SET enabled=1 WHERE id=?", conn); err != nil {
		t.Fatal(err)
	}
	for step := 0; step < 2; step++ {
		link.Up = step == 1
		link.At = link.At.Add(time.Second)
		got, err := s.ObserveEndpointLink(ctx, link)
		if err != nil || len(got) != maxEndpointLinkRules {
			t.Fatalf("step %d: got %d, %v", step, len(got), err)
		}
		for i, event := range got {
			want := Event{RuleID: id(i), At: link.At, Sequence: 1, Kind: EventActivated}
			if link.Up {
				want.Kind = EventRecovered
				want.Sequence = 2
				want.ActivationSequence = 1
			}
			if event != want {
				t.Fatalf("step %d: %+v want %+v", step, event, want)
			}
		}
	}
}

func TestSingleEndpointObservationRechecksPointEligibility(t *testing.T) {
	s, _ := alarmStore(t)
	ctx := context.Background()
	const conn = "dddddddddddddddddddddddddddddddd"
	const p = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	const r = "ffffffffffffffffffffffffffffffff"
	if _, err := s.DB.Exec(`INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES(?,'single-link','mqtt',1,'{}',0,0)`, conn); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,'probe','probe','probe','{}','float64',0,0)`, p, conn); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRule(ctx, r, p, Config{Comparator: MQTTLink}); err != nil {
		t.Fatal(err)
	}
	link := EndpointLinkObservation{Protocol: EndpointMQTT, ConnectionID: conn, At: time.Unix(1750000000, 0).UTC()}
	observe := func(enabled, archived, up bool, want ...Event) {
		t.Helper()
		if _, err := s.DB.Exec("UPDATE points SET enabled=?,archived=? WHERE id=?", enabled, archived, p); err != nil {
			t.Fatal(err)
		}
		link.At = link.At.Add(time.Second)
		link.Up = up
		for i := range want {
			want[i].At = link.At
		}
		got, err := s.ObserveEndpointLink(ctx, link)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("at %v: got %+v want %+v err=%v", link.At, got, want, err)
		}
	}
	observe(false, false, false)
	observe(true, true, false)
	observe(true, false, false, Event{RuleID: r, Sequence: 1, Kind: EventActivated})
	observe(true, true, true)
	observe(false, false, true)
	observe(true, false, true, Event{RuleID: r, Sequence: 2, Kind: EventRecovered, ActivationSequence: 1})
	if got := eventRows(t, s.DB); got != 2 {
		t.Fatalf("ledger rows=%d", got)
	}
}
