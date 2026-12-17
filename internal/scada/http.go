package scada

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mini-scada/internal/assets"
	httptransport "mini-scada/internal/transport/http"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

// failureClassifier is the scada half of the shared failure classifier: the
// whitelist of known domain errors is injected here as predicates because the
// generic classifier in internal/transport/http must not import scada (domain
// packages never depend on the HTTP boundary). Everything else - driver codes,
// body limits, opaque 500s and the rule that SQL text never reaches a 4xx - is
// owned by that package.
var failureClassifier = httptransport.FailureRules{
	Conflict: func(err error) bool {
		return errors.Is(err, ErrConflict) || errors.Is(err, ErrScreenPublished) || errors.Is(err, ErrScreenReferenced) ||
			errors.Is(err, ErrScreenNameTaken) || errors.Is(err, ErrScreenSlugTaken) ||
			errors.Is(err, ErrFolderNameTaken) || errors.Is(err, ErrFolderNotEmpty) ||
			errors.Is(err, ErrFolderCycle) || errors.Is(err, ErrFolderTooDeep)
	},
	PublishWarnings: func(err error) bool { return errors.Is(err, ErrPublishWarnings) },
}

// writeFailure renders the public error envelope for a service error. Business
// validation messages (Chinese operator guidance and the known domain errors)
// are preserved because the caller must act on them; SQL, driver and filesystem
// failures never reach the client verbatim.
func writeFailure(c *gin.Context, err error) {
	failureClassifier.Classify(err).Write(c)
}

// classifyFailure maps an error to the fixed public error contract through the
// shared transport classifier. It is kept as the in-package seam used by tests
// and by SafeFailureMessage.
func classifyFailure(err error) (int, string, string) {
	failure := failureClassifier.Classify(err)
	return failure.Status, failure.Code, failure.Message
}

// SafeFailureMessage returns the public message for an error using the same
// classification as HTTP responses. Importer per-screen commit records use it so
// driver/SQL details never reach the import report or diagnostics.
func SafeFailureMessage(err error) string {
	return failureClassifier.Classify(err).Message
}

// RegisterAdmin must be called on an authenticated, CSRF-protected router group.
// It does not expose a public runtime endpoint.
func RegisterAdmin(r *gin.RouterGroup, db *sql.DB, publicationChanged ...func(string)) {
	registerAdminWithImageLoader(r, db, assets.LoadImage, publicationChanged...)
}

