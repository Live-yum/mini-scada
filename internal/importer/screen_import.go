package importer

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
	"mini-scada/internal/assets/lifecycle"
	"mini-scada/internal/idempotency"
	"mini-scada/internal/scada"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/imports"
	"mini-scada/internal/storage/staging"
)

// screenImportService runs the editor's single-screen import pipeline:
// upload -> convert (shared ingestUpload) -> commit the staged scene as the
// target screen's new draft (CAS on expectedVersion) -> finalize the transient
// batch. It replaces the four-step import wizard for the common case where the
// operator is already editing the target screen.
type screenImportService struct {
	store    *importTaskStore
	runSem   chan struct{}
	inflight chan struct{}
	db       *sql.DB
	dataDir  string
}

func registerScreenImport(group *gin.RouterGroup, db *sql.DB, dataDir string, store *importTaskStore) {
	s := &screenImportService{
		store:    store,
		runSem:   make(chan struct{}, store.bounds.MaxRunning),
		inflight: make(chan struct{}, store.bounds.MaxInFlight),
		db:       db,
		dataDir:  dataDir,
	}
	group.POST("/screens/:id/import", s.enqueue)
	group.POST("/screens/import-batch", s.enqueueBatch)
	group.GET("/screens/:id/import-diagnostics", s.listDiagnostics)
	group.GET("/screens/:id/binding-candidates", s.listCandidates)
}

// enqueue validates one editor import request, spools the upload and schedules
// the pipeline. The response is always a task; polling GET /import-tasks/:id
// reports progress, diagnostics summary and the committed draft identity.
func (s *screenImportService) enqueue(c *gin.Context) {
	screenID := c.Param("id")
	if !staging.ValidID(screenID) {
		stageErr(c, 400, "IMPORT_INVALID", "画面 ID 无效")
		return
	}
	limit := CurrentLimits().MaxArchiveBytes
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit+(1<<20))
	file, header, err := c.Request.FormFile("file")
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	if err != nil {
		stageErr(c, 400, "IMPORT_INVALID", "请选择不超过 50 MiB 的 MGP、HT JSON 或 ZIP 文件")
		return
	}
	defer file.Close()
	mode := c.PostForm("mode")
	if mode == "" {
		mode = "editable"
	}
	if mode != "editable" && mode != "appearance" && mode != "hybrid" {
		stageErr(c, 400, "IMPORT_INVALID", "画面模式无效")
		return
	}
	width, _ := strconv.ParseFloat(c.PostForm("width"), 64)
	height, _ := strconv.ParseFloat(c.PostForm("height"), 64)
	expectedVersion, err := strconv.ParseInt(c.PostForm("expectedVersion"), 10, 64)
	if err != nil || expectedVersion < 1 {
		stageErr(c, 400, "IMPORT_INVALID", "expectedVersion 必填且必须是正整数")
		return
	}
	replace := c.PostForm("replace") == "true" || c.PostForm("replace") == "1"
	idemKey := c.GetHeader("Idempotency-Key")
	if idemKey != "" && !idempotency.Valid(idemKey) {
		stageErr(c, 400, "IMPORT_INVALID", "Idempotency-Key 无效")
		return
	}
	// Fail fast when the target screen is gone; the version CAS stays
	// authoritative at commit time.
	if _, _, draftErr := importcommit.SelectScreenDraftState(c.Request.Context(), s.db, screenID); errors.Is(draftErr, sql.ErrNoRows) {
		stageErr(c, 404, "NOT_FOUND", "目标画面不存在")
		return
	} else if draftErr != nil {
		stageErr(c, 500, "INTERNAL_ERROR", "读取目标画面失败")
		return
	}
	select {
	case s.inflight <- struct{}{}:
	default:
		stageErr(c, 429, "IMPORT_BUSY", "并发导入任务已达上限，请稍后重试")
		return
	}
	releaseInflight := func() { <-s.inflight }
	spoolRoot, spoolDirErr := spoolDir(s.dataDir)
	if spoolDirErr != nil {
		stageErr(c, 500, "INTERNAL_ERROR", "保存上传文件失败")
		return
	}
	spoolPath, digest, _, spoolErr := spoolUpload(spoolRoot, file, limit)
	if spoolErr != nil {
		releaseInflight()
		if spoolErr == errAsyncPayloadTooLarge {
			stageErr(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "导入文件超出限制")
			return
		}
		stageErr(c, 500, "INTERNAL_ERROR", "保存上传文件失败")
		return
	}
	cleanupSpool := func() { _ = os.Remove(spoolPath) }
	if idemKey != "" {
		stored, conflict, tryErr := idempotency.Try(c.Request.Context(), s.db, "screens-import", idemKey, digest)
		if tryErr == nil && conflict {
			cleanupSpool()
			releaseInflight()
			stageErr(c, 409, "CONFLICT", "Idempotency-Key 已用于不同请求")
			return
		}
		if tryErr == nil && stored != nil {
			cleanupSpool()
			releaseInflight()
			var data any
			_ = json.Unmarshal(stored, &data)
			c.Header("Cache-Control", "private, no-store")
			c.JSON(http.StatusAccepted, gin.H{"data": data, "requestId": c.GetString("requestId")})
			return
		}
	}
	taskID, err := stageID()
	if err != nil {
		cleanupSpool()
		releaseInflight()
		stageErr(c, 500, "INTERNAL_ERROR", "创建导入任务失败")
		return
	}
	task := &importTask{
		ID:             taskID,
		Kind:           "screen-import",
		Status:         "queued",
		Stage:          "queued",
		CreatedMS:      time.Now().UTC().UnixMilli(),
		TargetScreenID: screenID,
	}
	if !s.store.track(task) {
		cleanupSpool()
		releaseInflight()
		stageErr(c, 429, "IMPORT_BUSY", "导入任务数量已达上限，请稍后重试")
		return
	}
	if idemKey != "" {
		if tx, txErr := s.db.BeginTx(c.Request.Context(), nil); txErr == nil {
			_ = idempotency.Save(c.Request.Context(), tx, "screens-import", idemKey, digest, gin.H{"id": taskID, "status": "queued", "kind": "screen-import", "targetScreenId": screenID})
			_ = tx.Commit()
		}
	}
	go s.run(task, spoolPath, header.Filename, mode, width, height, expectedVersion, replace, releaseInflight, cleanupSpool)
	c.Header("Location", "/api/v1/import-tasks/"+taskID)
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"id": taskID, "status": "queued", "kind": "screen-import", "targetScreenId": screenID}, "requestId": c.GetString("requestId")})
}

