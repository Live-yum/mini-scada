package importer

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/idempotency"
)

// importTask is one asynchronous import job tracked in memory. The legacy
// POST /imports compatibility endpoint and the single-screen editor import
// share this record shape, so GET/DELETE /import-tasks/:id can poll and cancel
// either kind. Tasks disappear on restart.
type importTask struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind,omitempty"`
	Status     string          `json:"status"`
	Stage      string          `json:"stage,omitempty"`
	CreatedMS  int64           `json:"createdMs"`
	StartedMS  int64           `json:"startedMs,omitempty"`
	FinishedMS int64           `json:"finishedMs,omitempty"`
	BatchID    string          `json:"batchId,omitempty"`
	Error      string          `json:"error,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`

	// Screen-import outcome fields (empty for legacy stage tasks).
	TargetScreenID string         `json:"targetScreenId,omitempty"`
	DraftVersionID string         `json:"draftVersionId,omitempty"`
	ScreenVersion  int64          `json:"screenVersion,omitempty"`
	Diagnostics    map[string]int `json:"diagnosticSummary,omitempty"`

	cancel context.CancelFunc
}

func (t *importTask) public() map[string]any {
	out := map[string]any{"id": t.ID, "status": t.Status, "createdMs": t.CreatedMS}
	if t.Kind != "" {
		out["kind"] = t.Kind
	}
	if t.Stage != "" {
		out["stage"] = t.Stage
	}
	if t.StartedMS != 0 {
		out["startedMs"] = t.StartedMS
	}
	if t.FinishedMS != 0 {
		out["finishedMs"] = t.FinishedMS
	}
	if t.BatchID != "" {
		out["batchId"] = t.BatchID
	}
	if t.TargetScreenID != "" {
		out["targetScreenId"] = t.TargetScreenID
	}
	if t.DraftVersionID != "" {
		out["draftVersionId"] = t.DraftVersionID
	}
	if t.ScreenVersion != 0 {
		out["screenVersion"] = t.ScreenVersion
	}
	if len(t.Diagnostics) > 0 {
		out["diagnosticSummary"] = t.Diagnostics
	}
	if t.Error != "" {
		out["error"] = t.Error
	}
	if len(t.Result) > 0 {
		var data any
		if json.Unmarshal(t.Result, &data) == nil {
			out["result"] = data
		}
	}
	return out
}

func (t *importTask) finished() bool {
	return t.Status == "completed" || t.Status == "failed" || t.Status == "cancelled"
}

// importTaskBounds sizes one task store. Tracked tasks stay pollable until the
// TTL elapses; in-flight uploads are bounded so a burst of requests cannot pin
// an unbounded number of spooled files or conversions.
type importTaskBounds struct {
	MaxTracked  int
	MaxInFlight int
	MaxRunning  int
	TaskTTL     time.Duration
	RunTimeout  time.Duration
}

func defaultImportTaskBounds() importTaskBounds {
	return importTaskBounds{
		MaxTracked:  64,
		MaxInFlight: 8,
		MaxRunning:  2,
		TaskTTL:     30 * time.Minute,
		RunTimeout:  10 * time.Minute,
	}
}

// importTaskStore is the in-memory task registry shared by the async import
// endpoints and the single-screen import service.
type importTaskStore struct {
	mu     sync.Mutex
	tasks  map[string]*importTask
	order  []string
	bounds importTaskBounds
}

func newImportTaskStore(bounds importTaskBounds) *importTaskStore {
	if bounds.MaxTracked < 1 {
		bounds.MaxTracked = 1
	}
	if bounds.MaxInFlight < 1 {
		bounds.MaxInFlight = 1
	}
	if bounds.MaxRunning < 1 {
		bounds.MaxRunning = 1
	}
	if bounds.MaxRunning > bounds.MaxInFlight {
		bounds.MaxRunning = bounds.MaxInFlight
	}
	if bounds.TaskTTL <= 0 {
		bounds.TaskTTL = defaultImportTaskBounds().TaskTTL
	}
	if bounds.RunTimeout <= 0 {
		bounds.RunTimeout = defaultImportTaskBounds().RunTimeout
	}
	return &importTaskStore{tasks: map[string]*importTask{}, bounds: bounds}
}

