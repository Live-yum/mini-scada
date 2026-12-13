package importer

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// noopStage is a stage handler stub for service-level tests that never touch
// the real parser.
func noopStage(c *gin.Context) {
	c.JSON(200, gin.H{"data": gin.H{"id": "batch-batch-batch-batch-batch-batch01"}})
}

func newTestTaskStore(bounds importTaskBounds) *importTaskStore {
	return newImportTaskStore(bounds)
}

func TestAsyncTaskStoreBoundsAndEviction(t *testing.T) {
	s := newTestTaskStore(importTaskBounds{MaxTracked: 2, MaxInFlight: 2, MaxRunning: 1, TaskTTL: time.Minute, RunTimeout: time.Second})
	mk := func(id, status string, finishedMS int64) *importTask {
		return &importTask{ID: id, Status: status, CreatedMS: finishedMS, FinishedMS: finishedMS}
	}
	if !s.track(mk("a", "completed", 1000)) || !s.track(mk("b", "queued", 0)) {
		t.Fatal("first two tasks must be accepted")
	}
	// Map is full with one finished and one queued task: the finished one is
	// evicted to admit the third.
	if !s.track(mk("c", "queued", 0)) {
		t.Fatal("third task must evict the finished one")
	}
	s.mu.Lock()
	_, hasA := s.tasks["a"]
	_, hasB := s.tasks["b"]
	_, hasC := s.tasks["c"]
	s.mu.Unlock()
	if hasA || !hasB || !hasC {
		t.Fatalf("eviction state: a=%v b=%v c=%v", hasA, hasB, hasC)
	}
	// Only queued tasks remain: over-capacity requests are rejected outright.
	if s.track(mk("d", "queued", 0)) {
		t.Fatal("fourth task must be rejected while queued tasks fill the store")
	}
}

func TestAsyncTaskStoreTTLPurge(t *testing.T) {
	s := newTestTaskStore(importTaskBounds{MaxTracked: 8, MaxInFlight: 2, MaxRunning: 1, TaskTTL: time.Minute, RunTimeout: time.Second})
	now := time.Now().UTC().UnixMilli()
	old := &importTask{ID: "old", Status: "completed", CreatedMS: now - int64(2*time.Minute/time.Millisecond), FinishedMS: now - int64(2*time.Minute/time.Millisecond)}
	fresh := &importTask{ID: "fresh", Status: "failed", CreatedMS: now, FinishedMS: now}
	running := &importTask{ID: "running", Status: "running", CreatedMS: now - int64(2*time.Minute/time.Millisecond)}
	if !s.track(old) || !s.track(fresh) || !s.track(running) {
		t.Fatal("seed tasks must be accepted")
	}
	s.mu.Lock()
	s.purgeExpiredLocked(now)
	_, hasOld := s.tasks["old"]
	_, hasFresh := s.tasks["fresh"]
	_, hasRunning := s.tasks["running"]
	s.mu.Unlock()
	if hasOld || !hasFresh || !hasRunning {
		t.Fatalf("ttl purge: old=%v fresh=%v running=%v", hasOld, hasFresh, hasRunning)
	}
}

func TestAsyncTaskCancelQueuedAndFinished(t *testing.T) {
	s := newTestTaskStore(importTaskBounds{MaxTracked: 4, MaxInFlight: 2, MaxRunning: 1, TaskTTL: time.Minute, RunTimeout: time.Second})
	queued := &importTask{ID: "q", Status: "queued", CreatedMS: time.Now().UTC().UnixMilli()}
	done := &importTask{ID: "d", Status: "completed", CreatedMS: 1, FinishedMS: 2}
	if !s.track(queued) || !s.track(done) {
		t.Fatal("seed tasks must be accepted")
	}
	status, ok := s.cancel("q")
	if !ok || status != "cancelled" {
		t.Fatalf("cancel queued = %q %v", status, ok)
	}
	s.mu.Lock()
	got := s.tasks["q"].Status
	s.mu.Unlock()
	if got != "cancelled" {
		t.Fatalf("queued task status = %q", got)
	}
	if _, ok := s.cancel("d"); ok {
		t.Fatal("finished task must not be cancellable")
	}
	if _, ok := s.cancel("missing"); ok {
		t.Fatal("missing task cancel must report not ok")
	}
}

func TestAsyncImportCancelEndpoint(t *testing.T) {
	r, _, _ := inlineStageRouter(t)
	// Cancelling an unknown task is a 404.
	req := httptest.NewRequest("DELETE", "/api/v1/import-tasks/does-not-exist", nil)
	req.Header.Set("X-Auth", "yes")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 404 {
		t.Fatalf("cancel missing task: %d %s", w.Code, w.Body)
	}
	// A real task that already completed cannot be cancelled (409), and a
	// queued/running task reports its transition (200).
	res := postAsyncImport(t, r, "inline.json", inlineHT(t, 7))
	if res.Code != 202 {
		t.Fatalf("async import: %d %s", res.Code, res.Body)
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil || created.Data.ID == "" {
		t.Fatalf("payload: %s %v", res.Body, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	status := ""
	for time.Now().Before(deadline) {
		req := httptest.NewRequest("GET", "/api/v1/import-tasks/"+created.Data.ID, nil)
		req.Header.Set("X-Auth", "yes")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		var task struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(envelope.Data, &task); err != nil {
			t.Fatal(err)
		}
		status = task.Status
		if status == "completed" || status == "failed" {
			break
		}
		// Try to cancel while still in flight; either the cancel lands (200)
		// or the task finished first (409). Both are valid outcomes.
		cancelReq := httptest.NewRequest("DELETE", "/api/v1/import-tasks/"+created.Data.ID, nil)
		cancelReq.Header.Set("X-Auth", "yes")
		cancelW := httptest.NewRecorder()
		r.ServeHTTP(cancelW, cancelReq)
		if cancelW.Code == 200 {
			var cancelled struct {
				Data struct {
					Status string `json:"status"`
				} `json:"data"`
			}
			if err := json.Unmarshal(cancelW.Body.Bytes(), &cancelled); err != nil || cancelled.Data.Status == "" {
				t.Fatalf("cancel response: %s %v", cancelW.Body, err)
			}
			return
		}
		if cancelW.Code != 409 {
			t.Fatalf("cancel task: %d %s", cancelW.Code, cancelW.Body)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status != "completed" && status != "failed" {
		t.Fatalf("task never settled: %q", status)
	}
}