func (s *screenImportService) run(task *importTask, spoolPath, filename, mode string, width, height float64, expectedVersion int64, replace bool, releaseInflight, cleanupSpool func()) {
	defer releaseInflight()
	defer cleanupSpool()
	s.runSem <- struct{}{}
	defer func() { <-s.runSem }()
	ctx, cancel := context.WithTimeout(context.Background(), s.store.bounds.RunTimeout)
	defer cancel()
	if !s.store.beginRunning(task, cancel) {
		return
	}
	s.execute(ctx, task, spoolPath, filename, mode, width, height, expectedVersion, replace)
}

// execute runs the full pipeline for one task. A failed or cancelled import
// cleans up its transient staged batch and never touches the target screen.
func (s *screenImportService) execute(ctx context.Context, task *importTask, spoolPath, filename, mode string, width, height float64, expectedVersion int64, replace bool) {
	fail := func(message string) {
		s.store.finishRunning(task, func() {
			if task.Status == "cancelling" || ctx.Err() != nil {
				task.Status = "cancelled"
				task.Error = "任务已取消"
				return
			}
			task.Status = "failed"
			task.Error = message
		})
	}
	data, err := os.ReadFile(spoolPath)
	if err != nil {
		fail("读取上传文件失败")
		return
	}
	s.store.update(task, func() { task.Stage = "converting" })
	outcome, err := ingestUpload(ctx, s.db, s.dataDir, stageUploadRequest{
		Filename: filename,
		Data:     data,
		Mode:     mode,
		Width:    width,
		Height:   height,
	})
	if err != nil {
		message := "导入转换失败"
		if se := asStageError(err); se != nil {
			message = se.Message
		}
		fail(message)
		return
	}
	s.store.update(task, func() {
		task.BatchID = outcome.BatchID
		task.Diagnostics = diagnosticSummary(outcome.Diagnostics, outcome.Screens)
	})
	if len(outcome.Screens) != 1 {
		s.discardBatch(outcome.BatchID)
		fail(fmt.Sprintf("单画面导入需要恰好一个画面，当前文件包含 %d 个画面；多画面请分文件导入", len(outcome.Screens)))
		return
	}
	if ctx.Err() != nil {
		s.discardBatch(outcome.BatchID)
		fail("任务已取消")
		return
	}
	s.store.update(task, func() { task.Stage = "committing" })
	committed, newVersion, commitErr := s.commitToScreen(ctx, task.TargetScreenID, outcome, expectedVersion, replace)
	if commitErr != nil {
		// The batch is only an intermediate artifact: unless it already
		// committed together with the draft, drop it so it cannot hold a
		// staged-batch slot or grow stale.
		if !errors.Is(commitErr, errBatchFinalized) {
			s.discardBatch(outcome.BatchID)
		}
		fail(scada.SafeFailureMessage(commitErr))
		return
	}
	s.store.finishRunning(task, func() {
		// The draft committed atomically inside one transaction, so a late
		// cancel cannot undo it: report the real outcome.
		task.Status = "completed"
		task.Error = ""
		task.Stage = "done"
		task.DraftVersionID = committed.VersionID
		task.ScreenVersion = newVersion
	})
}