// The loader is injected so authorization can be tested across a version switch.
func registerAdminWithImageLoader(r *gin.RouterGroup, db *sql.DB, loadImage func(string, string) ([]byte, assets.Image, error), publicationChanged ...func(string)) {
	dir := os.Getenv("MINISCADA_DATA")
	if dir == "" {
		dir = "data"
	}
	s := Service{DB: db, AssetRoot: filepath.Join(dir, "assets")}
	registerVersionExport(r, db, s.AssetRoot, loadImage)
	registerManualBindings(r, s)
	success := func(c *gin.Context, v any) {
		c.JSON(http.StatusOK, gin.H{"data": v, "requestId": c.GetString("requestId")})
	}
	failure := writeFailure
	// Server-side pagination/search/folder filtering. The response keeps the
	// historical fields (items/total/page/pageSize) so old clients keep working;
	// total is now the real count instead of the truncated page length and the
	// default page still matches the historical 200-row cap. The optional
	// nextCursor field lets new clients use keyset paging instead of OFFSET so
	// concurrent inserts/deletes/renames cannot shift later pages.
	r.GET("/screens", func(c *gin.Context) {
		query, e := screenListQuery(c)
		if e != nil {
			failure(c, e)
			return
		}
		page, e := s.ListPage(c.Request.Context(), query)
		if e != nil {
			failure(c, e)
			return
		}
		success(c, page)
	})
	r.POST("/screens", func(c *gin.Context) {
		var v struct {
			Name     string `json:"name"`
			Slug     string `json:"slug"`
			Mode     string `json:"mode"`
			FolderID string `json:"folderId"`
		}
		if e := c.ShouldBindJSON(&v); e != nil {
			failure(c, e)
			return
		}
		item, e := s.CreateInFolder(v.Name, v.Slug, v.Mode, v.FolderID)
		if e != nil {
			failure(c, e)
			return
		}
		success(c, item)
	})
	r.GET("/screens/folders", func(c *gin.Context) {
		list, e := s.Folders()
		if e != nil {
			failure(c, e)
			return
		}
		success(c, gin.H{"items": list, "total": len(list)})
	})
	// Screen detail by ID: deep links (edit/versions/delete) no longer depend on
	// the screen being present in the currently loaded list page.
	r.GET("/screens/:id", func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		item, e := s.GetScreen(c.Param("id"))
		if e != nil {
			failure(c, e)
			return
		}
		success(c, item)
	})
	r.POST("/screens/folders", func(c *gin.Context) {
		var v struct {
			Name     string `json:"name"`
			ParentID string `json:"parentId"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
		if e := c.ShouldBindJSON(&v); e != nil {
			failure(c, e)
			return
		}
		folder, e := s.CreateFolder(v.Name, v.ParentID)
		if e != nil {
			failure(c, e)
			return
		}
		success(c, folder)
	})
	r.PATCH("/screens/folders/:id", func(c *gin.Context) {
		var v struct {
			ExpectedVersion int     `json:"expectedVersion"`
			Name            *string `json:"name"`
			ParentID        *string `json:"parentId"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
		if e := c.ShouldBindJSON(&v); e != nil {
			failure(c, e)
			return
		}
		folder, e := s.UpdateFolder(c.Param("id"), v.ExpectedVersion, v.Name, v.ParentID)
		if e != nil {
			failure(c, e)
			return
		}
		success(c, folder)
	})
	r.DELETE("/screens/folders/:id", func(c *gin.Context) {
		var v struct {
			ExpectedVersion int `json:"expectedVersion"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		if e := c.ShouldBindJSON(&v); e != nil {
			failure(c, e)
			return
		}
		if e := s.DeleteFolder(c.Param("id"), v.ExpectedVersion); e != nil {
			failure(c, e)
			return
		}
		success(c, gin.H{"deleted": true})
	})
	r.PATCH("/screens/:id", func(c *gin.Context) {
		var v struct {
			ExpectedVersion int     `json:"expectedVersion"`
			Name            *string `json:"name"`
			Slug            *string `json:"slug"`
			FolderID        *string `json:"folderId"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
		if e := c.ShouldBindJSON(&v); e != nil {
			failure(c, errors.New("invalid request"))
			return
		}
		item, e := s.UpdateScreen(c.Param("id"), v.ExpectedVersion, ScreenPatch{Name: v.Name, Slug: v.Slug, FolderID: v.FolderID})
		if e != nil {
			failure(c, e)
			return
		}
		success(c, item)
	})
	r.DELETE("/screens/:id", func(c *gin.Context) {
		var v struct {
			ExpectedVersion int `json:"expectedVersion"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		if e := c.ShouldBindJSON(&v); e != nil {
			failure(c, errors.New("invalid request"))
			return
		}
		if e := s.DeleteScreen(c.Param("id"), v.ExpectedVersion); e != nil {
			failure(c, e)
			return
		}
		success(c, gin.H{"deleted": true})
	})
	r.POST("/screens/:id/duplicate", func(c *gin.Context) {
		var v struct {
			Name     string  `json:"name"`
			Slug     string  `json:"slug"`
			FolderID *string `json:"folderId"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
		if e := c.ShouldBindJSON(&v); e != nil {
			failure(c, errors.New("invalid request"))
			return
		}
		item, e := s.DuplicateScreen(c.Param("id"), v.Name, v.Slug, v.FolderID)
		if e != nil {
			failure(c, e)
			return
		}
		success(c, item)
	})
	r.GET("/screens/:id/versions/:versionId", func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		scene, info, e := s.VersionDetail(c.Param("id"), c.Param("versionId"))
		if e != nil {
			failure(c, e)
			return
		}
		success(c, gin.H{"scene": scene, "version": info})
	})
	r.GET("/screens/:id/thumbnail", func(c *gin.Context) {
		raw, versionID, _, e := s.DraftVersion(c.Param("id"))
		if e != nil {
			failure(c, e)
			return
		}
		// Resolve image objects only from the draft version's own immutable asset
		// bindings, then verify the bytes through the injected loader. Anything
		// unbound, missing or invalid falls back to the placeholder box inside
		// RenderThumbnailWithImages; it never fails the whole thumbnail.
		thumbLoader := func(hash string, maxBytes int) ([]byte, string, error) {
			var mime string
			var size int64
			const query = `SELECT a.mime,a.size_bytes FROM version_assets va JOIN assets a ON a.sha256=va.asset_hash WHERE va.version_id=? AND va.asset_hash=? AND va.kind='image'`
			if e := db.QueryRowContext(c.Request.Context(), query, versionID, hash).Scan(&mime, &size); e != nil {
				return nil, "", e
			}
			if size <= 0 || size > int64(maxBytes) {
				return nil, "", errors.New("asset exceeds thumbnail budget")
			}
			data, meta, e := assets.LoadImageBounded(s.AssetRoot, hash, size)
			if e != nil || meta.MIME != mime || meta.Size != size {
				return nil, "", errors.New("asset unavailable")
			}
			return data, meta.MIME, nil
		}
		svg, e := renderThumbnailWithBudget(raw, thumbLoader)
		if e != nil {
			failure(c, e)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		// Inline data URIs need img-src data:; the rest of the document stays
		// locked down (no scripts, no external fetches).
		c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:")
		c.Data(http.StatusOK, "image/svg+xml; charset=utf-8", svg)
	})
	r.GET("/screens/:id/draft", func(c *gin.Context) {
		scene, versionID, screenVersion, e := s.DraftVersion(c.Param("id"))
		if e != nil {
			failure(c, e)
			return
		}
		success(c, gin.H{"scene": scene, "versionId": versionID, "screenVersion": screenVersion})
	})
	r.GET("/screens/:id/versions", func(c *gin.Context) {
		limit, before := 50, int64(0)
		if value := c.Query("limit"); value != "" {
			n, e := strconv.Atoi(value)
			if e != nil || n < 1 || n > 100 {
				failure(c, errors.New("invalid limit"))
				return
			}
			limit = n
		}
		if value := c.Query("before"); value != "" {
			n, e := strconv.ParseInt(value, 10, 64)
			if e != nil || n < 1 {
				failure(c, errors.New("invalid cursor"))
				return
			}
			before = n
		}
		page, e := s.versions(c.Request.Context(), c.Param("id"), before, limit, c.GetString("publicationActor") != "")
		if e != nil {
			failure(c, e)
			return
		}
		success(c, page)
	})
	r.POST("/screens/:id/versions/:versionId/restore", func(c *gin.Context) {
		var request struct {
			ExpectedVersion int `json:"expectedVersion"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		if e := c.ShouldBindJSON(&request); e != nil {
			failure(c, errors.New("invalid request"))
			return
		}
		id, e := s.RestoreDraft(c.Request.Context(), c.Param("id"), c.Param("versionId"), request.ExpectedVersion)
		if e != nil {
			failure(c, e)
			return
		}
		success(c, gin.H{"versionId": id, "screenVersion": request.ExpectedVersion + 1})
	})
	workers := make(chan struct{}, 1)
	r.POST("/screens/:id/assets", func(c *gin.Context) {
		select {
		case workers <- struct{}{}:
			defer func() { <-workers }()
		default:
			c.JSON(429, gin.H{"error": gin.H{"code": "ASSET_BUSY", "message": "图片处理正在运行"}, "requestId": c.GetString("requestId")})
			return
		}
		var present int
		if e := db.QueryRow("SELECT 1 FROM screens WHERE id=?", c.Param("id")).Scan(&present); e != nil {
			failure(c, e)
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, assets.MaxImageBytes+(1<<20))
		file, _, e := c.Request.FormFile("file")
		if c.Request.MultipartForm != nil {
			defer c.Request.MultipartForm.RemoveAll()
		}
		if e != nil {
			failure(c, errors.New("invalid image upload"))
			return
		}
		defer file.Close()
		data, e := io.ReadAll(io.LimitReader(file, assets.MaxImageBytes+1))
		if e != nil || len(data) > assets.MaxImageBytes {
			failure(c, errors.New("image upload exceeds limit"))
			return
		}
		meta, e := assets.StoreImageWithQuota(s.AssetRoot, data, assets.DefaultScreenQuota)
		if errors.Is(e, assets.ErrQuotaExceeded) {
			failure(c, errors.New("image storage quota exceeded"))
			return
		}
		if e != nil {
			failure(c, errors.New("image validation or storage failed"))
			return
		}
		success(c, meta)
	})
	serveAsset := func(runtime bool) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Header("Cache-Control", "private, no-store")
			c.Header("X-Content-Type-Options", "nosniff")
			hash := c.Param("hash")
			if !assetPattern.MatchString(hash) {
				failure(c, sql.ErrNoRows)
				return
			}
			// An omitted version retains compatibility, but a supplied one must be
			// unambiguous and identify the current draft or published snapshot.
			versions, supplied := c.Request.URL.Query()["version"]
			if supplied && (len(versions) != 1 || !idPattern.MatchString(versions[0])) {
				failure(c, errors.New("invalid asset version"))
				return
			}
			query := `SELECT a.mime,a.size_bytes,s.draft_version_id,s.version FROM screens s JOIN version_assets va ON va.version_id=s.draft_version_id JOIN assets a ON a.sha256=va.asset_hash WHERE s.id=? AND va.kind='image' AND a.sha256=?`
			key := c.Param("id")
			if runtime {
				query = `SELECT a.mime,a.size_bytes,s.published_version_id,s.version FROM screens s JOIN version_assets va ON va.version_id=s.published_version_id JOIN assets a ON a.sha256=va.asset_hash WHERE s.slug=? AND va.kind='image' AND a.sha256=?`
				key = c.Param("slug")
			}
			var mime, authorizedVersion string
			var size int64
			var revision int64
			if e := db.QueryRowContext(c.Request.Context(), query, key, hash).Scan(&mime, &size, &authorizedVersion, &revision); e != nil || supplied && versions[0] != authorizedVersion {
				failure(c, sql.ErrNoRows)
				return
			}
			data, meta, e := loadImage(s.AssetRoot, hash)
			if e != nil || mime != meta.MIME || size != meta.Size {
				failure(c, errors.New("asset unavailable"))
				return
			}
			// Verify again after file I/O. The revision also catches a switch away
			// from and back to the same version while the file was being read.
			var currentMIME, currentVersion string
			var currentSize, currentRevision int64
			if e := db.QueryRowContext(c.Request.Context(), query, key, hash).Scan(&currentMIME, &currentSize, &currentVersion, &currentRevision); e != nil || currentVersion != authorizedVersion || currentRevision != revision || currentMIME != mime || currentSize != size {
				failure(c, sql.ErrNoRows)
				return
			}
			c.Header("Content-Length", strconv.FormatInt(size, 10))
			c.Data(200, mime, data)
		}
	}
	r.GET("/screens/:id/assets/:hash", serveAsset(false))
	servePreview := func(runtime bool) gin.HandlerFunc {
		return func(c *gin.Context) {
			query := `SELECT a.sha256,a.mime,a.size_bytes FROM screens s JOIN version_assets va ON va.version_id=s.draft_version_id JOIN assets a ON a.sha256=va.asset_hash WHERE s.id=? AND va.kind='preview'`
			key := c.Param("id")
			if runtime {
				query = `SELECT a.sha256,a.mime,a.size_bytes FROM screens s JOIN version_assets va ON va.version_id=s.published_version_id JOIN assets a ON a.sha256=va.asset_hash WHERE s.slug=? AND va.kind='preview'`
				key = c.Param("slug")
			}
			var hash, mime string
			var size int64
			if e := db.QueryRow(query, key).Scan(&hash, &mime, &size); e != nil {
				failure(c, sql.ErrNoRows)
				return
			}
			data, meta, e := assets.LoadImage(s.AssetRoot, hash)
			if e != nil || mime != meta.MIME || size != meta.Size {
				failure(c, errors.New("preview unavailable"))
				return
			}
			c.Header("Cache-Control", "private, no-store")
			c.Header("X-Content-Type-Options", "nosniff")
			c.Data(200, mime, data)
		}
	}
	r.GET("/screens/:id/preview", servePreview(false))
	r.PUT("/screens/:id/draft", func(c *gin.Context) {
		var v struct {
			ExpectedVersion int             `json:"expectedVersion"`
			Scene           json.RawMessage `json:"scene"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxDraftRequestBytes)
		decoder := json.NewDecoder(c.Request.Body)
		if e := decoder.Decode(&v); e != nil {
			failure(c, e)
			return
		}
		// Read through EOF: chunked bodies and trailing whitespace must respect
		// the same limit as requests with a Content-Length.
		var tail json.RawMessage
		if e := decoder.Decode(&tail); e != io.EOF {
			if e == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"code": "VALIDATION_ERROR", "message": "草稿请求只能包含一个 JSON 对象"}, "requestId": c.GetString("requestId")})
				return
			}
			failure(c, e)
			return
		}
		id, e := s.SaveDraft(c.Param("id"), v.ExpectedVersion, v.Scene)
		if e != nil {
			failure(c, e)
			return
		}
		success(c, gin.H{"versionId": id})
	})
	r.GET("/screens/:id/publish-check", func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		expected, err := strconv.Atoi(c.Query("expectedVersion"))
		if err != nil || expected < 1 {
			failure(c, errors.New("expectedVersion 必须为正整数"))
			return
		}
		result, err := s.CheckDraftPublication(c.Request.Context(), c.Param("id"), expected)
		if err != nil {
			failure(c, err)
			return
		}
		success(c, result)
	})
	action := func(publish bool) gin.HandlerFunc {
		return func(c *gin.Context) {
			// Notify only after the publication transaction commits, and before
			// reporting success. Transport can synchronously retire the old
			// runtime streams without coupling the scene service to WebSockets.
			notifyPublicationChanged := func() {
				for _, notify := range publicationChanged {
					if notify != nil {
						notify(c.Param("id"))
					}
				}
			}
			var v struct {
				ExpectedVersion int    `json:"expectedVersion"`
				ConfirmWarnings bool   `json:"confirmWarnings"`
				Note            string `json:"note"`
			}
			if e := c.ShouldBindJSON(&v); e != nil {
				failure(c, e)
				return
			}
			if publish {
				note := strings.TrimSpace(v.Note)
				if utf8.RuneCountInString(note) > 200 || strings.ContainsRune(note, 0) {
					httptransport.Fail(c, 400, "VALIDATION_ERROR", "发布备注最多 200 字")
					return
				}
				warnings, e := s.publishWithRecord(c.Request.Context(), c.Param("id"), v.ExpectedVersion, v.ConfirmWarnings, publication{actor: c.GetString("publicationActor"), note: note})
				if errors.Is(e, ErrPublishWarnings) {
					c.JSON(http.StatusConflict, gin.H{"error": gin.H{"code": "PUBLISH_WARNINGS", "message": "发布存在警告，需要显式确认", "details": warnings}, "requestId": c.GetString("requestId")})
					return
				}
				if e != nil {
					failure(c, e)
					return
				}
				notifyPublicationChanged()
				success(c, gin.H{"warnings": warnings})
				return
			}
			if e := s.Unpublish(c.Param("id"), v.ExpectedVersion); e != nil {
				failure(c, e)
				return
			}
			notifyPublicationChanged()
			success(c, gin.H{})
		}
	}
	r.POST("/screens/:id/publish", action(true))
	r.POST("/screens/:id/unpublish", action(false))
}

