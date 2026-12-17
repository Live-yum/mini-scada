package scada

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"mini-scada/internal/assets"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/gin-gonic/gin"
)

// runtimeViewVersionKey is set only after validating a scoped view cookie.
type runtimeViewVersionKey struct{}

// WithRuntimeViewVersion carries the exact publication authorized for a scoped
// request across the transport and the published-scene handlers.
func WithRuntimeViewVersion(ctx context.Context, version string) context.Context {
	return context.WithValue(ctx, runtimeViewVersionKey{}, version)
}

// RuntimeVersionAllowed leaves administrator requests unchanged; scoped
// requests may read only their authenticated publication.
func RuntimeVersionAllowed(ctx context.Context, version string) bool {
	authorized, scoped := ctx.Value(runtimeViewVersionKey{}).(string)
	return !scoped || (authorized != "" && authorized == version)
}

// RegisterRuntimePublic registers the published-screen read routes. It must be
// mounted on a group that authorizes admins and scoped view sessions; it must
// never be mounted on the raw public router without that middleware.
func RegisterRuntimePublic(r *gin.RouterGroup, db *sql.DB) {
	registerRuntimePublicWithLoader(r, db, assets.LoadImage)
}

func registerRuntimePublicWithLoader(r *gin.RouterGroup, db *sql.DB, loadImage func(string, string) ([]byte, assets.Image, error)) {
	dir := os.Getenv("MINISCADA_DATA")
	if dir == "" {
		dir = "data"
	}
	assetRoot := filepath.Join(dir, "assets")
	success := func(c *gin.Context, v any) {
		c.JSON(http.StatusOK, gin.H{"data": v, "requestId": c.GetString("requestId")})
	}
	// Runtime responses are reachable with a scoped view session, so they share
	// the same redaction rules as the admin API.
	failure := writeFailure
	r.GET("/runtime/:slug/assets/:hash", func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		hash := c.Param("hash")
		if !assetPattern.MatchString(hash) {
			failure(c, sql.ErrNoRows)
			return
		}
		versions, supplied := c.Request.URL.Query()["version"]
		if supplied && (len(versions) != 1 || !idPattern.MatchString(versions[0])) {
			failure(c, errors.New("invalid asset version"))
			return
		}
		const query = `SELECT a.mime,a.size_bytes,s.published_version_id,s.version FROM screens s JOIN version_assets va ON va.version_id=s.published_version_id JOIN assets a ON a.sha256=va.asset_hash WHERE s.slug=? AND va.kind='image' AND a.sha256=?`
		var mime, authorizedVersion string
		var size int64
		var revision int64
		if e := db.QueryRowContext(c.Request.Context(), query, c.Param("slug"), hash).Scan(&mime, &size, &authorizedVersion, &revision); e != nil || supplied && versions[0] != authorizedVersion ||
			!RuntimeVersionAllowed(c.Request.Context(), authorizedVersion) {
			failure(c, sql.ErrNoRows)
			return
		}
		data, meta, e := loadImage(assetRoot, hash)
		if e != nil || mime != meta.MIME || size != meta.Size {
			failure(c, errors.New("asset unavailable"))
			return
		}
		var currentMIME, currentVersion string
		var currentSize, currentRevision int64
		if e := db.QueryRowContext(c.Request.Context(), query, c.Param("slug"), hash).Scan(&currentMIME, &currentSize, &currentVersion, &currentRevision); e != nil || currentVersion != authorizedVersion || currentRevision != revision || currentMIME != mime || currentSize != size {
			failure(c, sql.ErrNoRows)
			return
		}
		c.Header("Content-Length", strconv.FormatInt(size, 10))
		c.Data(200, mime, data)
	})
	r.GET("/runtime/:slug/preview", func(c *gin.Context) {
		const query = `SELECT a.sha256,a.mime,a.size_bytes,s.published_version_id FROM screens s JOIN version_assets va ON va.version_id=s.published_version_id JOIN assets a ON a.sha256=va.asset_hash WHERE s.slug=? AND va.kind='preview'`
		var hash, mime, version string
		var size int64
		if e := db.QueryRowContext(c.Request.Context(), query, c.Param("slug")).Scan(&hash, &mime, &size, &version); e != nil ||
			!RuntimeVersionAllowed(c.Request.Context(), version) {
			failure(c, sql.ErrNoRows)
			return
		}
		data, meta, e := assets.LoadImage(assetRoot, hash)
		if e != nil || mime != meta.MIME || size != meta.Size {
			failure(c, errors.New("preview unavailable"))
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(200, mime, data)
	})
	r.GET("/runtime/:slug/scene", func(c *gin.Context) {
		service := Service{DB: db, AssetRoot: assetRoot}
		raw, version, e := service.PublishedVersion(c.Param("slug"))
		if e != nil {
			if errors.Is(e, sql.ErrNoRows) {
				c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"code": "NOT_FOUND", "message": "画面未发布或发布版本不存在", "details": []any{}}, "requestId": c.GetString("requestId")})
				return
			}
			failure(c, e)
			return
		}
		if !RuntimeVersionAllowed(c.Request.Context(), version) {
			failure(c, sql.ErrNoRows)
			return
		}
		c.Header("X-Scene-Version", version)
		var scene map[string]any
		if e = json.Unmarshal(raw, &scene); e != nil {
			failure(c, e)
			return
		}
		clean := map[string]any{}
		for _, key := range []string{"schemaVersion", "canvas", "mode", "layers", "objects"} {
			if value, ok := scene[key]; ok {
				clean[key] = cleanRuntime(value)
			}
		}
		success(c, clean)
	})
}
