package importer

import (
	"context"

	"database/sql"

	"encoding/json"
	"errors"

	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"mini-scada/internal/assets"
	"mini-scada/internal/assets/lifecycle"
	"mini-scada/internal/idempotency"
	"mini-scada/internal/scada"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/imports"
	"mini-scada/internal/storage/staging"
)

var perScreenWorker = make(chan struct{}, 1)

// perScreenChoice is a commit target with an optional name/slug conflict policy.
// Supported policies: "" or "fail" (default), "skip" and "rename".
type perScreenChoice struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Slug         string `json:"slug"`
	NameConflict string `json:"nameConflict,omitempty"`
	// ExpectedScreenVersion pins the overwrite target: when set, the commit
	// fails instead of replacing a draft that changed after the caller read it.
	ExpectedScreenVersion *int64 `json:"expectedScreenVersion,omitempty"`
}

// markScreenSkipped records a requested skip without aborting the batch.
func markScreenSkipped(ctx context.Context, db *sql.DB, batchID, screenID, message string) {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return
	}
	defer tx.Rollback()
	if e = importcommit.UpdateImportScreenSkipped(ctx, tx, screenID); e != nil {
		return
	}
	_ = imports.Insert(ctx, tx, imports.Diagnostic{BatchID: batchID, ImportScreenID: imports.Ref(screenID), Severity: "info", Code: "COMMIT_SKIPPED", Message: message})
	_ = tx.Commit()
}

// screenCommitFailure is one per-screen outcome of a partial commit.
type screenCommitFailure struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	Status    string `json:"status"`
	Message   string `json:"message,omitempty"`
	VersionID string `json:"versionId,omitempty"`
	ScreenID  string `json:"screenId,omitempty"`
}

// perScreenConflict reports whether a name in the target folder or a globally
// unique slug is already taken.
func perScreenConflict(ctx context.Context, db *sql.DB, name, slug, folderID string) (bool, bool, error) {
	normalized := cases.Fold().String(norm.NFC.String(name))
	existing, err := importcommit.SelectSiblingNames(ctx, db, folderID)
	if err != nil {
		return false, false, err
	}
	nameConflict := false
	for _, candidate := range existing {
		if cases.Fold().String(norm.NFC.String(candidate)) == normalized {
			nameConflict = true
		}
	}
	slugCount, err := importcommit.CountScreensBySlug(ctx, db, slug)
	if err != nil {
		return false, false, err
	}
	return nameConflict, slugCount > 0, nil
}

// uniqueScreenChoice appends a numeric suffix until both the name and slug are
// free. It never exceeds the same 120-byte name and slug shape used on input.
func uniqueScreenChoice(ctx context.Context, db *sql.DB, choice screenChoice, nameConflict, slugConflict bool, folderID string) (screenChoice, error) {
	for suffix := 2; suffix <= 100; suffix++ {
		name := choice.Name
		if nameConflict {
			name = choice.Name + " (" + strconv.Itoa(suffix) + ")"
			if len(name) > 120 {
				continue
			}
		}
		slug := choice.Slug
		if slugConflict {
			slug = choice.Slug + "-" + strconv.Itoa(suffix)
			if len(slug) > 80 {
				suffixText := "-" + strconv.Itoa(suffix)
				slug = strings.TrimRight(choice.Slug[:80-len(suffixText)], "-") + suffixText
			}
			if !stageSlugPattern.MatchString(slug) {
				continue
			}
		}
		nameConflict, slugConflict, err := perScreenConflict(ctx, db, name, slug, folderID)
		if err != nil {
			return screenChoice{}, err
		}
		if !nameConflict && !slugConflict {
			return screenChoice{ID: choice.ID, Name: name, Slug: slug}, nil
		}
	}
	return screenChoice{}, errors.New("无法生成唯一画面名称或访问标识")
}

// verifyCommitImages re-reads the staged screen's image files while the caller
// holds the asset lifecycle lock and matches them with the metadata validated
// when the commit request was accepted. A missing, truncated or tampered file
// fails this per-screen commit closed instead of registering a version_assets
// row that points at no file.
func verifyCommitImages(root string, images []assets.Image) error {
	for _, image := range images {
		_, meta, e := assets.LoadImage(root, image.Hash)
		if e != nil || meta.MIME != image.MIME || meta.Size != image.Size {
			return errors.New("暂存图片在提交前已不可用或被修改，请重新导入")
		}
	}
	return nil
}

