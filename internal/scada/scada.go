// Package scada stores immutable scene revisions and publishes an existing draft.
package scada

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mini-scada/internal/assets"
	"mini-scada/internal/assets/lifecycle"
	"regexp"
	"strings"
	"time"
)

var ErrConflict = errors.New("version conflict")
var idPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
var assetPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// SceneSchemaVersion is the integer wire version accepted for persisted scenes.
// Screen optimistic-lock revisions are independent of this number.
const SceneSchemaVersion = 1

// MaxCanvasSide bounds logical scene units, independent of raster output size.
const MaxCanvasSide = 50_000

type Scene struct {
	SchemaVersion int `json:"schemaVersion"`
	Canvas        struct {
		Width    float64 `json:"width"`
		Height   float64 `json:"height"`
		Fit      string  `json:"fit,omitempty"`
		Align    string  `json:"align,omitempty"`
		Overflow string  `json:"overflow,omitempty"`
	} `json:"canvas"`
	Mode    string       `json:"mode"`
	Layers  []Layer      `json:"layers"`
	Assets  []SceneAsset `json:"assets"`
	Objects []Object     `json:"objects"`
}
type SceneAsset struct {
	Hash string `json:"hash"`
	MIME string `json:"mime"`
	Kind string `json:"kind"`
}
type Layer struct {
	ID string `json:"id"`
}
type Object struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	LayerID   string          `json:"layerId"`
	ParentID  *string         `json:"parentId"`
	Transform []float64       `json:"transform"`
	Pivot     []float64       `json:"pivot,omitempty"`
	Geometry  json.RawMessage `json:"geometry"`
	Style     json.RawMessage `json:"style"`
	Bindings  []Binding       `json:"bindings"`
	Actions   []Action        `json:"actions"`
}
type Binding struct {
	TransformScript string          `json:"transformScript,omitempty"`
	Property        string          `json:"property"`
	PointIDs        []string        `json:"pointIds"`
	Op              string          `json:"op"`
	Params          json.RawMessage `json:"params,omitempty"`
	BadPolicy       json.RawMessage `json:"badPolicy,omitempty"`
}
type Action struct {
	Type           string `json:"type"`
	Trigger        string `json:"trigger,omitempty"`
	PointID        string `json:"pointId"`
	TargetScreenID string `json:"targetScreenId"`
}
type Screen struct {
	ID                 string `json:"id"`
	FolderID           string `json:"folderId,omitempty"`
	Name               string `json:"name"`
	Slug               string `json:"slug"`
	Mode               string `json:"mode"`
	Version            int    `json:"version"`
	DraftVersionID     string `json:"draftVersionId"`
	PublishedVersionID string `json:"publishedVersionId"`
}
type Service struct {
	DB        *sql.DB
	AssetRoot string
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return hex.EncodeToString(b), nil
}
func stamp() int64            { return time.Now().UTC().UnixMilli() }
func isMode(mode string) bool { return mode == "editable" || mode == "appearance" || mode == "hybrid" }

