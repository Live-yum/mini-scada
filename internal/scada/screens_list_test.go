package scada

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// seedScreenRows inserts screens directly (bypassing slug/name validation) so
// the pagination tests can build 0/1/200/201/360 row fixtures cheaply.
func seedScreenRows(t *testing.T, db *sql.DB, count int, prefix string) {
	t.Helper()
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("%032x", i+1)
		name := fmt.Sprintf("%s-%03d", prefix, i)
		if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES(?,?,?,?,?,0,0)`, id, name, strings.ToLower(name), fmt.Sprintf("slug-%s-%03d", prefix, i), "editable"); err != nil {
			t.Fatal(err)
		}
	}
}

func insertFolder(t *testing.T, db *sql.DB, id, name, parent string) {
	t.Helper()
	var parentArg any
	if parent != "" {
		parentArg = parent
	}
	if _, err := db.Exec(`INSERT INTO folders(id,parent_id,name,name_norm,created_ms,updated_ms) VALUES(?,?,?,?,0,0)`, id, parentArg, name, strings.ToLower(name)); err != nil {
		t.Fatal(err)
	}
}

func insertNamedScreen(t *testing.T, db *sql.DB, id, name, slug, folder string) {
	t.Helper()
	var folderArg any
	if folder != "" {
		folderArg = folder
	}
	if _, err := db.Exec(`INSERT INTO screens(id,folder_id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES(?,?,?,?,?,?,0,0)`, id, folderArg, name, strings.ToLower(name), slug, "editable"); err != nil {
		t.Fatal(err)
	}
}

// allFilteredPages walks the offset (page) contract over an optional filter,
// one request per page, and fails if the total moves between pages.
func allFilteredPages(t *testing.T, service Service, filter ScreenQuery, pageSize int) ([]Screen, ScreenPage) {
	t.Helper()
	collected := make([]Screen, 0)
	var first ScreenPage
	for page := 1; page <= 1000; page++ {
		query := filter
		query.Page = page
		query.PageSize = pageSize
		result, err := service.ListPage(context.Background(), query)
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if page == 1 {
			first = result
		}
		if result.Total != first.Total {
			t.Fatalf("total changed between pages: %d then %d", first.Total, result.Total)
		}
		if result.Page != page || result.PageSize != pageSize {
			t.Fatalf("page echo: page=%d pageSize=%d", result.Page, result.PageSize)
		}
		collected = append(collected, result.Items...)
		if len(result.Items) < pageSize {
			return collected, first
		}
	}
	t.Fatal("pagination did not terminate")
	return nil, ScreenPage{}
}

func allListPages(t *testing.T, service Service, pageSize int) ([]Screen, ScreenPage) {
	t.Helper()
	return allFilteredPages(t, service, ScreenQuery{}, pageSize)
}

func TestScreenListPaginationBoundaries(t *testing.T) {
	for _, count := range []int{0, 1, 200, 201, 360} {
		t.Run(fmt.Sprintf("screens_%d", count), func(t *testing.T) {
			service, db := lifecycleService(t)
			seedScreenRows(t, db, count, "screen")
			const pageSize = 100
			collected, first := allListPages(t, service, pageSize)
			if first.Total != count || len(collected) != count {
				t.Fatalf("count=%d total=%d collected=%d", count, first.Total, len(collected))
			}
			if first.Page != 1 || first.PageSize != pageSize {
				t.Fatalf("first page echo: %+v", first)
			}
			seen := map[string]bool{}
			previous := ""
			for _, screen := range collected {
				if seen[screen.ID] {
					t.Fatalf("duplicate screen %s across pages", screen.ID)
				}
				seen[screen.ID] = true
				key := strings.ToLower(screen.Name) + "\x00" + screen.ID
				if previous != "" && key < previous {
					t.Fatalf("unstable order: %s before %s", key, previous)
				}
				previous = key
			}
			// A page past the end is empty but still reports the real total.
			beyond := count/pageSize + 2
			page, err := service.ListPage(context.Background(), ScreenQuery{Page: beyond, PageSize: pageSize})
			if err != nil {
				t.Fatal(err)
			}
			if page.Total != count || len(page.Items) != 0 || page.Page != beyond {
				t.Fatalf("beyond last page: %+v", page)
			}
			// Defaults and clamping keep the legacy first-page cap.
			defaults, err := service.ListPage(context.Background(), ScreenQuery{})
			if err != nil {
				t.Fatal(err)
			}
			if defaults.Page != 1 || defaults.PageSize != DefaultScreenPageSize || defaults.Total != count {
				t.Fatalf("defaults: page=%d pageSize=%d total=%d", defaults.Page, defaults.PageSize, defaults.Total)
			}
			wantItems := count
			if wantItems > MaxScreenPageSize {
				wantItems = MaxScreenPageSize
			}
			if len(defaults.Items) != wantItems {
				t.Fatalf("default items=%d want=%d", len(defaults.Items), wantItems)
			}
			clamped, err := service.ListPage(context.Background(), ScreenQuery{Page: 1, PageSize: 5000})
			if err != nil {
				t.Fatal(err)
			}
			if clamped.PageSize != MaxScreenPageSize {
				t.Fatalf("pageSize was not clamped: %d", clamped.PageSize)
			}
			if count == 0 && defaults.Items == nil {
				t.Fatal("empty page must serialize as an empty array, not null")
			}
		})
	}
}

func TestScreenListStableOrderAndDuplicateNames(t *testing.T) {
	service, db := lifecycleService(t)
	insertFolder(t, db, "f1", "一级", "")
	insertFolder(t, db, "f2", "二级", "f1")
	insertNamedScreen(t, db, "00000000000000000000000000000003", "同名", "same-3", "f1")
	insertNamedScreen(t, db, "00000000000000000000000000000001", "同名", "same-1", "f2")
	insertNamedScreen(t, db, "00000000000000000000000000000002", "Beta", "beta", "")
	insertNamedScreen(t, db, "00000000000000000000000000000004", "alpha", "alpha", "")
	collected, first := allListPages(t, service, 1)
	if first.Total != 4 || len(collected) != 4 {
		t.Fatalf("total=%d collected=%d", first.Total, len(collected))
	}
	want := []string{"00000000000000000000000000000004", "00000000000000000000000000000002", "00000000000000000000000000000001", "00000000000000000000000000000003"}
	for index, screen := range collected {
		if screen.ID != want[index] {
			t.Fatalf("order[%d]=%s want %s (collected %+v)", index, screen.ID, want[index], collected)
		}
	}
}

func TestScreenListSearchAndFolderFilter(t *testing.T) {
	service, db := lifecycleService(t)
	insertFolder(t, db, "11111111111111111111111111111111", "泵站", "")
	insertFolder(t, db, "22222222222222222222222222222222", "泵站子目录", "11111111111111111111111111111111")
	insertFolder(t, db, "33333333333333333333333333333333", "其他", "")
	insertNamedScreen(t, db, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "泵站A", "pump-a", "11111111111111111111111111111111")
	insertNamedScreen(t, db, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "泵站B", "pump-b", "22222222222222222222222222222222")
	insertNamedScreen(t, db, "cccccccccccccccccccccccccccccccc", "Other", "other", "33333333333333333333333333333333")
	insertNamedScreen(t, db, "dddddddddddddddddddddddddddddddd", "根画面", "root-screen", "")
	list := func(query ScreenQuery) ScreenPage {
		t.Helper()
		result, err := service.ListPage(context.Background(), query)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if result := list(ScreenQuery{Search: "泵站"}); result.Total != 2 {
		t.Fatalf("search 泵站: %+v", result)
	}
	if result := list(ScreenQuery{Search: "PUMP"}); result.Total != 2 {
		t.Fatalf("search PUMP: %+v", result)
	}
	if result := list(ScreenQuery{Search: "other"}); result.Total != 1 || result.Items[0].Slug != "other" {
		t.Fatalf("search other: %+v", result)
	}
	if result := list(ScreenQuery{Search: "%"}); result.Total != 0 {
		t.Fatalf("search %% escaped: %+v", result)
	}
	if result := list(ScreenQuery{Search: "_"}); result.Total != 0 {
		t.Fatalf("search _ escaped: %+v", result)
	}
	parent := list(ScreenQuery{FolderID: "11111111111111111111111111111111"})
	if parent.Total != 2 {
		t.Fatalf("folder with descendants: %+v", parent)
	}
	if child := list(ScreenQuery{FolderID: "22222222222222222222222222222222"}); child.Total != 1 || child.Items[0].ID != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("child folder: %+v", child)
	}
	if sibling := list(ScreenQuery{FolderID: "33333333333333333333333333333333"}); sibling.Total != 1 || sibling.Items[0].Slug != "other" {
		t.Fatalf("sibling folder: %+v", sibling)
	}
	if missing := list(ScreenQuery{FolderID: "ffffffffffffffffffffffffffffffff"}); missing.Total != 0 || len(missing.Items) != 0 {
		t.Fatalf("missing folder: %+v", missing)
	}
	combined := list(ScreenQuery{Search: "泵站", FolderID: "22222222222222222222222222222222"})
	if combined.Total != 1 || combined.Items[0].ID != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("search + folder: %+v", combined)
	}
	if _, err := service.ListPage(context.Background(), ScreenQuery{FolderID: "not-a-folder"}); err == nil {
		t.Fatal("invalid folder id was accepted")
	}
	if paged := list(ScreenQuery{Page: 2, PageSize: 1, FolderID: "11111111111111111111111111111111"}); len(paged.Items) != 1 || paged.Total != 2 {
		t.Fatalf("folder pagination: %+v", paged)
	}
}

func screenListHTTPRouter(t *testing.T, db *sql.DB) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v1")
	group.Use(func(c *gin.Context) {
		if c.GetHeader("X-Test-Auth") != "yes" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Next()
	})
	RegisterAdmin(group, db)
	return router
}

func getAuthed(router *gin.Engine, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("X-Test-Auth", "yes")
	router.ServeHTTP(w, req)
	return w
}

type screenPageEnvelope struct {
	Data struct {
		Items      []Screen `json:"items"`
		Total      int      `json:"total"`
		Page       int      `json:"page"`
		PageSize   int      `json:"pageSize"`
		NextCursor string   `json:"nextCursor"`
	} `json:"data"`
}

func decodeScreenPage(t *testing.T, w *httptest.ResponseRecorder) screenPageEnvelope {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var envelope screenPageEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode list: %v %s", err, w.Body)
	}
	return envelope
}

func TestScreenListHTTPPaginationAndCompatibility(t *testing.T) {
	service, db := lifecycleService(t)
	_ = service
	seedScreenRows(t, db, 201, "http")
	router := screenListHTTPRouter(t, db)
	page := decodeScreenPage(t, getAuthed(router, "/api/v1/screens?page=2&pageSize=100"))
	if page.Data.Total != 201 || page.Data.Page != 2 || page.Data.PageSize != 100 || len(page.Data.Items) != 100 {
		t.Fatalf("page 2: %+v", page.Data)
	}
	last := decodeScreenPage(t, getAuthed(router, "/api/v1/screens?page=3&pageSize=100"))
	if last.Data.Total != 201 || len(last.Data.Items) != 1 {
		t.Fatalf("last page: %+v", last.Data)
	}
	// Old clients that send no parameters keep getting the first legacy page,
	// but the reported total is now the real count instead of the truncation.
	legacy := decodeScreenPage(t, getAuthed(router, "/api/v1/screens"))
	if legacy.Data.Total != 201 || legacy.Data.Page != 1 || legacy.Data.PageSize != DefaultScreenPageSize || len(legacy.Data.Items) != 200 {
		t.Fatalf("legacy response: %+v", legacy.Data)
	}
	for _, path := range []string{"/api/v1/screens?page=0", "/api/v1/screens?page=abc", "/api/v1/screens?pageSize=0", "/api/v1/screens?pageSize=201", "/api/v1/screens?pageSize=abc"} {
		if w := getAuthed(router, path); w.Code != http.StatusBadRequest {
			t.Fatalf("%s status %d: %s", path, w.Code, w.Body)
		}
	}
	// Folders and detail routes stay reachable next to the pagination route.
	if w := getAuthed(router, "/api/v1/screens/folders"); w.Code != http.StatusOK {
		t.Fatalf("folders route: %d %s", w.Code, w.Body)
	}
	insertNamedScreen(t, db, "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", "深链画面", "deep-link", "")
	detail := getAuthed(router, "/api/v1/screens/eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee")
	if detail.Code != http.StatusOK {
		t.Fatalf("detail: %d %s", detail.Code, detail.Body)
	}
	var envelope struct {
		Data Screen `json:"data"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &envelope); err != nil || envelope.Data.Slug != "deep-link" {
		t.Fatalf("detail body: %v %s", err, detail.Body)
	}
	if missing := getAuthed(router, "/api/v1/screens/ffffffffffffffffffffffffffffffff"); missing.Code != http.StatusNotFound {
		t.Fatalf("missing detail: %d %s", missing.Code, missing.Body)
	}
}

