package retentionctl

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type fakeDB struct {
	rules   []rule
	err     error
	applied []int64
	changed bool
	reads   int
}

func (f *fakeDB) Rules() ([]rule, error) {
	f.reads++
	if f.changed && f.reads > 1 {
		return []rule{{"root.**", "123"}}, f.err
	}
	return append([]rule(nil), f.rules...), f.err
}
func (f *fakeDB) Apply(ttl int64) error {
	f.applied = append(f.applied, ttl)
	f.rules = append(f.rules, rule{path, fmt.Sprint(ttl)})
	return nil
}

func TestPreviewAndConfirmation(t *testing.T) {
	f := &fakeDB{rules: []rule{{"root.**", "999999"}}}
	var output bytes.Buffer
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	if err := run(f, 365, false, strings.NewReader(""), &output, now); err != nil {
		t.Fatal(err)
	}
	if len(f.applied) != 0 || !strings.Contains(output.String(), "31536000000") || !strings.Contains(output.String(), "2025-12-06T00:00:00Z") {
		t.Fatalf("bad preview: %s", output.String())
	}
	if err := run(f, 365, true, strings.NewReader("yes\n"), &output, now); err == nil || len(f.applied) != 0 {
		t.Fatal("bad confirmation accepted")
	}
	if err := run(f, 365, true, strings.NewReader("APPLY root.miniscada.** 365\n"), &output, now); err != nil || len(f.applied) != 1 || f.applied[0] != 31536000000 {
		t.Fatalf("apply: %v", err)
	}
}

func TestFailureIsClosed(t *testing.T) {
	f := &fakeDB{err: errors.New("unavailable")}
	if err := run(f, 365, true, strings.NewReader("APPLY root.miniscada.** 365\n"), &bytes.Buffer{}, time.Now()); err == nil || len(f.applied) != 0 {
		t.Fatal("applied without inspection")
	}
	for _, days := range []int{0, -1, 36501} {
		if err := run(f, days, true, strings.NewReader(""), &bytes.Buffer{}, time.Now()); err == nil {
			t.Fatalf("accepted %d", days)
		}
	}
	changed := &fakeDB{rules: []rule{{"root.**", "INF"}}, changed: true}
	if err := run(changed, 365, true, strings.NewReader("APPLY root.miniscada.** 365\n"), &bytes.Buffer{}, time.Now()); err == nil || len(changed.applied) != 0 {
		t.Fatal("applied after the rules changed")
	}
}
