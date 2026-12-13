package importcommit

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

var (
	draftScreenID    = strings.Repeat("a", 30) + "01"
	draftVersionID   = strings.Repeat("a", 30) + "02"
	thirdScreenID    = strings.Repeat("a", 30) + "03"
	thirdCandidateID = strings.Repeat("a", 30) + "04"
)

func insertFolder(t *testing.T, db *sql.DB) {
	t.Helper()
	mustExec(t, db, "INSERT INTO folders(id,name,name_norm,created_ms,updated_ms) VALUES(?,?,?,?,?)", folderID, "目录", "目录", 1, 1)
}

// insertPointFixture writes the connection and point rows that bindings, links
// and mappings reference through their foreign keys.
func insertPointFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	mustExec(t, db, "INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?,?,?,?,?)", connID, "连接", "simulator", "{}", 1, 1)
	mustExec(t, db, "INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?,?)", pointID, connID, "P1", "测点一", "src", "{}", "float64", 1, 1)
}

func TestInsertAndSelectScreens(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertFolder(t, db)
	insertLiveScreen(t, db, screenID, "root-screen", "根部画面")
	insertLiveScreen(t, db, screen2ID, "second-screen", "第二画面")
	if err := InsertScreen(ctx, db, Screen{ID: liveScreenID, Name: "目录画面", NameNorm: "目录画面", Slug: "folder-screen", Mode: "editable", FolderID: folderID, CreatedMS: 31, UpdatedMS: 31}); err != nil {
		t.Fatal(err)
	}
	// Root screens keep the historic SQL NULL folder, folder screens store the ID.
	for id, wantNull := range map[string]bool{screenID: true, liveScreenID: false} {
		var isNull int
		if err := db.QueryRow("SELECT folder_id IS NULL FROM screens WHERE id=?", id).Scan(&isNull); err != nil {
			t.Fatal(err)
		}
		if (isNull == 1) != wantNull {
			t.Fatalf("screen %s folder NULL = %v, want %v", id, isNull == 1, wantNull)
		}
	}
	rootNames, err := SelectSiblingNames(ctx, db, "")
	if err != nil {
		t.Fatal(err)
	}
	rootSet := map[string]bool{}
	for _, name := range rootNames {
		rootSet[name] = true
	}
	if len(rootNames) != 3 || !rootSet["根部画面"] || !rootSet["第二画面"] || !rootSet["目录"] {
		t.Fatalf("SelectSiblingNames root = %v", rootNames)
	}
	folderNames, err := SelectSiblingNames(ctx, db, folderID)
	if err != nil || len(folderNames) != 1 || folderNames[0] != "目录画面" {
		t.Fatalf("SelectSiblingNames folder = %v, %v", folderNames, err)
	}
	if count, err := CountScreensBySlug(ctx, db, "root-screen"); err != nil || count != 1 {
		t.Fatalf("CountScreensBySlug = %d, %v; want 1", count, err)
	}
	if count, err := CountScreensBySlug(ctx, db, "missing"); err != nil || count != 0 {
		t.Fatalf("CountScreensBySlug missing = %d, %v; want 0", count, err)
	}
	root, err := SelectScreenByFolderAndSlug(ctx, db, "", "root-screen")
	if err != nil || root.ID != screenID || root.Name != "根部画面" || root.Slug != "root-screen" || root.Version != 1 {
		t.Fatalf("SelectScreenByFolderAndSlug root = %+v, %v", root, err)
	}
	scoped, err := SelectScreenByFolderAndSlug(ctx, db, folderID, "folder-screen")
	if err != nil || scoped.ID != liveScreenID {
		t.Fatalf("SelectScreenByFolderAndSlug folder = %+v, %v", scoped, err)
	}
	// A folder screen is not a root sibling; the historic folder_id IS ? query
	// returns sql.ErrNoRows and the overwrite path reports "target missing".
	if _, err := SelectScreenByFolderAndSlug(ctx, db, "", "folder-screen"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("root lookup of folder screen error = %v, want sql.ErrNoRows", err)
	}
	// Slugs stay globally unique; names are unique per folder through the
	// historic screen_path index (COALESCE(folder_id,'')+name_norm).
	if err := InsertScreen(ctx, db, Screen{ID: targetScreenID, Name: "重复标识", NameNorm: "重复标识", Slug: "root-screen", Mode: "editable", CreatedMS: 1, UpdatedMS: 1}); err == nil {
		t.Fatal("duplicate screen slug was accepted")
	}
	if err := InsertScreen(ctx, db, Screen{ID: targetScreenID, Name: "根部画面", NameNorm: "根部画面", Slug: "duplicate-name", Mode: "editable", CreatedMS: 1, UpdatedMS: 1}); err == nil {
		t.Fatal("duplicate screen name in the same folder was accepted")
	}
	if err := InsertScreen(ctx, db, Screen{ID: targetScreenID, Name: "根部画面", NameNorm: "根部画面", Slug: "duplicate-name", Mode: "editable", FolderID: folderID, CreatedMS: 1, UpdatedMS: 1}); err != nil {
		t.Fatalf("same screen name in another folder should be allowed: %v", err)
	}
	// A rolled back screen insert leaves no row behind.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := InsertScreen(ctx, tx, Screen{ID: strings.Repeat("b", 31) + "1", Name: "回滚画面", NameNorm: "回滚画面", Slug: "rollback-screen", Mode: "editable", CreatedMS: 1, UpdatedMS: 1}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := mustCount(t, db, "SELECT count(*) FROM screens WHERE slug='rollback-screen'"); got != 0 {
		t.Fatalf("rolled back screen rows = %d", got)
	}
}