func TestScreenListHTTPFilteredPagination(t *testing.T) {
	service, db := lifecycleService(t)
	_ = service
	insertFolder(t, db, "44444444444444444444444444444444", "http 目录", "")
	insertFolder(t, db, "55555555555555555555555555555555", "http 子目录", "44444444444444444444444444444444")
	for i := 0; i < 120; i++ {
		folder := "55555555555555555555555555555555"
		if i%2 == 0 {
			folder = "44444444444444444444444444444444"
		}
		insertNamedScreen(t, db, fmt.Sprintf("%032x", i+1), fmt.Sprintf("http目录画面%03d", i), fmt.Sprintf("http-folder-%03d", i), folder)
	}
	insertNamedScreen(t, db, strings.Repeat("6", 32), "其他目录画面", "http-other", "")
	router := screenListHTTPRouter(t, db)
	filtered := decodeScreenPage(t, getAuthed(router, "/api/v1/screens?page=1&pageSize=50&folderId=44444444444444444444444444444444"))
	if filtered.Data.Total != 120 || len(filtered.Data.Items) != 50 {
		t.Fatalf("filtered page: %+v", filtered.Data)
	}
	searched := decodeScreenPage(t, getAuthed(router, "/api/v1/screens?search=%E5%85%B6%E4%BB%96&pageSize=50"))
	if searched.Data.Total != 1 || searched.Data.Items[0].Slug != "http-other" {
		t.Fatalf("searched page: %+v", searched.Data)
	}
	if w := getAuthed(router, "/api/v1/screens?folderId=not-a-folder"); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid folder status %d: %s", w.Code, w.Body)
	}
}