// screenListQuery parses the bounded GET /screens query. Legacy callers that
// send no pagination parameters keep the first historical page, while every
// new page beyond it is reachable through page/pageSize. A non-empty cursor is
// an opaque keyset position and takes precedence over page (the two are
// mutually exclusive on the wire), so a client can walk the list without
// LIMIT/OFFSET drift; an invalid cursor is an explicit 400. Out-of-contract
// values are explicit 400 validation errors rather than a silently truncated
// list.
func screenListQuery(c *gin.Context) (ScreenQuery, error) {
	query := ScreenQuery{Page: 1, PageSize: DefaultScreenPageSize}
	if cursor := strings.TrimSpace(c.Query("cursor")); cursor != "" {
		if _, e := decodeScreenCursor(cursor); e != nil {
			return query, e
		}
		query.Cursor = cursor
	} else if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		value, e := strconv.Atoi(raw)
		if e != nil || value < 1 || value > maxScreenListPage {
			return query, errors.New("page 必须为大于 0 的整数")
		}
		query.Page = value
	}
	if raw := strings.TrimSpace(c.Query("pageSize")); raw != "" {
		value, e := strconv.Atoi(raw)
		if e != nil || value < 1 || value > MaxScreenPageSize {
			return query, fmt.Errorf("pageSize 必须为 1 到 %d 之间的整数", MaxScreenPageSize)
		}
		query.PageSize = value
	}
	search := strings.TrimSpace(c.Query("search"))
	if search == "" {
		search = strings.TrimSpace(c.Query("q"))
	}
	if !utf8.ValidString(search) || utf8.RuneCountInString(search) > 120 {
		return query, errors.New("搜索词必须有效且不超过 120 个字符")
	}
	query.Search = search
	query.FolderID = strings.TrimSpace(c.Query("folderId"))
	if query.FolderID != "" && !idPattern.MatchString(query.FolderID) {
		return query, errors.New("folderId 无效")
	}
	query.Publication = strings.TrimSpace(c.Query("publication"))
	switch query.Publication {
	case "", "published", "draft":
		return query, nil
	default:
		return query, errors.New("publication 必须为 published 或 draft")
	}
}

