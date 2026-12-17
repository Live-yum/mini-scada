package importer

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
	"mini-scada/internal/scada"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/staging"
)

const versionImportLimit = 64 << 20
const versionImportAssetLimit = 100
const versionImportActiveBatches = 20

// versionImportStorageLimit is a variable so tests can force the quota path.
var versionImportStorageLimit = inlineMaxStoredBytes

var versionImportSlot = make(chan struct{}, 1)

type versionExportManifest struct {
	Format      string `json:"format"`
	ScreenID    string `json:"screenId"`
	VersionID   string `json:"versionId"`
	Revision    int    `json:"revision"`
	SceneSHA256 string `json:"sceneSha256"`
	Assets      []struct {
		Hash string `json:"sha256"`
		MIME string `json:"mime"`
		Size int64  `json:"size"`
		Path string `json:"path"`
	} `json:"assets"`
}

// registerVersionImport turns a screen version export ZIP into a normal staged
// batch. The operator still reviews diagnostics and commits through the import
// flow; this endpoint never writes to the live screen set.
func registerVersionImport(group *gin.RouterGroup, db *sql.DB, dataDir string) {
	group.POST("/imports/version", func(c *gin.Context) {
		select {
		case versionImportSlot <- struct{}{}:
			defer func() { <-versionImportSlot }()
		default:
			stageErr(c, 429, "IMPORT_BUSY", "版本导入正在进行，请稍后重试")
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, versionImportLimit+(4<<20))
		file, err := c.FormFile("file")
		if err != nil {
			stageErr(c, 400, "IMPORT_INVALID", "请选择版本导出 ZIP 文件")
			return
		}
		data, err := readVersionExport(file)
		if err != nil {
			stageErr(c, 400, "IMPORT_INVALID", "版本包读取失败或超过 64 MiB")
			return
		}
		manifest, sceneRaw, assetData, err := parseVersionExport(data)
		if err != nil {
			stageErr(c, 422, "UNPROCESSABLE_ENTITY", err.Error())
			return
		}
		scene, err := scada.Validate(sceneRaw)
		if err != nil || scene.Mode != "editable" {
			stageErr(c, 422, "UNPROCESSABLE_ENTITY", "版本画面无效或不是可编辑模式")
			return
		}
		if scene.Canvas.Width <= 0 || scene.Canvas.Height <= 0 || scene.Canvas.Width > scada.MaxCanvasSide || scene.Canvas.Height > scada.MaxCanvasSide || len(scene.Assets) > versionImportAssetLimit {
			stageErr(c, 400, "IMPORT_INVALID", "版本画布或资源数量超出限制")
			return
		}
		active, e := importcommit.CountStagedBatches(c.Request.Context(), db)
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "检查暂存批次失败")
			return
		}
		if active >= versionImportActiveBatches {
			stageErr(c, 429, "IMPORT_BUSY", "暂存导入批次过多，请先提交或取消部分批次")
			return
		}
		assetRoot := staging.AssetRoot(dataDir)
		budget := newInlineImageBudget(assetRoot)
		budget.storageLimit = versionImportStorageLimit
		sceneImages := make(map[string]bool, len(scene.Assets))
		for _, ref := range scene.Assets {
			sceneImages[ref.Hash] = true
		}
		var scenePixels int64
		for _, ref := range scene.Assets {
			content, ok := assetData[ref.Hash]
			if !ok {
				stageErr(c, 422, "UNPROCESSABLE_ENTITY", "版本包缺少画面资源")
				return
			}
			meta, storeErr := budget.accept(content, ref.MIME, sceneImages, scenePixels)
			if errors.Is(storeErr, errInlineStorageQuota) {
				stageErr(c, 400, "IMPORT_INVALID", "版本包资源超出暂存容量配额")
				return
			}
			if storeErr != nil || meta.Hash != ref.Hash || meta.MIME != ref.MIME {
				stageErr(c, 422, "UNPROCESSABLE_ENTITY", "版本包资源无效、数量/像素超限或摘要不匹配")
				return
			}
			scenePixels += int64(meta.Width) * int64(meta.Height)
		}
		root, err := staging.Root(dataDir)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "暂存目录不可用")
			return
		}
		batchID, e1 := stageID()
		fileID, e2 := stageID()
		screenID, e3 := stageID()
		if e1 != nil || e2 != nil || e3 != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "创建暂存批次失败")
			return
		}
		stagedPath, err := staging.Path(root, batchID, screenID)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "暂存画面写入失败")
			return
		}
		sceneSum := sha256.Sum256(sceneRaw)
		stagingKey := hex.EncodeToString(sceneSum[:])
		if err = os.WriteFile(stagedPath, sceneRaw, 0600); err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "暂存画面写入失败")
			return
		}
		zipSum := sha256.Sum256(data)
		name := strings.TrimSuffix(filepath.Base(file.Filename), filepath.Ext(file.Filename))
		if name == "" || len(name) > 120 {
			name = "导入画面"
		}
		tx, err := db.BeginTx(c.Request.Context(), nil)
		if err != nil {
			_ = os.Remove(stagedPath)
			stageErr(c, 500, "INTERNAL_ERROR", "保存暂存批次失败")
			return
		}
		defer tx.Rollback()
		stamp := time.Now().UTC().UnixMilli()
		err = importcommit.InsertBatch(c.Request.Context(), tx, importcommit.Batch{ID: batchID, Kind: "ZIP", Mode: "editable", ConflictPolicy: "skip", Status: "staged", ConverterVersion: "", CreatedMS: stamp, UpdatedMS: stamp})
		if err == nil {
			err = importcommit.InsertImportFile(c.Request.Context(), tx, importcommit.ImportFile{ID: fileID, BatchID: batchID, Name: name, RelativePath: "version-export", SHA256: hex.EncodeToString(zipSum[:]), SizeBytes: int64(len(data)), StorageKey: "version-export", Status: "staged"})
		}
		if err == nil {
			err = importcommit.InsertImportScreen(c.Request.Context(), tx, importcommit.ImportScreen{ID: screenID, FileID: fileID, SourcePath: "version:" + manifest.VersionID, Name: name, Width: scene.Canvas.Width, Height: scene.Canvas.Height, StagingKey: stagingKey, Status: "staged"})
		}
		if err != nil {
			_ = os.Remove(stagedPath)
			stageErr(c, 500, "INTERNAL_ERROR", "保存暂存批次失败")
			return
		}
		if err = tx.Commit(); err != nil {
			_ = os.Remove(stagedPath)
			stageErr(c, 500, "INTERNAL_ERROR", "保存暂存批次失败")
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"data": gin.H{"batchId": batchID, "version": 1, "mode": "editable", "kind": "ZIP", "screens": []gin.H{{"id": screenID, "sourcePath": "version:" + manifest.VersionID, "name": name, "width": scene.Canvas.Width, "height": scene.Canvas.Height, "objectCount": len(scene.Objects), "sourceVersion": manifest.VersionID}}}, "requestId": c.GetString("requestId")})
	})
}