var errBatchFinalized = errors.New("batch already finalized")

// commitToScreen turns the single staged screen into a new draft of the target
// screen and finalizes the transient batch in one transaction.
func (s *screenImportService) commitToScreen(ctx context.Context, targetScreenID string, outcome stageUploadOutcome, expectedVersion int64, replace bool) (committedScreen, int64, error) {
	screen := outcome.Screens[0]
	root, err := staging.Root(s.dataDir)
	if err != nil {
		return committedScreen{}, 0, errors.New("暂存目录不可用")
	}
	sum := sha256.Sum256(screen.Scene)
	hash := hex.EncodeToString(sum[:])
	raw, scene, err := readStagedScene(root, outcome.BatchID, screen.ID, hash)
	if err != nil {
		return committedScreen{}, 0, errors.New("暂存画面无效或已损坏")
	}
	images, err := s.collectImages(scene)
	if err != nil {
		return committedScreen{}, 0, err
	}
	item := pendingScene{
		choice: screenChoice{ID: screen.ID, Name: screen.Name},
		hash:   hash,
		raw:    raw,
		scene:  scene,
		images: images,
	}
	stamp := time.Now().UTC().UnixMilli()
	assetRoot := staging.AssetRoot(s.dataDir)
	if len(item.images) == 0 {
		return commitImportToScreenTxLocked(ctx, s.db, outcome.BatchID, targetScreenID, item, stamp, outcome.Kind, expectedVersion, replace)
	}
	var out committedScreen
	var newVersion int64
	e := lifecycle.WithLock(ctx, assetRoot, func() error {
		if verifyErr := verifyCommitImages(assetRoot, item.images); verifyErr != nil {
			return verifyErr
		}
		var inner error
		out, newVersion, inner = commitImportToScreenTxLocked(ctx, s.db, outcome.BatchID, targetScreenID, item, stamp, outcome.Kind, expectedVersion, replace)
		return inner
	})
	return out, newVersion, e
}

// collectImages loads the scene's asset references under the same budgets the
// per-screen commit enforces.
func (s *screenImportService) collectImages(scene *scada.Scene) ([]assets.Image, error) {
	assetRoot := staging.AssetRoot(s.dataDir)
	images := make([]assets.Image, 0, len(scene.Assets))
	var pixels, bytes int64
	for _, ref := range scene.Assets {
		_, meta, err := assets.LoadImage(assetRoot, ref.Hash)
		if err != nil || int64(meta.Width)*int64(meta.Height) > 16000000 {
			return nil, errors.New("暂存图片不可用或尺寸超限")
		}
		if meta.MIME != ref.MIME {
			return nil, errors.New("暂存图片类型不匹配")
		}
		pixels += int64(meta.Width) * int64(meta.Height)
		bytes += meta.Size
		if pixels > 32000000 || bytes > 128<<20 {
			return nil, errors.New("画面图片大小或像素超限")
		}
		images = append(images, meta)
	}
	return images, nil
}

