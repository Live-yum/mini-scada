package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mini-scada/internal/alarm"
)

// Both callers authenticate as the singleton administrator through different
// session/CSRF pairs. The acknowledgement is keyed to an activation, not a
// request, a session, or whatever activation happens to be current on retry.
func TestAlarmAcknowledgementAcrossTwoHTTPSessions(t *testing.T) {
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true) // activated 1, recovered 2, active 3
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := h.s.db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)`,
		hash("second"), hash("second-csrf"), now(), now()+3600000)
	request := func(seq, token, csrf string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, h.base+alarmHTTPRulePath+"/activations/"+seq+"/ack", nil)
		req.Header.Set("Origin", h.base)
		req.Header.Set("X-CSRF-Token", csrf)
		req.AddCookie(&http.Cookie{Name: "session", Value: token})
		res := httptest.NewRecorder()
		h.router.ServeHTTP(res, req)
		return res
	}
	type result struct {
		Event   alarmEventJSON
		Created bool
	}
	read := func(resp *httptest.ResponseRecorder) result {
		t.Helper()
		if resp.Code != http.StatusOK {
			t.Fatalf("ack: %d %s", resp.Code, resp.Body)
		}
		var out result
		h.data(resp, &out)
		return out
	}
	type condition struct {
		Phase                                       string
		Active, Sequence, Revision, Count, AckCount int64
	}
	state := func() condition {
		t.Helper()
		var x condition
		err := h.s.db.QueryRow(`SELECT phase,active_sequence,event_sequence,state_revision,
              (SELECT COUNT(*) FROM alarm_events WHERE rule_id=alarm_rules.id),
              (SELECT COUNT(*) FROM alarm_events WHERE rule_id=alarm_rules.id AND kind='acknowledged')
              FROM alarm_rules WHERE id=?`, alarmHTTPRuleID).Scan(&x.Phase, &x.Active, &x.Sequence, &x.Revision, &x.Count, &x.AckCount)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	before := state()
	if before.Phase != "active" || before.Active != 3 || before.Sequence != 3 || before.Count != 3 || before.AckCount != 0 {
		t.Fatal(before)
	}
	for _, bad := range []struct {
		seq, token, csrf string
		code             int
	}{
		{"3", "", "", 401}, {"3", "token", "", 403}, {"3", "second", "csrf", 403}, {"2", "second", "second-csrf", 404},
	} {
		if res := request(bad.seq, bad.token, bad.csrf); res.Code != bad.code {
			t.Fatalf("expected %d, got %d", bad.code, res.Code)
		}
	}
	// The rule's CAS update happens before INSERT. Failing INSERT must leave
	// both the revision and the event numbering untouched.
	exec(`CREATE TEMP TRIGGER stop_ack BEFORE INSERT ON alarm_events
          WHEN NEW.kind='acknowledged' BEGIN SELECT RAISE(ABORT,'synthetic ledger failure'); END`)
	if got := request("3", "token", "csrf"); got.Code != 500 {
		t.Fatalf("write failure: %d", got.Code)
	}
	exec("DROP TRIGGER stop_ack")
	if got := state(); got != before {
		t.Fatalf("rejected write changed %+v to %+v", before, got)
	}

	ready := make(chan struct{}, 2)
	start := make(chan struct{})
	replies := make(chan *httptest.ResponseRecorder, 2)
	for _, pair := range [][2]string{{"token", "csrf"}, {"second", "second-csrf"}} {
		go func() {
			ready <- struct{}{}
			<-start
			replies <- request("3", pair[0], pair[1])
		}()
	}
	<-ready
	<-ready
	close(start)
	a, b := read(<-replies), read(<-replies)
	if a.Created == b.Created || a.Event != b.Event || a.Event.Actor != "admin:1" || a.Event.Sequence != "4" ||
		a.Event.RuleID != alarmHTTPRuleID || a.Event.ActivationSequence != "3" || a.Event.Kind != alarm.EventAcknowledged || a.Event.OccurredAt.IsZero() {
		t.Fatalf("concurrent results %+v / %+v", a, b)
	}
	want := before
	want.Count++
	want.AckCount++
	want.Sequence++
	want.Revision++
	if got := state(); got != want {
		t.Fatalf("want %+v, got %+v", want, got)
	}
	observe := func(second int, number float64) {
		t.Helper()
		_, changed, err := (alarm.Store{DB: h.s.db}).Observe(context.Background(), alarmHTTPRuleID,
			alarm.Sample{At: time.Date(2026, 1, 1, 0, 0, second, 0, time.UTC), Quality: "good", Number: &number})
		if err != nil || !changed {
			t.Fatalf("observe: %v %v", changed, err)
		}
	}
	retryA := func() {
		t.Helper()
		old := read(request("3", "second", "second-csrf"))
		if old.Created || old.Event != a.Event {
			t.Fatalf("retry changed the original: %+v", old)
		}
	}
	observe(3, 2)
	retryA() // after recovery
	observe(4, 12)
	activeB := state()
	retryA() // after another activation
	if got := state(); got != activeB || got.Phase != "active" || got.Active != 6 || got.AckCount != 1 || got.Count != 6 {
		t.Fatalf("late acknowledgement affected B: %+v", got)
	}

	// Model a lost reply only after the router has finished committing B.
	_ = request("6", "second", "second-csrf")
	retry := read(request("6", "token", "csrf"))
	if retry.Created || retry.Event.ActivationSequence != "6" || retry.Event.Sequence != "7" {
		t.Fatal(retry)
	}
	if got := state(); got.Active != 6 || got.Count != 7 || got.AckCount != 2 || got.Sequence != 7 || got.Revision != activeB.Revision+1 {
		t.Fatal(got)
	}
}