// Validate checks structural safety, references and the supported expression whitelist.
func Validate(raw []byte) (*Scene, error) {
	if len(raw) > MaxSceneBytes {
		return nil, fmt.Errorf("scene exceeds %d MiB", MaxSceneBytes>>20)
	}
	var s Scene
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	if s.SchemaVersion != SceneSchemaVersion || !isMode(s.Mode) || s.Canvas.Width <= 0 || s.Canvas.Height <= 0 || s.Canvas.Width > MaxCanvasSide || s.Canvas.Height > MaxCanvasSide || math.IsInf(s.Canvas.Width, 0) || math.IsInf(s.Canvas.Height, 0) {
		return nil, errors.New("invalid canvas, mode or schema version")
	}
	// Missing fields retain native scale and scroll access for legacy drawings.
	// These settings describe our viewer.
	if !oneOf(s.Canvas.Fit, "", "none", "contain", "cover", "width", "height") ||
		!oneOf(s.Canvas.Align, "", "top-left", "center") || !oneOf(s.Canvas.Overflow, "", "auto", "hidden") {
		return nil, errors.New("invalid canvas viewport settings")
	}
	if err := validateCanvasViewportPresence(raw); err != nil {
		return nil, err
	}
	assetByHash := map[string]SceneAsset{}
	for _, a := range s.Assets {
		if !assetPattern.MatchString(a.Hash) || (a.MIME != "image/png" && a.MIME != "image/jpeg") || a.Kind != "image" {
			return nil, errors.New("invalid scene asset")
		}
		if _, ok := assetByHash[a.Hash]; ok {
			return nil, errors.New("duplicate scene asset")
		}
		assetByHash[a.Hash] = a
	}
	usedAssets := map[string]bool{}
	if len(s.Objects) > MaxSceneObjects {
		return nil, errors.New("too many objects")
	}
	layers := map[string]bool{}
	for _, l := range s.Layers {
		if l.ID == "" || layers[l.ID] {
			return nil, errors.New("duplicate or empty layer ID")
		}
		layers[l.ID] = true
	}
	ids := map[string]Object{}
	types := map[string]bool{"rect": true, "ellipse": true, "path": true, "polyline": true, "text": true, "image": true, "group": true, "edge": true, "symbol": true, "placeholder": true}
	props := map[string]bool{"x": true, "y": true, "width": true, "height": true, "text": true, "value": true, "fill": true, "stroke": true, "visible": true, "opacity": true, "rotation": true, "position": true, "level": true, "blink": true, "flow": true, "spin": true}
	ops := map[string]bool{"identity": true, "formatNumber": true, "enumText": true, "enumColor": true, "rangeColor": true, "bool": true, "compare": true, "signedFlow": true, "mapRange": true, "all": true, "any": true, "sum": true, "min": true, "max": true}
	for _, o := range s.Objects {
		if o.ID == "" || len(o.ID) > 256 || !types[o.Type] || !layers[o.LayerID] || len(o.Transform) != 6 || len(o.Geometry) == 0 || len(o.Style) == 0 {
			return nil, fmt.Errorf("invalid object %q", o.ID)
		}
		if _, ok := ids[o.ID]; ok {
			return nil, fmt.Errorf("duplicate object %q", o.ID)
		}
		for _, v := range o.Transform {
			if math.IsInf(v, 0) || math.IsNaN(v) {
				return nil, errors.New("invalid transform")
			}
		}
		if o.Pivot != nil && (len(o.Pivot) != 2 || math.IsInf(o.Pivot[0], 0) || math.IsNaN(o.Pivot[0]) || math.IsInf(o.Pivot[1], 0) || math.IsNaN(o.Pivot[1]) || o.Pivot[0] < 0 || o.Pivot[0] > 1 || o.Pivot[1] < 0 || o.Pivot[1] > 1) {
			return nil, fmt.Errorf("invalid object pivot %q", o.ID)
		}
		if o.Type == "image" {
			var g struct {
				AssetHash string  `json:"assetHash"`
				Width     float64 `json:"width"`
				Height    float64 `json:"height"`
			}
			if json.Unmarshal(o.Geometry, &g) != nil || g.Width <= 0 || g.Height <= 0 || math.IsInf(g.Width, 0) || math.IsInf(g.Height, 0) {
				return nil, errors.New("invalid image geometry")
			}
			if _, ok := assetByHash[g.AssetHash]; !ok {
				return nil, errors.New("image asset is not declared")
			}
			usedAssets[g.AssetHash] = true
		}
		seen := map[string]bool{}
		for _, b := range o.Bindings {
			if b.Property == "x" || b.Property == "y" || b.Property == "width" || b.Property == "height" {
				if (o.Type != "rect" && o.Type != "text" && o.Type != "ellipse" && o.Type != "image") || b.Op != "identity" || len(b.PointIDs) != 1 || len(b.Params) > 0 {
					return nil, errors.New("invalid layout binding")
				}
			}
			if len(b.TransformScript) > 16384 || (b.TransformScript != "" && len(b.PointIDs) != 1) {
				return nil, errors.New("invalid binding transform")
			}
			if !props[b.Property] || !ops[b.Op] || seen[b.Property] || len(b.PointIDs) == 0 {
				return nil, fmt.Errorf("invalid binding in %s", o.ID)
			}
			if b.Property == "position" {
				if b.Op != "mapRange" || len(b.PointIDs) != 1 || !manualPropertySupported("position", o.Type, o.Geometry) || !positionBindingParams(b.Params) {
					return nil, errors.New("invalid position range binding")
				}
				if len(b.BadPolicy) > 0 {
					var policy string
					if json.Unmarshal(b.BadPolicy, &policy) != nil || policy != "placeholder" {
						return nil, errors.New("position requires placeholder policy")
					}
				}
			}
			if b.Op == "signedFlow" {
				if b.Property != "flow" || o.Type != "polyline" || len(b.PointIDs) != 1 {
					return nil, fmt.Errorf("signed flow binding requires one point on a polyline")
				}
				if len(b.Params) > 0 {
					params, err := uniqueObject(b.Params)
					if err != nil || params == nil || len(params) != 0 {
						return nil, errors.New("signed flow does not accept parameters")
					}
				}
				if len(b.BadPolicy) > 0 {
					var policy string
					if json.Unmarshal(b.BadPolicy, &policy) != nil || policy != "placeholder" {
						return nil, errors.New("signed flow requires placeholder quality policy")
					}
				}
			}
			if b.Property == "spin" {
				if b.Op != "bool" || len(b.PointIDs) != 1 || !spinGeometrySupported(o.Type, o.Geometry) {
					return nil, fmt.Errorf("invalid spin binding in %s", o.ID)
				}
				if len(b.BadPolicy) > 0 {
					var policy string
					if json.Unmarshal(b.BadPolicy, &policy) != nil || policy != "placeholder" {
						return nil, errors.New("spin requires placeholder quality policy")
					}
				}
				if len(b.Params) > 0 {
					p, err := uniqueObject(b.Params)
					if err != nil || p == nil || len(p) != 0 {
						return nil, fmt.Errorf("invalid spin parameters in %s", o.ID)
					}
				}
			}
			seen[b.Property] = true
			for _, id := range b.PointIDs {
				if !idPattern.MatchString(id) {
					return nil, errors.New("invalid point ID")
				}
			}
		}
		if len(o.Actions) > 2 {
			return nil, fmt.Errorf("object %s has too many actions", o.ID)
		}
		triggers := map[string]bool{}
		seenActions := map[string]bool{}
		for _, a := range o.Actions {
			if a.Type != "history" && a.Type != "navigate" && a.Type != "popup" && a.Type != "back" {
				return nil, errors.New("unsupported action")
			}
			trigger := a.Trigger
			if trigger == "" {
				trigger = "click"
			}
			if trigger != "click" && trigger != "dblclick" {
				return nil, errors.New("unsupported action trigger")
			}
			if triggers[trigger] {
				return nil, fmt.Errorf("object %s has ambiguous %s actions", o.ID, trigger)
			}
			triggers[trigger] = true
			identity := a.Type + "\x00" + trigger + "\x00" + a.PointID + "\x00" + a.TargetScreenID
			if seenActions[identity] {
				return nil, fmt.Errorf("object %s has duplicate actions", o.ID)
			}
			seenActions[identity] = true
			switch a.Type {
			case "history", "popup":
				if !idPattern.MatchString(a.PointID) {
					return nil, errors.New("invalid action point")
				}
				if a.TargetScreenID != "" {
					return nil, errors.New("point action cannot carry a target screen")
				}
			case "navigate":
				if !idPattern.MatchString(a.TargetScreenID) {
					return nil, errors.New("invalid target screen")
				}
				if a.PointID != "" {
					return nil, errors.New("navigate action cannot carry a point")
				}
			case "back":
				if a.PointID != "" || a.TargetScreenID != "" {
					return nil, errors.New("back action cannot carry a point or target")
				}
			}
		}
		ids[o.ID] = o
	}
	if len(usedAssets) != len(assetByHash) {
		return nil, errors.New("scene has unreferenced assets")
	}
	done := map[string]bool{}
	for _, o := range s.Objects {
		visited := map[string]bool{}
		current := o.ID
		for !done[current] {
			if visited[current] {
				return nil, errors.New("object parent cycle")
			}
			v, ok := ids[current]
			if !ok {
				return nil, errors.New("missing parent object")
			}
			visited[current] = true
			if v.ParentID == nil {
				break
			}
			current = *v.ParentID
		}
		for id := range visited {
			done[id] = true
		}
	}
	return &s, nil
}

