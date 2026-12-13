package importer

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/scada"
	"mini-scada/internal/storage/staging"
	_ "modernc.org/sqlite"
)

// actionLinkFixture stages one or more screens with an identical scene and
// registers the normal commit endpoints (all-or-nothing and per-screen).
type actionLinkFixture struct {
	r       *gin.Engine
	db      *sql.DB
	dir     string
	batch   string
	screens []string
}

func newActionLinkFixture(t *testing.T, sceneRaw []byte, screenCount int) actionLinkFixture {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	schema, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(schema), "\uFEFF")); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "mini-scada-action-links-")
	if err != nil {
		t.Fatal(err)
	}
	root, err := staging.Root(dir)
	if err != nil {
		t.Fatal(err)
	}
	batch := strings.Repeat("a", 32)
	fileID := strings.Repeat("b", 32)
	sum := sha256.Sum256(sceneRaw)
	hash := hex.EncodeToString(sum[:])
	screens := make([]string, screenCount)
	for i := range screens {
		screens[i] = fmt.Sprintf("%032x", 0x100+i)
		path, pathErr := staging.Path(root, batch, screens[i])
		if pathErr != nil {
			t.Fatal(pathErr)
		}
		if err = os.WriteFile(path, sceneRaw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec(`INSERT INTO import_batches(id,kind,mode,conflict_policy,status,version,created_ms,updated_ms) VALUES(?,'MGP','editable','skip','staged',1,0,0)`, batch); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?,'f','f','h',1,'x','staged')`, fileID, batch); err != nil {
		t.Fatal(err)
	}
	for i, id := range screens {
		if _, err = db.Exec(`INSERT INTO import_screens(id,file_id,source_path,name,width,height,staging_key,status) VALUES(?,?,?,?,100,100,?,'staged')`, id, fileID, fmt.Sprintf("source-%d", i+1), fmt.Sprintf("导航画面%d", i+1), hash); err != nil {
			t.Fatal(err)
		}
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	group := r.Group("/api/v1")
	registerStagedCommit(group, db, dir)
	// The publish gate is exercised through the same real HTTP router the
	// operator uses, so import diagnostics and publish warnings are observed
	// end to end instead of through a test-only shortcut.
	scada.RegisterAdmin(group, db)
	return actionLinkFixture{r: r, db: db, dir: dir, batch: batch, screens: screens}
}

// commit submits every staged screen through the requested commit path.
func (f actionLinkFixture) commit(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	choices := make([]gin.H, 0, len(f.screens))
	for i, id := range f.screens {
		choices = append(choices, gin.H{"id": id, "name": fmt.Sprintf("导航画面%d", i+1), "slug": fmt.Sprintf("nav-screen-%d", i+1)})
	}
	return stagePost(f.r, "/api/v1/imports/"+f.batch+"/"+path, gin.H{"expectedVersion": 1, "screens": choices})
}

func (f actionLinkFixture) draftVersion(t *testing.T, slug string) string {
	t.Helper()
	var versionID string
	if err := f.db.QueryRow(`SELECT draft_version_id FROM screens WHERE slug=?`, slug).Scan(&versionID); err != nil {
		t.Fatalf("draft version for %s: %v", slug, err)
	}
	return versionID
}

func insertNavigationTarget(t *testing.T, db *sql.DB, id, slug string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES(?,?,?,?,'editable',0,0)`, id, "目标画面", "目标画面", slug); err != nil {
		t.Fatal(err)
	}
}

// sceneWithAction returns an editable scene with one text object carrying the
// given action. It has no bindings or assets so the test isolates action
// reference persistence.
func sceneWithAction(action map[string]any) []byte {
	scene := map[string]any{
		"schemaVersion": 1,
		"canvas":        map[string]any{"width": 100, "height": 100},
		"mode":          "editable",
		"layers":        []any{map[string]any{"id": "main"}},
		"assets":        []any{},
		"objects": []any{map[string]any{
			"id": "txt", "type": "text", "layerId": "main",
			"transform": []any{1, 0, 0, 1, 0, 0},
			"geometry":  map[string]any{"width": 80, "height": 20, "text": "动作"},
			"style":     map[string]any{},
			"bindings":  []any{},
			"actions":   []any{action},
		}},
	}
	encoded, err := json.Marshal(scene)
	if err != nil {
		panic(err)
	}
	return encoded
}