// ---- R5: keyset (seek) cursor pagination ----

// decodedScreenCursor decodes the opaque NextCursor format (base64url JSON
// {name,id}) so tests can assert it really is the last row's stable sort key.
func decodedScreenCursor(t *testing.T, cursor string) screenCursor {
	t.Helper()
	if cursor == "" {
		t.Fatal("expected a non-empty cursor")
	}
	payload, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		t.Fatalf("cursor %q is not base64url: %v", cursor, err)
	}
	var decoded screenCursor
	if err = json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("cursor %q is not JSON: %v", cursor, err)
	}
	return decoded
}

// fakeCursor builds an arbitrary base64url payload to feed malformed cursor
// cases through decodeScreenCursor.
func fakeCursor(value string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

// allCursorPages walks the list exactly like the web client: the first request
// stays page based for compatibility, then every following request carries the
// previous NextCursor. It returns the rows, the first response and the cursors
// consumed so tests can assert the mode switch and termination.
func allCursorPages(t *testing.T, service Service, filter ScreenQuery, pageSize int) ([]Screen, ScreenPage, []string) {
	t.Helper()
	firstQuery := filter
	firstQuery.Page = 1
	firstQuery.PageSize = pageSize
	current, err := service.ListPage(context.Background(), firstQuery)
	if err != nil {
		t.Fatalf("first cursor page: %v", err)
	}
	first := current
	collected := append([]Screen(nil), current.Items...)
	cursors := make([]string, 0)
	for requests := 0; ; requests++ {
		if requests > 1000 {
			t.Fatal("cursor pagination did not terminate")
		}
		if current.NextCursor == "" {
			break
		}
		cursor := current.NextCursor
		cursors = append(cursors, cursor)
		current, err = service.ListPage(context.Background(), ScreenQuery{Search: filter.Search, FolderID: filter.FolderID, Cursor: cursor, PageSize: pageSize})
		if err != nil {
			t.Fatalf("cursor page %d: %v", len(cursors), err)
		}
		if current.Page != 1 {
			t.Fatalf("cursor response page echo=%d want 1", current.Page)
		}
		collected = append(collected, current.Items...)
	}
	return collected, first, cursors
}

func TestScreenListCursorPaginationBoundaries(t *testing.T) {
	for _, count := range []int{0, 1, 200, 201, 360} {
		t.Run(fmt.Sprintf("screens_%d", count), func(t *testing.T) {
			service, db := lifecycleService(t)
			seedScreenRows(t, db, count, "cursor")
			const pageSize = 100
			cursorRows, first, cursors := allCursorPages(t, service, ScreenQuery{}, pageSize)
			pageRows, _ := allListPages(t, service, pageSize)
			if first.Total != count || len(cursorRows) != count {
				t.Fatalf("count=%d total=%d collected=%d", count, first.Total, len(cursorRows))
			}
			if len(pageRows) != len(cursorRows) {
				t.Fatalf("page rows=%d cursor rows=%d", len(pageRows), len(cursorRows))
			}
			// Cursor pages follow the exact same stable order as offset pages, so
			// switching modes cannot duplicate, skip or reorder rows on a stable
			// dataset.
			for index := range pageRows {
				if pageRows[index].ID != cursorRows[index].ID {
					t.Fatalf("order[%d] page=%s cursor=%s", index, pageRows[index].ID, cursorRows[index].ID)
				}
			}
			// Only a full page carries a continuation key; the walk ends with the
			// empty page after a divisible count.
			if want := count / pageSize; len(cursors) != want {
				t.Fatalf("cursors=%d want=%d", len(cursors), want)
			}
			if count == 0 {
				if first.Items == nil {
					t.Fatal("empty page must serialize as an empty array, not null")
				}
				if first.NextCursor != "" {
					t.Fatalf("empty list cursor=%q", first.NextCursor)
				}
			}
			// Offset page mode exposes the same continuation cursor for a full
			// page, so a legacy first page=1 request may switch to keyset mode.
			pageFirst, err := service.ListPage(context.Background(), ScreenQuery{Page: 1, PageSize: pageSize})
			if err != nil {
				t.Fatal(err)
			}
			if len(pageFirst.Items) == pageSize {
				if pageFirst.NextCursor != first.NextCursor {
					t.Fatalf("page-mode nextCursor=%q cursor-mode=%q", pageFirst.NextCursor, first.NextCursor)
				}
				last := pageFirst.Items[len(pageFirst.Items)-1]
				key := decodedScreenCursor(t, pageFirst.NextCursor)
				if key.Name != last.Name || key.ID != last.ID {
					t.Fatalf("cursor key=%+v want name=%q id=%s", key, last.Name, last.ID)
				}
			} else if pageFirst.NextCursor != "" {
				t.Fatalf("short page must not carry a cursor: %q", pageFirst.NextCursor)
			}
		})
	}
}

func TestScreenListCursorFormatAndPageEquivalence(t *testing.T) {
	service, db := lifecycleService(t)
	// Duplicate names are only legal in different folders (unique name per
	// folder), so the fixture uses two folders to exercise the id tie-break.
	insertFolder(t, db, "f1", "一级", "")
	insertFolder(t, db, "f2", "二级", "")
	insertNamedScreen(t, db, "00000000000000000000000000000003", "同名", "same-3", "f1")
	insertNamedScreen(t, db, "00000000000000000000000000000001", "同名", "same-1", "f2")
	insertNamedScreen(t, db, "00000000000000000000000000000002", "Beta", "beta", "")
	insertNamedScreen(t, db, "00000000000000000000000000000004", "alpha", "alpha", "")
	insertNamedScreen(t, db, "00000000000000000000000000000005", "中文名称", "zh", "")
	const pageSize = 2
	first, err := service.ListPage(context.Background(), ScreenQuery{Page: 1, PageSize: pageSize})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != pageSize || first.NextCursor == "" {
		t.Fatalf("first page: items=%d cursor=%q", len(first.Items), first.NextCursor)
	}
	last := first.Items[len(first.Items)-1]
	key := decodedScreenCursor(t, first.NextCursor)
	if key.Name != last.Name || key.ID != last.ID {
		t.Fatalf("cursor key=%+v want name=%q id=%s", key, last.Name, last.ID)
	}
	// Continuing page 1 by cursor returns exactly offset page 2, including the
	// case-insensitive + id tie-break order for equal names.
	byCursor, err := service.ListPage(context.Background(), ScreenQuery{Cursor: first.NextCursor, PageSize: pageSize})
	if err != nil {
		t.Fatal(err)
	}
	byPage, err := service.ListPage(context.Background(), ScreenQuery{Page: 2, PageSize: pageSize})
	if err != nil {
		t.Fatal(err)
	}
	if byCursor.Page != 1 {
		t.Fatalf("cursor response page echo=%d want 1", byCursor.Page)
	}
	if byCursor.Total != byPage.Total || len(byCursor.Items) != len(byPage.Items) || byCursor.NextCursor != byPage.NextCursor {
		t.Fatalf("cursor=%+v page=%+v", byCursor, byPage)
	}
	for index := range byPage.Items {
		if byCursor.Items[index].ID != byPage.Items[index].ID {
			t.Fatalf("continuation[%d] cursor=%s page=%s", index, byCursor.Items[index].ID, byPage.Items[index].ID)
		}
	}
	// The whole list keeps one unique row per id over duplicate names and
	// non-ASCII names; both modes agree.
	cursorRows, _, _ := allCursorPages(t, service, ScreenQuery{}, pageSize)
	pageRows, _ := allListPages(t, service, pageSize)
	if len(cursorRows) != 5 || len(pageRows) != 5 {
		t.Fatalf("cursor rows=%d page rows=%d", len(cursorRows), len(pageRows))
	}
	seen := map[string]bool{}
	for index := range pageRows {
		if pageRows[index].ID != cursorRows[index].ID {
			t.Fatalf("order[%d] page=%s cursor=%s", index, pageRows[index].ID, cursorRows[index].ID)
		}
		if seen[cursorRows[index].ID] {
			t.Fatalf("duplicate id %s", cursorRows[index].ID)
		}
		seen[cursorRows[index].ID] = true
	}
	// Padded base64url from a non-Go client decodes to the same position.
	payload, err := base64.RawURLEncoding.DecodeString(first.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	padded, err := service.ListPage(context.Background(), ScreenQuery{Cursor: base64.URLEncoding.EncodeToString(payload), PageSize: pageSize})
	if err != nil {
		t.Fatalf("padded cursor: %v", err)
	}
	if len(padded.Items) != len(byCursor.Items) || padded.Items[0].ID != byCursor.Items[0].ID {
		t.Fatalf("padded cursor items=%+v want=%+v", padded.Items, byCursor.Items)
	}
}

func TestScreenListCursorWithSearchAndFolderFilters(t *testing.T) {
	service, db := lifecycleService(t)
	insertFolder(t, db, "11111111111111111111111111111111", "泵站", "")
	insertFolder(t, db, "22222222222222222222222222222222", "泵站子目录", "11111111111111111111111111111111")
	insertNamedScreen(t, db, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "泵站A", "pump-a", "11111111111111111111111111111111")
	insertNamedScreen(t, db, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "泵站B", "pump-b", "22222222222222222222222222222222")
	insertNamedScreen(t, db, "cccccccccccccccccccccccccccccccc", "Other", "other", "")
	insertNamedScreen(t, db, "dddddddddddddddddddddddddddddddd", "根画面", "root-screen", "")
	filters := []ScreenQuery{
		{Search: "泵站"},
		{Search: "PUMP"},
		{Search: "不存在"},
		{FolderID: "11111111111111111111111111111111"},
		{Search: "泵站", FolderID: "22222222222222222222222222222222"},
	}
	for _, filter := range filters {
		filter := filter
		t.Run(fmt.Sprintf("search=%s_folder=%s", filter.Search, filter.FolderID), func(t *testing.T) {
			const pageSize = 1
			cursorRows, cursorFirst, _ := allCursorPages(t, service, filter, pageSize)
			pageRows, pageFirst := allFilteredPages(t, service, filter, pageSize)
			if cursorFirst.Total != pageFirst.Total {
				t.Fatalf("total cursor=%d page=%d", cursorFirst.Total, pageFirst.Total)
			}
			if len(cursorRows) != len(pageRows) {
				t.Fatalf("rows cursor=%d page=%d", len(cursorRows), len(pageRows))
			}
			ids := map[string]bool{}
			for index := range pageRows {
				if pageRows[index].ID != cursorRows[index].ID {
					t.Fatalf("order[%d] page=%s cursor=%s", index, pageRows[index].ID, cursorRows[index].ID)
				}
				ids[cursorRows[index].ID] = true
			}
			if len(ids) != len(cursorRows) {
				t.Fatalf("duplicate ids across cursor pages: %+v", cursorRows)
			}
		})
	}
}

func TestScreenListCursorConcurrentRenameDeduplicatesSeenIDs(t *testing.T) {
	service, db := lifecycleService(t)
	const count, pageSize = 12, 4
	for i := 0; i < count; i++ {
		insertNamedScreen(t, db, fmt.Sprintf("%032x", i+1), fmt.Sprintf("row-%02d", i), fmt.Sprintf("row-%02d", i), "")
	}
	first, err := service.ListPage(context.Background(), ScreenQuery{Page: 1, PageSize: pageSize})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != pageSize || first.NextCursor == "" {
		t.Fatalf("first page: %+v", first)
	}
	// Rename an already-seen row to a name after the cursor: the keyset
	// continuation returns its id again, which is exactly the duplicate a client
	// walking cursors must drop instead of appending twice.
	renamedID := first.Items[1].ID
	if _, err = db.Exec(`UPDATE screens SET name='zzz-renamed', name_norm='zzz-renamed' WHERE id=?`, renamedID); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	unique := make([]Screen, 0, count)
	duplicates := 0
	add := func(items []Screen) {
		for _, item := range items {
			if seen[item.ID] {
				duplicates++
				continue
			}
			seen[item.ID] = true
			unique = append(unique, item)
		}
	}
	add(first.Items)
	total := first.Total
	cursor := first.NextCursor
	for requests := 1; cursor != ""; requests++ {
		if requests > count+2 {
			t.Fatalf("cursor walk did not terminate: %q", cursor)
		}
		next, e := service.ListPage(context.Background(), ScreenQuery{Cursor: cursor, PageSize: pageSize})
		if e != nil {
			t.Fatal(e)
		}
		if next.Total != total {
			t.Fatalf("rename must keep total: %d then %d", total, next.Total)
		}
		add(next.Items)
		cursor = next.NextCursor
	}
	if duplicates == 0 {
		t.Fatal("rename scenario did not produce the duplicate the client must dedupe")
	}
	if len(unique) != total || len(seen) != total {
		t.Fatalf("unique=%d total=%d", len(unique), total)
	}
	// A fresh load after the rename is stable and covers every row exactly once.
	stable, stableFirst, _ := allCursorPages(t, service, ScreenQuery{}, pageSize)
	if stableFirst.Total != total || len(stable) != total {
		t.Fatalf("stable reload total=%d rows=%d want=%d", stableFirst.Total, len(stable), total)
	}
	stableSeen := map[string]bool{}
	for _, row := range stable {
		if stableSeen[row.ID] {
			t.Fatalf("duplicate id %s in stable reload", row.ID)
		}
		stableSeen[row.ID] = true
	}
}

func TestScreenListCursorConcurrentInsertAndStableReload(t *testing.T) {
	service, db := lifecycleService(t)
	const count, pageSize = 12, 4
	for i := 0; i < count; i++ {
		insertNamedScreen(t, db, fmt.Sprintf("%032x", i+1), fmt.Sprintf("row-%02d", i), fmt.Sprintf("row-%02d", i), "")
	}
	first, err := service.ListPage(context.Background(), ScreenQuery{Page: 1, PageSize: pageSize})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, item := range first.Items {
		seen[item.ID] = true
	}
	// A row inserted before the cursor position sorts behind the walk that
	// already passed it: it is not part of this in-flight load (documented
	// keyset semantics) but it is counted by total and appears on the next load.
	insertedID := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	insertNamedScreen(t, db, insertedID, "aaa-inserted", "aaa-inserted", "")
	cursor := first.NextCursor
	for requests := 1; cursor != ""; requests++ {
		if requests > count+2 {
			t.Fatalf("cursor walk did not terminate: %q", cursor)
		}
		next, e := service.ListPage(context.Background(), ScreenQuery{Cursor: cursor, PageSize: pageSize})
		if e != nil {
			t.Fatal(e)
		}
		if next.Total != count+1 {
			t.Fatalf("insert must be visible in total: %d want %d", next.Total, count+1)
		}
		for _, item := range next.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate id %s in keyset continuation", item.ID)
			}
			seen[item.ID] = true
		}
		cursor = next.NextCursor
	}
	if seen[insertedID] {
		t.Fatal("row inserted before the cursor must be skipped by the in-flight walk")
	}
	if len(seen) != count {
		t.Fatalf("in-flight walk rows=%d want=%d", len(seen), count)
	}
	// Once the total is stable the next load covers every row, including the
	// concurrently inserted one, exactly once.
	stable, stableFirst, _ := allCursorPages(t, service, ScreenQuery{}, pageSize)
	if stableFirst.Total != count+1 || len(stable) != count+1 {
		t.Fatalf("stable reload total=%d rows=%d want=%d", stableFirst.Total, len(stable), count+1)
	}
	stableSeen := map[string]bool{}
	for _, row := range stable {
		if stableSeen[row.ID] {
			t.Fatalf("duplicate id %s in stable reload", row.ID)
		}
		stableSeen[row.ID] = true
	}
	if !stableSeen[insertedID] {
		t.Fatal("stable reload is missing the concurrently inserted row")
	}
}

