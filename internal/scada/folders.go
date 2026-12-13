package scada

import (
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

var (
	ErrFolderNameTaken = errors.New("同一目录已存在同名文件夹")
	ErrFolderCycle     = errors.New("不能把文件夹移动到自身或其子目录")
	ErrFolderNotEmpty  = errors.New("文件夹仍包含子文件夹或画面")
	ErrFolderTooDeep   = errors.New("文件夹层级超过上限")
)

// maxFolderDepth bounds nesting so a malformed tree cannot exhaust recursion or
// produce unusable navigation.
const maxFolderDepth = 8

// Folder is one navigation folder. ParentID is empty at the root.
type Folder struct {
	ID        string `json:"id"`
	ParentID  string `json:"parentId,omitempty"`
	Name      string `json:"name"`
	Version   int    `json:"version"`
	CreatedMS int64  `json:"createdMs"`
}

func normalizeFolderName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if len(name) == 0 || len(name) > 120 || !utf8.ValidString(name) || strings.ContainsAny(name, "\x00\r\n/\\") {
		return "", errors.New("文件夹名称必须为 1 至 120 字节且不含控制字符或路径分隔符")
	}
	return strings.ToLower(name), nil
}

func folderParentKey(parent string) string { return parent }

// depthOf returns the depth of a folder id (root = 0) while walking parents.
func depthOf(tx *sql.Tx, id string) (int, error) {
	depth := 0
	seen := map[string]bool{}
	current := id
	for current != "" {
		if seen[current] {
			return 0, ErrFolderCycle
		}
		seen[current] = true
		var parent sql.NullString
		if e := tx.QueryRow(`SELECT parent_id FROM folders WHERE id=?`, current).Scan(&parent); e != nil {
			return 0, e
		}
		current = parent.String
		depth++
		if depth > maxFolderDepth+1 {
			return 0, ErrFolderTooDeep
		}
	}
	return depth, nil
}