// Both commit paths must persist a navigate action to version_links when the
// target screen exists; otherwise DeleteScreen's inbound reference check would
// keep being bypassed for imported scenes.
func TestImportNavigateActionPersistsVersionLinkAndBlocksDelete(t *testing.T) {
	for _, commitPath := range []string{"commit", "commit/per-screen"} {
		t.Run(commitPath, func(t *testing.T) {
			target := fmt.Sprintf("%032x", 0xdead)
			scene := sceneWithAction(map[string]any{"type": "navigate", "trigger": "click", "targetScreenId": target})
			f := newActionLinkFixture(t, scene, 1)
			insertNavigationTarget(t, f.db, target, "nav-target")

			res := f.commit(t, commitPath)
			if res.Code != 200 {
				t.Fatalf("%s with existing navigate target: %d %s", commitPath, res.Code, res.Body)
			}
			versionID := f.draftVersion(t, "nav-screen-1")
			var links int
			if err := f.db.QueryRow(`SELECT count(*) FROM version_links WHERE version_id=? AND object_id='txt' AND target_screen_id=?`, versionID, target).Scan(&links); err != nil {
				t.Fatal(err)
			}
			if links != 1 {
				t.Fatalf("%s: navigate link persisted %d times, want 1", commitPath, links)
			}
			err := (scada.Service{DB: f.db}).DeleteScreen(target, 1)
			if !errors.Is(err, scada.ErrScreenReferenced) {
				t.Fatalf("%s: DeleteScreen(%s) = %v, want ErrScreenReferenced", commitPath, target, err)
			}
		})
	}
}

// A navigate action whose target screen does not exist must not fail the
// import, must not fabricate a version_links row, and must leave a warning
// diagnostic for the operator to fix manually.
func TestImportNavigateActionMissingTargetRecordsWarning(t *testing.T) {
	for _, commitPath := range []string{"commit", "commit/per-screen"} {
		t.Run(commitPath, func(t *testing.T) {
			target := fmt.Sprintf("%032x", 0xbeef)
			scene := sceneWithAction(map[string]any{"type": "navigate", "trigger": "click", "targetScreenId": target})
			f := newActionLinkFixture(t, scene, 1)

			res := f.commit(t, commitPath)
			if res.Code != 200 {
				t.Fatalf("%s with missing navigate target must still commit: %d %s", commitPath, res.Code, res.Body)
			}
			versionID := f.draftVersion(t, "nav-screen-1")
			var sceneJSON string
			if err := f.db.QueryRow(`SELECT scene_json FROM screen_versions WHERE id=?`, versionID).Scan(&sceneJSON); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(sceneJSON, target) || !strings.Contains(sceneJSON, "navigate") {
				t.Fatalf("%s: action JSON must be preserved: %s", commitPath, sceneJSON)
			}
			var links int
			if err := f.db.QueryRow(`SELECT count(*) FROM version_links WHERE version_id=?`, versionID).Scan(&links); err != nil {
				t.Fatal(err)
			}
			if links != 0 {
				t.Fatalf("%s: missing navigate target fabricated %d links", commitPath, links)
			}
			var diagnostic int
			if err := f.db.QueryRow(`SELECT count(*) FROM import_diagnostics WHERE batch_id=? AND import_screen_id=? AND severity='warning' AND code='NAVIGATION_TARGET_MISSING'`, f.batch, f.screens[0]).Scan(&diagnostic); err != nil {
				t.Fatal(err)
			}
			if diagnostic != 1 {
				t.Fatalf("%s: NAVIGATION_TARGET_MISSING diagnostic count = %d, want 1", commitPath, diagnostic)
			}
		})
	}
}