func TestScreenListCursorValidationAndPrecedence(t *testing.T) {
	service, db := lifecycleService(t)
	seedScreenRows(t, db, 5, "valid")
	first, err := service.ListPage(context.Background(), ScreenQuery{Page: 1, PageSize: 2})
	if err != nil || first.NextCursor == "" {
		t.Fatalf("first page: %+v err=%v", first, err)
	}
	// Cursor wins over page: even a page above the allowed range is ignored
	// instead of rejecting an otherwise valid cursor request.
	byPrecedence, err := service.ListPage(context.Background(), ScreenQuery{Page: maxScreenListPage + 1, PageSize: 2, Cursor: first.NextCursor})
	if err != nil {
		t.Fatalf("cursor precedence: %v", err)
	}
	if byPrecedence.Page != 1 || len(byPrecedence.Items) != 2 {
		t.Fatalf("cursor precedence response: page=%d items=%d", byPrecedence.Page, len(byPrecedence.Items))
	}
	byCursor, err := service.ListPage(context.Background(), ScreenQuery{Cursor: first.NextCursor, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	for index := range byCursor.Items {
		if byPrecedence.Items[index].ID != byCursor.Items[index].ID {
			t.Fatalf("precedence[%d]=%s want %s", index, byPrecedence.Items[index].ID, byCursor.Items[index].ID)
		}
	}
	// An out-of-range page is still rejected without a cursor (legacy contract).
	if _, err = service.ListPage(context.Background(), ScreenQuery{Page: maxScreenListPage + 1, PageSize: 2}); err == nil {
		t.Fatal("page above the allowed range was accepted")
	}
	badCursors := map[string]string{
		"not base64":            "not-base64!!",
		"not json":              fakeCursor("not-json"),
		"missing id":            fakeCursor(`{"name":"x"}`),
		"short id":              fakeCursor(`{"name":"x","id":"abc"}`),
		"uppercase id":          fakeCursor(`{"name":"x","id":"` + strings.Repeat("A", 32) + `"}`),
		"oversized payload":     strings.Repeat("A", maxScreenListCursorSize+1),
		"not an object payload": fakeCursor("[1,2,3]"),
	}
	for name, cursor := range badCursors {
		if _, err = service.ListPage(context.Background(), ScreenQuery{Cursor: cursor}); err == nil {
			t.Fatalf("%s cursor was accepted", name)
		}
	}
	// An empty name is a legal ordering key (rows with an empty name are only
	// possible through direct SQL, but a server-issued cursor must round-trip).
	if _, err = service.ListPage(context.Background(), ScreenQuery{Cursor: fakeCursor(`{"name":"","id":"` + strings.Repeat("0", 32) + `"}`), PageSize: 2}); err != nil {
		t.Fatalf("empty-name cursor: %v", err)
	}
}

func TestScreenListHTTPCursorPagination(t *testing.T) {
	service, db := lifecycleService(t)
	_ = service
	seedScreenRows(t, db, 201, "httpcursor")
	router := screenListHTTPRouter(t, db)
	// Legacy requests without cursor keep the historical page fields, and now
	// also expose a cursor for clients that want keyset paging.
	page := decodeScreenPage(t, getAuthed(router, "/api/v1/screens"))
	if page.Data.Total != 201 || page.Data.Page != 1 || page.Data.PageSize != DefaultScreenPageSize || len(page.Data.Items) != 200 {
		t.Fatalf("legacy response: %+v", page.Data)
	}
	if page.Data.NextCursor == "" {
		t.Fatal("full legacy page must expose nextCursor")
	}
	// Walk the whole list over HTTP using only the returned cursors.
	seen := map[string]bool{}
	requests := 0
	for {
		if requests++; requests > 5 {
			t.Fatal("HTTP cursor walk did not terminate")
		}
		for _, item := range page.Data.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate screen %s across HTTP cursor pages", item.ID)
			}
			seen[item.ID] = true
		}
		if page.Data.NextCursor == "" {
			break
		}
		page = decodeScreenPage(t, getAuthed(router, "/api/v1/screens?pageSize=200&cursor="+url.QueryEscape(page.Data.NextCursor)))
	}
	if len(seen) != 201 {
		t.Fatalf("HTTP cursor walk rows=%d want 201", len(seen))
	}
	// A cursor takes precedence over an out-of-contract page parameter.
	firstTen := decodeScreenPage(t, getAuthed(router, "/api/v1/screens?pageSize=10"))
	precedence := decodeScreenPage(t, getAuthed(router, "/api/v1/screens?page=1000001&pageSize=10&cursor="+url.QueryEscape(firstTen.Data.NextCursor)))
	if precedence.Data.Page != 1 || len(precedence.Data.Items) != 10 {
		t.Fatalf("cursor precedence response: %+v", precedence.Data)
	}
	// Malformed cursors are explicit 400 validation errors.
	badCursors := []string{"not-base64!", url.QueryEscape(fakeCursor(`{"name":"x"}`)), url.QueryEscape(fakeCursor(`{"name":"x","id":"abc"}`)), strings.Repeat("A", maxScreenListCursorSize+1)}
	for _, cursor := range badCursors {
		w := getAuthed(router, "/api/v1/screens?cursor="+cursor)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("cursor %q status %d: %s", cursor, w.Code, w.Body)
		}
		var envelope struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil || envelope.Error.Code != "VALIDATION_ERROR" {
			t.Fatalf("cursor %q failure body: %v %s", cursor, err, w.Body)
		}
	}
}

