package importer

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/staging"
)

var stageSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)

// The direct upload parses multipart and reads the bounded file before reaching
// the shared conversion worker. Bound that pre-conversion stage too. Legacy
// background tasks retain their own bounded spool/run admission.
var directStageUploads = make(chan struct{}, 1)

const directStageReadTimeout = 5 * time.Minute

func stageID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
func stageErr(c *gin.Context, status int, code, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code, "message": msg, "details": []any{}}, "requestId": c.GetString("requestId")})
}

// stageUnprocessable reports a syntactically valid upload whose content could
// not be parsed/converted into a supported scene. Other validation failures
// keep 400/413/429/503 semantics.
func stageUnprocessable(c *gin.Context, msg string) {
	stageErr(c, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", msg)
}

type stagedScreen struct {
	ID          string          `json:"id"`
	SourcePath  string          `json:"sourcePath"`
	Name        string          `json:"name"`
	ObjectCount int             `json:"objectCount"`
	Diagnostics []Diagnostic    `json:"diagnostics"`
	Scene       json.RawMessage `json:"scene"`
}
type screenChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}
type committedScreen struct {
	ID        string `json:"id"`
	VersionID string `json:"versionId"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
}

// RegisterStaged requires an administrator-authenticated and CSRF-protected
// router group. Preview content is never published or committed implicitly.
func RegisterStaged(group *gin.RouterGroup, db *sql.DB, dataDir string) {
	group.GET("/imports/originals/usage", func(c *gin.Context) {
		root, err := staging.OriginalRoot(dataDir)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "原始导入目录不可用")
			return
		}
		usage, err := scanOriginalUsage(root)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "统计原始导入用量失败")
			return
		}
		quotaBytes, maxFiles := originalsQuota()
		c.Header("Cache-Control", "private, no-store")
		success := gin.H{"files": usage.Files, "bytes": usage.Bytes, "quotaBytes": quotaBytes, "maxFiles": maxFiles}
		c.JSON(200, gin.H{"data": success, "requestId": c.GetString("requestId")})
	})
	group.GET("/imports/:id/original", func(c *gin.Context) {
		batchID := c.Param("id")
		if !staging.ValidID(batchID) {
			stageErr(c, 400, "IMPORT_INVALID", "导入标识无效")
			return
		}
		original, err := importcommit.SelectOriginalFile(c.Request.Context(), db, batchID)
		name, size, storageKey := original.Name, original.SizeBytes, original.StorageKey
		if errors.Is(err, sql.ErrNoRows) {
			stageErr(c, 404, "NOT_FOUND", "原始导入文件不存在")
			return
		} else if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取原始导入文件失败")
			return
		}
		if storageKey != "originals/"+batchID || size <= 0 || size > CurrentLimits().MaxArchiveBytes {
			stageErr(c, 404, "NOT_FOUND", "该批次未保留原始导入文件")
			return
		}
		root, err := staging.OriginalRoot(dataDir)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "原始导入目录不可用")
			return
		}
		path := filepath.Join(root, batchID)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != size {
			stageErr(c, 404, "NOT_FOUND", "原始导入文件缺失或已变化")
			return
		}
		name = filepath.Base(name)
		if name == "." || name == string(filepath.Separator) || name == "" {
			name = "original-import"
		}
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.FileAttachment(path, name)
	})
	stageImportHandler := func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, CurrentLimits().MaxArchiveBytes+(1<<20))
		file, header, err := c.Request.FormFile("file")
		if c.Request.MultipartForm != nil {
			defer c.Request.MultipartForm.RemoveAll()
		}
		if err != nil {
			stageErr(c, 400, "IMPORT_INVALID", "请选择不超过 50 MiB 的 HT JSON 或 ZIP 文件")
			return
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, CurrentLimits().MaxArchiveBytes+1))
		if err != nil || int64(len(data)) > CurrentLimits().MaxArchiveBytes {
			stageErr(c, 400, "IMPORT_INVALID", "文件读取失败或过大")
			return
		}
		width, _ := strconv.ParseFloat(c.PostForm("width"), 64)
		height, _ := strconv.ParseFloat(c.PostForm("height"), 64)
		outcome, stageErr2 := ingestUpload(c.Request.Context(), db, dataDir, stageUploadRequest{
			Filename: header.Filename,
			Data:     data,
			Mode:     c.PostForm("mode"),
			Width:    width,
			Height:   height,
		})
		if stageErr2 != nil {
			if c.Request.Context().Err() != nil {
				return
			}
			if se := asStageError(stageErr2); se != nil {
				if se.Code == "UNPROCESSABLE_ENTITY" {
					stageUnprocessable(c, se.Message)
					return
				}
				stageErr(c, se.Status, se.Code, se.Message)
				return
			}
			stageErr(c, 500, "INTERNAL_ERROR", "导入暂存失败")
			return
		}
		c.JSON(200, gin.H{"data": gin.H{"id": outcome.BatchID, "version": 1, "screens": outcome.Screens, "diagnostics": outcome.Diagnostics,
			"candidateCount": outcome.CandidateCount, "candidateIssueCount": outcome.CandidateIssueCount,
			"status": outcome.Status, "needsConfirmation": outcome.NeedsConfirmation,
			"converterVersion": outcome.ConverterVersion, "engine": outcome.Engine, "isolation": outcome.Isolation}, "requestId": c.GetString("requestId")})
	}
	group.POST("/imports/stage", func(c *gin.Context) {
		select {
		case directStageUploads <- struct{}{}:
			defer func() { <-directStageUploads }()
		default:
			stageErr(c, http.StatusTooManyRequests, "IMPORT_BUSY", "已有图纸正在暂存，请稍后重试")
			return
		}
		// Apply only to reading this direct upload, not the server's
		// streaming endpoints or the already spooled background jobs.
		controller := http.NewResponseController(c.Writer)
		if controller.SetReadDeadline(time.Now().Add(directStageReadTimeout)) == nil {
			defer func() { _ = controller.SetReadDeadline(time.Time{}) }()
		}
		stageImportHandler(c)
	})
	tasks := newImportTaskStore(defaultImportTaskBounds())
	registerImportTaskRoutes(group, tasks)
	registerAsyncImport(group, db, dataDir, stageImportHandler, tasks)
	registerScreenImport(group, db, dataDir, tasks)
	registerStagedCommit(group, db, dataDir)
	registerStagedStatus(group, db, dataDir)
	registerStagedAssets(group, db, dataDir)
	registerStagedScenes(group, db, dataDir)
	registerCandidateMatches(group, db)
	registerVersionImport(group, db, dataDir)
	registerScreenActions(group, db, dataDir)
}