// purgeExpiredLocked drops finished tasks whose TTL has elapsed.
func (s *importTaskStore) purgeExpiredLocked(nowMS int64) {
	deadline := nowMS - s.bounds.TaskTTL.Milliseconds()
	kept := s.order[:0]
	for _, id := range s.order {
		task := s.tasks[id]
		if task == nil {
			continue
		}
		if task.finished() && task.FinishedMS > 0 && task.FinishedMS <= deadline {
			delete(s.tasks, id)
			continue
		}
		kept = append(kept, id)
	}
	s.order = kept
}

// evictOldestFinishedLocked frees one finished task so a new import can be
// accepted. It never drops queued or running tasks.
func (s *importTaskStore) evictOldestFinishedLocked() bool {
	for i, id := range s.order {
		task := s.tasks[id]
		if task == nil {
			continue
		}
		if task.finished() {
			delete(s.tasks, id)
			s.order = append(s.order[:i], s.order[i+1:]...)
			return true
		}
	}
	return false
}

func (s *importTaskStore) get(id string) *importTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeExpiredLocked(time.Now().UTC().UnixMilli())
	return s.tasks[id]
}

// cancel marks a queued task cancelled right away and signals a running task
// through its context. Finished tasks are not cancellable.
func (s *importTaskStore) cancel(id string) (status string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task := s.tasks[id]
	if task == nil {
		return "", false
	}
	switch task.Status {
	case "queued":
		task.Status = "cancelled"
		task.FinishedMS = time.Now().UTC().UnixMilli()
		task.Error = "任务已取消"
	case "running":
		task.Status = "cancelling"
		if task.cancel != nil {
			task.cancel()
		}
	default:
		return task.Status, false
	}
	return task.Status, true
}

// track registers a new task, purging expired records and evicting the oldest
// finished task when the map is full. Queued and running tasks are never
// evicted, so over-capacity requests are rejected instead of losing live work.
func (s *importTaskStore) track(task *importTask) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowMS := time.Now().UTC().UnixMilli()
	s.purgeExpiredLocked(nowMS)
	if len(s.tasks) >= s.bounds.MaxTracked {
		if !s.evictOldestFinishedLocked() {
			return false
		}
	}
	s.tasks[task.ID] = task
	s.order = append(s.order, task.ID)
	return true
}

// beginRunning flips a queued task to running and attaches the cancellable
// context its pipeline runs under. A task cancelled while queued reports false.
func (s *importTaskStore) beginRunning(task *importTask, cancel context.CancelFunc) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if task.Status == "cancelled" {
		return false
	}
	task.cancel = cancel
	task.Status = "running"
	task.StartedMS = time.Now().UTC().UnixMilli()
	return true
}

// finishRunning records the terminal state of a task under the store lock.
func (s *importTaskStore) finishRunning(task *importTask, mutate func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task.FinishedMS = time.Now().UTC().UnixMilli()
	task.cancel = nil
	if mutate != nil {
		mutate()
	}
}

// update applies a mid-run mutation (stage progress, batch identity) under the
// store lock so pollers never observe a torn task record.
func (s *importTaskStore) update(task *importTask, mutate func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if mutate != nil {
		mutate()
	}
}

// snapshotLocked exposes a consistent copy for handlers; callers hold the lock.
func (s *importTaskStore) public(id string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	task := s.tasks[id]
	if task == nil {
		return nil
	}
	return task.public()
}

// spoolDir returns the upload spool directory inside the server data dir:
// uploads land on the same volume as staging/originals (quota-manageable and
// cleanup-friendly) instead of the system temp dir, which hardened hosts may
// deny to service processes.
func spoolDir(dataDir string) (string, error) {
	dir := filepath.Join(dataDir, "import-spool")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// spoolUpload copies the request body into a temp file so queued tasks do not
// hold the payload in memory, and returns its SHA-256 for idempotency checks.
func spoolUpload(dir string, r io.Reader, limit int64) (path string, digest string, size int64, err error) {
	file, err := os.CreateTemp(dir, "upload-*")
	if err != nil {
		log.Printf("[importer] spool upload: create temp failed: %v", err)
		return "", "", 0, err
	}
	path = file.Name()
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(r, limit+1))
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil || written > limit {
		_ = os.Remove(path)
		log.Printf("[importer] spool upload: copy=%v close=%v written=%d limit=%d", copyErr, closeErr, written, limit)
		if copyErr != nil {
			return "", "", 0, copyErr
		}
		if closeErr != nil {
			return "", "", 0, closeErr
		}
		return "", "", 0, errAsyncPayloadTooLarge
	}
	return path, hex.EncodeToString(hash.Sum(nil)), written, nil
}

