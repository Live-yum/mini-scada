package alarm

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestActiveOverviewPriorityCursorAndCurrentAcknowledgement(t *testing.T) {
	s, _ := alarmStore(t)
	ctx := context.Background()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	critical, warning, info := "11111111111111111111111111111111", "22222222222222222222222222222222", "33333333333333333333333333333333"
	for i, f := range []struct {
		id       string
		severity Severity
	}{{critical, SeverityCritical}, {warning, SeverityWarning}, {info, SeverityInfo}} {
		if err := s.CreateRuleWithSeverityAt(ctx, f.id, pointID, Config{Comparator: High, Threshold: 10}, base, f.severity); err != nil {
			t.Fatal(err)
		}
		v := 12.0
		ev, emitted, err := s.Observe(ctx, f.id, Sample{At: base.Add(time.Duration(i+1) * time.Second), Quality: "good", Number: &v})
		if err != nil || !emitted || ev.Kind != EventActivated {
			t.Fatalf("activation: %+v %t %v", ev, emitted, err)
		}
	}
	if _, _, err := s.Acknowledge(ctx, critical, 1, "admin:1"); err != nil {
		t.Fatal(err)
	}
	first, err := s.Active(ctx, "", "", "", 1)
	if err != nil || len(first.Items) != 1 || first.Items[0].RuleID != critical || !first.Items[0].Acknowledged || first.NextCursor == "" {
		t.Fatalf("first: %+v %v", first, err)
	}
	next, err := s.Active(ctx, "", "", first.NextCursor, 2)
	if err != nil || len(next.Items) != 2 || next.Items[0].RuleID != warning || next.Items[1].RuleID != info || next.NextCursor != "" {
		t.Fatalf("second: %+v %v", next, err)
	}
	pending, err := s.Active(ctx, "", "pending", "", 25)
	if err != nil || len(pending.Items) != 2 || pending.Items[0].Acknowledged {
		t.Fatalf("pending: %+v %v", pending, err)
	}
	if _, err := s.Active(ctx, SeverityCritical, "", first.NextCursor, 2); !errors.Is(err, ErrAlarmInput) {
		t.Fatalf("cursor accepted under another filter: %v", err)
	}
	value := 0.0
	if _, emitted, err := s.Observe(ctx, critical, Sample{At: base.Add(4 * time.Second), Quality: "good", Number: &value}); err != nil || !emitted {
		t.Fatalf("recovery: %t %v", emitted, err)
	}
	n, err := s.Active(ctx, SeverityCritical, "", "", 5)
	if err != nil || len(n.Items) > 0 {
		t.Fatalf("recovered alarm appears current: %+v %v", n, err)
	}
}
