package importcommit

import (
	"context"
	"database/sql"
)

// Screen is the screens row a commit creates for one imported screen. FolderID
// is the empty string for the root folder, which is written as SQL NULL: the
// importer has always used a nil folder argument for root screens, and the
// sibling-name checks rely on folder_id IS NULL to find them.
type Screen struct {
	ID        string
	Name      string
	NameNorm  string
	Slug      string
	Mode      string
	FolderID  string
	CreatedMS int64
	UpdatedMS int64
}

// InsertScreen writes one screens row. A duplicate slug or primary key returns
// the driver's constraint error unchanged, so the importer keeps mapping it to
// its existing 409 message.
func InsertScreen(ctx context.Context, db Execer, s Screen) error {
	_, err := db.ExecContext(ctx, `INSERT INTO screens(id,name,name_norm,slug,mode,folder_id,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?)`, s.ID, s.Name, s.NameNorm, s.Slug, s.Mode, nullableID(s.FolderID), s.CreatedMS, s.UpdatedMS)
	return err
}

// SelectSiblingNames returns the names of root screens and folders (when
// folderID is empty) or of the screens and folders directly inside folderID.
// The two UNION ALL queries are the historic conflict checks; the caller keeps
// comparing NFC/case-folded values itself.
func SelectSiblingNames(ctx context.Context, db Reader, folderID string) ([]string, error) {
	if folderID == "" {
		return queryNames(ctx, db, `SELECT name FROM screens WHERE folder_id IS NULL UNION ALL SELECT name FROM folders WHERE parent_id IS NULL`)
	}
	return queryNames(ctx, db, `SELECT name FROM screens WHERE folder_id=? UNION ALL SELECT name FROM folders WHERE parent_id=?`, folderID, folderID)
}

// queryNames scans a single-name result set.
func queryNames(ctx context.Context, db Reader, query string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// CountScreensBySlug counts screens with one slug. Slugs are globally unique, so
// the per-screen conflict policy uses the count as "slug already taken".
func CountScreensBySlug(ctx context.Context, db Reader, slug string) (int, error) {
	var count int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM screens WHERE slug=?`, slug).Scan(&count)
	return count, err
}

// CountScreensByID counts screens with one ID. Action-reference persistence uses
// it to decide whether a navigate target exists before writing a version_links
// row; a missing target becomes a warning diagnostic instead of a foreign-key
// failure.
func CountScreensByID(ctx context.Context, db Reader, screenID string) (int, error) {
	var count int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM screens WHERE id=?`, screenID).Scan(&count)
	return count, err
}

// ScreenRef is the target a per-screen overwrite resolved by slug. Version is
// read because the historic query selected it; overwrite itself recomputes the
// next revision instead of trusting the screen's version counter.
type ScreenRef struct {
	ID      string
	Name    string
	Slug    string
	Version int64
}

// SelectScreenByFolderAndSlug resolves a screen in one folder by its globally
// unique slug. The folder comparison is the historic folder_id IS ? form, with
// an empty folder ID passed as SQL NULL for the root; no row returns
// sql.ErrNoRows, which the overwrite path maps to its existing message.
func SelectScreenByFolderAndSlug(ctx context.Context, db Reader, folderID, slug string) (ScreenRef, error) {
	var s ScreenRef
	err := db.QueryRowContext(ctx, `SELECT id,name,slug,version FROM screens WHERE folder_id IS ? AND slug=?`, nullableID(folderID), slug).Scan(&s.ID, &s.Name, &s.Slug, &s.Version)
	return s, err
}

// SelectScreenRefByID reads one screen by its immutable ID. The overwrite path
// resolves the target once up front and then commits against that ID, so a
// concurrent delete/recreate with the same slug cannot redirect the commit.
func SelectScreenRefByID(ctx context.Context, db Reader, screenID string) (ScreenRef, error) {
	var s ScreenRef
	err := db.QueryRowContext(ctx, `SELECT id,name,slug,version FROM screens WHERE id=?`, screenID).Scan(&s.ID, &s.Name, &s.Slug, &s.Version)
	return s, err
}

