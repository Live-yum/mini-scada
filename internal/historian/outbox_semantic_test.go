package historian

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type semanticFixtureSink struct {
	fail   error
	writes []int64
}

func (s *semanticFixtureSink) Write(_ context.Context, records []Record) error {
	if _, _, _, err := groupWriteRecords(records); err != nil {
		return err
	}
	if s.fail != nil {
		return s.fail
	}
	for _, r := range records {
		s.writes = append(s.writes, r.ID)
	}
	return nil
}

func TestOutboxQuarantinesSemanticRecordsAndRetriesTransientWrites(t *testing.T) {
	ctx := context.Background()
	db, q := openDeadLetterQueue(t)
	const valid = `{"pointId":"0123456789abcdef0123456789abcdef","type":"float64","timeMs":1,"value":2,"quality":"good"}`
	badQuality := strings.Replace(valid, "\"good\"", "\"unsupported\"", 1)
	badValue := strings.Replace(valid, "\"value\":2", "\"value\":true", 1)
	badType := strings.Replace(valid, "\"float64\"", "\"unsupported\"", 1)
	for i, raw := range []string{valid, badQuality, badQueueSample, badValue, badType, valid} {
		insertQueueRow(t, db, int64(i+1), raw, int64(1001+i))
	}

	outage := errors.New("temporary sink failure")
	s := &semanticFixtureSink{fail: outage}
	if n, err := q.Flush(ctx, s, 10); n != 0 || !errors.Is(err, ErrSinkWrite) || !errors.Is(err, outage) {
		t.Fatalf("transient flush: n=%d err=%v", n, err)
	}
	if got := countTableRows(t, db, "history_outbox"); got != 6 {
		t.Fatalf("transient failure acknowledged queue rows: %d remain", got)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 0 {
		t.Fatalf("partial dead-letter commit: %d rows", got)
	}
	s.fail = nil
	if n, err := q.Flush(ctx, s, 10); n != 6 || err != nil {
		t.Fatalf("recovery flush: n=%d err=%v", n, err)
	}
	if !reflect.DeepEqual(s.writes, []int64{1, 6}) {
		t.Fatalf("healthy write IDs/order: %v", s.writes)
	}
	if got := countTableRows(t, db, "history_outbox"); got != 0 {
		t.Fatalf("remaining queue rows: %d", got)
	}
	if got, _ := statsValue(t, db, "dead_letter_total"); got != 4 {
		t.Fatalf("dead-letter count: %d", got)
	}
	for _, tc := range []struct {
		id          int64
		raw, reason string
	}{
		{2, badQuality, "invalid quality"},
		{3, badQueueSample, "unexpected end"},
		{4, badValue, "invalid float"},
		{5, badType, "type"},
	} {
		var raw, reason string
		if err := db.QueryRow("SELECT sample_json,error FROM history_outbox_dead WHERE id=?", tc.id).Scan(&raw, &reason); err != nil || tc.raw != raw || !strings.Contains(reason, tc.reason) {
			t.Fatalf("quarantine id=%d raw=%q reason=%q err=%v", tc.id, raw, reason, err)
		}
	}
}

func TestOutboxDoesNotGuessWhichTypeOwnsAPoint(t *testing.T) {
	ctx := context.Background()
	db, q := openDeadLetterQueue(t)
	const good = `{"pointId":"0123456789abcdef0123456789abcdef","type":"float64","timeMs":1,"value":2,"quality":"good"}`
	insertQueueRow(t, db, 1, good, 1001)
	insertQueueRow(t, db, 2, strings.Replace(good, "\"float64\"", "\"int32\"", 1), 1002)
	if n, err := q.Flush(ctx, &semanticFixtureSink{}, 10); n != 0 || !errors.Is(err, ErrSinkWrite) {
		t.Fatalf("conflict flush: n=%d err=%v", n, err)
	}
	if kept, dead := countTableRows(t, db, "history_outbox"), countTableRows(t, db, "history_outbox_dead"); kept != 2 || dead != 0 {
		t.Fatalf("ambiguous records were altered: live=%d dead=%d", kept, dead)
	}
}
