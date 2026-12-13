package scada

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
)

const maxVersionExport = 64 << 20
const maxVersionExportAssets = 1000

// Export can decode large images, so a process-wide slot bounds concurrent work.
var versionExportSlot = make(chan struct{}, 1)
var errExportTooLarge = errors.New("export exceeds limit")

type boundedExport struct{ bytes.Buffer }

func (b *boundedExport) Write(p []byte) (int, error) {
	if len(p) > maxVersionExport-b.Len() {
		return 0, errExportTooLarge
	}
	return b.Buffer.Write(p)
}

func exportError(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{"error": gin.H{"code": code, "message": message, "details": []any{}}, "requestId": c.GetString("requestId")})
}

func registerVersionExport(r *gin.RouterGroup, db *sql.DB, root string, load func(string, string) ([]byte, assets.Image, error)) {
	r.POST("/screens/:id/export", func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		var request struct {
			VersionID string `json:"versionId"`
		}
		if c.ShouldBindJSON(&request) != nil || !idPattern.MatchString(c.Param("id")) || !idPattern.MatchString(request.VersionID) {
			exportError(c, 400, "VALIDATION_ERROR", "画面或版本标识无效")
			return
		}
		select {
		case versionExportSlot <- struct{}{}:
			defer func() { <-versionExportSlot }()
		default:
			exportError(c, 429, "EXPORT_BUSY", "已有导出任务正在执行")
			return
		}
		data, err := buildVersionExport(c, db, root, c.Param("id"), request.VersionID, load)
		if errors.Is(err, sql.ErrNoRows) {
			exportError(c, 404, "NOT_FOUND", "画面版本不存在")
			return
		}
		if errors.Is(err, errExportTooLarge) {
			exportError(c, 413, "EXPORT_TOO_LARGE", "导出归档超过 64 MiB 或图片数量超过 1000")
			return
		}
		if err != nil {
			exportError(c, 500, "EXPORT_FAILED", "画面或资源校验失败，未生成归档")
			return
		}
		c.Header("Content-Disposition", `attachment; filename="mini-scada-version.zip"`)
		c.Data(200, "application/zip", data)
	})
}

// A short database snapshot captures the immutable version and its asset
// authorizations. Files are verified independently after releasing the DB.
func buildVersionExport(c *gin.Context, db *sql.DB, root, screenID, versionID string, load func(string, string) ([]byte, assets.Image, error)) ([]byte, error) {
	tx, err := db.BeginTx(c.Request.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var raw, digest string
	var revision int
	if err = tx.QueryRowContext(c.Request.Context(), `SELECT scene_json,scene_sha256,revision FROM screen_versions WHERE id=? AND screen_id=?`, versionID, screenID).Scan(&raw, &digest, &revision); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(raw))
	if hex.EncodeToString(sum[:]) != digest {
		return nil, errors.New("scene digest mismatch")
	}
	scene, err := Validate([]byte(raw))
	if err != nil {
		return nil, err
	}
	if len(scene.Assets) > maxVersionExportAssets {
		return nil, errExportTooLarge
	}
	sort.Slice(scene.Assets, func(i, j int) bool { return scene.Assets[i].Hash < scene.Assets[j].Hash })
	type entry struct {
		Hash string `json:"sha256"`
		MIME string `json:"mime"`
		Size int64  `json:"size"`
		Path string `json:"path"`
	}
	entries := make([]entry, 0, len(scene.Assets))
	total := int64(len(raw))
	for _, ref := range scene.Assets {
		var mime string
		var size int64
		err = tx.QueryRowContext(c.Request.Context(), `SELECT a.mime,a.size_bytes FROM version_assets v JOIN assets a ON a.sha256=v.asset_hash WHERE v.version_id=? AND v.asset_hash=? AND v.kind='image'`, versionID, ref.Hash).Scan(&mime, &size)
		if err != nil || mime != ref.MIME || size <= 0 || size > assets.MaxImageBytes {
			return nil, errors.New("image authorization mismatch")
		}
		total += size
		if total > maxVersionExport {
			return nil, errExportTooLarge
		}
		entries = append(entries, entry{ref.Hash, mime, size, "assets/" + ref.Hash})
	}
	// Do not hold the application's sole database connection while reading and
	// decoding potentially large files. Version metadata is immutable through
	// the application API; every asset is independently checked against this
	// captured authorization snapshot before it is placed in the archive.
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("finish export snapshot: %w", err)
	}
	if err = c.Request.Context().Err(); err != nil {
		return nil, err
	}
	manifest, err := json.Marshal(struct {
		Format      string  `json:"format"`
		ScreenID    string  `json:"screenId"`
		VersionID   string  `json:"versionId"`
		Revision    int     `json:"revision"`
		SceneSHA256 string  `json:"sceneSha256"`
		Assets      []entry `json:"assets"`
	}{"mini-scada-screen-version-v1", screenID, versionID, revision, digest, entries})
	if err != nil {
		return nil, err
	}
	var out boundedExport
	zw := zip.NewWriter(&out)
	add := func(name string, data []byte) error {
		w, e := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if e != nil {
			return e
		}
		_, e = w.Write(data)
		return e
	}
	if err = add("manifest.json", manifest); err != nil {
		return nil, err
	}
	if err = add("scene.json", []byte(raw)); err != nil {
		return nil, err
	}
	for _, item := range entries {
		if err = c.Request.Context().Err(); err != nil {
			return nil, err
		}
		var data []byte
		var meta assets.Image
		data, meta, err = load(root, item.Hash)
		if err != nil || meta.Hash != item.Hash || meta.MIME != item.MIME || meta.Size != item.Size || int64(len(data)) != item.Size {
			return nil, errors.New("image content mismatch")
		}
		if err = c.Request.Context().Err(); err != nil {
			return nil, err
		}
		actual := sha256.Sum256(data)
		if hex.EncodeToString(actual[:]) != item.Hash {
			return nil, errors.New("image digest mismatch")
		}
		if err = add(item.Path, data); err != nil {
			return nil, err
		}
	}
	if err = zw.Close(); err != nil {
		return nil, err
	}
	if err = c.Request.Context().Err(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

var _ io.Writer = (*boundedExport)(nil)