// commitScreenOverwriteTx verifies the staged image files under the asset
// lifecycle lock, then replaces the draft of an existing root screen with the
// imported scene. The published snapshot stays untouched and the old draft
// version remains in history, so an overwrite is recoverable from the version
// list.
func commitScreenOverwriteTx(ctx context.Context, db *sql.DB, assetRoot, batchID, stagingKey string, item pendingScene, mode string, stamp int64, expectedVersion int, target importcommit.ScreenRef, casVersion int64) (committedScreen, error) {
	if len(item.images) == 0 {
		return commitScreenOverwriteTxLocked(ctx, db, batchID, stagingKey, item, mode, stamp, expectedVersion, target, casVersion)
	}
	var out committedScreen
	e := lifecycle.WithLock(ctx, assetRoot, func() error {
		if verifyErr := verifyCommitImages(assetRoot, item.images); verifyErr != nil {
			return verifyErr
		}
		var inner error
		out, inner = commitScreenOverwriteTxLocked(ctx, db, batchID, stagingKey, item, mode, stamp, expectedVersion, target, casVersion)
		return inner
	})
	return out, e
}

// commitScreenOverwriteTxLocked is the overwrite body; the wrapper above holds
// the asset lifecycle lock for screens that reference asset files. The target
// was resolved once before the batch loop; the draft update is a CAS against
// the version observed at that point so concurrent edits cannot be clobbered.
func commitScreenOverwriteTxLocked(ctx context.Context, db *sql.DB, batchID, stagingKey string, item pendingScene, mode string, stamp int64, expectedVersion int, target importcommit.ScreenRef, casVersion int64) (committedScreen, error) {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return committedScreen{}, e
	}
	defer tx.Rollback()
	state, e := importcommit.SelectBatchState(ctx, tx, batchID)
	if e != nil || state.Status != "staged" || state.Version != expectedVersion {
		return committedScreen{}, errors.New("批次状态或版本已变化")
	}
	storedHash, e := importcommit.SelectStagedScreenStagingKey(ctx, tx, item.choice.ID, batchID)
	if e != nil || storedHash != item.hash {
		return committedScreen{}, errors.New("暂存画面状态已变化")
	}
	raw, scene, sceneHash, e := applyConfirmedMappings(ctx, tx, item.choice.ID, item.raw, item.scene)
	if e != nil {
		return committedScreen{}, errors.New("已确认映射或测点已变化")
	}
	versionID, e := stageID()
	if e != nil {
		return committedScreen{}, e
	}
	revision, e := importcommit.SelectNextVersionRevision(ctx, tx, target.ID)
	if e != nil {
		return committedScreen{}, e
	}
	if e = importcommit.InsertScreenVersion(ctx, tx, importcommit.ScreenVersion{ID: versionID, ScreenID: target.ID, Revision: revision, SceneJSON: string(raw), SceneSHA256: sceneHash, CreatedMS: stamp, Note: "import-overwrite"}); e != nil {
		return committedScreen{}, e
	}
	for _, image := range item.images {
		if e = assets.RegisterImage(ctx, tx, image, versionID, "image", stamp); e != nil {
			return committedScreen{}, e
		}
	}
	for _, object := range scene.Objects {
		for _, binding := range object.Bindings {
			for _, pointID := range binding.PointIDs {
				if e = importcommit.InsertVersionBinding(ctx, tx, versionID, object.ID, binding.Property, pointID); e != nil {
					return committedScreen{}, e
				}
			}
		}
	}
	// Imported navigate actions must produce the same runtime links the editor
	// writes; missing targets become warnings instead of blocking the overwrite.
	if e = persistActionReferences(ctx, tx, batchID, item.choice.ID, versionID, scene); e != nil {
		return committedScreen{}, e
	}
	n, e := importcommit.UpdateScreenDraftVersionBump(ctx, tx, versionID, stamp, target.ID, casVersion)
	if e != nil {
		return committedScreen{}, e
	}
	if n != 1 {
		return committedScreen{}, errors.New("目标画面版本已变化，请刷新后重试")
	}
	if e = importcommit.UpdateImportScreenCommitted(ctx, tx, target.ID, versionID, item.choice.ID); e != nil {
		return committedScreen{}, e
	}
	if e = tx.Commit(); e != nil {
		return committedScreen{}, e
	}
	return committedScreen{ID: target.ID, VersionID: versionID, Name: target.Name, Slug: target.Slug}, nil
}