// Redaction walks every value in a large published document. Reuse one
// read-only allowlist rather than allocating ~60 entries for each leaf.
var runtimeSceneAllowedKeys = map[string]bool{"schemaVersion": true, "canvas": true, "width": true, "height": true, "background": true, "fit": true, "align": true, "overflow": true, "mode": true, "layers": true, "objects": true, "id": true, "name": true, "visible": true, "locked": true, "type": true, "layerId": true, "parentId": true, "z": true, "transform": true, "pivot": true, "geometry": true, "assetHash": true, "style": true, "bindings": true, "actions": true, "x": true, "y": true, "points": true, "closed": true, "segments": true, "text": true, "fill": true, "stroke": true, "strokeWidth": true, "opacity": true, "fontSize": true, "fontFamily": true, "textAlign": true, "textVAlign": true, "textWrap": true, "textScaleX": true, "textLineHeight": true, "fontWeight": true, "fontStyle": true, "startArrow": true, "endArrow": true, "dashPattern": true, "rotation": true, "property": true, "pointIds": true, "op": true, "params": true, "decimals": true, "suffix": true, "badPolicy": true, "trigger": true, "pointId": true, "targetScreenId": true, "textAnchorInset": true}

func cleanRuntime(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, value := range x {
			switch k {
			case "gradientDirection":
				if dir, ok := value.(string); ok && (dir == "linear.east" || dir == "linear.south") {
					out[k] = dir
				}
				continue
			case "gradientColor":
				if color, ok := value.(string); ok && len(color) <= 9 && len(color) > 0 && color[0] == '#' && strings.Trim(color[1:], "0123456789abcdefABCDEF") == "" && (len(color) == 4 || len(color) == 5 || len(color) == 7 || len(color) == 9) {
					out[k] = color
				}
				continue
			case "htText", "fillOpenPath", "pipeBand", "flowReverse":
				if enabled, ok := value.(bool); ok && enabled {
					out[k] = true
				}
				continue
			case "flowRate":
				// Decode paths can use either float64 or json.Number. Never
				// coerce strings or admit a non-finite value.
				var rate float64
				var valid bool
				switch number := value.(type) {
				case float64:
					rate, valid = number, true
				case json.Number:
					n, err := number.Float64()
					rate, valid = n, err == nil
				}
				if valid && rate >= 0.25 && rate <= 4 {
					out[k] = rate
				}
				continue
			}
			if !runtimeSceneAllowedKeys[k] {
				continue
			}
			if k == "params" {
				out[k] = cleanRuntimeParams(value)
				continue
			}
			if k == "bindings" {
				out[k] = cleanRuntimeBindings(value)
				continue
			}
			if k == "actions" {
				out[k] = cleanRuntimeActions(value)
				continue
			}
			out[k] = cleanRuntime(value)
		}
		return out
	case []any:
		out := make([]any, 0, len(x))
		for _, item := range x {
			out = append(out, cleanRuntime(item))
		}
		return out
	default:
		return v
	}
}

