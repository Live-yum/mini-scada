package importer

import (
	"database/sql"
	"errors"
	"io"
	"mini-scada/internal/assets"
	"mini-scada/internal/scada"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/storage/importcommit"
)

// Conversion work shares one process-wide slot, including preview and staged
// imports, so concurrent API routes cannot multiply the configured CPU load.
var importWorker = make(chan struct{}, 1)

// RegisterPreview requires an authenticated and CSRF-protected router group.
// Results are transient and are not committed as screens.
func RegisterPreview(group *gin.RouterGroup) {
	group.POST("/imports/preview", func(c *gin.Context) {
		select {
		case importWorker <- struct{}{}:
			defer func() { <-importWorker }()
		default:
			c.JSON(http.StatusTooManyRequests, gin.H{"error": gin.H{"code": "IMPORT_BUSY", "message": "导入任务正在运行", "details": []any{}}, "requestId": c.GetString("requestId")})
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, CurrentLimits().MaxArchiveBytes+(1<<20))
		fail := func(message string) {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"code": "IMPORT_INVALID", "message": message, "details": []any{}}, "requestId": c.GetString("requestId")})
		}
		file, header, e := c.Request.FormFile("file")
		if c.Request.MultipartForm != nil {
			defer c.Request.MultipartForm.RemoveAll()
		}
		if e != nil {
			fail("请选择文件，且上传大小不得超过 50 MiB")
			return
		}
		defer file.Close()
		data, e := io.ReadAll(io.LimitReader(file, CurrentLimits().MaxArchiveBytes+1))
		if e != nil || int64(len(data)) > CurrentLimits().MaxArchiveBytes {
			fail("读取文件失败或超出大小限制")
			return
		}
		mode := c.PostForm("mode")
		if mode == "" {
			mode = "editable"
		}
		var result any
		switch strings.ToLower(filepath.Ext(header.Filename)) {
		case ".zip":
			result, e = ReadZIP(data, mode)
		case ".json":
			w, _ := strconv.ParseFloat(c.PostForm("width"), 64)
			h, _ := strconv.ParseFloat(c.PostForm("height"), 64)
			result, e = ConvertHT(data, w, h, mode)
		default:
			fail("仅支持 HT JSON 和 ZIP 预览；MGP 桥接尚未接入接口")
			return
		}
		if e != nil {
			fail(e.Error())
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": result, "requestId": c.GetString("requestId")})
	})
}

// RegisterCommit attaches a verified single-screen ZIP as a new immutable draft
// of an existing screen. The caller must use an authenticated CSRF group.
func RegisterCommit(group *gin.RouterGroup, db *sql.DB, assetRoot string) {
	group.POST("/screens/:id/import-zip", func(c *gin.Context) {
		select {
		case importWorker <- struct{}{}:
			defer func() { <-importWorker }()
		default:
			c.JSON(429, gin.H{"error": gin.H{"code": "IMPORT_BUSY", "message": "导入任务正在运行"}, "requestId": c.GetString("requestId")})
			return
		}
		fail := func(status int, code, message string) {
			c.JSON(status, gin.H{"error": gin.H{"code": code, "message": message, "details": []any{}}, "requestId": c.GetString("requestId")})
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, CurrentLimits().MaxArchiveBytes+(1<<20))
		file, _, e := c.Request.FormFile("file")
		if c.Request.MultipartForm != nil {
			defer c.Request.MultipartForm.RemoveAll()
		}
		if e != nil {
			fail(400, "IMPORT_INVALID", "请选择 ZIP 文件")
			return
		}
		defer file.Close()
		expected, e := strconv.Atoi(c.PostForm("expectedVersion"))
		if e != nil || expected < 1 {
			fail(400, "IMPORT_INVALID", "缺少画面版本")
			return
		}
		data, e := io.ReadAll(io.LimitReader(file, CurrentLimits().MaxArchiveBytes+1))
		if e != nil || int64(len(data)) > CurrentLimits().MaxArchiveBytes {
			fail(400, "IMPORT_INVALID", "读取文件失败或文件过大")
			return
		}
		var mode string
		var version int
		if mode, version, e = importcommit.SelectScreenModeVersion(c.Request.Context(), db, c.Param("id")); e != nil {
			fail(404, "NOT_FOUND", "画面不存在")
			return
		}
		if version != expected {
			fail(409, "CONFLICT", "画面版本已变化")
			return
		}
		result, images, e := StageArchiveImages(data, mode, assetRoot)
		if e != nil {
			fail(400, "IMPORT_INVALID", e.Error())
			return
		}
		if len(result.Screens) != 1 {
			fail(400, "IMPORT_INVALID", "仅支持单画面 ZIP")
			return
		}
		source := result.Screens[0]
		stem := strings.TrimSuffix(source.Path, path.Ext(source.Path))
		previews := []assets.Image{}
		for _, img := range images {
			if strings.TrimSuffix(img.SourcePath, path.Ext(img.SourcePath)) == stem {
				previews = append(previews, img.Image)
			}
		}
		if len(previews) > 1 {
			fail(400, "IMPORT_INVALID", "存在多个匹配预览图")
			return
		}
		service := scada.Service{DB: db, AssetRoot: assetRoot}
		id, e := service.SaveDraftWithPreviews(c.Param("id"), expected, source.Result.Scene, previews)
		if e != nil {
			if errors.Is(e, scada.ErrConflict) {
				fail(409, "CONFLICT", "画面版本已变化")
			} else {
				fail(400, "IMPORT_INVALID", e.Error())
			}
			return
		}
		c.JSON(200, gin.H{"data": gin.H{"versionId": id, "objectCount": source.Result.ObjectCount, "diagnostics": source.Result.Diagnostics, "archiveDiagnostics": result.Diagnostics, "previewAttached": len(previews) > 0}, "requestId": c.GetString("requestId")})
	})
}
