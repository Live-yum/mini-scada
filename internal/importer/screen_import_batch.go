package importer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/idempotency"
	"mini-scada/internal/scada"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/staging"
)

// batch screen names come from upload file names; the slug keeps only the
// stageSlugPattern shape and falls back to "screen" for non-ASCII names.
var batchSlugStrip = regexp.MustCompile(`[^a-z0-9-]+`)

func batchSlug(name string) string {
	s := strings.ToLower(filepath.Base(name))
	s = strings.TrimSuffix(s, filepath.Ext(s))
	s = batchSlugStrip.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" || !stageSlugPattern.MatchString(s) {
		s = "screen"
	}
	if len(s) > 80 {
		s = strings.TrimRight(s[:80], "-")
	}
	return s
}

func batchScreenName(name string) string {
	base := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	base = strings.TrimSpace(base)
	if base == "" {
		base = "导入画面"
	}
	if len(base) > 120 {
		base = base[:120]
	}
	return base
}

type spooledUpload struct {
	name string
	path string
}

type batchFileResult struct {
	File      string `json:"file"`
	Name      string `json:"name,omitempty"`
	Status    string `json:"status"`
	Message   string `json:"message,omitempty"`
	ScreenID  string `json:"screenId,omitempty"`
	VersionID string `json:"versionId,omitempty"`
}

type batchOutcome struct {
	Results []batchFileResult `json:"results"`
	Created int               `json:"created"`
	Failed  int               `json:"failed"`
}

// enqueueBatch admits a multi-file "create new screens" import: every upload
// becomes its own screen draft in the target folder. Screens are committed one
// by one — a failing file never rolls back the screens already created.
func (s *screenImportService) enqueueBatch(c *gin.Context) {
	limit := CurrentLimits().MaxArchiveBytes
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, (limit+1<<20)*2)
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	folderID := c.PostForm("folderId")
	if folderID != "" && !staging.ValidID(folderID) {
		stageErr(c, 400, "IMPORT_INVALID", "目标目录无效")
		return
	}
	if folderID != "" {
		exists, e := folderExists(c.Request.Context(), s.db, folderID)
		if e != nil || !exists {
			stageErr(c, 400, "IMPORT_INVALID", "目标目录不存在")
			return
		}
	}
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
	conflict := c.PostForm("conflict")
	if conflict == "" {
		conflict = "rename"
	}
	if conflict != "rename" && conflict != "fail" {
		stageErr(c, 400, "IMPORT_INVALID", "冲突策略无效")
		return
	}
	files := c.Request.MultipartForm.File["files"]
	if len(files) == 0 {
		stageErr(c, 400, "IMPORT_INVALID", "请选择至少一个 MGP、HT JSON 或 ZIP 文件")
		return
	}
	if len(files) > 20 {
		stageErr(c, 400, "IMPORT_INVALID", "单次批量导入最多 20 个文件")
		return
	}
	idemKey := c.GetHeader("Idempotency-Key")
	if idemKey != "" && !idempotency.Valid(idemKey) {
		stageErr(c, 400, "IMPORT_INVALID", "Idempotency-Key 无效")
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
		releaseInflight()
		stageErr(c, 500, "INTERNAL_ERROR", "保存上传文件失败")
		return
	}
	uploads := make([]spooledUpload, 0, len(files))
	hasher := sha256.New()
	cleanupAll := func() {
		for _, u := range uploads {
			_ = os.Remove(u.path)
		}
	}
	for _, header := range files {
		f, err := header.Open()
		if err != nil {
			cleanupAll()
			releaseInflight()
			stageErr(c, 400, "IMPORT_INVALID", "读取上传文件失败")
			return
		}
		path, digest, _, spoolErr := spoolUpload(spoolRoot, f, limit)
		_ = f.Close()
		if spoolErr != nil {
			cleanupAll()
			releaseInflight()
			if spoolErr == errAsyncPayloadTooLarge {
				stageErr(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "导入文件超出限制："+header.Filename)
				return
			}
			stageErr(c, 500, "INTERNAL_ERROR", "保存上传文件失败")
			return
		}
		uploads = append(uploads, spooledUpload{name: header.Filename, path: path})
		hasher.Write([]byte(digest))
		hasher.Write([]byte{0})
	}
	digest := hex.EncodeToString(hasher.Sum(nil))
	if idemKey != "" {
		stored, conflict2, err := idempotency.Try(c.Request.Context(), s.db, "screens-import-batch", idemKey, digest)
		if err == nil && conflict2 {
			cleanupAll()
			releaseInflight()
			stageErr(c, 409, "CONFLICT", "Idempotency-Key 已用于不同请求")
			return
		}
		if err == nil && stored != nil {
			cleanupAll()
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
		cleanupAll()
		releaseInflight()
		stageErr(c, 500, "INTERNAL_ERROR", "创建导入任务失败")
		return
	}
	task := &importTask{
		ID:        taskID,
		Kind:      "screen-import-batch",
		Status:    "queued",
		Stage:     "queued",
		CreatedMS: time.Now().UTC().UnixMilli(),
	}
	if !s.store.track(task) {
		cleanupAll()
		releaseInflight()
		stageErr(c, 429, "IMPORT_BUSY", "导入任务数量已达上限，请稍后重试")
		return
	}
	if idemKey != "" {
		if tx, txErr := s.db.BeginTx(c.Request.Context(), nil); txErr == nil {
			_ = idempotency.Save(c.Request.Context(), tx, "screens-import-batch", idemKey, digest, gin.H{"id": taskID, "status": "queued", "kind": "screen-import-batch"})
			_ = tx.Commit()
		}
	}
	go s.runBatch(task, uploads, mode, width, height, folderID, conflict, releaseInflight, cleanupAll)
	c.Header("Location", "/api/v1/import-tasks/"+taskID)
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"id": taskID, "status": "queued", "kind": "screen-import-batch"}, "requestId": c.GetString("requestId")})
}

