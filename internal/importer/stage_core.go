package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mini-scada/internal/scada"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/imports"
	"mini-scada/internal/storage/staging"

	mgpstatus "mini-scada/internal/mgp/status"
)

// stageUploadRequest is one uploaded import source: a single MGP, HT JSON or
// ZIP archive plus the display mode the caller wants it converted for.
type stageUploadRequest struct {
	Filename string
	Data     []byte
	Mode     string
	Width    float64
	Height   float64
}

// stageError is the shared failure shape of the staging core: the HTTP adapter
// maps it onto the legacy error envelope, the screen-import service records it
// as the task failure reason.
type stageError struct {
	Status  int
	Code    string
	Message string
}

func (e *stageError) Error() string { return e.Message }

func stageFail(status int, code, message string) error {
	return &stageError{Status: status, Code: code, Message: message}
}

// stageUploadOutcome is everything the callers need after a successful stage:
// the batch identity, per-screen previews and the converter diagnostics.
type stageUploadOutcome struct {
	BatchID             string
	Kind                string
	Screens             []stagedScreen
	Diagnostics         []Diagnostic
	CandidateCount      int
	CandidateIssueCount int
	ConverterVersion    string
	Engine              string
	Isolation           string
	NeedsConfirmation   bool
	Status              string
}