// Preserve the fact that action fields were removed; a filtered script or
// option must never turn an imported action into an apparently safe command.
func cleanRuntimeActions(value any) []any {
	actions, ok := value.([]any)
	if !ok {
		return []any{map[string]any{"_unsupported": true}}
	}
	out := make([]any, 0, len(actions))
	for _, raw := range actions {
		action, ok := raw.(map[string]any)
		if !ok {
			out = append(out, map[string]any{"_unsupported": true})
			continue
		}
		clean := map[string]any{}
		for key, item := range action {
			switch key {
			case "type", "trigger", "targetScreenId", "pointId":
				clean[key] = cleanRuntime(item)
			default:
				clean["_unsupported"] = true
			}
		}
		out = append(out, clean)
	}
	return out
}

func cleanRuntimeBindings(value any) []any {
	bindings, ok := value.([]any)
	if !ok {
		return []any{map[string]any{"params": map[string]any{"_unsupported": true}}}
	}
	out := make([]any, 0, len(bindings))
	for _, raw := range bindings {
		binding, ok := raw.(map[string]any)
		if !ok {
			out = append(out, map[string]any{"params": map[string]any{"_unsupported": true}})
			continue
		}
		clean := make(map[string]any, len(binding))
		unsupported := false
		for key, value := range binding {
			switch key {
			case "params":
				if property, ok := binding["property"].(string); ok && binding["op"] == "mapRange" && animationRangeProperty(property) {
					clean[key] = cleanRuntimeAnimationParams(property, value)
				} else {
					clean[key] = cleanRuntimeParams(value)
				}
			case "id":
				// A binding identifier is inert metadata used by the source schema.
				if id, ok := value.(string); ok && len(id) <= 256 {
					clean[key] = id
				} else {
					unsupported = true
				}
			case "transformScript":
				if source, ok := value.(string); ok && len(source) <= 16384 {
					clean[key] = source
				} else {
					unsupported = true
				}
			case "property", "pointIds", "op", "badPolicy":
				clean[key] = cleanRuntime(value)
			default:
				unsupported = true
			}
		}
		if unsupported {
			params, ok := clean["params"].(map[string]any)
			if !ok {
				params = make(map[string]any)
			}
			params["_unsupported"] = true
			clean["params"] = params
		}
		out = append(out, clean)
	}
	return out
}

