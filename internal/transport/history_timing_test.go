package transport

import (
	"encoding/json"
	"mini-scada/internal/historian"
	"strings"
	"testing"
)

func TestHistoryStageTimingIsAdminOnlyAndBounded(t *testing.T) {
	h := newViewHarness(t)
	q := historian.Queue{DB: h.s.db, Timing: &historian.FlushTiming{}}
	hub, err := historian.NewEventHub(&historian.Sampler{Queue: q}, h.s.db, 4, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := hub.Install("private-conn-timing", 1, map[string]historian.Policy{"private-point-timing": {Mode: "all", IntervalMS: 1000}}); err != nil {
		t.Fatal(err)
	}
	h.s.history = &historyRuntime{queue: q, hub: hub}
	unauth := h.do("GET", "/api/v1/settings", nil, false)
	if unauth.Code != 401 || strings.Contains(unauth.Body.String(), "outboxTiming") {
		t.Fatalf("public status %d", unauth.Code)
	}
	res := h.do("GET", "/api/v1/settings", nil, true)
	if res.Code != 200 || strings.Contains(res.Body.String(), "private-") {
		t.Fatalf("status response %d", res.Code)
	}
	var envelope struct {
		Data struct {
			History struct {
				Outbox historian.FlushTimingSnapshot `json:"outboxTiming"`
				Events struct {
					Timing historian.EventTimingSnapshot `json:"timing"`
				} `json:"eventQueue"`
			} `json:"history"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	parts := envelope.Data.History
	for _, stage := range []historian.TimingSummary{parts.Outbox.Sink, parts.Outbox.Ack, parts.Events.Timing.SourceToReceive, parts.Events.Timing.Wait, parts.Events.Timing.Sampler} {
		if stage.Window != 256 || stage.Samples != 0 || stage.MaxUS != 0 || stage.P95US != 0 {
			t.Fatal(stage)
		}
	}
}