var _ = context.Background

func TestScreenListHTTPPublicationIntersectsDescendantsSearchAndCursor(t *testing.T) {
	service, db := lifecycleService(t)
	folder, child, other := strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32)
	insertFolder(t, db, folder, "主目录", "")
	insertFolder(t, db, child, "子目录", folder)
	insertFolder(t, db, other, "外部目录", "")
	a, b, c, d := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32)
	zh := strings.Repeat("工", 44)
	insertNamedScreen(t, db, a, zh+" A", "pub-a", folder)
	insertNamedScreen(t, db, b, zh+" B", "pub-b", child)
	insertNamedScreen(t, db, c, zh+" C", "draft-c", child)
	insertNamedScreen(t, db, d, zh+" D", "pub-d", other)
	for _, id := range []string{a, b, d} {
		if _, err := service.SaveDraft(id, 1, sceneJSON(t, "[]", "[]")); err != nil {
			t.Fatal(err)
		}
		if err := service.Publish(id, 2); err != nil {
			t.Fatal(err)
		}
	}
	router := screenListHTTPRouter(t, db)
	path := "/api/v1/screens?pageSize=1&folderId=" + folder + "&search=" + url.QueryEscape(zh)
	published := decodeScreenPage(t, getAuthed(router, path+"&publication=published")).Data
	if published.Total != 2 || len(published.Items) != 1 || published.Items[0].ID != a || published.NextCursor == "" {
		t.Fatalf("first published page = %+v", published)
	}
	next := decodeScreenPage(t, getAuthed(router, path+"&publication=published&cursor="+url.QueryEscape(published.NextCursor))).Data
	if next.Total != 2 || len(next.Items) != 1 || next.Items[0].ID != b {
		t.Fatalf("published continuation = %+v", next)
	}
	draft := decodeScreenPage(t, getAuthed(router, path+"&publication=draft")).Data
	if draft.Total != 1 || len(draft.Items) != 1 || draft.Items[0].ID != c {
		t.Fatalf("draft page = %+v", draft)
	}
	if unfiltered := decodeScreenPage(t, getAuthed(router, path)).Data; unfiltered.Total != 3 {
		t.Fatalf("old filters without publication changed: %+v", unfiltered)
	}
	for _, query := range []string{"publication=removed", "search=%FF", "search=" + url.QueryEscape(strings.Repeat("泵", 121))} {
		w := getAuthed(router, "/api/v1/screens?"+query)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("query %q status=%d: %s", query, w.Code, w.Body)
		}
	}
}
