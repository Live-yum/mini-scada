package templates

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
)

const MaxTemplates = 500

var (
	ErrCapacity = errors.New("component template library is full")
	ErrConflict = errors.New("component template version has changed")
	idPattern   = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

type Store struct{ DB *sql.DB }
type Item struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ObjectCount int    `json:"objectCount"`
	Version     string `json:"version"`
	Archived    bool   `json:"archived"`
}
type Detail struct {
	Item
	Document json.RawMessage `json:"document"`
}
type Page struct {
	Items       []Item `json:"items"`
	NextAfterID string `json:"nextAfterId"`
}

func (s Store) Create(ctx context.Context, name string, raw []byte) (Detail, error) {
	name, err := NormalizeName(name)
	if err != nil {
		return Detail{}, err
	}
	doc, normalized, err := Normalize(raw)
	if err != nil {
		return Detail{}, err
	}
	digest := sha256.Sum256(append([]byte(name+"\x00"), normalized...))
	id := hex.EncodeToString(digest[:16])
	_, err = s.DB.ExecContext(ctx, `INSERT INTO component_templates(id,name,document_json,object_count)
 SELECT ?,?,?,? WHERE (SELECT count(*) FROM component_templates)<?
 ON CONFLICT(id) DO NOTHING`, id, name, string(normalized), len(doc.Objects), MaxTemplates)
	if err != nil {
		return Detail{}, err
	}
	item, err := s.Get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Detail{}, ErrCapacity
	}
	if err != nil {
		return Detail{}, err
	}
	if item.Name != name || string(item.Document) != string(normalized) {
		return Detail{}, ErrConflict
	}
	return item, nil
}
func (s Store) Get(ctx context.Context, id string) (Detail, error) {
	if !idPattern.MatchString(id) {
		return Detail{}, ErrInput
	}
	out := Detail{Item: Item{ID: id}}
	var raw string
	var version int64
	err := s.DB.QueryRowContext(ctx, `SELECT name,object_count,version,archived,document_json FROM component_templates WHERE id=?`, id).
		Scan(&out.Name, &out.ObjectCount, &version, &out.Archived, &raw)
	if err != nil {
		return Detail{}, err
	}
	_, clean, err := Normalize([]byte(raw))
	if err != nil {
		return Detail{}, errors.New("stored component template is invalid")
	}
	out.Version = strconv.FormatInt(version, 10)
	out.Document = clean
	return out, nil
}
func (s Store) List(ctx context.Context, archived bool, after string, limit int) (Page, error) {
	if after != "" && !idPattern.MatchString(after) || limit < 1 || limit > 100 {
		return Page{}, ErrInput
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,name,object_count,version,archived FROM component_templates
 WHERE archived=? AND id>? ORDER BY id LIMIT ?`, archived, after, limit+1)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	out := Page{Items: make([]Item, 0, limit)}
	for rows.Next() {
		var item Item
		var version int64
		if err := rows.Scan(&item.ID, &item.Name, &item.ObjectCount, &version, &item.Archived); err != nil {
			return Page{}, err
		}
		if len(out.Items) == limit {
			out.NextAfterID = out.Items[limit-1].ID
			break
		}
		item.Version = strconv.FormatInt(version, 10)
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}
func (s Store) SetArchived(ctx context.Context, id string, version int64, archived bool) (Item, error) {
	if !idPattern.MatchString(id) || version < 1 {
		return Item{}, ErrInput
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, err
	}
	defer tx.Rollback()
	var out = Item{ID: id}
	var current int64
	err = tx.QueryRowContext(ctx, `SELECT name,object_count,version,archived FROM component_templates WHERE id=?`, id).
		Scan(&out.Name, &out.ObjectCount, &current, &out.Archived)
	if err != nil {
		return Item{}, err
	}
	if current != version {
		return Item{}, ErrConflict
	}
	if archived != out.Archived {
		result, err := tx.ExecContext(ctx, `UPDATE component_templates SET archived=?,version=version+1
 WHERE id=? AND version=? AND version<9223372036854775807`, archived, id, version)
		if err != nil {
			return Item{}, err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return Item{}, err
		}
		if changed != 1 {
			return Item{}, ErrConflict
		}
		current++
		out.Archived = archived
	}
	if err := tx.Commit(); err != nil {
		return Item{}, err
	}
	out.Version = strconv.FormatInt(current, 10)
	return out, nil
}