// stageUpload converts one upload into a staged batch. It is the only import
// ingestion path: the legacy /imports/stage handler and the single-screen
// editor import service both run through here, so conversion, quota, staging
// and candidate semantics stay in one place.
func ingestUpload(ctx context.Context, db *sql.DB, dataDir string, req stageUploadRequest) (stageUploadOutcome, error) {
	select {
	case importWorker <- struct{}{}:
		defer func() { <-importWorker }()
	default:
		return stageUploadOutcome{}, stageFail(429, "IMPORT_BUSY", "导入任务正在运行")
	}
	mode := req.Mode
	if mode == "" {
		mode = "editable"
	}
	if mode != "editable" && mode != "appearance" && mode != "hybrid" {
		return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "画面模式无效")
	}
	data := req.Data
	if len(data) == 0 || int64(len(data)) > CurrentLimits().MaxArchiveBytes {
		return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "文件读取失败或过大")
	}
	// The worker serializes stage creation in this process. The transactional
	// check below remains authoritative across concurrent database writers.
	active, err := importcommit.CountStagedBatches(ctx, db)
	if err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "读取导入状态失败")
	}
	if active >= 10 {
		return stageUploadOutcome{}, stageFail(429, "LIMIT_EXCEEDED", "暂存批次已达上限，请取消不需要的批次")
	}
	kind := ""
	var input []ImportedScreen
	var batchDiagnostics []Diagnostic
	var mgp mgpOutput
	var stagedPNGs map[string][]byte
	switch strings.ToLower(filepath.Ext(req.Filename)) {
	case ".zip":
		kind = "ZIP"
		var result ArchiveResult
		result, err = readZIPForStage(data, mode, req.Width, req.Height)
		if err == nil {
			input = result.Screens
			batchDiagnostics = result.Diagnostics
			stagedPNGs = result.PNGData
		}
	case ".json":
		kind = "HT"
		var result Result
		result, err = ConvertHT(data, req.Width, req.Height, mode)
		if err == nil {
			input = []ImportedScreen{{Path: filepath.Base(req.Filename), Result: result}}
		}
	case ".mgp":
		kind = "MGP"
		mgp, err = runMGP(ctx, data, mode, dataDir)
		if err == nil {
			input = []ImportedScreen{{Path: filepath.Base(req.Filename), Result: mgp.Result}}
			if mode == "hybrid" && len(mgp.PreviewPNG) > 0 {
				stagedPNGs = map[string][]byte{"mgp-preview.png": mgp.PreviewPNG}
			}
		}
	default:
		return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "仅支持 MGP、HT JSON 或 ZIP")
	}
	if err != nil {
		if errors.Is(err, errZIPTooManyScreens) {
			return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "每批画面数量必须在 1 至 100 之间")
		}
		if errors.Is(err, errMGPEngineUnavailable) {
			return stageUploadOutcome{}, stageFail(503, "CONVERTER_UNAVAILABLE", err.Error())
		}
		return stageUploadOutcome{}, stageFail(422, "UNPROCESSABLE_ENTITY", err.Error())
	}
	if len(input) == 0 || len(input) > 100 {
		return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "每批画面数量必须在 1 至 100 之间")
	}
	sort.Slice(input, func(i, j int) bool { return input[i].Path < input[j].Path })
	if len(stagedPNGs) > 0 {
		var total int64
		for _, payload := range stagedPNGs {
			total += int64(len(payload))
		}
		if total > inlineMaxStoredBytes {
			return stageUploadOutcome{}, stageFail(413, "LIMIT_EXCEEDED", "背景图片存储超过导入配额")
		}
		for _, payload := range stagedPNGs {
			if _, err = StoreImage(staging.AssetRoot(dataDir), payload); err != nil {
				return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "背景图片存储失败")
			}
		}
	}
	imageBudget := newInlineImageBudget(staging.AssetRoot(dataDir))
	imageBudget.storageLimit = inlineMaxStoredBytes
	for i := range input {
		if ctx.Err() != nil {
			return stageUploadOutcome{}, ctx.Err()
		}
		input[i].Result, err = convertInlineImages(input[i].Result, imageBudget)
		if err != nil {
			if errors.Is(err, errInlineStorageQuota) {
				return stageUploadOutcome{}, stageFail(413, "LIMIT_EXCEEDED", "图片存储已达到导入配额，请联系管理员检查资源占用")
			}
			return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "内嵌图片处理失败，请检查图片格式和存储状态")
		}
	}
	if mode == "hybrid" && len(mgp.PreviewPNG) > 0 {
		cfg, format, decodeErr := image.DecodeConfig(bytes.NewReader(mgp.PreviewPNG))
		if decodeErr != nil || format != "png" || cfg.Width <= 0 || cfg.Height <= 0 {
			return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "转换预览背景图片无效")
		}
		scene, attachErr := attachPNGBackground(input[0].Result.Scene, mgp.PreviewPNG, cfg)
		if attachErr != nil {
			return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "转换预览背景附加失败")
		}
		input[0].Result.Scene = scene
		input[0].Result.ObjectCount++
		input[0].Result.Diagnostics = append(input[0].Result.Diagnostics, Diagnostic{Severity: "info", Code: "PNG_BACKGROUND", Message: "MGP 转换预览 PNG 已作为背景图片图元导入（请核对尺寸）"})
	}
	// Match companions only inside ZIPs. The MGP converter preview was
	// already attached above; its internal key is not a user filename.
	if kind == "ZIP" && mode != "editable" && len(stagedPNGs) > 0 {
		for i := range input {
			base := strings.TrimSuffix(input[i].Path, path.Ext(input[i].Path))
			payload, found := stagedPNGs[base]
			if !found {
				continue
			}
			cfg, format, decodeErr := image.DecodeConfig(bytes.NewReader(payload))
			if decodeErr != nil || format != "png" || cfg.Width <= 0 || cfg.Height <= 0 {
				return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "背景图片无效")
			}
			scene, attachErr := attachPNGBackground(input[i].Result.Scene, payload, cfg)
			if attachErr != nil {
				return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "背景图片附加失败")
			}
			input[i].Result.Scene = scene
			input[i].Result.ObjectCount++
			input[i].Result.Diagnostics = append(input[i].Result.Diagnostics, Diagnostic{Severity: "info", Code: "PNG_BACKGROUND", Message: "同名 PNG 已作为背景图片图元导入（请核对尺寸，动态图元覆盖在背景之上）: " + base + ".png"})
		}
	}
	batchID, err := stageID()
	if err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "创建暂存失败")
	}
	fileID, err := stageID()
	if err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "创建暂存失败")
	}
	root, err := staging.Root(dataDir)
	if err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "暂存目录不可用")
	}
	origRoot, err := staging.OriginalRoot(dataDir)
	if err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "原始导入目录不可用")
	}
	quotaBytes, quotaFiles := originalsQuota()
	usage, err := scanOriginalUsage(origRoot)
	if err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "统计原始导入用量失败")
	}
	if usage.Files+1 > quotaFiles || usage.Bytes+int64(len(data)) > quotaBytes {
		return stageUploadOutcome{}, stageFail(507, "QUOTA_EXCEEDED", "原始导入文件配额已满，请使用 scadactl imports -apply 清理过期原件")
	}
	// Preserve the originals quota check above, then validate the final scene
	// bytes (including image rewrites) before opening either output file. Keep
	// only canvas dimensions, not the decoded scenes.
	prepared, err := prepareStageScenes(ctx, input)
	if err != nil {
		return stageUploadOutcome{}, err
	}
	if err := ctx.Err(); err != nil {
		return stageUploadOutcome{}, err
	}
	written := make([]string, 0, len(input)+1)
	originalPath := filepath.Join(origRoot, batchID)
	originalFile, err := os.OpenFile(originalPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "保存原始导入文件失败")
	}
	_, writeErr := originalFile.Write(data)
	if writeErr == nil {
		writeErr = originalFile.Sync()
	}
	closeErr := originalFile.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(originalPath)
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "保存原始导入文件失败")
	}
	written = append(written, originalPath)
	committed := false
	defer func() {
		if !committed {
			for _, p := range written {
				_ = os.Remove(p)
			}
		}
	}()
	screens := make([]stagedScreen, 0, len(input))
	for i, item := range input {
		if err := ctx.Err(); err != nil {
			return stageUploadOutcome{}, err
		}
		id, err := stageID()
		if err != nil {
			return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "创建暂存失败")
		}
		p, _ := staging.Path(root, batchID, id)
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "写入暂存失败")
		}
		written = append(written, p)
		_, err = f.Write(item.Result.Scene)
		if err == nil {
			err = f.Sync()
		}
		closeScene := f.Close()
		if err != nil || closeScene != nil {
			return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "写入暂存失败")
		}
		sum := sha256.Sum256(item.Result.Scene)
		prepared[i].stagingKey = hex.EncodeToString(sum[:])
		name := strings.TrimSuffix(path.Base(item.Path), path.Ext(item.Path))
		if name == "" {
			name = "导入画面"
		}
		screens = append(screens, stagedScreen{ID: id, SourcePath: item.Path, Name: name, ObjectCount: item.Result.ObjectCount, Diagnostics: item.Result.Diagnostics, Scene: item.Result.Scene})
	}
	batchDiagnostics = append(batchDiagnostics, Diagnostic{Severity: "info", Code: "SOURCE_RETAINED", Message: "原始上传文件已按批次不可变保留，可在导入页下载核对；未识别图元仍以占位和诊断保留"})
	digest := sha256.Sum256(data)
	originalSHA := hex.EncodeToString(digest[:])
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "创建导入批次失败")
	}
	defer tx.Rollback()
	active, err = importcommit.CountStagedBatches(ctx, tx)
	if err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "读取导入状态失败")
	}
	if active >= 10 {
		return stageUploadOutcome{}, stageFail(429, "LIMIT_EXCEEDED", "暂存批次已达上限，请取消不需要的批次")
	}
	now := time.Now().UTC().UnixMilli()
	err = importcommit.InsertBatch(ctx, tx, importcommit.Batch{ID: batchID, Kind: kind, Mode: mode, ConflictPolicy: "skip", Status: "staged", ConverterVersion: mgp.Version, CreatedMS: now, UpdatedMS: now})
	if err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "保存导入批次失败")
	}
	err = importcommit.InsertImportFile(ctx, tx, importcommit.ImportFile{ID: fileID, BatchID: batchID, Name: filepath.Base(req.Filename), RelativePath: "upload", SHA256: originalSHA, SizeBytes: int64(len(data)), StorageKey: "originals/" + batchID, Status: "staged"})
	if err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "保存导入文件失败")
	}
	for i, item := range screens {
		meta := prepared[i]
		err = importcommit.InsertImportScreen(ctx, tx, importcommit.ImportScreen{ID: item.ID, FileID: fileID, SourcePath: item.SourcePath, Name: item.Name, Width: meta.width, Height: meta.height, StagingKey: meta.stagingKey, Status: "staged"})
		if err != nil {
			return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "保存画面暂存失败")
		}
		for _, d := range item.Diagnostics {
			if err = recordDiagnostic(ctx, tx, batchID, fileID, item.ID, d); err != nil {
				return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "保存诊断失败")
			}
		}
	}
	for _, d := range batchDiagnostics {
		if err = recordDiagnostic(ctx, tx, batchID, fileID, "", d); err != nil {
			return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "保存诊断失败")
		}
	}
	if kind == "MGP" {
		for _, raw := range mgp.Candidates.Points {
			var candidate struct {
				Name       string   `json:"name"`
				X          *float64 `json:"x"`
				Y          *float64 `json:"y"`
				Source     string   `json:"source"`
				Confidence string   `json:"confidence"`
				ObjectID   any      `json:"object_id"`
			}
			if len(raw) > 65536 || json.Unmarshal(raw, &candidate) != nil || strings.TrimSpace(candidate.Name) == "" || len(candidate.Name) > 1024 || len(candidate.Source) > 1024 || len(candidate.Confidence) > 128 {
				return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "转换器候选点格式无效")
			}
			var objectID any
			if candidate.ObjectID != nil {
				objectID = fmt.Sprint(candidate.ObjectID)
				if len(objectID.(string)) > 1024 {
					return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "转换器候选点来源无效")
				}
			}
			if candidate.Confidence == "" {
				candidate.Confidence = "unknown"
			}
			candidateID, e := stageID()
			if e != nil {
				return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "保存候选点失败")
			}
			err = importcommit.InsertCandidate(ctx, tx, importcommit.Candidate{ID: candidateID, ImportScreenID: screens[0].ID, SourceObjectID: objectID, Name: candidate.Name, X: candidate.X, Y: candidate.Y, Source: candidate.Source, Confidence: candidate.Confidence, DetailsJSON: string(raw), Status: "pending"})
			if err != nil {
				return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "保存候选点失败")
			}
		}
		// The converter also supplies these issues in its rich diagnostic
		// report. Only persist candidate-only entries as the legacy fallback.
		for _, raw := range mgp.unreportedCandidateIssues {
			if len(raw) > 65536 || !json.Valid(raw) {
				return stageUploadOutcome{}, stageFail(400, "IMPORT_INVALID", "转换器未解析项无效")
			}
			err = imports.Insert(ctx, tx, imports.Diagnostic{BatchID: batchID, FileID: imports.Ref(fileID), ImportScreenID: imports.Ref(screens[0].ID), Severity: "warning", Code: "MGP_POINT_ISSUE", Message: "候选点存在未解析内容", DetailsJSON: string(raw)})
			if err != nil {
				return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "保存未解析项失败")
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return stageUploadOutcome{}, stageFail(500, "INTERNAL_ERROR", "提交暂存失败")
	}
	committed = true
	engine, _ := mgpstatus.EngineFromEnv()
	isolation, _ := mgpstatus.IsolationFromEnv()
	statusText := "ok"
	partial := false
	for _, d := range batchDiagnostics {
		if d.Code == "MGP_PARTIAL" {
			partial = true
		}
	}
	if kind == "MGP" && (partial || len(mgp.Candidates.Points) > 0) {
		statusText = "partial"
	}
	return stageUploadOutcome{
		BatchID:             batchID,
		Kind:                kind,
		Screens:             screens,
		Diagnostics:         batchDiagnostics,
		CandidateCount:      len(mgp.Candidates.Points),
		CandidateIssueCount: len(mgp.Candidates.Issues),
		ConverterVersion:    mgp.Version,
		Engine:              engine,
		Isolation:           isolation,
		NeedsConfirmation:   len(mgp.Candidates.Points) > 0,
		Status:              statusText,
	}, nil
}

