package importer

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/staging"
)

var stagedAssetHash = regexp.MustCompile(`^[0-9a-f]{64}$`)
var errStagedAssetBusy = errors.New("staged asset queue is full or timed out")

type stagedAssetGate struct {
	worker  chan struct{}
	waiters chan struct{}
	wait    time.Duration
}

var stagedAssetLimiter = stagedAssetGate{worker: make(chan struct{}, 1), waiters: make(chan struct{}, 8), wait: 5 * time.Second}

func (g *stagedAssetGate) acquire(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case g.worker <- struct{}{}:
		return func() { <-g.worker }, nil
	default:
	}
	select {
	case g.waiters <- struct{}{}:
		defer func() { <-g.waiters }()
	default:
		return nil, errStagedAssetBusy
	}
	timer := time.NewTimer(g.wait)
	defer timer.Stop()
	select {
	case g.worker <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-g.worker
			return nil, err
		}
		return func() { <-g.worker }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errStagedAssetBusy
	}
}

// stagedAssetState confines access to an active batch and one of its screens.
// The repository keeps the historic staged-batch/staged-screen join, so wrong
// batch or terminal state still reads as "not found".
func stagedAssetState(ctx context.Context, db *sql.DB, batch, screen string) (string, int64, error) {
	return importcommit.SelectStagedScreenAssetState(ctx, db, batch, screen)
}

func registerStagedAssets(group *gin.RouterGroup, db *sql.DB, dataDir string) {
	registerStagedAssetsWithLoader(group, db, dataDir, assets.LoadImage)
}

func registerStagedAssetsWithLoader(group *gin.RouterGroup, db *sql.DB, dataDir string, loadImage func(string, string) ([]byte, assets.Image, error)) {
	group.GET("/imports/:id/screens/:screen/assets/:hash", func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		batch, screen, hash := c.Param("id"), c.Param("screen"), c.Param("hash")
		if !staging.ValidID(batch) || !staging.ValidID(screen) || !stagedAssetHash.MatchString(hash) {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存图片不可用")
			return
		}
		release, err := stagedAssetLimiter.acquire(c.Request.Context())
		if err != nil {
			if c.Request.Context().Err() != nil {
				return
			}
			stageErr(c, http.StatusTooManyRequests, "ASSET_BUSY", "图片读取正在运行")
			return
		}
		defer release()
		key, version, err := stagedAssetState(c.Request.Context(), db, batch, screen)
		if err != nil {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存图片不可用")
			return
		}
		root, err := staging.Root(dataDir)
		if err != nil {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存图片不可用")
			return
		}
		_, scene, err := readStagedScene(root, batch, screen, key)
		if err != nil {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存图片不可用")
			return
		}
		mime := ""
		for _, ref := range scene.Assets {
			if ref.Hash == hash && ref.Kind == "image" {
				mime = ref.MIME
			}
		}
		if mime == "" {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存图片不可用")
			return
		}
		data, meta, err := loadImage(staging.AssetRoot(dataDir), hash)
		if err != nil || meta.MIME != mime || int64(meta.Width)*int64(meta.Height) > 16000000 {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存图片不可用")
			return
		}
		// Verify the staged file again after image I/O, including its digest.
		if _, _, err = readStagedScene(root, batch, screen, key); err != nil {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存图片不可用")
			return
		}
		currentKey, currentVersion, err := stagedAssetState(c.Request.Context(), db, batch, screen)
		if err != nil || currentKey != key || currentVersion != version || c.Request.Context().Err() != nil {
			stageErr(c, http.StatusNotFound, "NOT_FOUND", "暂存图片不可用")
			return
		}
		c.Header("Content-Length", strconv.FormatInt(meta.Size, 10))
		c.Data(http.StatusOK, mime, data)
	})
}
