package importer

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/staging"
)

// registerScreenActions adds single-screen cancel and retry. Retry only works for
// a failed screen whose staged file was deliberately kept by cleanupStaged; it
// creates a fresh staged batch so the normal review/commit flow still applies.
func registerScreenActions(group *gin.RouterGroup, db *sql.DB, dataDir string) {
	group.POST("/imports/:id/screens/:screen/cancel", func(c *gin.Context) {
		batchID, screenID := c.Param("id"), c.Param("screen")
		var request struct {
			ExpectedVersion int `json:"expectedVersion"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
		if c.ShouldBindJSON(&request) != nil || request.ExpectedVersion < 1 || !staging.ValidID(batchID) || !staging.ValidID(screenID) {
			stageErr(c, 400, "IMPORT_INVALID", "取消参数无效")
			return
		}
		tx, err := db.BeginTx(c.Request.Context(), nil)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "取消暂存画面失败")
			return
		}
		defer tx.Rollback()
		n, err := importcommit.UpdateBatchVersion(c.Request.Context(), tx, time.Now().UTC().UnixMilli(), batchID, request.ExpectedVersion)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "取消暂存画面失败")
			return
		}
		if n != 1 {
			stageErr(c, 409, "CONFLICT", "批次状态或版本已变化")
			return
		}
		n, err = importcommit.UpdateImportScreenCancelled(c.Request.Context(), tx, screenID, batchID)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "取消暂存画面失败")
			return
		}
		if n != 1 {
			stageErr(c, 409, "CONFLICT", "画面不存在、已处理或不在此批次")
			return
		}
		if err = tx.Commit(); err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "取消暂存画面失败")
			return
		}
		c.JSON(200, gin.H{"data": gin.H{"version": request.ExpectedVersion + 1, "status": "cancelled"}, "requestId": c.GetString("requestId")})
	})
	group.POST("/imports/:id/screens/:screen/retry", func(c *gin.Context) {
		batchID, screenID := c.Param("id"), c.Param("screen")
		if !staging.ValidID(batchID) || !staging.ValidID(screenID) {
			stageErr(c, 400, "IMPORT_INVALID", "重试参数无效")
			return
		}
		select {
		case mappingWorker <- struct{}{}:
			defer func() { <-mappingWorker }()
		default:
			stageErr(c, 429, "IMPORT_BUSY", "导入操作繁忙，请稍后重试")
			return
		}
		retryScreen, err := importcommit.SelectRetryScreen(c.Request.Context(), db, batchID, screenID)
		if errors.Is(err, sql.ErrNoRows) {
			stageErr(c, 404, "NOT_FOUND", "画面不属于此批次")
			return
		} else if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取暂存画面失败")
			return
		}
		kind, mode, status, screenStatus := retryScreen.Kind, retryScreen.Mode, retryScreen.BatchStatus, retryScreen.ScreenStatus
		fileID, sourcePath, name, stagingKey := retryScreen.FileID, retryScreen.SourcePath, retryScreen.Name, retryScreen.StagingKey
		width, height := retryScreen.Width, retryScreen.Height
		if status != "committed" || screenStatus != "failed" {
			stageErr(c, 409, "CONFLICT", "仅已提交批次中的失败画面可以重试")
			return
		}
		_ = fileID
		root, err := staging.Root(dataDir)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "暂存目录不可用")
			return
		}
		oldPath, err := staging.Path(root, batchID, screenID)
		if err != nil {
			stageErr(c, 409, "CONFLICT", "失败画面的暂存文件不可用，无法重试")
			return
		}
		raw, err := readStagedFile(oldPath, stagingKey)
		if err != nil {
			stageErr(c, 409, "CONFLICT", "失败画面的暂存文件已损坏或缺失，无法重试")
			return
		}
		newBatch, e1 := stageID()
		newFile, e2 := stageID()
		newScreen, e3 := stageID()
		if e1 != nil || e2 != nil || e3 != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "创建重试批次失败")
			return
		}
		newPath, err := staging.Path(root, newBatch, newScreen)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "创建重试批次失败")
			return
		}
		if err = os.WriteFile(newPath, raw, 0600); err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "写入重试暂存画面失败")
			return
		}
		fileSum := sha256.Sum256(raw)
		tx, err := db.BeginTx(c.Request.Context(), nil)
		if err != nil {
			_ = os.Remove(newPath)
			stageErr(c, 500, "INTERNAL_ERROR", "创建重试批次失败")
			return
		}
		defer tx.Rollback()
		stamp := time.Now().UTC().UnixMilli()
		err = importcommit.InsertBatch(c.Request.Context(), tx, importcommit.Batch{ID: newBatch, Kind: kind, Mode: mode, ConflictPolicy: "skip", Status: "staged", ConverterVersion: "", CreatedMS: stamp, UpdatedMS: stamp})
		if err == nil {
			err = importcommit.InsertImportFile(c.Request.Context(), tx, importcommit.ImportFile{ID: newFile, BatchID: newBatch, Name: name, RelativePath: "retry", SHA256: hex.EncodeToString(fileSum[:]), SizeBytes: int64(len(raw)), StorageKey: "retry", Status: "staged"})
		}
		if err == nil {
			err = importcommit.InsertImportScreen(c.Request.Context(), tx, importcommit.ImportScreen{ID: newScreen, FileID: newFile, SourcePath: sourcePath, Name: name, Width: width, Height: height, StagingKey: stagingKey, Status: "staged"})
		}
		if err == nil {
			err = importcommit.UpdateImportScreenRetried(c.Request.Context(), tx, screenID)
		}
		if err != nil || tx.Commit() != nil {
			_ = os.Remove(newPath)
			stageErr(c, 500, "INTERNAL_ERROR", "创建重试批次失败")
			return
		}
		c.JSON(200, gin.H{"data": gin.H{"batchId": newBatch, "screenId": newScreen, "version": 1, "mode": mode, "kind": kind}, "requestId": c.GetString("requestId")})
	})
}

func readStagedFile(path, expectedHash string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxJSON {
		return nil, errors.New("staged file unavailable")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxJSON+1))
	if err != nil || len(raw) > MaxJSON {
		return nil, errors.New("staged file unreadable")
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != expectedHash {
		return nil, errors.New("staged checksum mismatch")
	}
	return raw, nil
}