// commitImportToScreenTxLocked is the single-screen import commit body: it
// replaces the target screen's draft with the imported scene under a CAS on the
// caller's expectedVersion, keeps the published snapshot untouched and
// finalizes the transient staged batch in the same transaction.
func commitImportToScreenTxLocked(ctx context.Context, db *sql.DB, batchID, targetScreenID string, item pendingScene, stamp int64, kind string, expectedVersion int64, replace bool) (committedScreen, int64, error) {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return committedScreen{}, 0, e
	}
	defer tx.Rollback()
	state, e := importcommit.SelectBatchState(ctx, tx, batchID)
	if e != nil || state.Status != "staged" {
		return committedScreen{}, 0, errors.New("批次状态已变化")
	}
	storedHash, e := importcommit.SelectStagedScreenStagingKey(ctx, tx, item.choice.ID, batchID)
	if e != nil || storedHash != item.hash {
		return committedScreen{}, 0, errors.New("暂存画面状态已变化")
	}
	target, err := importcommit.SelectScreenRefByID(ctx, tx, targetScreenID)
	if errors.Is(err, sql.ErrNoRows) {
		return committedScreen{}, 0, errors.New("目标画面不存在")
	} else if err != nil {
		return committedScreen{}, 0, err
	}
	if target.Version != expectedVersion {
		return committedScreen{}, 0, errors.New("目标画面版本已变化，请刷新后重试")
	}
	if !replace {
		if _, hasDraft, draftErr := importcommit.SelectScreenDraftState(ctx, tx, targetScreenID); draftErr == nil && hasDraft {
			return committedScreen{}, 0, errors.New("目标画面已有草稿，请确认替换当前草稿")
		}
	}
	raw, scene, sceneHash, e := applyConfirmedMappings(ctx, tx, item.choice.ID, item.raw, item.scene)
	if e != nil {
		return committedScreen{}, 0, errors.New("已确认映射或测点已变化")
	}
	versionID, e := stageID()
	if e != nil {
		return committedScreen{}, 0, e
	}
	revision, e := importcommit.SelectNextVersionRevision(ctx, tx, target.ID)
	if e != nil {
		return committedScreen{}, 0, e
	}
	note := "screen-import"
	if kind != "" {
		note = "screen-import/" + kind
	}
	if e = importcommit.InsertScreenVersion(ctx, tx, importcommit.ScreenVersion{ID: versionID, ScreenID: target.ID, Revision: revision, SceneJSON: string(raw), SceneSHA256: sceneHash, CreatedMS: stamp, Note: note}); e != nil {
		return committedScreen{}, 0, e
	}
	for _, image := range item.images {
		if e = assets.RegisterImage(ctx, tx, image, versionID, "image", stamp); e != nil {
			return committedScreen{}, 0, e
		}
	}
	for _, object := range scene.Objects {
		for _, binding := range object.Bindings {
			for _, pointID := range binding.PointIDs {
				if e = importcommit.InsertVersionBinding(ctx, tx, versionID, object.ID, binding.Property, pointID); e != nil {
					return committedScreen{}, 0, e
				}
			}
		}
	}
	if e = persistActionReferences(ctx, tx, batchID, item.choice.ID, versionID, scene); e != nil {
		return committedScreen{}, 0, e
	}
	n, e := importcommit.UpdateScreenDraftVersionBump(ctx, tx, versionID, stamp, target.ID, expectedVersion)
	if e != nil {
		return committedScreen{}, 0, e
	}
	if n != 1 {
		return committedScreen{}, 0, errors.New("目标画面版本已变化，请刷新后重试")
	}
	if e = importcommit.UpdateImportScreenCommitted(ctx, tx, target.ID, versionID, item.choice.ID); e != nil {
		return committedScreen{}, 0, e
	}
	if e = importcommit.UpdateImportScreensSkippedByBatch(ctx, tx, batchID); e != nil {
		return committedScreen{}, 0, e
	}
	finalized, e := importcommit.UpdateBatchCommitted(ctx, tx, stamp, batchID, state.Version)
	if e != nil {
		return committedScreen{}, 0, e
	}
	if finalized != 1 {
		return committedScreen{}, 0, errBatchFinalized
	}
	if e = tx.Commit(); e != nil {
		return committedScreen{}, 0, e
	}
	return committedScreen{ID: target.ID, VersionID: versionID, Name: target.Name, Slug: target.Slug}, target.Version + 1, nil
}