// commitScreenTx verifies the staged image files under the asset lifecycle
// lock, then commits one staged screen inside its own transaction. The caller
// that needs per-screen partial success can keep earlier screens and record the
// failure of this one without leaving a half-written screen.
func commitScreenTx(ctx context.Context, db *sql.DB, assetRoot, batchID string, item pendingScene, mode string, stamp int64, expectedVersion int, usedNames map[string]bool, folderID string) (committedScreen, error) {
	if len(item.images) == 0 {
		return commitScreenTxLocked(ctx, db, batchID, item, mode, stamp, expectedVersion, usedNames, folderID)
	}
	var out committedScreen
	e := lifecycle.WithLock(ctx, assetRoot, func() error {
		if verifyErr := verifyCommitImages(assetRoot, item.images); verifyErr != nil {
			return verifyErr
		}
		var inner error
		out, inner = commitScreenTxLocked(ctx, db, batchID, item, mode, stamp, expectedVersion, usedNames, folderID)
		return inner
	})
	return out, e
}

// commitScreenTxLocked is the new-screen commit body; the wrapper above holds
// the asset lifecycle lock for screens that reference asset files.
func commitScreenTxLocked(ctx context.Context, db *sql.DB, batchID string, item pendingScene, mode string, stamp int64, expectedVersion int, usedNames map[string]bool, folderID string) (committedScreen, error) {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return committedScreen{}, e
	}
	defer tx.Rollback()
	state, e := importcommit.SelectBatchState(ctx, tx, batchID)
	if e != nil || state.Status != "staged" || state.Version != expectedVersion {
		return committedScreen{}, errors.New("批次状态或版本已变化")
	}
	storedHash, e := importcommit.SelectStagedScreenStagingKey(ctx, tx, item.choice.ID, batchID)
	if e != nil || storedHash != item.hash {
		return committedScreen{}, errors.New("暂存画面状态已变化")
	}
	// Name conflicts are checked inside the screen transaction against the root
	// folder and against screens already created by this run.
	normalized := cases.Fold().String(norm.NFC.String(item.choice.Name))
	if usedNames[normalized] {
		return committedScreen{}, errors.New("本次提交中画面名称重复")
	}
	// Compare NFC/case-folded names across root screens and folders, matching
	// the all-or-nothing handler rather than trusting only the stored name_norm.
	existing, e := importcommit.SelectSiblingNames(ctx, tx, folderID)
	if e != nil {
		return committedScreen{}, e
	}
	conflict := false
	for _, candidate := range existing {
		if cases.Fold().String(norm.NFC.String(candidate)) == normalized {
			conflict = true
		}
	}
	if conflict {
		return committedScreen{}, errors.New("同级画面名称已存在")
	}
	raw, scene, sceneHash, e := applyConfirmedMappings(ctx, tx, item.choice.ID, item.raw, item.scene)
	if e != nil {
		return committedScreen{}, errors.New("已确认映射或测点已变化")
	}
	screenID, e := stageID()
	if e != nil {
		return committedScreen{}, e
	}
	versionID, e := stageID()
	if e != nil {
		return committedScreen{}, e
	}
	if e = importcommit.InsertScreen(ctx, tx, importcommit.Screen{ID: screenID, Name: item.choice.Name, NameNorm: normalized, Slug: item.choice.Slug, Mode: mode, FolderID: folderID, CreatedMS: stamp, UpdatedMS: stamp}); e != nil {
		return committedScreen{}, errors.New("画面名称或标识已存在")
	}
	if e = importcommit.InsertScreenVersion(ctx, tx, importcommit.ScreenVersion{ID: versionID, ScreenID: screenID, Revision: 1, SceneJSON: string(raw), SceneSHA256: sceneHash, CreatedMS: stamp, Note: "import"}); e != nil {
		return committedScreen{}, e
	}
	for _, image := range item.images {
		if e = assets.RegisterImage(ctx, tx, image, versionID, "image", stamp); e != nil {
			return committedScreen{}, e
		}
	}
	for _, object := range scene.Objects {
		for _, binding := range object.Bindings {
			for _, pointID := range binding.PointIDs {
				if e = importcommit.InsertVersionBinding(ctx, tx, versionID, object.ID, binding.Property, pointID); e != nil {
					return committedScreen{}, e
				}
			}
		}
	}
	// Imported navigate actions must produce the same runtime links the editor
	// writes; missing targets become warnings instead of blocking the commit.
	if e = persistActionReferences(ctx, tx, batchID, item.choice.ID, versionID, scene); e != nil {
		return committedScreen{}, e
	}
	if e = importcommit.UpdateScreenDraft(ctx, tx, versionID, screenID); e != nil {
		return committedScreen{}, e
	}
	if e = importcommit.UpdateImportScreenCommitted(ctx, tx, screenID, versionID, item.choice.ID); e != nil {
		return committedScreen{}, e
	}
	if e = tx.Commit(); e != nil {
		return committedScreen{}, e
	}
	usedNames[normalized] = true
	return committedScreen{ID: screenID, VersionID: versionID, Name: item.choice.Name, Slug: item.choice.Slug}, nil
}