// history/popup actions reference a point. A missing point is reported, but the
// import must not invent a version_bindings row for it and must keep the action
// JSON (schema-preserving re-encoding only).
func TestImportHistoryActionMissingPointRecordsWarningWithoutBinding(t *testing.T) {
	point := fmt.Sprintf("%032x", 0xfeed)
	scene := sceneWithAction(map[string]any{"type": "history", "trigger": "click", "pointId": point})
	for _, commitPath := range []string{"commit", "commit/per-screen"} {
		t.Run(commitPath, func(t *testing.T) {
			f := newActionLinkFixture(t, scene, 1)
			res := f.commit(t, commitPath)
			if res.Code != 200 {
				t.Fatalf("%s with missing action point must still commit: %d %s", commitPath, res.Code, res.Body)
			}
			versionID := f.draftVersion(t, "nav-screen-1")
			var bindings int
			if err := f.db.QueryRow(`SELECT count(*) FROM version_bindings WHERE version_id=?`, versionID).Scan(&bindings); err != nil {
				t.Fatal(err)
			}
			if bindings != 0 {
				t.Fatalf("%s: fabricated %d version_bindings rows for a missing action point", commitPath, bindings)
			}
			var sceneJSON string
			if err := f.db.QueryRow(`SELECT scene_json FROM screen_versions WHERE id=?`, versionID).Scan(&sceneJSON); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(sceneJSON, point) || !strings.Contains(sceneJSON, "history") {
				t.Fatalf("%s: history action JSON must be preserved: %s", commitPath, sceneJSON)
			}
			var diagnostic int
			if err := f.db.QueryRow(`SELECT count(*) FROM import_diagnostics WHERE batch_id=? AND import_screen_id=? AND severity='warning' AND code='ACTION_POINT_MISSING'`, f.batch, f.screens[0]).Scan(&diagnostic); err != nil {
				t.Fatal(err)
			}
			if diagnostic != 1 {
				t.Fatalf("%s: ACTION_POINT_MISSING diagnostic count = %d, want 1", commitPath, diagnostic)
			}
		})
	}
}

// insertActionPoint creates the connection/point rows an imported history or
// popup action can reference, so the "point exists" branch can be exercised
// without the full point-management API.
func insertActionPoint(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	connection := fmt.Sprintf("%032x", 0xabc)
	if _, err := db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?,'simulator','{}',0,0)`, connection, "动作测点连接"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?,'{}','float32',0,0)`, id, connection, "action-"+id[:8], "动作测点", "src-"+id[:8]); err != nil {
		t.Fatal(err)
	}
}

// When the referenced point exists, history/popup actions must produce the same
// version_bindings rows the editor path writes (property action:<type>).
// Otherwise runtime detail/history lookups silently return NOT_FOUND and
// version restore rejects the imported version as missing point references.
func TestImportActionBindingPersistsForExistingPoint(t *testing.T) {
	point := fmt.Sprintf("%032x", 0xcafe)
	for _, actionType := range []string{"history", "popup"} {
		scene := sceneWithAction(map[string]any{"type": actionType, "trigger": "click", "pointId": point})
		for _, commitPath := range []string{"commit", "commit/per-screen"} {
			t.Run(actionType+"/"+commitPath, func(t *testing.T) {
				f := newActionLinkFixture(t, scene, 1)
				insertActionPoint(t, f.db, point)
				res := f.commit(t, commitPath)
				if res.Code != 200 {
					t.Fatalf("%s with existing %s point: %d %s", commitPath, actionType, res.Code, res.Body)
				}
				versionID := f.draftVersion(t, "nav-screen-1")
				var bindings int
				if err := f.db.QueryRow(`SELECT count(*) FROM version_bindings WHERE version_id=? AND object_id='txt' AND property=? AND point_id=?`, versionID, "action:"+actionType, point).Scan(&bindings); err != nil {
					t.Fatal(err)
				}
				if bindings != 1 {
					t.Fatalf("%s: action:%s binding count = %d, want 1", commitPath, actionType, bindings)
				}
				var diagnostics int
				if err := f.db.QueryRow(`SELECT count(*) FROM import_diagnostics WHERE code='ACTION_POINT_MISSING'`).Scan(&diagnostics); err != nil {
					t.Fatal(err)
				}
				if diagnostics != 0 {
					t.Fatalf("%s: existing point produced %d missing-point diagnostics", commitPath, diagnostics)
				}
			})
		}
	}
}

// screenBySlug returns the committed screen and its optimistic version.
func (f actionLinkFixture) screenBySlug(t *testing.T, slug string) (string, int) {
	t.Helper()
	var id string
	var version int
	if err := f.db.QueryRow(`SELECT id,version FROM screens WHERE slug=?`, slug).Scan(&id, &version); err != nil {
		t.Fatalf("screen %s: %v", slug, err)
	}
	return id, version
}

