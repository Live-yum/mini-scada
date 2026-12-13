package scada

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"mini-scada/internal/assets"
	"mini-scada/internal/assets/lifecycle"
)

// VersionInfo exposes metadata only; historical scenes remain immutable.
type VersionInfo struct {
	ID          string `json:"id"`
	Revision    string `json:"revision"`
	CreatedMS   int64  `json:"createdMs"`
	Draft       bool   `json:"draft"`
	Published   bool   `json:"published"`
	PublishedMS int64  `json:"publishedMs,omitempty"`
	Publisher   string `json:"publisher,omitempty"`
	PublishNote string `json:"publishNote,omitempty"`
	// Note and SHA256 are only populated by the single-version detail query.
	Note   string `json:"note,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

type VersionPage struct {
	ScreenVersion int           `json:"screenVersion"`
	Items         []VersionInfo `json:"items"`
	NextBefore    *string       `json:"nextBefore"`
}

// Versions snapshots the screen pointers and a bounded descending revision page.
func (s Service) Versions(ctx context.Context, id string, before int64, limit int) (VersionPage, error) {
	return s.versions(ctx, id, before, limit, false)
}
func (s Service) versions(ctx context.Context, id string, before int64, limit int, includePublication bool) (VersionPage, error) {
	var page VersionPage
	if !idPattern.MatchString(id) || before < 0 || limit < 1 || limit > 100 {
		return page, errors.New("invalid version query")
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var draft, published sql.NullString
	if err = tx.QueryRowContext(ctx, `SELECT version,draft_version_id,published_version_id FROM screens WHERE id=?`, id).Scan(&page.ScreenVersion, &draft, &published); err != nil {
		return page, err
	}
	query := `SELECT id,revision,created_ms,0,'','' FROM screen_versions WHERE screen_id=? AND (?=0 OR revision<?) ORDER BY revision DESC LIMIT ?`
	if includePublication {
		query = `SELECT v.id,v.revision,v.created_ms,COALESCE(p.published_ms,0),COALESCE(p.actor,''),COALESCE(p.note,'')
 FROM screen_versions v LEFT JOIN screen_publications p ON p.version_id=v.id
 AND p.screen_revision=(SELECT MAX(screen_revision) FROM screen_publications WHERE version_id=v.id)
 WHERE v.screen_id=? AND (?=0 OR v.revision<?) ORDER BY v.revision DESC LIMIT ?`
	}
	rows, err := tx.QueryContext(ctx, query, id, before, before, limit+1)
	if err != nil {
		return page, err
	}
	page.Items = make([]VersionInfo, 0, limit+1)
	for rows.Next() {
		var v VersionInfo
		var revision int64
		if err = rows.Scan(&v.ID, &revision, &v.CreatedMS, &v.PublishedMS, &v.Publisher, &v.PublishNote); err != nil {
			rows.Close()
			return page, err
		}
		v.Revision = strconv.FormatInt(revision, 10)
		v.Draft = draft.Valid && v.ID == draft.String
		v.Published = published.Valid && v.ID == published.String
		page.Items = append(page.Items, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return page, err
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		n := page.Items[len(page.Items)-1].Revision
		page.NextBefore = &n
	}
	if err = tx.Commit(); err != nil {
		return page, err
	}
	return page, nil
}

// RestoreDraft copies a historical version into a new draft atomically. The
// published pointer and the source version are never changed.
//
// D03b: when the source version references asset files, the verification and
// the reference copy run while holding the cross-process asset lifecycle lock,
// so the online GC cannot delete a verified file before the copied
// version_assets rows commit.
func (s Service) RestoreDraft(ctx context.Context, screenID, sourceID string, expected int) (string, error) {
	if !idPattern.MatchString(screenID) || !idPattern.MatchString(sourceID) || expected < 1 {
		return "", errors.New("invalid version request")
	}
	images, err := listVersionImages(ctx, s.DB, sourceID)
	if err != nil {
		return "", err
	}
	if len(images) == 0 {
		return s.restoreDraft(ctx, screenID, sourceID, expected)
	}
	if s.AssetRoot == "" {
		return "", errors.New("画面资源目录不可用")
	}
	var out string
	err = lifecycle.WithLock(ctx, s.AssetRoot, func() error {
		var inner error
		out, inner = s.restoreDraft(ctx, screenID, sourceID, expected)
		return inner
	})
	return out, err
}

// restoreDraft is the copy body. When called by RestoreDraft for a version with
// assets it already holds the asset lifecycle lock, and it verifies the files
// again before the short transaction commits the copied references.
func (s Service) restoreDraft(ctx context.Context, screenID, sourceID string, expected int) (string, error) {
	var raw, hash, mode string
	var sourceRevision int64
	err := s.DB.QueryRowContext(ctx, `SELECT v.scene_json,v.scene_sha256,v.revision,s.mode FROM screen_versions v JOIN screens s ON s.id=v.screen_id WHERE v.id=? AND v.screen_id=?`, sourceID, screenID).Scan(&raw, &hash, &sourceRevision, &mode)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(raw))
	if hex.EncodeToString(sum[:]) != hash {
		return "", errors.New("historical scene integrity check failed")
	}
	scene, err := Validate([]byte(raw))
	if err != nil || scene.Mode != mode {
		return "", errors.New("historical scene is invalid")
	}
	images, err := listVersionImages(ctx, s.DB, sourceID)
	if err != nil {
		return "", err
	}
	if err = verifyVersionImages(s.AssetRoot, images, scene); err != nil {
		return "", err
	}
	newVersion, err := newID()
	if err != nil {
		return "", err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// Acquire the write reservation before reading the source. The draft FK is
	// deferred until commit and the transaction rolls back on any later failure.
	result, err := tx.ExecContext(ctx, `UPDATE screens SET draft_version_id=?,version=version+1,updated_ms=? WHERE id=? AND version=?`, newVersion, stamp(), screenID, expected)
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if n != 1 {
		return "", ErrConflict
	}
	var currentRaw, currentHash, currentMode string
	var currentRevision int64
	err = tx.QueryRowContext(ctx, `SELECT v.scene_json,v.scene_sha256,v.revision,s.mode FROM screen_versions v JOIN screens s ON s.id=v.screen_id WHERE v.id=? AND v.screen_id=?`, sourceID, screenID).Scan(&currentRaw, &currentHash, &currentRevision, &currentMode)
	if err != nil {
		return "", err
	}
	if currentRaw != raw || currentHash != hash || currentMode != mode || currentRevision != sourceRevision {
		return "", errors.New("historical scene changed during restore")
	}
	currentImages, err := listVersionImages(ctx, tx, sourceID)
	if err != nil {
		return "", err
	}
	if !reflect.DeepEqual(images, currentImages) {
		return "", errors.New("historical resources changed during restore")
	}
	if err = verifyVersionReferences(ctx, tx, sourceID, scene); err != nil {
		return "", err
	}
	var revision int64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(revision),0)+1 FROM screen_versions WHERE screen_id=?`, screenID).Scan(&revision); err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES(?,?,?,?,?,?,?)`, newVersion, screenID, revision, raw, hash, stamp(), fmt.Sprintf("restored from revision %d", sourceRevision))
	if err != nil {
		return "", err
	}
	for _, query := range []string{
		`INSERT INTO version_assets(version_id,asset_hash,kind) SELECT ?,asset_hash,kind FROM version_assets WHERE version_id=?`,
		`INSERT INTO version_bindings(version_id,object_id,property,point_id) SELECT ?,object_id,property,point_id FROM version_bindings WHERE version_id=?`,
		`INSERT INTO version_links(version_id,object_id,target_screen_id) SELECT ?,object_id,target_screen_id FROM version_links WHERE version_id=?`,
	} {
		if _, err = tx.ExecContext(ctx, query, newVersion, sourceID); err != nil {
			return "", err
		}
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return newVersion, nil
}

type versionImage struct {
	hash, mime, kind string
	size             int64
}

type versionQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func listVersionImages(ctx context.Context, queryer versionQueryer, version string) ([]versionImage, error) {
	rows, err := queryer.QueryContext(ctx, `SELECT a.sha256,a.mime,a.size_bytes,v.kind FROM version_assets v JOIN assets a ON a.sha256=v.asset_hash WHERE v.version_id=? AND v.kind IN ('image','preview') ORDER BY v.kind,a.sha256`, version)
	if err != nil {
		return nil, err
	}
	var images []versionImage
	for rows.Next() {
		var i versionImage
		if err = rows.Scan(&i.hash, &i.mime, &i.size, &i.kind); err != nil {
			rows.Close()
			return nil, err
		}
		images = append(images, i)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return images, nil
}

// verifyVersionAssetFiles re-reads every referenced image/preview file and
// checks its digest, size and MIME against the assets row. The caller must hold
// the asset lifecycle lock so the online GC cannot delete the file between this
// verification and the reference registration.
func verifyVersionAssetFiles(root string, images []versionImage) error {
	for _, image := range images {
		_, meta, e := assets.LoadImage(root, image.hash)
		if e != nil || meta.MIME != image.mime || meta.Size != image.size {
			return errors.New("画面资源缺失、被篡改或与登记信息不一致")
		}
	}
	return nil
}

func verifyVersionImages(root string, images []versionImage, scene *Scene) error {
	found := map[string]string{}
	for _, i := range images {
		_, meta, e := assets.LoadImage(root, i.hash)
		if e != nil || meta.MIME != i.mime || meta.Size != i.size {
			return errors.New("historical image is unavailable or invalid")
		}
		if i.kind == "image" {
			found[i.hash] = i.mime
		}
	}
	for _, a := range scene.Assets {
		if found[a.Hash] != a.MIME {
			return errors.New("historical image reference is missing")
		}
	}
	return nil
}

func verifyVersionReferences(ctx context.Context, tx *sql.Tx, version string, scene *Scene) error {
	type binding struct{ object, property, point string }
	type link struct{ object, target string }
	expectedBindings := map[binding]bool{}
	expectedLinks := map[link]bool{}
	for _, o := range scene.Objects {
		for _, b := range o.Bindings {
			for _, id := range b.PointIDs {
				expectedBindings[binding{o.ID, b.Property, id}] = true
			}
		}
		for _, a := range o.Actions {
			if a.Type == "history" || a.Type == "popup" {
				expectedBindings[binding{o.ID, "action:" + a.Type, a.PointID}] = true
			}
			if a.Type == "navigate" {
				expectedLinks[link{o.ID, a.TargetScreenID}] = true
			}
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT b.object_id,b.property,b.point_id,p.id,p.archived FROM version_bindings b LEFT JOIN points p ON p.id=b.point_id WHERE b.version_id=?`, version)
	if err != nil {
		return err
	}
	for rows.Next() {
		var b binding
		var id sql.NullString
		var archived sql.NullInt64
		if err = rows.Scan(&b.object, &b.property, &b.point, &id, &archived); err != nil {
			rows.Close()
			return err
		}
		if !id.Valid || !archived.Valid || !expectedBindings[b] {
			rows.Close()
			return errors.New("historical point reference is unavailable or invalid")
		}
		// Action references keep their binding while the point is archived (the
		// importer records it, the editor keeps it, and runtime queries hide the
		// point per request). Rejecting the version would block restoring a draft
		// that becomes usable again as soon as the operator restores the point.
		// Ordinary bindings keep the existing strict rule: they are only created
		// for live points when the operator edits the scene, and F2 is limited to
		// imported action references.
		if archived.Int64 != 0 && !strings.HasPrefix(b.property, "action:") {
			rows.Close()
			return errors.New("historical point reference is unavailable or invalid")
		}
		delete(expectedBindings, b)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(expectedBindings) != 0 {
		return errors.New("historical point reference is missing")
	}
	rows, err = tx.QueryContext(ctx, `SELECT l.object_id,l.target_screen_id,s.id FROM version_links l LEFT JOIN screens s ON s.id=l.target_screen_id WHERE l.version_id=?`, version)
	if err != nil {
		return err
	}
	for rows.Next() {
		var l link
		var id sql.NullString
		if err = rows.Scan(&l.object, &l.target, &id); err != nil {
			rows.Close()
			return err
		}
		if !id.Valid || !expectedLinks[l] {
			rows.Close()
			return errors.New("historical screen reference is unavailable or invalid")
		}
		delete(expectedLinks, l)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(expectedLinks) != 0 {
		return errors.New("historical screen reference is missing")
	}
	return nil
}
