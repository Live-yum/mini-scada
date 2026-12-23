package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestStageQueueCancellationAndRejection(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"code":"IMPORT_BUSY"}}`)
	}))
	defer server.Close()
	client, err := newAPIClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	opts := options{stageSlots: make(chan struct{}, 1), timeout: 5 * time.Second}
	run := func(ctx context.Context) ModeResult {
		return runMode(ctx, client, opts, Sample{File: "fixture.mgp"}, []byte("fixture"), "editable", 1, 0)
	}
	opts.stageSlots <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := run(ctx); got.Passed || got.Error != context.Canceled.Error() || calls.Load() != 0 {
		t.Fatalf("canceled upload reached server: %+v", got)
	}
	<-opts.stageSlots
	got := run(context.Background())
	if got.Passed || got.StageStatus != http.StatusTooManyRequests || calls.Load() != 1 || len(opts.stageSlots) != 0 {
		t.Fatalf("rejection lost, retried, or slot leaked: %+v", got)
	}
}

func TestConcurrentSamplesKeepInputOrder(t *testing.T) {
	paths := make([]string, 17)
	for i := range paths {
		paths[i] = fmt.Sprint(i)
	}
	var active, calls atomic.Int32
	started := make(chan struct{}, len(paths))
	release := make(chan struct{})
	done := make(chan []Sample, 1)
	go func() {
		done <- collectSamples(paths, 4, func(i int, path string) Sample {
			if active.Add(1) > 4 {
				t.Error("worker limit exceeded")
			}
			defer active.Add(-1)
			calls.Add(1)
			started <- struct{}{}
			<-release
			return Sample{File: path}
		})
	}()
	for range 4 {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("workers did not overlap")
		}
	}
	close(release)
	got := <-done
	if len(got) != len(paths) || int(calls.Load()) != len(paths) {
		t.Fatal("missing or duplicated samples")
	}
	for i, result := range got {
		if result.File != paths[i] {
			t.Errorf("slot %d contains %s", i, result.File)
		}
	}
}

func TestInvalidConcurrencyRejected(t *testing.T) {
	for _, count := range []int{-1, 0, 5} {
		if _, err := runAcceptance(options{workers: count}); err == nil || err.Error() != "--workers 必须在 1 至 4 之间" {
			t.Errorf("workers=%d: %v", count, err)
		}
	}
}