// This is a batch cap on the sum of final scene JSON bytes, separate
// from the per-scene validation limit.
const stageSceneBytesLimit = 32 << 20

type preparedStageScene struct {
	width, height float64
	stagingKey    string
}

func prepareStageScenes(ctx context.Context, input []ImportedScreen) ([]preparedStageScene, error) {
	prepared := make([]preparedStageScene, len(input))
	total := 0
	for i, item := range input {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		scene, err := scada.Validate(item.Result.Scene)
		if err != nil {
			return nil, stageFail(400, "IMPORT_INVALID", "转换后的画面校验失败："+err.Error())
		}
		// Keep validation before the incremental cap so an invalid scene
		// is still a 400 at the position where it is first encountered.
		if len(item.Result.Scene) > stageSceneBytesLimit-total {
			return nil, stageFail(413, "LIMIT_EXCEEDED", "转换结果超过 32 MiB")
		}
		total += len(item.Result.Scene)
		prepared[i] = preparedStageScene{width: scene.Canvas.Width, height: scene.Canvas.Height}
	}
	return prepared, nil
}

// asStageError unwraps the shared failure shape for HTTP and task adapters.
func asStageError(err error) *stageError {
	var se *stageError
	if errors.As(err, &se) {
		return se
	}
	return nil
}