// Keep exactly the validated numeric mapRange schema for the declared animation
// properties. A malformed import still reaches the UI as unsupported; no
// source expressions or unknown parameters get through the allowlist.
func animationRangeProperty(property string) bool {
	return property == "rotation" || property == "opacity" || property == "level" || property == "position"
}

func cleanRuntimeAnimationParams(property string, value any) map[string]any {
	raw, err := json.Marshal(value)
	if err != nil || !parseAnimationBindingParams(property, raw) {
		return map[string]any{"_unsupported": true}
	}
	// Guard both in-memory ownership and future callers by decoding the
	// sanitized data; parseAnimationBindingParams admitted only finite numbers
	// in the precise property-specific key sets.
	var clean map[string]any
	if json.Unmarshal(raw, &clean) != nil {
		return map[string]any{"_unsupported": true}
	}
	return clean
}

// Preserve the fact that parameters were discarded, without exposing unknown
// content. Otherwise a filtered binding can appear to have different semantics.
func cleanRuntimeParams(value any) map[string]any {
	input, ok := value.(map[string]any)
	if !ok {
		return map[string]any{"_unsupported": true}
	}
	out := make(map[string]any, len(input))
	for key, value := range input {
		switch key {
		case "decimals", "suffix", "trueColor", "falseColor":
			out[key] = cleanRuntime(value)
		case "defaultColor", "unknownColor":
			if color, ok := value.(string); ok {
				out[key] = color
			} else {
				out["_unsupported"] = true
			}
		case "ranges":
			ranges, valid := cleanRuntimeRanges(value)
			if !valid {
				out["_unsupported"] = true
			}
			out[key] = ranges
		case "map":
			entries, ok := value.(map[string]any)
			if !ok || len(entries) == 0 || len(entries) > 128 {
				out["_unsupported"] = true
				continue
			}
			mapped := make(map[string]any, len(entries))
			for name, raw := range entries {
				text, ok := raw.(string)
				if !ok || len(name) > 512 || len(text) > 1024 {
					out["_unsupported"] = true
					continue
				}
				mapped[name] = text
			}
			out[key] = mapped
		default:
			out["_unsupported"] = true
		}
	}
	return out
}

// Range endpoints are inclusive/exclusive [min,max); input order is preserved.
// Unknown fields invalidate the complete rule rather than being silently lost.
func cleanRuntimeRanges(value any) ([]any, bool) {
	items, ok := value.([]any)
	if !ok || len(items) == 0 || len(items) > 64 {
		return nil, false
	}
	out := make([]any, 0, len(items))
	valid := true
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			valid = false
			continue
		}
		entry := make(map[string]any, 3)
		for key, value := range item {
			switch key {
			case "min", "max":
				if n, ok := value.(float64); ok {
					entry[key] = n
				} else {
					valid = false
				}
			case "color":
				if color, ok := value.(string); ok {
					entry[key] = color
				} else {
					valid = false
				}
			default:
				valid = false
			}
		}
		if len(entry) != 3 {
			valid = false
		}
		out = append(out, entry)
	}
	return out, valid
}