// discardBatch cancels and cleans a transient staged batch after a failed or
// cancelled single-screen import. Errors are ignored: the retention tooling
// sweeps leftovers.
func (s *screenImportService) discardBatch(batchID string) {
	if batchID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	state, err := importcommit.SelectBatchState(ctx, s.db, batchID)
	if err == nil && state.Status == "staged" {
		_, _ = importcommit.UpdateBatchCancelled(ctx, s.db, time.Now().UTC().UnixMilli(), batchID, state.Version)
	}
	if root, rootErr := staging.Root(s.dataDir); rootErr == nil {
		cleanupStaged(s.db, root, batchID)
	}
}

// diagnosticSummary counts diagnostics per severity for the task payload.
func diagnosticSummary(batch []Diagnostic, screens []stagedScreen) map[string]int {
	summary := map[string]int{}
	add := func(d Diagnostic) {
		switch d.Severity {
		case "info", "warning", "error":
			summary[d.Severity]++
		}
	}
	for _, d := range batch {
		add(d)
	}
	for _, screen := range screens {
		for _, d := range screen.Diagnostics {
			add(d)
		}
	}
	if len(summary) == 0 {
		return nil
	}
	return summary
}

// listDiagnostics reports the findings of every import committed onto the
// screen, newest first, independent of the staged batch's lifetime.
func (s *screenImportService) listDiagnostics(c *gin.Context) {
	screenID := c.Param("id")
	if !staging.ValidID(screenID) {
		stageErr(c, 400, "IMPORT_INVALID", "画面 ID 无效")
		return
	}
	limit := 200
	if raw := c.Query("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 200 {
			stageErr(c, 400, "IMPORT_INVALID", "诊断分页 limit 必须是 1 至 200 的整数")
			return
		}
		limit = value
	}
	var before int64
	if raw := c.Query("before"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 1 {
			stageErr(c, 400, "IMPORT_INVALID", "诊断分页游标无效")
			return
		}
		before = value
	}
	rows, err := imports.ListByTargetScreenBefore(c.Request.Context(), s.db, screenID, before, limit+1)
	if err != nil {
		stageErr(c, 500, "INTERNAL_ERROR", "读取导入诊断失败")
		return
	}
	hasMore := len(rows) > limit
	nextCursor := ""
	if hasMore {
		rows = rows[:limit]
		nextCursor = strconv.FormatInt(rows[len(rows)-1].ID, 10)
	}
	items := make([]gin.H, 0, len(rows))
	for _, d := range rows {
		details := json.RawMessage(d.DetailsJSON)
		if !json.Valid(details) {
			details = json.RawMessage(`{}`)
		}
		item := gin.H{"id": strconv.FormatInt(d.ID, 10), "batchId": d.BatchID, "severity": d.Severity, "code": d.Code, "message": d.Message, "details": details}
		if d.SourceObjectID != nil {
			item["sourceObjectId"] = *d.SourceObjectID
		}
		items = append(items, item)
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"data": gin.H{"items": items, "count": len(items), "hasMore": hasMore, "nextCursor": nextCursor}, "requestId": c.GetString("requestId")})
}

// listCandidates reports binding candidates extracted by past imports of this
// screen so the editor can propose mappings without re-staging the file.
func (s *screenImportService) listCandidates(c *gin.Context) {
	screenID := c.Param("id")
	if !staging.ValidID(screenID) {
		stageErr(c, 400, "IMPORT_INVALID", "画面 ID 无效")
		return
	}
	rows, err := importcommit.SelectCandidatesByTargetScreen(c.Request.Context(), s.db, screenID, 500)
	if err != nil {
		stageErr(c, 500, "INTERNAL_ERROR", "读取候选测点失败")
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		item := gin.H{"id": row.ID, "name": row.Name, "sourceObjectId": row.SourceObjectID, "source": row.Source, "confidence": row.Confidence, "status": row.Status}
		if row.X.Valid {
			item["x"] = row.X.Float64
		}
		if row.Y.Valid {
			item["y"] = row.Y.Float64
		}
		items = append(items, item)
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"data": gin.H{"items": items, "count": len(items)}, "requestId": c.GetString("requestId")})
}
