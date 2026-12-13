package importer

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
)

func waitForAssetQueue(t *testing.T, queue chan struct{}) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(queue) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(queue) == 0 {
		t.Fatal("request did not enter asset queue")
	}
}

func TestStagedAssetQueueBoundAndCancellation(t *testing.T) {
	gate := stagedAssetGate{worker: make(chan struct{}, 1), waiters: make(chan struct{}, 1), wait: time.Second}
	release, err := gate.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { _, err := gate.acquire(ctx); result <- err }()
	waitForAssetQueue(t, gate.waiters)
	if _, err := gate.acquire(context.Background()); !errors.Is(err, errStagedAssetBusy) {
		t.Fatalf("queue bound: %v", err)
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	gate.wait = 10 * time.Millisecond
	if _, err := gate.acquire(context.Background()); !errors.Is(err, errStagedAssetBusy) {
		t.Fatalf("timeout: %v", err)
	}
	if len(gate.waiters) != 0 {
		t.Fatal("waiter slot leaked")
	}
}

func TestStagedAssetPreviewQueuesConcurrentRequests(t *testing.T) {
	r, db, dir := inlineStageRouter(t)
	batch, hash := stageImageHash(t, stageUpload(t, r, "inline.json", inlineHT(t, 41)))
	path := fmt.Sprintf("/api/v1/imports/%s/screens/%s/assets/%s", batch.Data.ID, batch.Data.Screens[0].ID, hash)
	started, unblock := make(chan struct{}), make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(unblock) })
	var count int32
	router := gin.New()
	registerStagedAssetsWithLoader(router.Group("/api/v1"), db, dir, func(root, key string) ([]byte, assets.Image, error) {
		if atomic.AddInt32(&count, 1) == 1 {
			close(started)
			<-unblock
		}
		return assets.LoadImage(root, key)
	})
	responses := make(chan *httptest.ResponseRecorder, 2)
	go func() { responses <- stageGet(router, path) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first request did not start")
	}
	go func() { responses <- stageGet(router, path) }()
	waitForAssetQueue(t, stagedAssetLimiter.waiters)
	release.Do(func() { close(unblock) })
	for i := 0; i < 2; i++ {
		select {
		case response := <-responses:
			if response.Code != 200 {
				t.Fatalf("preview: %d %s", response.Code, response.Body.String())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("preview did not complete")
		}
	}
}