// Folders lists every folder ordered by parent and name; the client can build
// the tree from parentId without a second request.
func (s Service) Folders() ([]Folder, error) {
	rows, e := s.DB.Query(`SELECT id,COALESCE(parent_id,''),name,version,created_ms FROM folders ORDER BY COALESCE(parent_id,''),name_norm`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := make([]Folder, 0)
	for rows.Next() {
		var f Folder
		if e = rows.Scan(&f.ID, &f.ParentID, &f.Name, &f.Version, &f.CreatedMS); e != nil {
			return nil, e
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// CreateFolder creates one folder below an existing parent (or at the root).
func (s Service) CreateFolder(name, parentID string) (Folder, error) {
	normalized, e := normalizeFolderName(name)
	if e != nil {
		return Folder{}, e
	}
	if parentID != "" && !idPattern.MatchString(parentID) {
		return Folder{}, errors.New("父文件夹 ID 无效")
	}
	tx, e := s.DB.Begin()
	if e != nil {
		return Folder{}, e
	}
	defer tx.Rollback()
	if parentID != "" {
		depth, e := depthOf(tx, parentID)
		if e != nil {
			return Folder{}, e
		}
		if depth >= maxFolderDepth {
			return Folder{}, ErrFolderTooDeep
		}
	}
	var taken int
	if e = tx.QueryRow(`SELECT count(*) FROM folders WHERE COALESCE(parent_id,'')=? AND name_norm=?`, parentID, normalized).Scan(&taken); e != nil {
		return Folder{}, e
	}
	if taken > 0 {
		return Folder{}, ErrFolderNameTaken
	}
	id, e := newID()
	if e != nil {
		return Folder{}, e
	}
	var parentArg any
	if parentID != "" {
		parentArg = parentID
	}
	t := stamp()
	if _, e = tx.Exec(`INSERT INTO folders(id,parent_id,name,name_norm,created_ms,updated_ms) VALUES(?,?,?,?,?,?)`, id, parentArg, strings.TrimSpace(name), normalized, t, t); e != nil {
		return Folder{}, e
	}
	if e = tx.Commit(); e != nil {
		return Folder{}, e
	}
	return Folder{ID: id, ParentID: parentID, Name: strings.TrimSpace(name), Version: 1, CreatedMS: t}, nil
}

// UpdateFolder renames and/or moves a folder with cycle prevention.
func (s Service) UpdateFolder(id string, expected int, name, parentID *string) (Folder, error) {
	if !idPattern.MatchString(id) || expected < 1 {
		return Folder{}, errors.New("文件夹参数无效")
	}
	tx, e := s.DB.Begin()
	if e != nil {
		return Folder{}, e
	}
	defer tx.Rollback()
	var currentName, currentParent string
	var version int
	var createdMS int64
	if e = tx.QueryRow(`SELECT name,COALESCE(parent_id,''),version,created_ms FROM folders WHERE id=?`, id).Scan(&currentName, &currentParent, &version, &createdMS); e != nil {
		return Folder{}, e
	}
	if version != expected {
		return Folder{}, ErrConflict
	}
	newName, newParent := currentName, currentParent
	if name != nil {
		normalized, e := normalizeFolderName(*name)
		if e != nil {
			return Folder{}, e
		}
		newName = strings.TrimSpace(*name)
		_ = normalized
	}
	if parentID != nil {
		newParent = *parentID
		if newParent != "" && !idPattern.MatchString(newParent) {
			return Folder{}, errors.New("父文件夹 ID 无效")
		}
		if newParent == id {
			return Folder{}, ErrFolderCycle
		}
		// Walk up from the new parent: reaching this folder would create a cycle.
		seen := map[string]bool{}
		walk := newParent
		for walk != "" {
			if seen[walk] {
				return Folder{}, ErrFolderCycle
			}
			seen[walk] = true
			if walk == id {
				return Folder{}, ErrFolderCycle
			}
			var parent sql.NullString
			if e = tx.QueryRow(`SELECT parent_id FROM folders WHERE id=?`, walk).Scan(&parent); e != nil {
				return Folder{}, e
			}
			walk = parent.String
		}
		depth, e := depthOf(tx, newParent)
		if e != nil {
			return Folder{}, e
		}
		if depth+1 > maxFolderDepth {
			return Folder{}, ErrFolderTooDeep
		}
	}
	if name == nil && parentID == nil {
		return Folder{}, errors.New("没有需要修改的字段")
	}
	normalized, e := normalizeFolderName(newName)
	if e != nil {
		return Folder{}, e
	}
	var taken int
	if e = tx.QueryRow(`SELECT count(*) FROM folders WHERE COALESCE(parent_id,'')=? AND name_norm=? AND id<>?`, newParent, normalized, id).Scan(&taken); e != nil {
		return Folder{}, e
	}
	if taken > 0 {
		return Folder{}, ErrFolderNameTaken
	}
	var parentArg any
	if newParent != "" {
		parentArg = newParent
	}
	res, e := tx.Exec(`UPDATE folders SET parent_id=?,name=?,name_norm=?,version=version+1,updated_ms=? WHERE id=? AND version=?`, parentArg, newName, normalized, stamp(), id, expected)
	if e != nil {
		return Folder{}, e
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return Folder{}, ErrConflict
	}
	if e = tx.Commit(); e != nil {
		return Folder{}, e
	}
	return Folder{ID: id, ParentID: newParent, Name: newName, Version: version + 1, CreatedMS: createdMS}, nil
}

// DeleteFolder removes an empty folder; screens and child folders must be moved
// or removed first so no navigation entry silently disappears.
func (s Service) DeleteFolder(id string, expected int) error {
	if !idPattern.MatchString(id) || expected < 1 {
		return errors.New("文件夹参数无效")
	}
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var version int
	if e = tx.QueryRow(`SELECT version FROM folders WHERE id=?`, id).Scan(&version); e != nil {
		return e
	}
	if version != expected {
		return ErrConflict
	}
	var childFolders, childScreens int
	if e = tx.QueryRow(`SELECT (SELECT count(*) FROM folders WHERE parent_id=?), (SELECT count(*) FROM screens WHERE folder_id=?)`, id, id).Scan(&childFolders, &childScreens); e != nil {
		return e
	}
	if childFolders > 0 || childScreens > 0 {
		return ErrFolderNotEmpty
	}
	res, e := tx.Exec(`DELETE FROM folders WHERE id=? AND version=?`, id, expected)
	if e != nil {
		return e
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return ErrConflict
	}
	return tx.Commit()
}
