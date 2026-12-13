package importer

import (
	"strings"
	"testing"
)

func TestCommitIntoSelectedFolder(t *testing.T) {
	fixture := newPerScreenFixture(t)
	folderID := strings.Repeat("f", 32)
	if _, e := fixture.db.Exec("INSERT INTO folders(id,name,name_norm,created_ms,updated_ms) VALUES(?,?,?,0,0)", folderID, "目标", "目标"); e != nil {
		t.Fatal(e)
	}
	body := map[string]any{
		"expectedVersion": 1,
		"folderId":        folderID,
		"screens": []map[string]any{
			{"id": fixture.screenA, "name": "folder-a", "slug": "folder-a"},
			{"id": fixture.screenB, "name": "folder-b", "slug": "folder-b"},
		},
	}
	response := stagePost(fixture.r, "/api/v1/imports/"+fixture.batch+"/commit", body)
	if response.Code != 200 {
		t.Fatalf("commit: %d %s", response.Code, response.Body)
	}
	var count int
	if e := fixture.db.QueryRow("SELECT count(*) FROM screens WHERE folder_id=?", folderID).Scan(&count); e != nil || count != 2 {
		t.Fatalf("screens in folder: %d %v", count, e)
	}
}