var errAsyncPayloadTooLarge = errors.New("导入文件超出限制")

// asyncImportService wraps the authenticated stage handler with the
// contract-compatible POST /imports endpoint. It does not add a second parser:
// all validation, limits and staging semantics stay in the existing stage
// handler.
type asyncImportService struct {
	store    *importTaskStore
	runSem   chan struct{}
	inflight chan struct{}
	handler  gin.HandlerFunc
	db       *sql.DB
	dataDir  string
}

func newAsyncImportService(db *sql.DB, dataDir string, handler gin.HandlerFunc, store *importTaskStore) *asyncImportService {
	return &asyncImportService{
		store:    store,
		runSem:   make(chan struct{}, store.bounds.MaxRunning),
		inflight: make(chan struct{}, store.bounds.MaxInFlight),
		handler:  handler,
		db:       db,
		dataDir:  dataDir,
	}
}

// enqueue admits one upload: it rejects past the task cap (after expiry purge
// and finished-task eviction), dedupes Idempotency-Key replays, spools the body
// and schedules the stage handler under the concurrency gates.
func (s *asyncImportService) enqueue(c *gin.Context) {
	limit := CurrentLimits().MaxArchiveBytes
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit+(1<<20))
	contentType := c.GetHeader("Content-Type")
	idemKey := c.GetHeader("Idempotency-Key")
	if idemKey != "" && !idempotency.Valid(idemKey) {
		stageErr(c, 400, "IMPORT_INVALID", "Idempotency-Key 无效")
		return
	}
	// Admission before spooling: a burst of uploads must not create unbounded
	// temp files. The slot is released when the task finishes.
	select {
	case s.inflight <- struct{}{}:
	default:
		stageErr(c, 429, "IMPORT_BUSY", "并发导入任务已达上限，请稍后重试")
		return
	}
	releaseInflight := func() { <-s.inflight }
	spoolRoot, spoolErr := spoolDir(s.dataDir)
	if spoolErr != nil {
		stageErr(c, 500, "INTERNAL_ERROR", "保存上传文件失败")
		return
	}
	path, digest, _, spoolErr := spoolUpload(spoolRoot, c.Request.Body, limit)
	if spoolErr != nil {
		releaseInflight()
		if spoolErr == errAsyncPayloadTooLarge {
			stageErr(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "导入文件超出限制")
			return
		}
		stageErr(c, 500, "INTERNAL_ERROR", "保存上传文件失败")
		return
	}
	cleanupSpool := func() { _ = os.Remove(path) }
	if idemKey != "" && s.db != nil {
		stored, conflict, err := idempotency.Try(c.Request.Context(), s.db, "imports-async", idemKey, digest)
		if err == nil && conflict {
			cleanupSpool()
			releaseInflight()
			stageErr(c, 409, "CONFLICT", "Idempotency-Key 已用于不同请求")
			return
		}
		if err == nil && stored != nil {
			cleanupSpool()
			releaseInflight()
			var data any
			_ = json.Unmarshal(stored, &data)
			c.Header("Cache-Control", "private, no-store")
			c.JSON(http.StatusAccepted, gin.H{"data": data, "requestId": c.GetString("requestId")})
			return
		}
	}
	id, err := stageID()
	if err != nil {
		cleanupSpool()
		releaseInflight()
		stageErr(c, 500, "INTERNAL_ERROR", "创建导入任务失败")
		return
	}
	task := &importTask{ID: id, Kind: "import", Status: "queued", CreatedMS: time.Now().UTC().UnixMilli()}
	if !s.store.track(task) {
		cleanupSpool()
		releaseInflight()
		stageErr(c, 429, "IMPORT_BUSY", "导入任务数量已达上限，请稍后重试")
		return
	}
	if idemKey != "" && s.db != nil {
		if tx, txErr := s.db.BeginTx(c.Request.Context(), nil); txErr == nil {
			_ = idempotency.Save(c.Request.Context(), tx, "imports-async", idemKey, digest, gin.H{"id": id, "status": "queued", "kind": "import"})
			_ = tx.Commit()
		}
	}
	go s.run(task, path, contentType, releaseInflight, cleanupSpool)
	c.Header("Location", "/api/v1/import-tasks/"+id)
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"id": id, "status": "queued", "kind": "import"}, "requestId": c.GetString("requestId")})
}