func (s *screenImportService) runBatch(task *importTask, uploads []spooledUpload, mode string, width, height float64, folderID, conflict string, releaseInflight, cleanupAll func()) {
	defer releaseInflight()
	defer cleanupAll()
	s.runSem <- struct{}{}
	defer func() { <-s.runSem }()
	ctx, cancel := context.WithTimeout(context.Background(), s.store.bounds.RunTimeout)
	defer cancel()
	if !s.store.beginRunning(task, cancel) {
		return
	}
	out := batchOutcome{Results: make([]batchFileResult, 0, len(uploads))}
	usedNames := map[string]bool{}
	for i, upload := range uploads {
		s.store.update(task, func() {
			task.Stage = "converting"
		})
		result := s.importBatchFile(ctx, upload, mode, width, height, folderID, conflict, usedNames)
		out.Results = append(out.Results, result)
		if result.Status == "committed" {
			out.Created++
		} else {
			out.Failed++
		}
		if ctx.Err() != nil {
			for _, rest := range uploads[i+1:] {
				out.Results = append(out.Results, batchFileResult{File: rest.name, Status: "cancelled", Message: "任务已取消"})
				out.Failed++
			}
			break
		}
	}
	raw, _ := json.Marshal(out)
	s.store.finishRunning(task, func() {
		task.Result = raw
		task.Stage = "done"
		if ctx.Err() != nil && out.Created == 0 {
			task.Status = "cancelled"
			task.Error = "任务已取消"
			return
		}
		task.Status = "completed"
	})
}

// importBatchFile stages one upload and commits it as a brand-new screen draft
// in the target folder. Failures are reported per file and leave no half
// screen; the transient staged batch is always discarded or finalized.
func (s *screenImportService) importBatchFile(ctx context.Context, upload spooledUpload, mode string, width, height float64, folderID, conflict string, usedNames map[string]bool) batchFileResult {
	result := batchFileResult{File: upload.name}
	fail := func(message string) batchFileResult {
		result.Status = "failed"
		result.Message = message
		return result
	}
	data, err := os.ReadFile(upload.path)
	if err != nil {
		return fail("读取上传文件失败")
	}
	outcome, err := ingestUpload(ctx, s.db, s.dataDir, stageUploadRequest{
		Filename: upload.name,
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
		return fail(message)
	}
	if len(outcome.Screens) != 1 {
		s.discardBatch(outcome.BatchID)
		return fail(fmt.Sprintf("批量创建要求每个文件恰好一个画面，当前文件包含 %d 个画面", len(outcome.Screens)))
	}
	if ctx.Err() != nil {
		s.discardBatch(outcome.BatchID)
		return fail("任务已取消")
	}
	screen := outcome.Screens[0]
	root, err := staging.Root(s.dataDir)
	if err != nil {
		s.discardBatch(outcome.BatchID)
		return fail("暂存目录不可用")
	}
	sum := sha256.Sum256(screen.Scene)
	hash := hex.EncodeToString(sum[:])
	raw, scene, err := readStagedScene(root, outcome.BatchID, screen.ID, hash)
	if err != nil {
		s.discardBatch(outcome.BatchID)
		return fail("暂存画面无效或已损坏")
	}
	images, err := s.collectImages(scene)
	if err != nil {
		s.discardBatch(outcome.BatchID)
		return fail(scada.SafeFailureMessage(err))
	}
	choice := screenChoice{ID: screen.ID, Name: batchScreenName(upload.name), Slug: batchSlug(upload.name)}
	if conflict == "rename" {
		nameConflict, slugConflict, checkErr := perScreenConflict(ctx, s.db, choice.Name, choice.Slug, folderID)
		if checkErr != nil {
			s.discardBatch(outcome.BatchID)
			return fail("检查画面名称冲突失败")
		}
		if nameConflict || slugConflict {
			renamed, renameErr := uniqueScreenChoice(ctx, s.db, choice, nameConflict, slugConflict, folderID)
			if renameErr != nil {
				s.discardBatch(outcome.BatchID)
				return fail("无法生成唯一画面名称或访问标识")
			}
			choice = renamed
		}
	}
	item := pendingScene{choice: choice, hash: hash, raw: raw, scene: scene, images: images}
	stamp := time.Now().UTC().UnixMilli()
	assetRoot := staging.AssetRoot(s.dataDir)
	committed, commitErr := commitScreenTx(ctx, s.db, assetRoot, outcome.BatchID, item, mode, stamp, 1, usedNames, folderID)
	if commitErr != nil {
		s.discardBatch(outcome.BatchID)
		return fail(scada.SafeFailureMessage(commitErr))
	}
	s.finalizeBatch(outcome.BatchID)
	result.Status = "committed"
	result.Name = committed.Name
	result.ScreenID = committed.ID
	result.VersionID = committed.VersionID
	return result
}

// finalizeBatch marks the transient batch committed so it no longer counts
// against the staged-batch cap.
func (s *screenImportService) finalizeBatch(batchID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	state, err := importcommit.SelectBatchState(ctx, s.db, batchID)
	if err == nil && state.Status == "staged" {
		_, _ = importcommit.UpdateBatchCommitted(ctx, s.db, time.Now().UTC().UnixMilli(), batchID, state.Version)
	}
	if root, rootErr := staging.Root(s.dataDir); rootErr == nil {
		cleanupStaged(s.db, root, batchID)
	}
}
