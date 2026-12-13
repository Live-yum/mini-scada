package scada

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mini-scada/internal/assets/lifecycle"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrScreenPublished  = errors.New("画面已发布，须先取消发布")
	ErrScreenReferenced = errors.New("画面仍被其他画面的跳转引用")
	ErrScreenNameTaken  = errors.New("同一目录已存在同名画面")
	ErrScreenSlugTaken  = errors.New("画面标识已被占用")
)

// ScreenPatch carries the optional fields of an update. A nil field is left
// unchanged; an empty folderID moves the screen to the root. A slug change is
// refused while the screen is published, because the published URL must stay
// stable for operators and embeds.
type ScreenPatch struct {
	Name     *string
	Slug     *string
	FolderID *string
}

func normalizeScreenName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if len(name) == 0 || len(name) > 120 || !utf8.ValidString(name) || strings.ContainsAny(name, "\x00\r\n") {
		return "", errors.New("画面名称必须为 1 至 120 字节且不含控制字符")
	}
	return strings.ToLower(name), nil
}

func validSlug(slug string) bool { return slugPattern.MatchString(slug) }

// folderForNormalization maps an optional folder to the key used by the unique
// (folder, name_norm) index.
func folderKey(folder string) string { return folder }

// UpdateScreen applies a name/slug/folder change with optimistic concurrency.
func (s Service) UpdateScreen(id string, expected int, patch ScreenPatch) (Screen, error) {
	if expected < 1 {
		return Screen{}, errors.New("expectedVersion 必填")
	}
	tx, e := s.DB.Begin()
	if e != nil {
		return Screen{}, e
	}
	defer tx.Rollback()
	var name, slug, mode string
	var version int
	var published sql.NullString
	var folder sql.NullString
	if e = tx.QueryRow(`SELECT name,slug,mode,version,published_version_id,folder_id FROM screens WHERE id=?`, id).Scan(&name, &slug, &mode, &version, &published, &folder); e != nil {
		return Screen{}, e
	}
	if version != expected {
		return Screen{}, ErrConflict
	}
	newName, newSlug, newFolder := name, slug, folder.String
	nameChanged, slugChanged, folderChanged := false, false, false
	if patch.Name != nil {
		normalized, err := normalizeScreenName(*patch.Name)
		if err != nil {
			return Screen{}, err
		}
		if *patch.Name != name {
			newName = strings.TrimSpace(*patch.Name)
			nameChanged = true
			// Uniqueness is checked in the same transaction against the target
			// folder, so two concurrent renames cannot both win.
			var taken int
			if e = tx.QueryRow(`SELECT count(*) FROM screens WHERE COALESCE(folder_id,'')=? AND name_norm=? AND id<>?`, folderKey(newFolder), normalized, id).Scan(&taken); e != nil {
				return Screen{}, e
			}
			if taken > 0 {
				return Screen{}, ErrScreenNameTaken
			}
		}
	}
	if patch.Slug != nil && *patch.Slug != slug {
		if published.Valid {
			return Screen{}, ErrScreenPublished
		}
		if !validSlug(*patch.Slug) {
			return Screen{}, errors.New("画面标识须为 1 至 80 位小写字母、数字或连字符，且以字母或数字开头")
		}
		var taken int
		if e = tx.QueryRow(`SELECT count(*) FROM screens WHERE slug=? AND id<>?`, *patch.Slug, id).Scan(&taken); e != nil {
			return Screen{}, e
		}
		if taken > 0 {
			return Screen{}, ErrScreenSlugTaken
		}
		newSlug = *patch.Slug
		slugChanged = true
	}
	if patch.FolderID != nil {
		newFolder = *patch.FolderID
		folderChanged = true
		if newFolder != "" {
			var present int
			if e = tx.QueryRow(`SELECT count(*) FROM folders WHERE id=?`, newFolder).Scan(&present); e != nil {
				return Screen{}, e
			}
			if present == 0 {
				return Screen{}, sql.ErrNoRows
			}
		}
		// Moving to a folder that already contains the same name must be
		// explicit rather than silently creating a duplicate path.
		var taken int
		if e = tx.QueryRow(`SELECT count(*) FROM screens WHERE COALESCE(folder_id,'')=? AND name_norm=? AND id<>?`, folderKey(newFolder), strings.ToLower(newName), id).Scan(&taken); e != nil {
			return Screen{}, e
		}
		if taken > 0 {
			return Screen{}, ErrScreenNameTaken
		}
	}
	if !nameChanged && !slugChanged && !folderChanged {
		return Screen{}, errors.New("没有需要修改的字段")
	}
	var folderArg any
	if newFolder != "" {
		folderArg = newFolder
	}
	res, e := tx.Exec(`UPDATE screens SET name=?,name_norm=?,slug=?,folder_id=?,version=version+1,updated_ms=? WHERE id=? AND version=?`, newName, strings.ToLower(newName), newSlug, folderArg, stamp(), id, expected)
	if e != nil {
		return Screen{}, e
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return Screen{}, ErrConflict
	}
	if e = tx.Commit(); e != nil {
		return Screen{}, e
	}
	return s.GetScreen(id)
}

