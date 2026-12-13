package historian

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestSchemaMemoCachesSuccessByTypeExpiresAndBounds(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(100, 0)
	m := &schemaMemo{now: func() time.Time { return now }, window: time.Minute, limit: 2}
	a, b, c := schemaMemoKey{"point-a", 1}, schemaMemoKey{"point-a", 2}, schemaMemoKey{"point-c", 1}
	checks := 0
	check := func() error { checks++; return nil }
	assert := func(key schemaMemoKey, cached bool) {
		t.Helper()
		reused, err := m.confirm(ctx, key, check)
		if err != nil || reused != cached {
			t.Fatalf("key %v: reused=%v, err=%v, expected reuse %v", key, reused, err, cached)
		}
	}
	assert(a, false)
	assert(a, true)
	now = now.Add(time.Second)
	assert(b, false)
	assert(c, false)
	if len(m.expires) != 2 || checks != 3 {
		t.Fatalf("cache size %d checks %d", len(m.expires), checks)
	}
	assert(a, false)
	m.invalidate(a)
	assert(a, false)
	now = now.Add(time.Minute)
	assert(a, false)
}

func TestSchemaMemoCancellationAndFailedConfirmationDoNotPoisonRetry(t *testing.T) {
	ctx := context.Background()
	key := schemaMemoKey{"point-a", 1}
	m := &schemaMemo{}
	remote := errors.New("temporarily unavailable")
	started, release := make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, err := m.confirm(ctx, key, func() error {
			close(started)
			<-release
			return remote
		})
		result <- err
	}()
	<-started
	waiting, cancel := context.WithTimeout(ctx, time.Millisecond*10)
	defer cancel()
	var second atomic.Bool
	if _, err := m.confirm(waiting, key, func() error { second.Store(true); return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting confirmation should cancel: %v", err)
	}
	if second.Load() {
		t.Fatal("waiting caller issued another remote check")
	}
	close(release)
	if err := <-result; !errors.Is(err, remote) {
		t.Fatalf("remote confirmation failed: %v", err)
	}
	if cached, err := m.confirm(ctx, key, func() error { return nil }); err != nil || cached {
		t.Fatalf("remote failure must not be cached: reused=%v err=%v", cached, err)
	}
	if cached, err := m.confirm(ctx, key, func() error { t.Fatal("unnecessary confirmation"); return nil }); err != nil || !cached {
		t.Fatalf("retry success should be reused: reused=%v err=%v", cached, err)
	}
}

func TestSchemaMemoInvalidationDuringConfirmationPreventsRemembering(t *testing.T) {
	ctx := context.Background()
	key := schemaMemoKey{"point-a", 1}
	m := &schemaMemo{}
	_, err := m.confirm(ctx, key, func() error {
		m.invalidate(key)
		return nil
	})
	if err != nil || len(m.expires) != 0 {
		t.Fatalf("forgotten confirmation was retained: err=%v cache=%v", err, m.expires)
	}
}
