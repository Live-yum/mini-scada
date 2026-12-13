package importer

import (
	"encoding/json"
	"strconv"
	"testing"
)

// Real MGP object diagnostics exceed the old 200-row ceiling. Exercise the
// same persistent endpoint with >400 findings and an insert between reads.
func TestImportDiagnosticsCursorDoesNotTruncateOrDuplicate(t *testing.T) {
	router, db, _ := stagedTestRouter(t)
	objects := make([]any, 421)
	for index := range objects {
		objects[index] = map[string]any{"c": "ht.Unrecognised", "i": index + 1, "p": map[string]any{"width": 1, "height": 1}}
	}
	raw, err := json.Marshal(map[string]any{"v": "1", "d": objects})
	if err != nil {
		t.Fatal(err)
	}
	batch := parseStage(t, stageUpload(t, router, "many-diagnostics.json", raw))
	importScreenID := batch.Data.Screens[0].ID
	commit := stagePost(router, "/api/v1/imports/"+batch.Data.ID+"/commit", map[string]any{"expectedVersion": batch.Data.Version, "screens": []any{map[string]any{"id": importScreenID, "name": "完整诊断", "slug": "diagnostic-pages"}}})
	if commit.Code != 200 {
		t.Fatalf("commit: %d %s", commit.Code, commit.Body)
	}
	var screenID string
	if err := db.QueryRow(`SELECT target_screen_id FROM import_screens WHERE id=?`, importScreenID).Scan(&screenID); err != nil {
		t.Fatal(err)
	}
	var expected int
	if err := db.QueryRow(`SELECT count(*) FROM import_diagnostics WHERE import_screen_id=?`, importScreenID).Scan(&expected); err != nil || expected <= 400 {
		t.Fatalf("test requires a large persistent report: %d %v", expected, err)
	}
	type diagnosticPage struct {
		Data struct {
			Items []struct {
				ID   string `json:"id"`
				Code string `json:"code"`
			} `json:"items"`
			Count      int    `json:"count"`
			HasMore    bool   `json:"hasMore"`
			NextCursor string `json:"nextCursor"`
		} `json:"data"`
	}
	endpoint := "/api/v1/screens/" + screenID + "/import-diagnostics"
	read := func(url string) diagnosticPage {
		t.Helper()
		response := stageGet(router, url)
		var page diagnosticPage
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil {
			t.Fatalf("page: %d %s", response.Code, response.Body)
		}
		if page.Data.Count != len(page.Data.Items) || len(page.Data.Items) > 200 {
			t.Fatalf("invalid page bounds: %+v", page)
		}
		return page
	}
	page := read(endpoint) // Existing calls retain the default 200-row shape.
	if len(page.Data.Items) != 200 || !page.Data.HasMore {
		t.Fatalf("first page still silently truncates: %+v", page.Data)
	}
	if _, err := db.Exec(`INSERT INTO import_diagnostics(batch_id,import_screen_id,severity,code,message) VALUES(?,?,'info','LATE_DIAGNOSTIC','inserted between page reads')`, batch.Data.ID, importScreenID); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var previous int64
	for {
		for _, item := range page.Data.Items {
			id, err := strconv.ParseInt(item.ID, 10, 64)
			if err != nil || id <= 0 || seen[item.ID] || (previous != 0 && id >= previous) || item.Code == "LATE_DIAGNOSTIC" {
				t.Fatalf("cursor duplicated or shifted rows: id=%q previous=%d code=%s", item.ID, previous, item.Code)
			}
			seen[item.ID], previous = true, id
		}
		if !page.Data.HasMore {
			if page.Data.NextCursor != "" {
				t.Fatal("terminal page has a next cursor")
			}
			break
		}
		if len(page.Data.Items) == 0 || page.Data.NextCursor != page.Data.Items[len(page.Data.Items)-1].ID {
			t.Fatal("cursor does not identify the last delivered row")
		}
		page = read(endpoint + "?limit=37&before=" + page.Data.NextCursor)
	}
	if len(seen) != expected {
		t.Fatalf("report was truncated: read %d of %d", len(seen), expected)
	}
	refreshed := read(endpoint + "?limit=1")
	if len(refreshed.Data.Items) != 1 || refreshed.Data.Items[0].Code != "LATE_DIAGNOSTIC" {
		t.Fatal("refresh did not expose the new finding")
	}
	for _, query := range []string{"limit=0", "limit=201", "limit=-1", "limit=x", "before=0", "before=-1", "before=1.5", "before=9223372036854775808"} {
		if response := stageGet(router, endpoint+"?"+query); response.Code != 400 {
			t.Fatalf("invalid cursor/limit accepted: %s => %d", query, response.Code)
		}
	}
}