// GetScreen returns one screen with its current draft/published pointers.
func (s Service) GetScreen(id string) (Screen, error) {
	var item Screen
	e := s.DB.QueryRow(`SELECT id,COALESCE(folder_id,''),name,slug,mode,version,COALESCE(draft_version_id,''),COALESCE(published_version_id,'') FROM screens WHERE id=?`, id).Scan(&item.ID, &item.FolderID, &item.Name, &item.Slug, &item.Mode, &item.Version, &item.DraftVersionID, &item.PublishedVersionID)
	return item, e
}

// DeleteScreen removes an unpublished, unreferenced screen and all its versions.
func (s Service) DeleteScreen(id string, expected int) error {
	if expected < 1 {
		return errors.New("expectedVersion 必填")
	}
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var version int
	var published sql.NullString
	if e = tx.QueryRow(`SELECT version,published_version_id FROM screens WHERE id=?`, id).Scan(&version, &published); e != nil {
		return e
	}
	if version != expected {
		return ErrConflict
	}
	if published.Valid {
		return ErrScreenPublished
	}
	var inbound int
	if e = tx.QueryRow(`SELECT count(*) FROM version_links l JOIN screen_versions v ON v.id=l.version_id WHERE l.target_screen_id=?`, id).Scan(&inbound); e != nil {
		return e
	}
	if inbound > 0 {
		return fmt.Errorf("%w（%d 处跳转）", ErrScreenReferenced, inbound)
	}
	// screen_versions references screens with ON DELETE RESTRICT, so delete the
	// versions first; their assets/bindings/links cascade. view_tokens.version_id
	// references screen_versions without an ON DELETE clause, so any token that
	// still names one of these versions would abort the delete with a foreign key
	// error. Tokens belonging to this screen are removed by the screens cascade;
	// clearing the version reference first (for stray references of other screens
	// too) keeps the whole delete in one transaction.
	if _, e = tx.Exec(`UPDATE view_tokens SET version_id=NULL WHERE version_id IN (SELECT id FROM screen_versions WHERE screen_id=?)`, id); e != nil {
		return e
	}
	if _, e = tx.Exec(`DELETE FROM screen_versions WHERE screen_id=?`, id); e != nil {
		return e
	}
	res, e := tx.Exec(`DELETE FROM screens WHERE id=? AND version=?`, id, expected)
	if e != nil {
		return e
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return ErrConflict
	}
	return tx.Commit()
}