// markScreenFailed records the failure of one screen without aborting the rest
// of the batch, and stores a diagnostic for the operator.
func markScreenFailed(ctx context.Context, db *sql.DB, batchID, screenID, message string) {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return
	}
	defer tx.Rollback()
	if e = importcommit.UpdateImportScreenFailed(ctx, tx, screenID); e != nil {
		return
	}
	_ = imports.Insert(ctx, tx, imports.Diagnostic{BatchID: batchID, ImportScreenID: imports.Ref(screenID), Severity: "error", Code: "COMMIT_FAILED", Message: message})
	_ = tx.Commit()
}

// registerPerScreenCommit adds the partial-success commit strategy. The default
// commit endpoint remains all-or-nothing so existing clients keep exactly-one
// outcome semantics.
func registerPerScreenCommit(group *gin.RouterGroup, db *sql.DB, dataDir string) {
	group.POST("/imports/:id/commit/per-screen", func(c *gin.Context) {
		select {
		case perScreenWorker <- struct{}{}:
			defer func() { <-perScreenWorker }()
		default:
			stageErr(c, 429, "IMPORT_BUSY", "导入提交繁忙，请稍后重试")
			return
		}
		batchID := c.Param("id")
		if !staging.ValidID(batchID) {
			stageErr(c, 400, "IMPORT_INVALID", "批次 ID 无效")
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
		reqBody, e := io.ReadAll(c.Request.Body)
		if e != nil {
			stageErr(c, 400, "IMPORT_INVALID", "确认参数无效")
			return
		}
		var request struct {
			ExpectedVersion int               `json:"expectedVersion"`
			Screens         []perScreenChoice `json:"screens"`
			PartIndex       int               `json:"partIndex,omitempty"`
			PartTotal       int               `json:"partTotal,omitempty"`
			FolderID        string            `json:"folderId,omitempty"`
		}
		if json.Unmarshal(reqBody, &request) != nil || request.ExpectedVersion < 1 || len(request.Screens) == 0 || len(request.Screens) > 100 {
			stageErr(c, 400, "IMPORT_INVALID", "确认参数无效")
			return
		}
		partTotal := request.PartTotal
		partIndex := request.PartIndex
		if partTotal == 0 && partIndex == 0 {
			partTotal, partIndex = 1, 1
		}
		if partTotal < 1 || partTotal > 1000 || partIndex < 1 || partIndex > partTotal {
			stageErr(c, 400, "IMPORT_INVALID", "分批参数无效")
			return
		}
		if request.FolderID != "" {
			if !staging.ValidID(request.FolderID) {
				stageErr(c, 400, "IMPORT_INVALID", "目标目录无效")
				return
			}
			exists, e := folderExists(c.Request.Context(), db, request.FolderID)
			if e != nil || !exists {
				stageErr(c, 400, "IMPORT_INVALID", "目标目录不存在")
				return
			}
		}
		lastPart := partIndex == partTotal
		idemKey := c.GetHeader("Idempotency-Key")
		if idemKey != "" && !idempotency.Valid(idemKey) {
			stageErr(c, 400, "IMPORT_INVALID", "Idempotency-Key 无效")
			return
		}
		digest := idempotency.Digest(reqBody)
		if idemKey != "" {
			if stored, conflict, err := idempotency.Try(c.Request.Context(), db, "imports-commit", idemKey, digest); err != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "幂等记录读取失败")
				return
			} else if conflict {
				stageErr(c, 409, "CONFLICT", "Idempotency-Key 已用于不同请求")
				return
			} else if stored != nil {
				var data any
				_ = json.Unmarshal(stored, &data)
				c.JSON(200, gin.H{"data": data, "requestId": c.GetString("requestId")})
				return
			}
		}
		seen, names, slugs := map[string]bool{}, map[string]bool{}, map[string]bool{}
		strategies := make([]string, len(request.Screens))
		for i := range request.Screens {
			v := &request.Screens[i]
			v.Name = strings.TrimSpace(v.Name)
			if !staging.ValidID(v.ID) || v.Name == "" || len(v.Name) > 120 || !stageSlugPattern.MatchString(v.Slug) || seen[v.ID] {
				stageErr(c, 400, "IMPORT_INVALID", "画面名称、标识或选择无效")
				return
			}
			if v.NameConflict != "" && v.NameConflict != "fail" && v.NameConflict != "skip" && v.NameConflict != "rename" && v.NameConflict != "overwrite" {
				stageErr(c, 400, "IMPORT_INVALID", "冲突策略无效")
				return
			}
			if v.ExpectedScreenVersion != nil && *v.ExpectedScreenVersion < 0 {
				stageErr(c, 400, "IMPORT_INVALID", "目标画面版本无效")
				return
			}
			strategies[i] = v.NameConflict
			n := cases.Fold().String(norm.NFC.String(v.Name))
			if names[n] || slugs[v.Slug] {
				stageErr(c, 409, "CONFLICT", "画面名称或标识重复")
				return
			}
			seen[v.ID] = true
			names[n] = true
			slugs[v.Slug] = true
		}
		root, e := staging.Root(dataDir)
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "暂存目录不可用")
			return
		}
		assetRoot := staging.AssetRoot(dataDir)
		batch, e := importcommit.SelectBatch(c.Request.Context(), db, batchID)
		if errors.Is(e, sql.ErrNoRows) {
			stageErr(c, 404, "NOT_FOUND", "导入批次不存在")
			return
		} else if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取导入批次失败")
			return
		}
		mode := batch.Mode
		if batch.Status != "staged" || batch.Version != request.ExpectedVersion {
			stageErr(c, 409, "CONFLICT", "导入批次状态或版本已变化")
			return
		}
		pending := make([]pendingScene, 0, len(request.Screens))
		imageCache := make(map[string]assets.Image)
		var batchPixels, batchBytes int64
		for _, screenChoiceIn := range request.Screens {
			choice := screenChoice{ID: screenChoiceIn.ID, Name: screenChoiceIn.Name, Slug: screenChoiceIn.Slug}
			hash, e := importcommit.SelectStagedScreenStagingKey(c.Request.Context(), db, choice.ID, batchID)
			if e != nil {
				stageErr(c, 400, "IMPORT_INVALID", "画面不属于此暂存批次")
				return
			}
			raw, scene, err := readStagedScene(root, batchID, choice.ID, hash)
			if err != nil || scene.Mode != mode {
				stageErr(c, 400, "IMPORT_INVALID", "暂存画面无效、已损坏或不匹配")
				return
			}
			if len(scene.Assets) > 32 {
				stageErr(c, 400, "IMPORT_INVALID", "画面图片数量超限")
				return
			}
			images := make([]assets.Image, 0, len(scene.Assets))
			var scenePixels, sceneBytes int64
			for _, ref := range scene.Assets {
				meta, found := imageCache[ref.Hash]
				if !found {
					if len(imageCache) >= 64 {
						stageErr(c, 400, "IMPORT_INVALID", "导入批次图片数量超限")
						return
					}
					var loadErr error
					_, meta, loadErr = assets.LoadImage(staging.AssetRoot(dataDir), ref.Hash)
					if loadErr != nil || int64(meta.Width)*int64(meta.Height) > 16000000 {
						stageErr(c, 400, "IMPORT_INVALID", "暂存图片不可用或尺寸超限")
						return
					}
					batchPixels += int64(meta.Width) * int64(meta.Height)
					batchBytes += meta.Size
					if batchPixels > 64000000 || batchBytes > 64<<20 {
						stageErr(c, 400, "IMPORT_INVALID", "导入批次图片大小或像素超限")
						return
					}
					imageCache[ref.Hash] = meta
				}
				if meta.MIME != ref.MIME {
					stageErr(c, 400, "IMPORT_INVALID", "暂存图片类型不匹配")
					return
				}
				scenePixels += int64(meta.Width) * int64(meta.Height)
				sceneBytes += meta.Size
				if scenePixels > 32000000 || sceneBytes > 128<<20 {
					stageErr(c, 400, "IMPORT_INVALID", "画面图片大小或像素超限")
					return
				}
				images = append(images, meta)
			}
			pending = append(pending, pendingScene{choice: choice, hash: hash, raw: raw, scene: scene, images: images, targetVersion: screenChoiceIn.ExpectedScreenVersion})
		}
		stamp := time.Now().UTC().UnixMilli()
		usedNames := map[string]bool{}
		results := make([]screenCommitFailure, 0, len(pending))
		failed, skipped := 0, 0
		for index, item := range pending {
			strategy := strategies[index]
			if strategy != "skip" && strategy != "rename" && strategy != "overwrite" {
				strategy = "fail"
			}
			if strategy == "overwrite" {
				resolved, resolveErr := importcommit.SelectScreenByFolderAndSlug(c.Request.Context(), db, request.FolderID, item.choice.Slug)
				if errors.Is(resolveErr, sql.ErrNoRows) {
					failed++
					message := "覆盖目标不存在：没有相同访问标识的画面"
					markScreenFailed(c.Request.Context(), db, batchID, item.choice.ID, message)
					results = append(results, screenCommitFailure{ID: item.choice.ID, Name: item.choice.Name, Slug: item.choice.Slug, Status: "failed", Message: message})
					continue
				} else if resolveErr != nil {
					stageErr(c, 500, "INTERNAL_ERROR", "读取覆盖目标失败")
					return
				}
				// Overwrite resolves the target once here and commits against
				// that immutable ID; the draft update is a CAS on this version.
				casVersion := resolved.Version
				if item.targetVersion != nil {
					if *item.targetVersion != resolved.Version {
						failed++
						message := "目标画面版本已变化，请刷新后重试"
						markScreenFailed(c.Request.Context(), db, batchID, item.choice.ID, message)
						results = append(results, screenCommitFailure{ID: item.choice.ID, Name: item.choice.Name, Slug: item.choice.Slug, Status: "failed", Message: message})
						continue
					}
					casVersion = *item.targetVersion
				}
				target, overwriteErr := commitScreenOverwriteTx(c.Request.Context(), db, assetRoot, batchID, item.hash, item, mode, stamp, request.ExpectedVersion, resolved, casVersion)
				if overwriteErr != nil {
					failed++
					message := scada.SafeFailureMessage(overwriteErr)
					markScreenFailed(c.Request.Context(), db, batchID, item.choice.ID, message)
					results = append(results, screenCommitFailure{ID: item.choice.ID, Name: item.choice.Name, Slug: item.choice.Slug, Status: "failed", Message: message})
					continue
				}
				results = append(results, screenCommitFailure{ID: item.choice.ID, Name: target.Name, Slug: target.Slug, Status: "committed", Message: "已覆盖既有画面草稿；旧版本仍在版本列表", ScreenID: target.ID, VersionID: target.VersionID})
				continue
			}
			if strategy != "fail" {
				nameConflict, slugConflict, conflictErr := perScreenConflict(c.Request.Context(), db, item.choice.Name, item.choice.Slug, request.FolderID)
				if conflictErr != nil {
					stageErr(c, 500, "INTERNAL_ERROR", "检查画面冲突失败")
					return
				}
				if nameConflict || slugConflict {
					if strategy == "skip" {
						skipped++
						markScreenSkipped(c.Request.Context(), db, batchID, item.choice.ID, "目标画面名称或访问标识已存在，已按策略跳过")
						results = append(results, screenCommitFailure{ID: item.choice.ID, Name: item.choice.Name, Slug: item.choice.Slug, Status: "skipped", Message: "目标画面名称或访问标识已存在，已按策略跳过"})
						continue
					}
					renamed, renameErr := uniqueScreenChoice(c.Request.Context(), db, item.choice, nameConflict, slugConflict, request.FolderID)
					if renameErr != nil {
						failed++
						message := scada.SafeFailureMessage(renameErr)
						markScreenFailed(c.Request.Context(), db, batchID, item.choice.ID, message)
						results = append(results, screenCommitFailure{ID: item.choice.ID, Name: item.choice.Name, Slug: item.choice.Slug, Status: "failed", Message: message})
						continue
					}
					item.choice = renamed
				}
			}
			screen, err := commitScreenTx(c.Request.Context(), db, assetRoot, batchID, item, mode, stamp, request.ExpectedVersion, usedNames, request.FolderID)
			if err != nil {
				failed++
				message := scada.SafeFailureMessage(err)
				markScreenFailed(c.Request.Context(), db, batchID, item.choice.ID, message)
				results = append(results, screenCommitFailure{ID: item.choice.ID, Name: item.choice.Name, Slug: item.choice.Slug, Status: "failed", Message: message})
				continue
			}
			results = append(results, screenCommitFailure{ID: item.choice.ID, Name: item.choice.Name, Slug: item.choice.Slug, Status: "committed", ScreenID: screen.ID, VersionID: screen.VersionID})
		}
		if !lastPart {
			tx, e := db.BeginTx(c.Request.Context(), nil)
			if e != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "导入提交失败")
				return
			}
			defer tx.Rollback()
			n, e := importcommit.UpdateBatchVersion(c.Request.Context(), tx, stamp, batchID, request.ExpectedVersion)
			if e != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "保存导入状态失败")
				return
			}
			if n != 1 {
				stageErr(c, 409, "CONFLICT", "导入批次状态已变化")
				return
			}
			response := gin.H{"version": request.ExpectedVersion + 1, "screens": results, "committed": len(results) - failed - skipped, "failed": failed, "skipped": skipped, "final": false, "partIndex": partIndex, "partTotal": partTotal}
			if idemKey != "" {
				if e = idempotency.Save(c.Request.Context(), tx, "imports-commit", idemKey, digest, response); e != nil {
					stageErr(c, 500, "INTERNAL_ERROR", "导入提交失败")
					return
				}
			}
			if e = tx.Commit(); e != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "导入提交失败")
				return
			}
			c.JSON(200, gin.H{"data": response, "requestId": c.GetString("requestId")})
			return
		}
		tx, e := db.BeginTx(c.Request.Context(), nil)
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "导入提交失败")
			return
		}
		defer tx.Rollback()
		if e = importcommit.UpdateImportScreensSkippedByBatch(c.Request.Context(), tx, batchID); e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "保存导入状态失败")
			return
		}
		n, e := importcommit.UpdateBatchCommitted(c.Request.Context(), tx, stamp, batchID, request.ExpectedVersion)
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "保存导入状态失败")
			return
		}
		if n != 1 {
			stageErr(c, 409, "CONFLICT", "导入批次状态已变化")
			return
		}
		response := gin.H{"version": request.ExpectedVersion + 1, "screens": results, "committed": len(results) - failed - skipped, "failed": failed, "skipped": skipped, "final": true, "partIndex": partIndex, "partTotal": partTotal}
		if idemKey != "" {
			if e = idempotency.Save(c.Request.Context(), tx, "imports-commit", idemKey, digest, response); e != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "导入提交失败")
				return
			}
		}
		if e = tx.Commit(); e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "导入提交失败")
			return
		}
		cleanupStaged(db, root, batchID)
		c.JSON(200, gin.H{"data": response, "requestId": c.GetString("requestId")})
	})
}

// per-screen commit keeps earlier successes on later failures