func (s Service) Create(name, slug, mode string) (Screen, error) {
	return s.CreateInFolder(name, slug, mode, "")
}

// CreateInFolder creates a screen inside an existing folder (empty means root).
// The folder must exist; a unique (folder, name) path is enforced by the schema.
func (s Service) CreateInFolder(name, slug, mode, folderID string) (Screen, error) {
	var out Screen
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 || !slugPattern.MatchString(slug) || !isMode(mode) {
		return out, errors.New("invalid screen fields")
	}
	if folderID != "" {
		if !idPattern.MatchString(folderID) {
			return out, errors.New("invalid folder id")
		}
		var present int
		if e := s.DB.QueryRow(`SELECT count(*) FROM folders WHERE id=?`, folderID).Scan(&present); e != nil {
			return out, e
		}
		if present == 0 {
			return out, sql.ErrNoRows
		}
	}
	var taken int
	if e := s.DB.QueryRow(`SELECT count(*) FROM screens WHERE COALESCE(folder_id,'')=? AND name_norm=?`, folderID, strings.ToLower(name)).Scan(&taken); e != nil {
		return out, e
	}
	if taken > 0 {
		return out, ErrScreenNameTaken
	}
	id, e := newID()
	if e != nil {
		return out, e
	}
	t := stamp()
	var folderArg any
	if folderID != "" {
		folderArg = folderID
	}
	_, e = s.DB.Exec(`INSERT INTO screens(id,folder_id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?)`, id, folderArg, name, strings.ToLower(name), slug, mode, t, t)
	if e != nil {
		return out, e
	}
	return Screen{ID: id, FolderID: folderID, Name: name, Slug: slug, Mode: mode, Version: 1}, nil
}

// Screen pagination contract shared by the repository and the HTTP boundary.
// The page size stays capped at the historical 200-row first page so a legacy
// caller that ignores pagination cannot request an unbounded response, while
// total is now the real row count and every page after the first is reachable.
const (
	DefaultScreenPageSize = 200
	MaxScreenPageSize     = 200
	maxScreenListPage     = 1000000
)

// ScreenQuery is one server-side screen list request. FolderID selects the
// folder and all of its descendants ("" means every folder); Search matches the
// name and slug case-insensitively. Cursor selects a keyset page strictly after
// an opaque NextCursor position and takes precedence over Page.
type ScreenQuery struct {
	Search      string
	FolderID    string
	Publication string
	Page        int
	PageSize    int
	// Cursor is the opaque keyset position returned as ScreenPage.NextCursor. A
	// non-empty cursor ignores Page and continues the stable (name, id) order.
	Cursor string
}

// ScreenPage is the paginated response. Items is always a slice so an empty
// page serializes as [] instead of null. NextCursor is the position of the last
// row when this response is a full page (len(Items) == PageSize), and "" on a
// short/final page; old clients ignore the field, new clients walk it instead
// of LIMIT/OFFSET so concurrent inserts, deletes and renames cannot shift later
// pages under them.
type ScreenPage struct {
	Items      []Screen `json:"items"`
	Total      int      `json:"total"`
	Page       int      `json:"page"`
	PageSize   int      `json:"pageSize"`
	NextCursor string   `json:"nextCursor"`
}

// List keeps the historical in-package call shape: the first page only, now
// with the real total exposed through ListPage. The HTTP API uses ListPage.
func (s Service) List() ([]Screen, error) {
	page, e := s.ListPage(context.Background(), ScreenQuery{Page: 1, PageSize: DefaultScreenPageSize})
	return page.Items, e
}