func TestScreenVersionsBindingsAndLinks(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertLiveScreen(t, db, screenID, "screen-a", "画面甲")
	insertLiveScreen(t, db, targetScreenID, "nav-target", "跳转目标")
	insertPointFixture(t, db)
	if revision, err := SelectNextVersionRevision(ctx, db, screenID); err != nil || revision != 1 {
		t.Fatalf("first revision = %d, %v; want 1", revision, err)
	}
	if err := InsertScreenVersion(ctx, db, ScreenVersion{ID: versionID, ScreenID: screenID, Revision: 1, SceneJSON: `{"objects":[]}`, SceneSHA256: "sha-1", CreatedMS: 10, Note: "import"}); err != nil {
		t.Fatal(err)
	}
	if revision, err := SelectNextVersionRevision(ctx, db, screenID); err != nil || revision != 2 {
		t.Fatalf("second revision = %d, %v; want 2", revision, err)
	}
	var note string
	if err := db.QueryRow("SELECT note FROM screen_versions WHERE id=?", versionID).Scan(&note); err != nil || note != "import" {
		t.Fatalf("inserted version note = %q, %v", note, err)
	}
	if err := InsertScreenVersion(ctx, db, ScreenVersion{ID: draftVersionID, ScreenID: screenID, Revision: 1, SceneJSON: `{"objects":[]}`, SceneSHA256: "sha-x", CreatedMS: 1, Note: "import"}); err == nil {
		t.Fatal("duplicate (screen_id,revision) version was accepted")
	}
	// Plain bindings reject duplicates; the action-reference flavour ignores them.
	if err := InsertVersionBinding(ctx, db, versionID, "obj-1", "text", pointID); err != nil {
		t.Fatal(err)
	}
	if err := InsertVersionBinding(ctx, db, versionID, "obj-1", "text", pointID); err == nil {
		t.Fatal("duplicate version_binding was accepted")
	}
	if err := InsertVersionBindingIgnore(ctx, db, versionID, "obj-2", "visible", pointID); err != nil {
		t.Fatal(err)
	}
	if err := InsertVersionBindingIgnore(ctx, db, versionID, "obj-2", "visible", pointID); err != nil {
		t.Fatalf("INSERT OR IGNORE binding repeat = %v", err)
	}
	if got := mustCount(t, db, "SELECT count(*) FROM version_bindings WHERE version_id=?", versionID); got != 2 {
		t.Fatalf("version_bindings rows = %d, want 2", got)
	}
	// Navigate links are ignored on repeat, but a missing target is still a
	// foreign-key failure (INSERT OR IGNORE only suppresses uniqueness errors).
	if err := InsertVersionLinkIgnore(ctx, db, versionID, "obj-3", targetScreenID); err != nil {
		t.Fatal(err)
	}
	if err := InsertVersionLinkIgnore(ctx, db, versionID, "obj-3", targetScreenID); err != nil {
		t.Fatalf("INSERT OR IGNORE link repeat = %v", err)
	}
	if got := mustCount(t, db, "SELECT count(*) FROM version_links WHERE version_id=?", versionID); got != 1 {
		t.Fatalf("version_links rows = %d, want 1", got)
	}
	if err := InsertVersionLinkIgnore(ctx, db, versionID, "obj-4", liveScreen2ID); err == nil {
		t.Fatal("link to missing target screen was accepted")
	}
	if count, err := CountScreensByID(ctx, db, targetScreenID); err != nil || count != 1 {
		t.Fatalf("CountScreensByID existing = %d, %v", count, err)
	}
	if count, err := CountScreensByID(ctx, db, liveScreen2ID); err != nil || count != 0 {
		t.Fatalf("CountScreensByID missing = %d, %v", count, err)
	}
	// Draft updates keep the two historic shapes: draft only, and draft+version.
	if err := InsertScreen(ctx, db, Screen{ID: draftScreenID, Name: "草稿画面", NameNorm: "草稿画面", Slug: "draft-screen", Mode: "editable", CreatedMS: 40, UpdatedMS: 40}); err != nil {
		t.Fatal(err)
	}
	if revision, err := SelectNextVersionRevision(ctx, db, draftScreenID); err != nil || revision != 1 {
		t.Fatalf("empty screen revision = %d, %v; want 1", revision, err)
	}
	if err := InsertScreenVersion(ctx, db, ScreenVersion{ID: draftVersionID, ScreenID: draftScreenID, Revision: 1, SceneJSON: `{"objects":[]}`, SceneSHA256: "sha-d", CreatedMS: 41, Note: "import"}); err != nil {
		t.Fatal(err)
	}
	if err := UpdateScreenDraft(ctx, db, draftVersionID, draftScreenID); err != nil {
		t.Fatal(err)
	}
	var draft string
	var screenVersion int64
	var updatedMS int64
	if err := db.QueryRow("SELECT draft_version_id,version,updated_ms FROM screens WHERE id=?", draftScreenID).Scan(&draft, &screenVersion, &updatedMS); err != nil {
		t.Fatal(err)
	}
	if draft != draftVersionID || screenVersion != 1 || updatedMS != 40 {
		t.Fatalf("draft update = %q/%d/%d, want draft/1/40", draft, screenVersion, updatedMS)
	}
	if n, err := UpdateScreenDraftVersionBump(ctx, db, draftVersionID, 99, draftScreenID, 1); err != nil || n != 1 {
		t.Fatalf("draft bump rows = %d, %v; want 1", n, err)
	}
	if err := db.QueryRow("SELECT version,updated_ms FROM screens WHERE id=?", draftScreenID).Scan(&screenVersion, &updatedMS); err != nil {
		t.Fatal(err)
	}
	if screenVersion != 2 || updatedMS != 99 {
		t.Fatalf("draft bump = version %d updated %d, want 2/99", screenVersion, updatedMS)
	}
	// A stale expected version must not clobber the newer draft.
	if n, err := UpdateScreenDraftVersionBump(ctx, db, draftVersionID, 100, draftScreenID, 1); err != nil || n != 0 {
		t.Fatalf("stale draft bump rows = %d, %v; want 0", n, err)
	}
	// A rolled back version insert leaves the revision free.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := InsertScreenVersion(ctx, tx, ScreenVersion{ID: strings.Repeat("b", 31) + "2", ScreenID: screenID, Revision: 7, SceneJSON: `{"objects":[]}`, SceneSHA256: "sha-r", CreatedMS: 1, Note: "import"}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := mustCount(t, db, "SELECT count(*) FROM screen_versions WHERE revision=7"); got != 0 {
		t.Fatalf("rolled back version rows = %d", got)
	}
}