// DuplicateScreen copies the current draft (scene, assets and bindings) into a
// brand-new unpublished screen. The source is never modified.
//
// D03b: a source draft that references asset files is copied while holding the
// cross-process asset lifecycle lock, after every referenced file has been
// re-read and matched against the assets row. The reference rows and the new
// screen commit in one short transaction before the lock is released, so the
// online GC cannot delete a file between the check and the copied reference.
func (s Service) DuplicateScreen(sourceID, name, slug string, folderID *string) (Screen, error) {
	if !validSlug(slug) {
		return Screen{}, errors.New("画面标识须为 1 至 80 位小写字母、数字或连字符，且以字母或数字开头")
	}
	if _, e := normalizeScreenName(name); e != nil {
		return Screen{}, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var draftVersion string
	if e := s.DB.QueryRowContext(ctx, `SELECT COALESCE(draft_version_id,'') FROM screens WHERE id=?`, sourceID).Scan(&draftVersion); e != nil {
		return Screen{}, e
	}
	if draftVersion == "" {
		return Screen{}, errors.New("源画面还没有草稿，无法复制")
	}
	images, e := listVersionImages(ctx, s.DB, draftVersion)
	if e != nil {
		return Screen{}, e
	}
	if len(images) == 0 {
		// No referenced files: no lock is needed, but the transaction below
		// still fails closed if the draft changes to a version with assets.
		return s.duplicateScreen(ctx, sourceID, name, slug, folderID, false)
	}
	if s.AssetRoot == "" {
		return Screen{}, errors.New("画面资源目录不可用")
	}
	var out Screen
	e = lifecycle.WithLock(ctx, s.AssetRoot, func() error {
		var inner error
		out, inner = s.duplicateScreen(ctx, sourceID, name, slug, folderID, true)
		return inner
	})
	return out, e
}

// duplicateScreen performs the copy. locked reports whether the caller holds
// the asset lifecycle lock; when it does not, a draft that turns out to
// reference asset files is rejected instead of copied without verification.
func (s Service) duplicateScreen(ctx context.Context, sourceID, name, slug string, folderID *string, locked bool) (Screen, error) {
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return Screen{}, e
	}
	defer tx.Rollback()
	var mode, sourceName, sourceFolder string
	var draft sql.NullString
	if e = tx.QueryRow(`SELECT name,mode,COALESCE(draft_version_id,''),COALESCE(folder_id,'') FROM screens WHERE id=?`, sourceID).Scan(&sourceName, &mode, &draft, &sourceFolder); e != nil {
		return Screen{}, e
	}
	if draft.String == "" {
		return Screen{}, errors.New("源画面还没有草稿，无法复制")
	}
	// Re-read the reference rows and verify the files inside the same lock (or
	// fail closed when the draft changed and the lock was not taken).
	referencedImages, e := listVersionImages(ctx, tx, draft.String)
	if e != nil {
		return Screen{}, e
	}
	if len(referencedImages) > 0 {
		if !locked {
			return Screen{}, errors.New("源画面资源在复制期间发生变化，请重试")
		}
		if e = verifyVersionAssetFiles(s.AssetRoot, referencedImages); e != nil {
			return Screen{}, e
		}
	}
	targetFolder := sourceFolder
	if folderID != nil {
		targetFolder = *folderID
	}
	if targetFolder != "" {
		var present int
		if e = tx.QueryRow(`SELECT count(*) FROM folders WHERE id=?`, targetFolder).Scan(&present); e != nil {
			return Screen{}, e
		}
		if present == 0 {
			return Screen{}, sql.ErrNoRows
		}
	}
	var taken int
	if e = tx.QueryRow(`SELECT count(*) FROM screens WHERE COALESCE(folder_id,'')=? AND name_norm=?`, targetFolder, strings.ToLower(strings.TrimSpace(name))).Scan(&taken); e != nil {
		return Screen{}, e
	}
	if taken > 0 {
		return Screen{}, ErrScreenNameTaken
	}
	if e = tx.QueryRow(`SELECT count(*) FROM screens WHERE slug=?`, slug).Scan(&taken); e != nil {
		return Screen{}, e
	}
	if taken > 0 {
		return Screen{}, ErrScreenSlugTaken
	}
	var sceneJSON, sha string
	if e = tx.QueryRow(`SELECT scene_json,scene_sha256 FROM screen_versions WHERE id=? AND screen_id=?`, draft.String, sourceID).Scan(&sceneJSON, &sha); e != nil {
		return Screen{}, e
	}
	newIDValue, e := newID()
	if e != nil {
		return Screen{}, e
	}
	versionID, e := newID()
	if e != nil {
		return Screen{}, e
	}
	t := stamp()
	var folderArg any
	if targetFolder != "" {
		folderArg = targetFolder
	}
	if _, e = tx.Exec(`INSERT INTO screens(id,folder_id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?)`, newIDValue, folderArg, strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(name)), slug, mode, t, t); e != nil {
		return Screen{}, e
	}
	if _, e = tx.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES(?,?,1,?,?,?,?)`, versionID, newIDValue, sceneJSON, sha, t, "复制自 "+sourceName); e != nil {
		return Screen{}, e
	}
	if _, e = tx.Exec(`INSERT INTO version_assets(version_id,asset_hash,kind) SELECT ?,asset_hash,kind FROM version_assets WHERE version_id=?`, versionID, draft.String); e != nil {
		return Screen{}, e
	}
	if _, e = tx.Exec(`INSERT INTO version_bindings(version_id,object_id,property,point_id) SELECT ?,object_id,property,point_id FROM version_bindings WHERE version_id=?`, versionID, draft.String); e != nil {
		return Screen{}, e
	}
	if _, e = tx.Exec(`INSERT INTO version_links(version_id,object_id,target_screen_id) SELECT ?,object_id,target_screen_id FROM version_links WHERE version_id=?`, versionID, draft.String); e != nil {
		return Screen{}, e
	}
	if _, e = tx.Exec(`UPDATE screens SET draft_version_id=?,version=1 WHERE id=?`, versionID, newIDValue); e != nil {
		return Screen{}, e
	}
	if e = tx.Commit(); e != nil {
		return Screen{}, e
	}
	return Screen{ID: newIDValue, Name: strings.TrimSpace(name), Slug: slug, Mode: mode, Version: 1, DraftVersionID: versionID}, nil
}

// VersionDetail returns one version of one screen, never of another screen.
func (s Service) VersionDetail(screenID, versionID string) (json.RawMessage, VersionInfo, error) {
	if !idPattern.MatchString(versionID) {
		return nil, VersionInfo{}, errors.New("无效的版本 ID")
	}
	var raw string
	var revision int64
	var info VersionInfo
	if e := s.DB.QueryRow(`SELECT scene_json,revision,created_ms,note,scene_sha256 FROM screen_versions WHERE id=? AND screen_id=?`, versionID, screenID).Scan(&raw, &revision, &info.CreatedMS, &info.Note, &info.SHA256); e != nil {
		return nil, VersionInfo{}, e
	}
	info.ID = versionID
	info.Revision = strconv.FormatInt(revision, 10)
	var draft, published sql.NullString
	if e := s.DB.QueryRow(`SELECT draft_version_id,published_version_id FROM screens WHERE id=?`, screenID).Scan(&draft, &published); e != nil {
		return nil, VersionInfo{}, e
	}
	info.Draft = draft.Valid && draft.String == versionID
	info.Published = published.Valid && published.String == versionID
	return json.RawMessage(raw), info, nil
}