// SelectScreenDraftState returns the optimistic-lock version of a screen and
// whether a draft version is already attached. The single-screen import uses it
// to refuse replacing a draft the caller has not confirmed.
func SelectScreenDraftState(ctx context.Context, db Reader, screenID string) (version int64, hasDraft bool, err error) {
	var draft sql.NullString
	err = db.QueryRowContext(ctx, `SELECT version,draft_version_id FROM screens WHERE id=?`, screenID).Scan(&version, &draft)
	if err != nil {
		return 0, false, err
	}
	return version, draft.Valid && draft.String != "", nil
}

// SelectNextVersionRevision returns COALESCE(MAX(revision),0)+1 for a screen, the
// revision an overwrite appends to the version history.
func SelectNextVersionRevision(ctx context.Context, db Reader, screenID string) (int64, error) {
	var revision int64
	err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(revision),0)+1 FROM screen_versions WHERE screen_id=?`, screenID).Scan(&revision)
	return revision, err
}

// ScreenVersion is one immutable screen_versions row created by a commit. Note
// distinguishes the initial "import" version from an "import-overwrite" version,
// exactly as the historic inline INSERT literals did.
type ScreenVersion struct {
	ID          string
	ScreenID    string
	Revision    int64
	SceneJSON   string
	SceneSHA256 string
	CreatedMS   int64
	Note        string
}

// InsertScreenVersion writes one screen_versions row.
func InsertScreenVersion(ctx context.Context, db Execer, v ScreenVersion) error {
	_, err := db.ExecContext(ctx, `INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES(?,?,?,?,?,?,?)`, v.ID, v.ScreenID, v.Revision, v.SceneJSON, v.SceneSHA256, v.CreatedMS, v.Note)
	return err
}

// InsertVersionBinding writes one version_bindings row for an object property
// bound to a point. A duplicate binding returns the primary-key constraint error
// unchanged.
func InsertVersionBinding(ctx context.Context, db Execer, versionID, objectID, property, pointID string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES(?,?,?,?)`, versionID, objectID, property, pointID)
	return err
}

// InsertVersionBindingIgnore writes a binding only when the same reference does
// not exist yet. Action references use INSERT OR IGNORE so several actions that
// resolve to one point/property cannot fail the commit on a duplicate row.
func InsertVersionBindingIgnore(ctx context.Context, db Execer, versionID, objectID, property, pointID string) error {
	_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO version_bindings(version_id,object_id,property,point_id) VALUES(?,?,?,?)`, versionID, objectID, property, pointID)
	return err
}

// InsertVersionLinkIgnore writes a navigate reference only when it does not
// exist yet; version_links has a primary key over the triple, and the action
// path deliberately ignores a repeated reference instead of failing the commit.
func InsertVersionLinkIgnore(ctx context.Context, db Execer, versionID, objectID, targetScreenID string) error {
	_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO version_links(version_id,object_id,target_screen_id) VALUES(?,?,?)`, versionID, objectID, targetScreenID)
	return err
}

// UpdateScreenDraft points a screen's draft at the version a commit created,
// without bumping the screen's optimistic-lock version (the all-or-nothing and
// per-screen new-screen paths).
func UpdateScreenDraft(ctx context.Context, db Execer, versionID, screenID string) error {
	_, err := db.ExecContext(ctx, `UPDATE screens SET draft_version_id=? WHERE id=?`, versionID, screenID)
	return err
}

// UpdateScreenDraftVersionBump points an overwritten screen's draft at the new
// version and bumps its optimistic-lock version plus updated_ms, but only when
// the screen still carries the version the caller resolved up front. A zero
// row count means the screen changed underneath the import and the caller must
// surface a conflict instead of silently overwriting newer edits.
func UpdateScreenDraftVersionBump(ctx context.Context, db Execer, versionID string, updatedMS int64, screenID string, expectedVersion int64) (int64, error) {
	res, err := db.ExecContext(ctx, `UPDATE screens SET draft_version_id=?,version=version+1,updated_ms=? WHERE id=? AND version=?`, versionID, updatedMS, screenID, expectedVersion)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SelectScreenModeVersion reads the mode and optimistic-lock version of a live
// screen. The single-screen ZIP import checks the version before staging the
// archive so a changed screen is rejected with its existing 409; a missing
// screen returns sql.ErrNoRows and the importer keeps its 404.
func SelectScreenModeVersion(ctx context.Context, db Reader, screenID string) (string, int, error) {
	var mode string
	var version int
	err := db.QueryRowContext(ctx, "SELECT mode,version FROM screens WHERE id=?", screenID).Scan(&mode, &version)
	return mode, version, err
}