// run executes the stage handler under the running gate and the per-task
// timeout, then records the outcome and releases the admission slot.
func (s *asyncImportService) run(task *importTask, spoolPath, contentType string, releaseInflight, cleanupSpool func()) {
	defer releaseInflight()
	defer cleanupSpool()
	// Queue behind running conversions by blocking on the gate.
	s.runSem <- struct{}{}
	defer func() { <-s.runSem }()
	ctx, cancel := context.WithTimeout(context.Background(), s.store.bounds.RunTimeout)
	defer cancel()
	if !s.store.beginRunning(task, cancel) {
		return
	}
	s.execute(ctx, task, spoolPath, contentType)
}

// execute calls the stage handler with the spooled upload and stores the
// result envelope on the task.
func (s *asyncImportService) execute(ctx context.Context, task *importTask, spoolPath, contentType string) {
	file, err := os.Open(spoolPath)
	var recorder *httptest.ResponseRecorder
	if err == nil {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/imports/stage", file).WithContext(ctx)
		req.Header.Set("Content-Type", contentType)
		recorder = httptest.NewRecorder()
		fake, _ := gin.CreateTestContext(recorder)
		fake.Request = req
		s.handler(fake)
		_ = file.Close()
	}
	s.store.finishRunning(task, func() {
		if err != nil {
			task.Status = "failed"
			task.Error = "读取上传文件失败"
			return
		}
		// A finished stage result wins over a late cancel: the batch already
		// exists, so reporting "cancelled" would hide real staged work.
		if recorder.Code == http.StatusOK {
			var envelope struct {
				Data struct {
					ID string `json:"id"`
				} `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err == nil && envelope.Data.ID != "" {
				task.Result = append([]byte(nil), recorder.Body.Bytes()...)
				task.BatchID = envelope.Data.ID
				task.Status = "completed"
				return
			}
		}
		if task.Status == "cancelling" || ctx.Err() != nil {
			task.Status = "cancelled"
			task.Error = "任务已取消"
			return
		}
		task.Result = append([]byte(nil), recorder.Body.Bytes()...)
		var envelope struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(recorder.Body.Bytes(), &envelope)
		task.Status = "failed"
		if envelope.Error.Message != "" {
			task.Error = envelope.Error.Message
		} else {
			task.Error = "导入暂存失败"
		}
	})
}

// registerImportTaskRoutes exposes polling and cancellation for every async
// import kind (legacy stage tasks and screen-import tasks).
func registerImportTaskRoutes(group *gin.RouterGroup, store *importTaskStore) {
	group.GET("/import-tasks/:id", func(c *gin.Context) {
		payload := store.public(c.Param("id"))
		if payload == nil {
			stageErr(c, 404, "NOT_FOUND", "导入任务不存在")
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(200, gin.H{"data": payload, "requestId": c.GetString("requestId")})
	})
	group.DELETE("/import-tasks/:id", func(c *gin.Context) {
		status, ok := store.cancel(c.Param("id"))
		if !ok {
			if status == "" {
				stageErr(c, 404, "NOT_FOUND", "导入任务不存在")
				return
			}
			stageErr(c, 409, "CONFLICT", "任务已结束，无法取消")
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(200, gin.H{"data": gin.H{"id": c.Param("id"), "status": status}, "requestId": c.GetString("requestId")})
	})
}

// registerAsyncImport wraps the authenticated stage handler with the
// contract-compatible POST /imports endpoint.
func registerAsyncImport(group *gin.RouterGroup, db *sql.DB, dataDir string, handler gin.HandlerFunc, store *importTaskStore) {
	s := newAsyncImportService(db, dataDir, handler, store)
	group.POST("/imports", s.enqueue)
}