// maxScreenListCursorSize bounds the opaque cursor payload so a hostile query
// string cannot force unbounded base64/JSON decoding.
const maxScreenListCursorSize = 4096

// screenCursor is the stable sort key (name, id) of the last row of a page,
// serialized as base64url(JSON). Clients treat it as opaque. The keyset
// predicate must use exactly the ORDER BY key (name COLLATE NOCASE, id), so a
// cursor stays valid while rows are inserted, deleted or renamed around it.
type screenCursor struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

func encodeScreenCursor(name, id string) string {
	raw, err := json.Marshal(screenCursor{Name: name, ID: id})
	if err != nil {
		// Two strings always marshal; keep the empty-cursor contract if that
		// invariant is ever broken.
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// decodeScreenCursor validates the opaque cursor. Malformed base64/JSON, a bad
// id and oversized payloads are validation errors (HTTP 400), never a silent
// fallback to the first page.
func decodeScreenCursor(raw string) (screenCursor, error) {
	var cursor screenCursor
	invalid := errors.New("cursor 无效")
	if raw == "" || len(raw) > maxScreenListCursorSize {
		return cursor, invalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		// Tolerate padded base64url from non-Go clients; the canonical encoding
		// above has no padding.
		payload, err = base64.URLEncoding.DecodeString(raw)
	}
	if err != nil || len(payload) > maxScreenListCursorSize {
		return cursor, invalid
	}
	if err = json.Unmarshal(payload, &cursor); err != nil {
		return cursor, invalid
	}
	if !idPattern.MatchString(cursor.ID) {
		return cursor, invalid
	}
	return cursor, nil
}

// ListPage returns one stable, server-side filtered page. Ordering is
// (name, id) with case-insensitive names, so equal names never swap between
// requests and paging cannot duplicate or skip a row.
//
// Two paging modes share the same filtering and ordering:
//   - Page > 0 (and no Cursor) is the historical LIMIT/OFFSET page.
//   - Cursor != "" is a keyset (seek) page: the SQL adds
//     (name COLLATE NOCASE > ? OR (name COLLATE NOCASE = ? AND id > ?)) so a
//     concurrent insert/delete/rename before the cursor cannot shift the rows
//     that follow it. Cursor takes precedence over Page.
func (s Service) ListPage(ctx context.Context, query ScreenQuery) (ScreenPage, error) {
	var cursor *screenCursor
	if query.Cursor != "" {
		decoded, e := decodeScreenCursor(query.Cursor)
		if e != nil {
			return ScreenPage{}, e
		}
		cursor = &decoded
	}
	page := query.Page
	if page < 1 {
		page = 1
	}
	if cursor == nil && page > maxScreenListPage {
		return ScreenPage{}, errors.New("page 超出允许范围")
	}
	if cursor != nil {
		// Page is meaningless in keyset mode; keep the historical positive page
		// echo for response-schema compatibility.
		page = 1
	}
	pageSize := query.PageSize
	if pageSize < 1 {
		pageSize = DefaultScreenPageSize
	}
	if pageSize > MaxScreenPageSize {
		pageSize = MaxScreenPageSize
	}
	where := make([]string, 0, 3)
	args := make([]any, 0, 5)
	if search := strings.ToLower(strings.TrimSpace(query.Search)); search != "" {
		pattern := "%" + escapeLikePattern(search) + "%"
		where = append(where, `(name_norm LIKE ? ESCAPE '\' OR slug LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern)
	}
	if query.FolderID != "" {
		if !idPattern.MatchString(query.FolderID) {
			return ScreenPage{}, errors.New("invalid folder id")
		}
		where = append(where, `folder_id IN (WITH RECURSIVE subtree(id) AS (SELECT id FROM folders WHERE id=? UNION ALL SELECT f.id FROM folders f JOIN subtree s ON f.parent_id=s.id) SELECT id FROM subtree)`)
		args = append(args, query.FolderID)
	}
	switch query.Publication {
	case "":
	case "published":
		where = append(where, "COALESCE(published_version_id,'') <> ''")
	case "draft":
		where = append(where, "COALESCE(published_version_id,'') = ''")
	default:
		return ScreenPage{}, errors.New("publication 无效")
	}
	// total counts the whole filtered result set; the seek predicate below only
	// narrows the page query, never the count.
	countClause := ""
	if len(where) > 0 {
		countClause = " WHERE " + strings.Join(where, " AND ")
	}
	countArgs := append(make([]any, 0, len(args)), args...)
	if cursor != nil {
		// Parameterized seek predicate mirroring ORDER BY name COLLATE NOCASE, id;
		// no SQL text from the client is ever concatenated.
		where = append(where, `(name COLLATE NOCASE > ? OR (name COLLATE NOCASE = ? AND id > ?))`)
		args = append(args, cursor.Name, cursor.Name, cursor.ID)
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	result := ScreenPage{Items: make([]Screen, 0, pageSize), Page: page, PageSize: pageSize}
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM screens`+countClause, countArgs...).Scan(&result.Total); err != nil {
		return ScreenPage{}, err
	}
	statement := `SELECT id,COALESCE(folder_id,''),name,slug,mode,version,COALESCE(draft_version_id,''),COALESCE(published_version_id,'') FROM screens` + clause + ` ORDER BY name COLLATE NOCASE, id`
	var rows *sql.Rows
	var err error
	if cursor != nil {
		rows, err = s.DB.QueryContext(ctx, statement+` LIMIT ?`, append(args, pageSize)...)
	} else {
		rows, err = s.DB.QueryContext(ctx, statement+` LIMIT ? OFFSET ?`, append(args, pageSize, (page-1)*pageSize)...)
	}
	if err != nil {
		return ScreenPage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Screen
		if err = rows.Scan(&item.ID, &item.FolderID, &item.Name, &item.Slug, &item.Mode, &item.Version, &item.DraftVersionID, &item.PublishedVersionID); err != nil {
			return ScreenPage{}, err
		}
		result.Items = append(result.Items, item)
	}
	if err = rows.Err(); err != nil {
		return ScreenPage{}, err
	}
	if len(result.Items) == pageSize {
		last := result.Items[len(result.Items)-1]
		result.NextCursor = encodeScreenCursor(last.Name, last.ID)
	}
	return result, nil
}

// escapeLikePattern neutralizes LIKE wildcards in operator search input so a
// literal % or _ matches itself instead of every row.
func escapeLikePattern(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
}

// SaveDraft uses optimistic concurrency and inserts derived point/link references in the same transaction.
func (s Service) SaveDraft(id string, expected int, raw []byte) (string, error) {
	return s.SaveDraftWithPreviews(id, expected, raw, nil)
}

// SaveDraftWithPreviews registers optional preview images in the same
// transaction as the new version. Preview images do not become scene objects.
func (s Service) SaveDraftWithPreviews(id string, expected int, raw []byte, previews []assets.Image) (string, error) {
	return s.saveDraftWithPoint(id, expected, raw, previews, "", "")
}

// A manual binding checks its selected point inside the same transaction as
// the new immutable revision, so concurrent archival cannot leave a binding.
//
// D03b: referenced asset files are re-read and verified while holding the
// cross-process asset lifecycle lock, and the version_assets rows are committed
// before the lock is released. The online GC re-checks references and deletes
// only while holding the same lock, so it cannot remove a file between the
// checksum check and the reference registration.
func (s Service) saveDraftWithPoint(id string, expected int, raw []byte, previews []assets.Image, point string, requiredType string) (string, error) {
	scene, e := Validate(raw)
	if e != nil {
		return "", e
	}
	if len(previews) > 1 {
		return "", errors.New("at most one preview image is supported")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if len(scene.Assets) == 0 && len(previews) == 0 {
		return s.saveDraftReferences(ctx, id, expected, raw, scene, nil, nil, point, requiredType)
	}
	if s.AssetRoot == "" {
		return "", errors.New("画面资源目录不可用")
	}
	var versionID string
	e = lifecycle.WithLock(ctx, s.AssetRoot, func() error {
		verified, verifiedPreviews, verifyErr := s.verifyDraftImagesLocked(scene, previews)
		if verifyErr != nil {
			return verifyErr
		}
		versionID, verifyErr = s.saveDraftReferences(ctx, id, expected, raw, scene, verified, verifiedPreviews, point, requiredType)
		return verifyErr
	})
	return versionID, e
}

// verifyDraftImagesLocked re-reads every referenced image from disk and
// compares it with the declared MIME/size and content digest. It must only be
// called while holding the asset lifecycle lock.
func (s Service) verifyDraftImagesLocked(scene *Scene, previews []assets.Image) ([]assets.Image, []assets.Image, error) {
	verified := make([]assets.Image, 0, len(scene.Assets))
	for _, ref := range scene.Assets {
		_, meta, err := assets.LoadImage(s.AssetRoot, ref.Hash)
		if err != nil {
			return nil, nil, fmt.Errorf("asset unavailable: %w", err)
		}
		if meta.MIME != ref.MIME {
			return nil, nil, errors.New("asset MIME mismatch")
		}
		verified = append(verified, meta)
	}
	verifiedPreviews := make([]assets.Image, 0, len(previews))
	for _, preview := range previews {
		_, meta, err := assets.LoadImage(s.AssetRoot, preview.Hash)
		if err != nil {
			return nil, nil, fmt.Errorf("preview unavailable: %w", err)
		}
		if meta.MIME != preview.MIME || meta.Size != preview.Size {
			return nil, nil, errors.New("preview metadata mismatch")
		}
		verifiedPreviews = append(verifiedPreviews, meta)
	}
	return verified, verifiedPreviews, nil
}

// saveDraftReferences writes the immutable revision and its references in one
// short transaction. When called from saveDraftWithPoint the caller already
// holds the lifecycle lock; the transaction must stay short.
func (s Service) saveDraftReferences(ctx context.Context, id string, expected int, raw []byte, scene *Scene, verified, verifiedPreviews []assets.Image, point string, requiredType string) (string, error) {
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	var version, revision int
	var mode string
	if e = tx.QueryRow(`SELECT version,mode FROM screens WHERE id=?`, id).Scan(&version, &mode); e != nil {
		return "", e
	}
	if version != expected {
		return "", ErrConflict
	}
	if mode != scene.Mode {
		return "", errors.New("scene mode differs from screen")
	}
	if point != "" {
		var typ string
		if e = tx.QueryRow(`SELECT type FROM points WHERE id=? AND archived=0`, point).Scan(&typ); e != nil {
			return "", errors.New("selected point is unavailable")
		}
		if requiredType == "bool" && typ != "bool" {
			return "", errors.New("selected point must be boolean")
		}
		if requiredType == "number" && typ != "int32" && typ != "float32" && typ != "float64" {
			return "", errors.New("selected point must be numeric")
		}
		if requiredType == "enum" && typ == "int64" {
			return "", errors.New("int64 values are not supported by text binding")
		}
	}
	if e = tx.QueryRow(`SELECT COALESCE(MAX(revision),0)+1 FROM screen_versions WHERE screen_id=?`, id).Scan(&revision); e != nil {
		return "", e
	}
	vid, e := newID()
	if e != nil {
		return "", e
	}
	sum := sha256.Sum256(raw)
	_, e = tx.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms) VALUES(?,?,?,?,?,?)`, vid, id, revision, string(raw), hex.EncodeToString(sum[:]), stamp())
	if e != nil {
		return "", e
	}
	for _, meta := range verified {
		if e = assets.RegisterImage(ctx, tx, meta, vid, "image", stamp()); e != nil {
			return "", e
		}
	}
	for _, meta := range verifiedPreviews {
		if e = assets.RegisterImage(ctx, tx, meta, vid, "preview", stamp()); e != nil {
			return "", e
		}
	}
	for _, o := range scene.Objects {
		for _, b := range o.Bindings {
			for _, point := range b.PointIDs {
				if _, e = tx.Exec(`INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES(?,?,?,?)`, vid, o.ID, b.Property, point); e != nil {
					return "", fmt.Errorf("binding reference: %w", e)
				}
			}
		}
		for _, a := range o.Actions {
			if a.Type == "history" || a.Type == "popup" {
				property := "action:" + a.Type
				if _, e = tx.Exec(`INSERT OR IGNORE INTO version_bindings(version_id,object_id,property,point_id) VALUES(?,?,?,?)`, vid, o.ID, property, a.PointID); e != nil {
					return "", e
				}
			}
			if a.Type == "navigate" {
				if _, e = tx.Exec(`INSERT INTO version_links(version_id,object_id,target_screen_id) VALUES(?,?,?) ON CONFLICT(version_id,object_id,target_screen_id) DO NOTHING`, vid, o.ID, a.TargetScreenID); e != nil {
					return "", e
				}
			}
		}
	}
	res, e := tx.Exec(`UPDATE screens SET draft_version_id=?,version=version+1,updated_ms=? WHERE id=? AND version=?`, vid, stamp(), id, expected)
	if e != nil {
		return "", e
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return "", ErrConflict
	}
	if e = tx.Commit(); e != nil {
		return "", e
	}
	return vid, nil
}

// PublishWarning is a non-fatal publish finding that an operator must confirm.
// PointID is set for point-reference findings so the operator can jump straight
// to the offending point instead of searching the scene JSON.
type PublishWarning struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	ObjectID string `json:"objectId,omitempty"`
	PointID  string `json:"pointId,omitempty"`
}

// Publish warning codes for history/popup action references. They are shared
// with the importer diagnostics so the import report and the publish response
// use one vocabulary: an action whose point is missing or archived is never
// silently accepted, but it is confirmable because the operator may still fix
// or restore the reference.
const (
	PublishWarningActionPointMissing   = "ACTION_POINT_MISSING"
	PublishWarningActionPointArchived  = "ACTION_POINT_ARCHIVED"
	PublishWarningActionBindingMissing = "ACTION_POINT_BINDING_MISSING"
	PublishWarningActionBindingStale   = "ACTION_POINT_BINDING_STALE"
)

// ErrPublishWarnings means the draft has non-fatal findings that require an
// explicit confirmation before publishing.
var ErrPublishWarnings = errors.New("publish requires warning confirmation")

// PublishChecked validates the draft before publishing. Missing navigate targets
// or referenced assets are fatal and never publishable. Unpublished navigate
// targets, placeholder objects, unbound objects and broken history/popup action
// references are warnings the caller must confirm: the action JSON is preserved
// and may become usable again after the operator fixes or restores the target,
// so a hard block would strand an otherwise publishable scene. A warning is
// never silent - without confirmWarnings the call returns ErrPublishWarnings and
// leaves the published pointer unchanged.
func (s Service) PublishChecked(id string, expected int, confirmWarnings bool) ([]PublishWarning, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return s.PublishCheckedContext(ctx, id, expected, confirmWarnings)
}

// PublishCheckedContext is PublishChecked with a caller-owned context. The HTTP
// handler passes the request context so a cancelled request cannot keep waiting
// for the asset lifecycle lock.
//
// D04: the fatal asset gate and the published-pointer switch run while holding
// the cross-process asset lifecycle lock, so the online GC cannot remove a
// verified file between the check and the switch. Every referenced image and
// preview is re-read from disk and compared with the assets row, the
// version_assets row and the scene declaration; a missing, tampered,
// non-regular (for example a symlink) or wrongly typed file rejects the
// publish and leaves the previous published version and its view tokens
// untouched.
func (s Service) PublishCheckedContext(ctx context.Context, id string, expected int, confirmWarnings bool) ([]PublishWarning, error) {
	return s.publishWithRecord(ctx, id, expected, confirmWarnings, publication{})
}

type publication struct{ actor, note string }

func (s Service) publishWithRecord(ctx context.Context, id string, expected int, confirmWarnings bool, record publication) ([]PublishWarning, error) {
	plan, err := s.preparePublish(ctx, id, expected)
	if err != nil {
		return nil, err
	}
	if len(plan.warnings) > 0 && !confirmWarnings {
		return plan.warnings, ErrPublishWarnings
	}
	err = s.withVerifiedPublishAssets(ctx, plan, func() error {
		return s.publishAndRecord(id, expected, plan.versionID, record)
	})
	return plan.warnings, err
}

// verifyPublishImages is the D04 fatal publish gate. It runs inside the asset
// lifecycle lock and verifies every image/preview referenced by the draft
// version: the file must exist as a regular file (symlinks are rejected), its
// digest and size must match the assets row, its MIME must match both the
// assets row and the scene declaration, and the version_assets rows must agree
// with the scene declarations in both directions. Errors carry operator
// guidance and a content hash only - never a local path or storage detail.
func (s Service) verifyPublishImages(ctx context.Context, versionID string, scene *Scene) error {
	images, err := listVersionImages(ctx, s.DB, versionID)
	if err != nil {
		return err
	}
	declared := make(map[string]string, len(scene.Assets))
	for _, asset := range scene.Assets {
		declared[asset.Hash] = asset.MIME
	}
	imageRefs := 0
	for _, image := range images {
		if image.kind != "image" {
			continue
		}
		imageRefs++
		if mime, ok := declared[image.hash]; !ok || mime != image.mime {
			return publishAssetRejected("的引用与画面声明不一致")
		}
	}
	if imageRefs != len(declared) {
		return publishAssetRejected("的引用与画面声明不一致")
	}
	if len(images) == 0 {
		return nil
	}
	if err = verifyVersionImages(s.AssetRoot, images, scene); err != nil {
		return publishAssetRejected("缺失、被篡改、类型不符或与登记信息不一致")
	}
	return nil
}

// publishAssetRejected renders the fatal, path-free publish error for a broken
// asset reference.
func publishAssetRejected(reason string) error {
	return fmt.Errorf("发布拒绝：画面资源%s；请重新上传图片并保存草稿", reason)
}

// actionPointState is the publish-time view of one referenced point.
type actionPointState struct {
	exists   bool
	archived bool
}

// actionPointWarningMessage renders the operator-facing explanation for one
// action reference finding. Every message says what breaks at runtime so a
// confirmed publish is an informed decision, not a silent bypass.
func actionPointWarningMessage(code, objectID, actionType, pointID string) string {
	switch code {
	case PublishWarningActionPointMissing:
		return fmt.Sprintf("图元 %s 的 %s 动作引用的测点 %s 不存在：发布后运行态无法解析该动作，请先导入或修正测点后再发布", objectID, actionType, pointID)
	case PublishWarningActionPointArchived:
		return fmt.Sprintf("图元 %s 的 %s 动作引用的测点 %s 已归档：版本绑定已保留，确认后仍可发布，但运行态仍未恢复，需恢复该测点（恢复后无需重新发布即可解析该动作）", objectID, actionType, pointID)
	case PublishWarningActionBindingMissing:
		return fmt.Sprintf("图元 %s 的 %s 动作未写入本版本的测点引用（测点 %s）：运行态无法解析该动作，请重新保存草稿或重新导入", objectID, actionType, pointID)
	case PublishWarningActionBindingStale:
		return fmt.Sprintf("图元 %s 的 %s 动作测点引用与草稿不一致（绑定测点 %s）：运行态可能解析到错误或重复测点，请重新保存草稿", objectID, actionType, pointID)
	default:
		return fmt.Sprintf("图元 %s 的动作引用测点 %s 不可用", objectID, pointID)
	}
}

// actionPointWarnings validates every history/popup action reference of the
// draft. Both sides of the reference are checked because they can drift apart:
// the scene JSON carry pointId (what the editor shows) while runtime
// detail/history resolve through version_bindings rows. A point that does not
// exist at all is reported as ACTION_POINT_MISSING. A point that exists but is
// archived is reported as ACTION_POINT_ARCHIVED while still being treated as an
// expected binding: import and the editor both record action:<type> bindings for
// archived points, so the binding side must not additionally report BINDING_STALE
// or BINDING_MISSING (that would send the operator to re-save a draft whose
// binding is already correct). Findings are confirmable warnings, not fatal
// errors: publishing is allowed after confirmation because the binding survives,
// and restoring the point makes the action resolve again without republishing.
func (s Service) actionPointWarnings(versionID string, scene *Scene) ([]PublishWarning, error) {
	states := map[string]actionPointState{}
	stateOf := func(pointID string) (actionPointState, error) {
		if state, ok := states[pointID]; ok {
			return state, nil
		}
		var archived int
		err := s.DB.QueryRow(`SELECT archived FROM points WHERE id=?`, pointID).Scan(&archived)
		if errors.Is(err, sql.ErrNoRows) {
			states[pointID] = actionPointState{}
			return actionPointState{}, nil
		}
		if err != nil {
			return actionPointState{}, err
		}
		state := actionPointState{exists: true, archived: archived != 0}
		states[pointID] = state
		return state, nil
	}
	warnings := make([]PublishWarning, 0)
	seen := map[string]bool{}
	add := func(code, objectID, actionType, pointID string) {
		key := code + "\x00" + objectID + "\x00" + pointID
		if seen[key] {
			return
		}
		seen[key] = true
		warnings = append(warnings, PublishWarning{Code: code, Message: actionPointWarningMessage(code, objectID, actionType, pointID), ObjectID: objectID, PointID: pointID})
	}
	type actionBinding struct{ object, property, point string }
	expected := map[actionBinding]bool{}
	for index := range scene.Objects {
		object := &scene.Objects[index]
		for _, action := range object.Actions {
			if action.Type != "history" && action.Type != "popup" {
				continue
			}
			if action.PointID == "" {
				continue
			}
			state, err := stateOf(action.PointID)
			if err != nil {
				return nil, err
			}
			if !state.exists {
				add(PublishWarningActionPointMissing, object.ID, action.Type, action.PointID)
				continue
			}
			// An existing point always has an expected action binding, archived or
			// not: the importer and the editor both write the row, and version
			// restore verifies it. Treating an archived point as "no expected
			// binding" misreports the already-correct row as stale and later as
			// missing, which is exactly the misleading diagnosis F2 removes.
			expected[actionBinding{object.ID, "action:" + action.Type, action.PointID}] = true
			if state.archived {
				add(PublishWarningActionPointArchived, object.ID, action.Type, action.PointID)
			}
		}
	}
	rows, err := s.DB.Query(`SELECT object_id,property,point_id FROM version_bindings WHERE version_id=? AND property IN ('action:history','action:popup')`, versionID)
	if err != nil {
		return nil, err
	}
	bindings := make([]actionBinding, 0)
	for rows.Next() {
		var binding actionBinding
		if err = rows.Scan(&binding.object, &binding.property, &binding.point); err != nil {
			rows.Close()
			return nil, err
		}
		bindings = append(bindings, binding)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for _, binding := range bindings {
		actionType := strings.TrimPrefix(binding.property, "action:")
		state, err := stateOf(binding.point)
		if err != nil {
			return nil, err
		}
		switch {
		case !state.exists:
			add(PublishWarningActionPointMissing, binding.object, actionType, binding.point)
		case state.archived:
			add(PublishWarningActionPointArchived, binding.object, actionType, binding.point)
		}
		if expected[binding] {
			delete(expected, binding)
			continue
		}
		add(PublishWarningActionBindingStale, binding.object, actionType, binding.point)
	}
	for binding := range expected {
		add(PublishWarningActionBindingMissing, binding.object, strings.TrimPrefix(binding.property, "action:"), binding.point)
	}
	return warnings, nil
}

func (s Service) publish(id string, expected int, checkedDraftID string) error {
	return s.publishAndRecord(id, expected, checkedDraftID, publication{})
}
func (s Service) publishAndRecord(id string, expected int, checkedDraftID string, record publication) error {
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	stampMS := stamp()
	res, e := tx.Exec(`UPDATE screens SET published_version_id=draft_version_id,version=version+1,updated_ms=? WHERE id=? AND version=? AND draft_version_id=?`, stampMS, id, expected, checkedDraftID)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrConflict
	}
	if record.actor != "" {
		if _, e = tx.Exec(`INSERT INTO screen_publications(version_id,screen_revision,published_ms,actor,note) VALUES(?,?,?,?,?)`, checkedDraftID, expected+1, stampMS, record.actor, record.note); e != nil {
			return e
		}
	}
	// A token is scoped to the published version at issue time. Republishing
	// must not silently hand old recipients the new snapshot. The screen update
	// and token revocation are one transaction: a failed revocation must not
	// leave the new version published.
	if _, e = tx.Exec(`UPDATE view_tokens SET revoked_ms=? WHERE screen_id=? AND revoked_ms IS NULL`, stampMS, id); e != nil {
		return e
	}
	return tx.Commit()
}

// Publish keeps the historical call shape used by internal callers and treats
// warnings as pre-confirmed; the HTTP API uses PublishChecked instead.
func (s Service) Publish(id string, expected int) error {
	_, err := s.PublishChecked(id, expected, true)
	return err
}

func (s Service) Unpublish(id string, expected int) error {
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	stampMS := stamp()
	res, e := tx.Exec(`UPDATE screens SET published_version_id=NULL,version=version+1,updated_ms=? WHERE id=? AND version=?`, stampMS, id, expected)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrConflict
	}
	if _, e = tx.Exec(`UPDATE view_tokens SET revoked_ms=? WHERE screen_id=? AND revoked_ms IS NULL`, stampMS, id); e != nil {
		return e
	}
	return tx.Commit()
}
func (s Service) Draft(id string) (json.RawMessage, error) {
	raw, _, _, e := s.DraftVersion(id)
	return raw, e
}

// DraftVersion reads the scene and both version identifiers in one snapshot.
func (s Service) DraftVersion(id string) (json.RawMessage, string, int, error) {
	var raw string
	var versionID string
	var screenVersion int
	e := s.DB.QueryRow(`SELECT v.scene_json,v.id,s.version FROM screens s JOIN screen_versions v ON v.id=s.draft_version_id AND v.screen_id=s.id WHERE s.id=?`, id).Scan(&raw, &versionID, &screenVersion)
	return json.RawMessage(raw), versionID, screenVersion, e
}
func (s Service) Published(slug string) (json.RawMessage, error) {
	raw, _, e := s.PublishedVersion(slug)
	return raw, e
}

// PublishedVersion returns the scene and its immutable version from one query.
func (s Service) PublishedVersion(slug string) (json.RawMessage, string, error) {
	var raw string
	var version string
	e := s.DB.QueryRow(`SELECT v.scene_json,v.id FROM screens s JOIN screen_versions v ON v.id=s.published_version_id AND v.screen_id=s.id WHERE s.slug=?`, slug).Scan(&raw, &version)
	return json.RawMessage(raw), version, e
}

func oneOf(value string, allowed ...string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}