// publish sends the real publish request through the admin router.
func (f actionLinkFixture) publish(t *testing.T, screenID string, expected int, confirmWarnings bool) *httptest.ResponseRecorder {
	t.Helper()
	return stagePost(f.r, "/api/v1/screens/"+screenID+"/publish", gin.H{"expectedVersion": expected, "confirmWarnings": confirmWarnings})
}

func (f actionLinkFixture) publishedVersion(t *testing.T, screenID string) string {
	t.Helper()
	var published sql.NullString
	if err := f.db.QueryRow(`SELECT published_version_id FROM screens WHERE id=?`, screenID).Scan(&published); err != nil {
		t.Fatalf("published version: %v", err)
	}
	return published.String
}

func (f actionLinkFixture) countDiagnostics(t *testing.T, code string) int {
	t.Helper()
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM import_diagnostics WHERE batch_id=? AND code=?`, f.batch, code).Scan(&count); err != nil {
		t.Fatalf("diagnostics %s: %v", code, err)
	}
	return count
}

// TestActionPointPublishGateMatrix covers the 8 combinations required by F-03/F2:
// {history, popup} x {all-or-nothing commit, per-screen commit} x
// {point missing, point archived}. Import must keep the action and record the
// matching warning diagnostic. A missing point has no row, so no binding is
// fabricated; an archived point keeps its action:<type> binding (the same row the
// editor writes) so restoring the point repairs the version. Publishing the
// resulting draft must not silently succeed: without confirmWarnings the real
// HTTP route returns 409 PUBLISH_WARNINGS carrying the same code plus object and
// point identity, and confirming publishes while reporting the warning. The
// archived binding must never be misreported as ACTION_POINT_BINDING_MISSING or
// ACTION_POINT_BINDING_STALE.
func TestActionPointPublishGateMatrix(t *testing.T) {
	states := []struct {
		name     string
		code     string
		other    string
		archived bool
	}{
		{"missing", scada.PublishWarningActionPointMissing, scada.PublishWarningActionPointArchived, false},
		{"archived", scada.PublishWarningActionPointArchived, scada.PublishWarningActionPointMissing, true},
	}
	for _, actionType := range []string{"history", "popup"} {
		for _, commitPath := range []string{"commit", "commit/per-screen"} {
			for _, state := range states {
				t.Run(actionType+"/"+commitPath+"/"+state.name, func(t *testing.T) {
					point := fmt.Sprintf("%032x", 0xf03a)
					scene := sceneWithAction(map[string]any{"type": actionType, "trigger": "click", "pointId": point})
					f := newActionLinkFixture(t, scene, 1)
					if state.archived {
						insertActionPoint(t, f.db, point)
						if _, err := f.db.Exec(`UPDATE points SET archived=1 WHERE id=?`, point); err != nil {
							t.Fatal(err)
						}
					}
					res := f.commit(t, commitPath)
					if res.Code != 200 {
						t.Fatalf("%s commit with %s %s point: %d %s", commitPath, state.name, actionType, res.Code, res.Body)
					}
					versionID := f.draftVersion(t, "nav-screen-1")
					var bindings int
					if err := f.db.QueryRow(`SELECT count(*) FROM version_bindings WHERE version_id=? AND object_id='txt' AND property=? AND point_id=?`, versionID, "action:"+actionType, point).Scan(&bindings); err != nil {
						t.Fatal(err)
					}
					wantBindings := 0
					if state.archived {
						wantBindings = 1
					}
					if bindings != wantBindings {
						t.Fatalf("%s: %s %s point action bindings = %d, want %d", commitPath, state.name, actionType, bindings, wantBindings)
					}
					if got := f.countDiagnostics(t, state.code); got != 1 {
						t.Fatalf("%s: %s diagnostic count = %d, want 1", commitPath, state.code, got)
					}
					if got := f.countDiagnostics(t, state.other); got != 0 {
						t.Fatalf("%s: unexpected %s diagnostic count = %d", commitPath, state.other, got)
					}
					if state.archived {
						var message string
						if err := f.db.QueryRow(`SELECT message FROM import_diagnostics WHERE batch_id=? AND code=?`, f.batch, state.code).Scan(&message); err != nil {
							t.Fatal(err)
						}
						for _, phrase := range []string{"版本绑定已保留", "恢复测点后可运行", "发布需确认"} {
							if !strings.Contains(message, phrase) {
								t.Fatalf("archived diagnostic message %q missing %q", message, phrase)
							}
						}
					}

					screenID, version := f.screenBySlug(t, "nav-screen-1")
					w := f.publish(t, screenID, version, false)
					if w.Code != 409 || !strings.Contains(w.Body.String(), "PUBLISH_WARNINGS") || !strings.Contains(w.Body.String(), state.code) || !strings.Contains(w.Body.String(), point) || !strings.Contains(w.Body.String(), "\"objectId\":\"txt\"") {
						t.Fatalf("%s: unconfirmed publish of %s %s point: %d %s", commitPath, state.name, actionType, w.Code, w.Body)
					}
					if state.archived && (strings.Contains(w.Body.String(), scada.PublishWarningActionBindingMissing) || strings.Contains(w.Body.String(), scada.PublishWarningActionBindingStale)) {
						t.Fatalf("%s: archived action binding misreported as drift: %s", commitPath, w.Body)
					}
					if published := f.publishedVersion(t, screenID); published != "" {
						t.Fatalf("%s: warning draft was published as %s without confirmation", commitPath, published)
					}
					w = f.publish(t, screenID, version, true)
					if w.Code != 200 || !strings.Contains(w.Body.String(), state.code) {
						t.Fatalf("%s: confirmed publish of %s %s point: %d %s", commitPath, state.name, actionType, w.Code, w.Body)
					}
					if state.archived && !strings.Contains(w.Body.String(), "仍未恢复") {
						t.Fatalf("%s: confirmed archived publish must state the runtime stays unavailable: %s", commitPath, w.Body)
					}
					if published := f.publishedVersion(t, screenID); published != versionID {
						t.Fatalf("%s: confirmed publish published %q, want draft %q", commitPath, published, versionID)
					}
				})
			}
		}
	}
}

// TestActionPointPublishGateHealthyArchiveRecoveryAndDisable proves the other
// side of the gate: an imported live point publishes without warnings, an
// archive/unarchive cycle blocks then clears the warning, and disabling a point
// (still resolvable at runtime) does not invent a warning.
func TestActionPointPublishGateHealthyArchiveRecoveryAndDisable(t *testing.T) {
	for _, actionType := range []string{"history", "popup"} {
		t.Run(actionType, func(t *testing.T) {
			point := fmt.Sprintf("%032x", 0x0f03)
			scene := sceneWithAction(map[string]any{"type": actionType, "trigger": "click", "pointId": point})
			f := newActionLinkFixture(t, scene, 1)
			insertActionPoint(t, f.db, point)
			if res := f.commit(t, "commit"); res.Code != 200 {
				t.Fatalf("commit: %d %s", res.Code, res.Body)
			}
			versionID := f.draftVersion(t, "nav-screen-1")
			var bindings int
			if err := f.db.QueryRow(`SELECT count(*) FROM version_bindings WHERE version_id=? AND property=? AND point_id=?`, versionID, "action:"+actionType, point).Scan(&bindings); err != nil {
				t.Fatal(err)
			}
			if bindings != 1 {
				t.Fatalf("live point action binding count = %d, want 1", bindings)
			}

			screenID, version := f.screenBySlug(t, "nav-screen-1")
			w := f.publish(t, screenID, version, false)
			if w.Code != 200 || strings.Contains(w.Body.String(), "ACTION_POINT") {
				t.Fatalf("healthy action point publish: %d %s", w.Code, w.Body)
			}

			if _, err := f.db.Exec(`UPDATE points SET archived=1 WHERE id=?`, point); err != nil {
				t.Fatal(err)
			}
			screenID, version = f.screenBySlug(t, "nav-screen-1")
			publishedBefore := f.publishedVersion(t, screenID)
			w = f.publish(t, screenID, version, false)
			if w.Code != 409 || !strings.Contains(w.Body.String(), scada.PublishWarningActionPointArchived) {
				t.Fatalf("archived action point publish: %d %s", w.Code, w.Body)
			}
			if published := f.publishedVersion(t, screenID); published != publishedBefore {
				t.Fatalf("archived warning changed published pointer to %q", published)
			}

			if _, err := f.db.Exec(`UPDATE points SET archived=0 WHERE id=?`, point); err != nil {
				t.Fatal(err)
			}
			screenID, version = f.screenBySlug(t, "nav-screen-1")
			w = f.publish(t, screenID, version, false)
			if w.Code != 200 || strings.Contains(w.Body.String(), "ACTION_POINT") {
				t.Fatalf("restored action point publish: %d %s", w.Code, w.Body)
			}

			if _, err := f.db.Exec(`UPDATE points SET enabled=0 WHERE id=?`, point); err != nil {
				t.Fatal(err)
			}
			screenID, version = f.screenBySlug(t, "nav-screen-1")
			w = f.publish(t, screenID, version, false)
			if w.Code != 200 || strings.Contains(w.Body.String(), "ACTION_POINT") {
				t.Fatalf("disabled (but live) action point publish: %d %s", w.Code, w.Body)
			}
		})
	}
}

// TestActionPointArchivedAtImportKeepsBindingThroughRestore covers the F2 repair
// path end to end: an archived point that exists at import time keeps the
// action:<type> binding (only a missing point has no row to record), version
// restore accepts the archived binding so the draft is repairable, restoring the
// point clears the publish warning without a re-import, and the imported version
// stays restorable afterwards.
func TestActionPointArchivedAtImportKeepsBindingThroughRestore(t *testing.T) {
	point := fmt.Sprintf("%032x", 0xf052)
	scene := sceneWithAction(map[string]any{"type": "history", "trigger": "click", "pointId": point})
	f := newActionLinkFixture(t, scene, 1)
	insertActionPoint(t, f.db, point)
	if _, err := f.db.Exec(`UPDATE points SET archived=1 WHERE id=?`, point); err != nil {
		t.Fatal(err)
	}
	if res := f.commit(t, "commit"); res.Code != 200 {
		t.Fatalf("commit: %d %s", res.Code, res.Body)
	}
	if got := f.countDiagnostics(t, scada.PublishWarningActionPointArchived); got != 1 {
		t.Fatalf("archived diagnostic count = %d, want 1", got)
	}
	versionID := f.draftVersion(t, "nav-screen-1")
	var bindings int
	if err := f.db.QueryRow(`SELECT count(*) FROM version_bindings WHERE version_id=? AND property='action:history' AND point_id=?`, versionID, point).Scan(&bindings); err != nil {
		t.Fatal(err)
	}
	if bindings != 1 {
		t.Fatalf("archived point at import action bindings = %d, want 1", bindings)
	}

	// Version restore must accept the archived action binding: the binding row the
	// scene references exists and the point can come back, so restoring the draft
	// is repairable instead of being rejected as a missing reference.
	screenID, version := f.screenBySlug(t, "nav-screen-1")
	restoredArchived, err := (scada.Service{DB: f.db}).RestoreDraft(context.Background(), screenID, versionID, version)
	if err != nil {
		t.Fatalf("restore of an archived action binding: %v", err)
	}
	var restoredBindings int
	if err := f.db.QueryRow(`SELECT count(*) FROM version_bindings WHERE version_id=? AND property='action:history' AND point_id=?`, restoredArchived, point).Scan(&restoredBindings); err != nil {
		t.Fatal(err)
	}
	if restoredBindings != 1 {
		t.Fatalf("restored version action bindings = %d, want 1", restoredBindings)
	}

	// Restoring the point is enough: the publish gate no longer reports the action
	// reference and the recorded binding becomes usable at runtime.
	if _, err = f.db.Exec(`UPDATE points SET archived=0 WHERE id=?`, point); err != nil {
		t.Fatal(err)
	}
	screenID, version = f.screenBySlug(t, "nav-screen-1")
	w := f.publish(t, screenID, version, false)
	if w.Code != 200 || strings.Contains(w.Body.String(), "ACTION_POINT") {
		t.Fatalf("publish after point restore: %d %s", w.Code, w.Body)
	}
	// The imported version is still restorable after the point is live again and
	// the screen was published (restore only moves the draft pointer).
	screenID, version = f.screenBySlug(t, "nav-screen-1")
	if _, err = (scada.Service{DB: f.db}).RestoreDraft(context.Background(), screenID, versionID, version); err != nil {
		t.Fatalf("restore after point restore: %v", err)
	}
}