func readVersionExport(file *multipart.FileHeader) ([]byte, error) {
	src, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	return io.ReadAll(io.LimitReader(src, versionImportLimit+1))
}

func parseVersionExport(data []byte) (versionExportManifest, []byte, map[string][]byte, error) {
	// Native exports store entries without compression and cap the whole
	// archive at the same size. Compressed copies share the expanded budget.
	return parseVersionExportWithExpandedLimit(data, versionImportLimit)
}

func parseVersionExportWithExpandedLimit(data []byte, expandedLimit uint64) (versionExportManifest, []byte, map[string][]byte, error) {
	var manifest versionExportManifest
	if len(data) == 0 || len(data) > versionImportLimit {
		return manifest, nil, nil, errors.New("版本包为空或超过 64 MiB")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(zr.File) > versionImportAssetLimit+3 {
		return manifest, nil, nil, errors.New("版本包不是有效 ZIP 或条目过多")
	}
	// Reject excessive aggregate size before allocating any member bodies.
	var expanded uint64
	seen := make(map[string]bool, len(zr.File))
	for _, entry := range zr.File {
		if strings.Contains(entry.Name, "..") || strings.HasPrefix(entry.Name, "/") || strings.ContainsRune(entry.Name, '\\') {
			return manifest, nil, nil, errors.New("版本包包含非法路径")
		}
		if entry.FileInfo().IsDir() || entry.UncompressedSize64 > versionImportLimit {
			return manifest, nil, nil, errors.New("版本包条目无效")
		}
		if seen[entry.Name] {
			return manifest, nil, nil, errors.New("版本包包含重复条目")
		}
		seen[entry.Name] = true
		if entry.UncompressedSize64 > expandedLimit-expanded {
			return manifest, nil, nil, errors.New("版本包解压总大小超限")
		}
		expanded += entry.UncompressedSize64
	}
	var sceneRaw []byte
	assetsByHash := map[string][]byte{}
	seenManifest := false
	for _, entry := range zr.File {
		rc, e := entry.Open()
		if e != nil {
			return manifest, nil, nil, errors.New("版本包条目无法读取")
		}
		// The declared size was already budgeted; reading to EOF preserves
		// the archive/zip checksum verification.
		content, e := io.ReadAll(io.LimitReader(rc, int64(entry.UncompressedSize64)+1))
		closeErr := rc.Close()
		if e != nil || closeErr != nil || uint64(len(content)) != entry.UncompressedSize64 {
			return manifest, nil, nil, errors.New("版本包条目读取失败")
		}
		switch {
		case entry.Name == "manifest.json":
			if json.Unmarshal(content, &manifest) != nil {
				return manifest, nil, nil, errors.New("版本包 manifest 无效")
			}
			seenManifest = true
		case entry.Name == "scene.json":
			sceneRaw = content
		case strings.HasPrefix(entry.Name, "assets/"):
			hash := strings.TrimPrefix(entry.Name, "assets/")
			if len(hash) != 64 || strings.ToLower(hash) != hash {
				return manifest, nil, nil, errors.New("版本包资源名称无效")
			}
			assetsByHash[hash] = content
		default:
			return manifest, nil, nil, errors.New("版本包包含未登记条目")
		}
	}
	if !seenManifest || manifest.Format != "mini-scada-screen-version-v1" || len(sceneRaw) == 0 {
		return manifest, nil, nil, errors.New("版本包格式不正确")
	}
	sum := sha256.Sum256(sceneRaw)
	if !strings.EqualFold(manifest.SceneSHA256, hex.EncodeToString(sum[:])) {
		return manifest, nil, nil, errors.New("版本包画面摘要不匹配")
	}
	if len(manifest.Assets) > versionImportAssetLimit {
		return manifest, nil, nil, errors.New("版本包资源数量超出限制")
	}
	declared := map[string]struct {
		MIME string
		Size int64
	}{}
	for _, item := range manifest.Assets {
		if len(item.Hash) != 64 || item.Path != "assets/"+item.Hash || item.Size <= 0 || item.Size > assets.MaxImageBytes {
			return manifest, nil, nil, errors.New("版本包资源声明无效")
		}
		if _, exists := declared[item.Hash]; exists {
			return manifest, nil, nil, errors.New("版本包包含重复资源声明")
		}
		declared[item.Hash] = struct {
			MIME string
			Size int64
		}{item.MIME, item.Size}
		content, ok := assetsByHash[item.Hash]
		if !ok || int64(len(content)) != item.Size {
			return manifest, nil, nil, errors.New("版本包资源缺失或大小不符")
		}
		sum := sha256.Sum256(content)
		if hex.EncodeToString(sum[:]) != item.Hash {
			return manifest, nil, nil, errors.New("版本包资源摘要不匹配")
		}
		meta, err := assets.ValidateImage(content)
		if err != nil || meta.Hash != item.Hash || meta.MIME != item.MIME {
			return manifest, nil, nil, errors.New("版本包资源无效")
		}
	}
	for hash := range assetsByHash {
		if _, ok := declared[hash]; !ok {
			return manifest, nil, nil, errors.New("版本包包含未声明资源")
		}
	}
	return manifest, sceneRaw, assetsByHash, nil
}
