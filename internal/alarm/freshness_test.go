package alarm

import (
	"context"
	"testing"
	"time"
)

func TestAlarmFreshnessDoesNotTreatDriverStaleOrBadAsTimeout(t *testing.T) {
	ctx := context.Background()
	s, _ := alarmStore(t)
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	freshID := "cccccccccccccccccccccccccccccccc"
	if err := s.CreateRuleAt(ctx, freshID, pointID, Config{Comparator: Stale}, at); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRuleAt(ctx, ruleID, pointID, Config{Comparator: High, Threshold: 5}, at); err != nil {
		t.Fatal(err)
	}
	sample := func(offset int, quality string, timeout bool, value any) []Event {
		t.Helper()
		events, err := s.ObservePoint(ctx, PointObservation{PointID: pointID, At: at.Add(time.Duration(offset) * time.Second), Quality: quality, Value: value, FreshnessExpired: timeout})
		if err != nil {
			t.Fatal(err)
		}
		return events
	}
	if e := sample(-1, "stale", true, nil); len(e) != 0 {
		t.Fatal("pre-creation alarm", e)
	}
	if e := sample(0, "good", false, 10.0); len(e) != 1 || e[0].RuleID != ruleID {
		t.Fatal("high", e)
	}
	if e := sample(1, "stale", false, nil); len(e) != 0 {
		t.Fatal("driver status confused with timeout", e)
	}
	if e := sample(2, "stale", true, nil); len(e) != 1 || e[0].RuleID != freshID || e[0].Kind != EventActivated {
		t.Fatal("expiry", e)
	}
	if e := sample(2, "good", false, 0.0); len(e) != 0 {
		t.Fatal("replay", e)
	}
	if e := sample(3, "bad", false, nil); len(e) != 0 {
		t.Fatal("bad recovered alarm", e)
	}
	if e := sample(4, "uncertain", false, nil); len(e) != 0 {
		t.Fatal("uncertain recovered alarm", e)
	}
	if e := sample(5, "good", false, 10.0); len(e) != 1 || e[0].RuleID != freshID || e[0].Kind != EventRecovered {
		t.Fatal("same high value should recover only expiry", e)
	}
}
