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
	"os"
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
	"mini-scada/internal/storage/staging"
)

type pendingScene struct {
	choice screenChoice
	hash   string
	raw    []byte
	scene  *scada.Scene
	images []assets.Image
	// targetVersion is the caller-supplied overwrite CAS version (optional).
	targetVersion *int64
}

// readStagedScene only opens a generated path, checks it is a bounded regular
// file, and verifies its original digest before using it in a transaction.
func readStagedScene(root, batchID, screenID, expectedHash string) ([]byte, *scada.Scene, error) {
	filename, e := staging.Path(root, batchID, screenID)
	if e != nil {
		return nil, nil, e
	}
	info, e := os.Lstat(filename)
	if e != nil {
		return nil, nil, e
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxJSON {
		return nil, nil, errors.New("invalid staging file")
	}
	f, e := os.Open(filename)
	if e != nil {
		return nil, nil, e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, MaxJSON+1))
	if e != nil || len(raw) > MaxJSON {
		return nil, nil, errors.New("cannot read staged scene")
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != expectedHash {
		return nil, nil, errors.New("staged scene checksum mismatch")
	}
	scene, e := scada.Validate(raw)
	if e != nil {
		return nil, nil, e
	}
	// Bindings and actions are validated by scada.Validate and are preserved:
	// rejecting them made an exported screen with bindings/actions impossible to
	// reimport. They are data interpreted client-side, not server-side execution.
	// Navigate actions are additionally persisted to version_links at commit time
	// when the target screen exists (see persistActionReferences); a missing
	// target becomes a warning diagnostic instead of a fabricated link.
	_ = scene
	return raw, scene, nil
}

func registerStagedCommit(group *gin.RouterGroup, db *sql.DB, dataDir string) {
	registerMappings(group, db, dataDir)
	registerMappingBatch(group, db, dataDir)
	registerImportReport(group, db)
	registerPerScreenCommit(group, db, dataDir)
	group.POST("/imports/:id/commit", func(c *gin.Context) {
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
			ExpectedVersion int            `json:"expectedVersion"`
			Screens         []screenChoice `json:"screens"`
			FolderID        string         `json:"folderId,omitempty"`
		}
		if json.Unmarshal(reqBody, &request) != nil || request.ExpectedVersion < 1 || len(request.Screens) == 0 || len(request.Screens) > 100 {
			stageErr(c, 400, "IMPORT_INVALID", "确认参数无效")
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
		for i := range request.Screens {
			v := &request.Screens[i]
			v.Name = strings.TrimSpace(v.Name)
			if !staging.ValidID(v.ID) || v.Name == "" || len(v.Name) > 120 || !stageSlugPattern.MatchString(v.Slug) || seen[v.ID] {
				stageErr(c, 400, "IMPORT_INVALID", "画面名称、标识或选择无效")
				return
			}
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
		for _, choice := range request.Screens {
			hash, e := importcommit.SelectStagedScreenStagingKey(c.Request.Context(), db, choice.ID, batchID)
			if e != nil {
				stageErr(c, 400, "IMPORT_INVALID", "画面不属于此暂存批次")
				return
			}
			raw, scene, e := readStagedScene(root, batchID, choice.ID, hash)
			if e != nil || scene.Mode != mode {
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
					_, meta, e = assets.LoadImage(staging.AssetRoot(dataDir), ref.Hash)
					if e != nil || int64(meta.Width)*int64(meta.Height) > 16000000 {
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
			pending = append(pending, pendingScene{choice: choice, hash: hash, raw: raw, scene: scene, images: images})
		}
		// D03b: re-verify every staged image file under the asset lifecycle lock
		// before opening the single all-or-nothing transaction, so the online GC
		// cannot delete a verified file between the check and the version_assets
		// rows. Lock ordering is always asset lock -> DB transaction.
		imageCount := 0
		for _, item := range pending {
			imageCount += len(item.images)
		}
		if imageCount > 0 {
			lock, lockErr := lifecycle.Acquire(c.Request.Context(), staging.AssetRoot(dataDir))
			if lockErr != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "导入提交暂不可用，请稍后重试")
				return
			}
			defer lock.Release()
			for _, item := range pending {
				if verifyErr := verifyCommitImages(staging.AssetRoot(dataDir), item.images); verifyErr != nil {
					stageErr(c, 500, "INTERNAL_ERROR", "暂存图片在提交前已不可用或被修改，请重新导入")
					return
				}
			}
		}
		tx, e := db.BeginTx(c.Request.Context(), nil)
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "导入提交失败")
			return
		}
		defer tx.Rollback()
		if idemKey != "" {
			// Re-check inside the transaction so a concurrent same-key
			// request that lost the race replays instead of erroring.
			if stored, conflict, err := idempotency.Try(c.Request.Context(), tx, "imports-commit", idemKey, digest); err != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "幂等记录读取失败")
				return
			} else if conflict {
				stageErr(c, 409, "CONFLICT", "Idempotency-Key 已用于不同请求")
				return
			} else if stored != nil {
				_ = tx.Rollback()
				var data any
				_ = json.Unmarshal(stored, &data)
				c.JSON(200, gin.H{"data": data, "requestId": c.GetString("requestId")})
				return
			}
		}
		state, e := importcommit.SelectBatchState(c.Request.Context(), tx, batchID)
		if e != nil || state.Status != "staged" || state.Version != request.ExpectedVersion {
			stageErr(c, 409, "CONFLICT", "导入批次状态或版本已变化")
			return
		}
		// Existing data may have been created with a previous normalization rule;
		// compare actual names as NFC/case-folded values across root folders and
		// screens rather than relying only on the stored name_norm index.
		existing, e := importcommit.SelectSiblingNames(c.Request.Context(), tx, request.FolderID)
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "检查画面名称失败")
			return
		}
		existingNames := map[string]bool{}
		for _, name := range existing {
			existingNames[cases.Fold().String(norm.NFC.String(name))] = true
		}
		for name := range names {
			if existingNames[name] {
				stageErr(c, 409, "CONFLICT", "同级画面或目录名称已存在，未创建任何画面")
				return
			}
		}
		created := make([]committedScreen, 0, len(pending))
		stamp := time.Now().UTC().UnixMilli()
		for _, item := range pending {
			storedHash, e := importcommit.SelectStagedScreenStagingKey(c.Request.Context(), tx, item.choice.ID, batchID)
			if e != nil || storedHash != item.hash {
				stageErr(c, 409, "CONFLICT", "暂存画面状态已变化")
				return
			}
			raw, scene, sceneHash, e := applyConfirmedMappings(c.Request.Context(), tx, item.choice.ID, item.raw, item.scene)
			if e != nil {
				stageErr(c, 409, "CONFLICT", "已确认映射或测点已变化，请重新核对")
				return
			}
			screenID, e := stageID()
			if e != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "创建画面失败")
				return
			}
			versionID, e := stageID()
			if e != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "创建画面失败")
				return
			}
			normalized := cases.Fold().String(norm.NFC.String(item.choice.Name))
			e = importcommit.InsertScreen(c.Request.Context(), tx, importcommit.Screen{ID: screenID, Name: item.choice.Name, NameNorm: normalized, Slug: item.choice.Slug, Mode: mode, FolderID: request.FolderID, CreatedMS: stamp, UpdatedMS: stamp})
			if e != nil {
				stageErr(c, 409, "CONFLICT", "画面名称或标识已存在，未创建任何画面")
				return
			}
			e = importcommit.InsertScreenVersion(c.Request.Context(), tx, importcommit.ScreenVersion{ID: versionID, ScreenID: screenID, Revision: 1, SceneJSON: string(raw), SceneSHA256: sceneHash, CreatedMS: stamp, Note: "import"})
			if e != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "保存画面版本失败")
				return
			}
			for _, image := range item.images {
				if e = assets.RegisterImage(c.Request.Context(), tx, image, versionID, "image", stamp); e != nil {
					stageErr(c, 500, "INTERNAL_ERROR", "保存画面图片失败")
					return
				}
			}
			for _, object := range scene.Objects {
				for _, binding := range object.Bindings {
					for _, pointID := range binding.PointIDs {
						if e = importcommit.InsertVersionBinding(c.Request.Context(), tx, versionID, object.ID, binding.Property, pointID); e != nil {
							stageErr(c, 500, "INTERNAL_ERROR", "保存画面测点引用失败")
							return
						}
					}
				}
			}
			if e = persistActionReferences(c.Request.Context(), tx, batchID, item.choice.ID, versionID, scene); e != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "保存画面跳转引用失败")
				return
			}
			if e = importcommit.UpdateScreenDraft(c.Request.Context(), tx, versionID, screenID); e != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "保存画面草稿失败")
				return
			}
			if e = importcommit.UpdateImportScreenCommitted(c.Request.Context(), tx, screenID, versionID, item.choice.ID); e != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "保存导入状态失败")
				return
			}
			created = append(created, committedScreen{ID: screenID, VersionID: versionID, Name: item.choice.Name, Slug: item.choice.Slug})
		}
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
		response := gin.H{"screens": created}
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
	group.POST("/imports/:id/cancel", func(c *gin.Context) {
		id := c.Param("id")
		if !staging.ValidID(id) {
			stageErr(c, 400, "IMPORT_INVALID", "批次 ID 无效")
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
		var request struct {
			ExpectedVersion int `json:"expectedVersion"`
		}
		body, e := io.ReadAll(c.Request.Body)
		if e != nil || json.Unmarshal(body, &request) != nil || request.ExpectedVersion < 1 {
			stageErr(c, 400, "IMPORT_INVALID", "expectedVersion 必填")
			return
		}
		n, e := importcommit.UpdateBatchCancelled(c.Request.Context(), db, time.Now().UTC().UnixMilli(), id, request.ExpectedVersion)
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "取消导入失败")
			return
		}
		if n != 1 {
			stageErr(c, 409, "CONFLICT", "批次不存在、已结束或版本不匹配")
			return
		}
		root, e := staging.Root(dataDir)
		if e == nil {
			cleanupStaged(db, root, id)
		}
		c.JSON(200, gin.H{"data": gin.H{"status": "cancelled"}, "requestId": c.GetString("requestId")})
	})
}

// cleanupStaged removes only names generated from validated IDs. Metadata and
// diagnostics remain available in SQLite after the import is finalized.
func cleanupStaged(db *sql.DB, root, batchID string) {
	// Failed screens keep their staged file so an explicit retry can copy it into a
	// new staged batch; all other terminal states are cleaned up. The historic
	// cleanup used the database handle directly, so a request cancellation does not
	// stop it: the background context keeps that behaviour.
	ids, e := importcommit.SelectCleanupScreenIDs(context.Background(), db, batchID)
	if e != nil {
		return
	}
	for _, id := range ids {
		p, e := staging.Path(root, batchID, id)
		if e == nil {
			_ = os.Remove(p)
		}
	}
}