func TestSelectConfirmedMappings(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	insertPointFixture(t, db)
	// A second staged screen in the same file keeps per-screen filtering honest.
	if err := InsertImportScreen(ctx, db, ImportScreen{ID: screen2ID, FileID: fileID, SourcePath: "source-2", Name: "画面二", Width: 10, Height: 10, StagingKey: "other", Status: "staged"}); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []struct{ id, screen string }{{candidateID, screenID}, {candidate2ID, screenID}, {thirdCandidateID, screen2ID}} {
		mustExec(t, db, "INSERT INTO import_candidates(id,import_screen_id,name,confidence,status) VALUES(?,?,?,?,?)", candidate.id, candidate.screen, "候选", "exact", "confirmed")
	}
	mustExec(t, db, "INSERT INTO import_mappings(candidate_id,object_id,property,point_id,confirmed_ms) VALUES(?,?,?,?,?)", candidateID, "obj-1", "text", pointID, 1)
	mustExec(t, db, "INSERT INTO import_mappings(candidate_id,object_id,property,point_id,confirmed_ms) VALUES(?,?,?,?,?)", candidate2ID, "obj-2", "visible", pointID, 2)
	mustExec(t, db, "INSERT INTO import_mappings(candidate_id,object_id,property,point_id,confirmed_ms) VALUES(?,?,?,?,?)", thirdCandidateID, "obj-3", "text", pointID, 3)
	mappings, err := SelectConfirmedMappings(ctx, db, screenID, 11)
	if err != nil {
		t.Fatal(err)
	}
	if len(mappings) != 2 || mappings[0].CandidateID != candidateID || mappings[1].CandidateID != candidate2ID {
		t.Fatalf("SelectConfirmedMappings = %+v", mappings)
	}
	if mappings[0].ObjectID != "obj-1" || mappings[0].Property != "text" || mappings[0].PointID != pointID {
		t.Fatalf("mapping columns = %+v", mappings[0])
	}
	limited, err := SelectConfirmedMappings(ctx, db, screenID, 1)
	if err != nil || len(limited) != 1 || limited[0].CandidateID != candidateID {
		t.Fatalf("limited SelectConfirmedMappings = %+v, %v", limited, err)
	}
	other, err := SelectConfirmedMappings(ctx, db, screen2ID, 11)
	if err != nil || len(other) != 1 || other[0].CandidateID != thirdCandidateID {
		t.Fatalf("other screen mappings = %+v, %v", other, err)
	}
	empty, err := SelectConfirmedMappings(ctx, db, targetScreenID, 11)
	if err != nil || len(empty) != 0 {
		t.Fatalf("missing screen mappings = %+v, %v; want empty", empty, err)
	}
}

func TestClosedDatabaseErrors(t *testing.T) {
	db := testDB(t)
	insertStagedBatch(t, db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := SelectBatch(ctx, db, batchID); err == nil {
		t.Fatal("SelectBatch on a closed database returned no error")
	}
	if _, err := SelectSiblingNames(ctx, db, ""); err == nil {
		t.Fatal("SelectSiblingNames on a closed database returned no error")
	}
	if _, err := SelectCleanupScreenIDs(ctx, db, batchID); err == nil {
		t.Fatal("SelectCleanupScreenIDs on a closed database returned no error")
	}
	if err := InsertScreen(ctx, db, Screen{ID: screenID, Name: "n", NameNorm: "n", Slug: "s", Mode: "editable", CreatedMS: 1, UpdatedMS: 1}); err == nil {
		t.Fatal("InsertScreen on a closed database returned no error")
	}
	if _, err := UpdateBatchCommitted(ctx, db, 1, batchID, 1); err == nil {
		t.Fatal("UpdateBatchCommitted on a closed database returned no error")
	}
}
