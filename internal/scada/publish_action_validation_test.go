package scada

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// insertGatedPoint creates one point row for the publish-gate tests. archived
// mirrors the DB column (0/1); enabled stays at its schema default.
func insertGatedPoint(t *testing.T, db *sql.DB, id string, archived int) {
	t.Helper()
	connection := strings.Repeat("c", 32)
	if _, err := db.Exec(`INSERT OR IGNORE INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?,'simulator','{}',0,0)`, connection, "发布门禁连接"); err != nil {
		t.Fatalf("connection: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,archived,created_ms,updated_ms) VALUES(?,?,?,?,?,'{}','float32',?,0,0)`, id, connection, "code-"+id[24:], "发布测点", "src-"+id[24:], archived); err != nil {
		t.Fatalf("point: %v", err)
	}
}

// insertPublishDraft stores a draft version directly, like an imported batch
// does, and optionally seeds the version_bindings the runtime would resolve.
func insertPublishDraft(t *testing.T, service Service, screenID, versionID string, scene []byte, bindings [][3]string) {
	t.Helper()
	if _, err := service.DB.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES(?,?,1,?,?,0,'gate-test')`, versionID, screenID, string(scene), strings.Repeat("0", 64)); err != nil {
		t.Fatalf("version: %v", err)
	}
	for _, binding := range bindings {
		if _, err := service.DB.Exec(`INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES(?,?,?,?)`, versionID, binding[0], binding[1], binding[2]); err != nil {
			t.Fatalf("binding: %v", err)
		}
	}
	if _, err := service.DB.Exec(`UPDATE screens SET draft_version_id=? WHERE id=?`, versionID, screenID); err != nil {
		t.Fatalf("attach draft: %v", err)
	}
}

func actionScene(t *testing.T, actionType, pointID string) []byte {
	t.Helper()
	objects := `[{"id":"obj-1","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":10,"height":10},"style":{},"bindings":[],"actions":[{"type":"` + actionType + `","trigger":"click","pointId":"` + pointID + `"}]}]`
	return sceneJSON(t, objects, "")
}

// TestPublishWarnsMissingOrArchivedActionPoint is the publish-side contract for
// F-03/F2: history/popup actions whose point is missing or archived are never
// silently publishable. The archived case seeds the action:<type> binding the
// importer and editor keep for an archived point, so the only action warning is
// ACTION_POINT_ARCHIVED - the correct binding must not be misreported as stale
// or missing. Without confirmWarnings the draft is not published and the response
// carries code/objectId/pointId; confirming publishes, echoes the warning and its
// message states the runtime stays unavailable until the point is restored.
func TestPublishWarnsMissingOrArchivedActionPoint(t *testing.T) {
	service, router := publishTestService(t)
	cases := []struct {
		name     string
		code     string
		archived bool
	}{
		{"missing", PublishWarningActionPointMissing, false},
		{"archived", PublishWarningActionPointArchived, true},
	}
	index := 0
	for _, actionType := range []string{"history", "popup"} {
		for _, tc := range cases {
			index++
			t.Run(actionType+"/"+tc.name, func(t *testing.T) {
				point := fmt.Sprintf("%032x", 0xb000+index)
				var bindings [][3]string
				if tc.archived {
					insertGatedPoint(t, service.DB, point, 1)
					bindings = [][3]string{{"obj-1", "action:" + actionType, point}}
				}
				screen, err := service.Create("动作门禁"+actionType+tc.name, fmt.Sprintf("action-gate-%s-%s", actionType, tc.name), "editable")
				if err != nil {
					t.Fatal(err)
				}
				versionID := fmt.Sprintf("%032x", 0xe000+index)
				insertPublishDraft(t, service, screen.ID, versionID, actionScene(t, actionType, point), bindings)

				w := publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": 1})
				if w.Code != 409 || !strings.Contains(w.Body.String(), "PUBLISH_WARNINGS") || !strings.Contains(w.Body.String(), tc.code) || !strings.Contains(w.Body.String(), point) || !strings.Contains(w.Body.String(), `"objectId":"obj-1"`) {
					t.Fatalf("unconfirmed publish: %d %s", w.Code, w.Body)
				}
				if tc.archived {
					body := w.Body.String()
					if strings.Contains(body, PublishWarningActionBindingStale) || strings.Contains(body, PublishWarningActionBindingMissing) {
						t.Fatalf("archived action binding misreported as drift: %s", body)
					}
				}
				if publishedOf(t, service.DB, screen.ID) != "" {
					t.Fatal("action-point warning draft was published without confirmation")
				}
				w = publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": 1, "confirmWarnings": true})
				if w.Code != 200 || !strings.Contains(w.Body.String(), tc.code) {
					t.Fatalf("confirmed publish: %d %s", w.Code, w.Body)
				}
				if tc.archived {
					body := w.Body.String()
					if !strings.Contains(body, "仍未恢复") || !strings.Contains(body, "版本绑定已保留") {
						t.Fatalf("confirmed archived publish must state runtime stays unavailable and the binding is kept: %s", body)
					}
				}
				if publishedOf(t, service.DB, screen.ID) != versionID {
					t.Fatal("confirmed publish did not publish the checked draft")
				}
			})
		}
	}
}

// TestPublishWarnsVersionBindingDrift checks the version_bindings side of the
// contract: a binding that points at an archived point, a binding the scene no
// longer declares, and a scene action without any binding are all visible to
// the publish gate instead of producing a runtime-only failure.
func TestPublishWarnsVersionBindingDrift(t *testing.T) {
	service, router := publishTestService(t)
	live := fmt.Sprintf("%032x", 0xd001)
	archived := fmt.Sprintf("%032x", 0xd002)
	insertGatedPoint(t, service.DB, live, 0)
	insertGatedPoint(t, service.DB, archived, 1)

	screen, err := service.Create("绑定漂移画面", "binding-drift", "editable")
	if err != nil {
		t.Fatal(err)
	}
	insertPublishDraft(t, service, screen.ID, strings.Repeat("e", 31)+"1", actionScene(t, "history", live), [][3]string{
		{"obj-1", "action:history", archived},
	})
	w := publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": 1})
	body := w.Body.String()
	if w.Code != 409 || !strings.Contains(body, PublishWarningActionPointArchived) || !strings.Contains(body, PublishWarningActionBindingStale) || !strings.Contains(body, PublishWarningActionBindingMissing) {
		t.Fatalf("drifted binding publish: %d %s", w.Code, body)
	}
	if !strings.Contains(body, archived) || !strings.Contains(body, live) {
		t.Fatalf("drifted binding publish lost point identity: %s", body)
	}
	if publishedOf(t, service.DB, screen.ID) != "" {
		t.Fatal("drifted binding draft was published without confirmation")
	}
	w = publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": 1, "confirmWarnings": true})
	if w.Code != 200 || !strings.Contains(w.Body.String(), PublishWarningActionPointArchived) {
		t.Fatalf("confirmed drifted binding publish: %d %s", w.Code, w.Body)
	}
}

// TestPublishCheckedArchivedActionBindingIsSingleConfirmableWarning pins the
// service contract for the F2 archived case: the scene action and its
// action:<type> binding produce exactly one ACTION_POINT_ARCHIVED finding - not a
// duplicated warning and not a misleading BINDING_STALE/BINDING_MISSING - because
// the binding is already the row import/editor keep. confirmWarnings=false returns
// ErrPublishWarnings and publishes nothing; the message explains that confirming
// still leaves the runtime unavailable until the operator restores the point.
func TestPublishCheckedArchivedActionBindingIsSingleConfirmableWarning(t *testing.T) {
	service, _ := publishTestService(t)
	point := fmt.Sprintf("%032x", 0xad01)
	insertGatedPoint(t, service.DB, point, 1)
	screen, err := service.Create("归档绑定服务层画面", "archived-binding-service", "editable")
	if err != nil {
		t.Fatal(err)
	}
	versionID := strings.Repeat("e", 31) + "3"
	insertPublishDraft(t, service, screen.ID, versionID, actionScene(t, "history", point), [][3]string{{"obj-1", "action:history", point}})
	warnings, err := service.PublishChecked(screen.ID, 1, false)
	if !errors.Is(err, ErrPublishWarnings) || len(warnings) != 1 {
		t.Fatalf("PublishChecked warnings=%+v err=%v", warnings, err)
	}
	w := warnings[0]
	if w.Code != PublishWarningActionPointArchived || w.ObjectID != "obj-1" || w.PointID != point || !strings.Contains(w.Message, "版本绑定已保留") || !strings.Contains(w.Message, "仍未恢复") {
		t.Fatalf("unexpected warning: %+v", w)
	}
	if publishedOf(t, service.DB, screen.ID) != "" {
		t.Fatal("archived action binding draft was published without confirmation")
	}
	confirmed, err := service.PublishChecked(screen.ID, 1, true)
	if err != nil || len(confirmed) != 1 || confirmed[0].Code != PublishWarningActionPointArchived {
		t.Fatalf("confirmed PublishChecked warnings=%+v err=%v", confirmed, err)
	}
	if publishedOf(t, service.DB, screen.ID) != versionID {
		t.Fatal("confirmed publish did not publish the checked draft")
	}
}

// TestPublishHealthyActionBindingHasNoWarning is the positive control: an
// action drafted through the editor path (SaveDraft writes action:<type>
// bindings) publishes without confirmation, so the new gate does not block
// normal screens.
func TestPublishHealthyActionBindingHasNoWarning(t *testing.T) {
	service, router := publishTestService(t)
	index := 0
	for _, actionType := range []string{"history", "popup"} {
		index++
		t.Run(actionType, func(t *testing.T) {
			point := fmt.Sprintf("%032x", 0xca00+index)
			insertGatedPoint(t, service.DB, point, 0)
			screen, err := service.Create("正常动作画面"+actionType, fmt.Sprintf("healthy-action-%s", actionType), "editable")
			if err != nil {
				t.Fatal(err)
			}
			draft, err := service.SaveDraft(screen.ID, 1, actionScene(t, actionType, point))
			if err != nil {
				t.Fatal(err)
			}
			w := publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": 2})
			if w.Code != 200 || strings.Contains(w.Body.String(), "ACTION_POINT") {
				t.Fatalf("healthy action publish: %d %s", w.Code, w.Body)
			}
			if publishedOf(t, service.DB, screen.ID) != draft {
				t.Fatal("healthy action draft was not published")
			}
		})
	}
}

// TestRestoreAcceptsArchivedActionBinding pins the F2 restore contract: a
// historical version with an action:<type> binding to an archived point can be
// restored as a draft. The binding is the same row the importer records for an
// archived point and the editor keeps, so restore must not reject a version the
// operator can repair by restoring the point. The binding row is still required:
// deleting it makes restore fail, which is the asymmetry F2 fixed on import.
func TestRestoreAcceptsArchivedActionBinding(t *testing.T) {
	service, _ := publishTestService(t)
	point := fmt.Sprintf("%032x", 0xac01)
	insertGatedPoint(t, service.DB, point, 0)
	screen, err := service.Create("历史动作画面", "restore-action", "editable")
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.SaveDraft(screen.ID, 1, actionScene(t, "history", point))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.DB.Exec(`UPDATE points SET archived=1 WHERE id=?`, point); err != nil {
		t.Fatal(err)
	}
	restored, err := service.RestoreDraft(context.Background(), screen.ID, first, 2)
	if err != nil {
		t.Fatalf("restore rejected an archived action binding it can repair: %v", err)
	}
	var copied int
	if err = service.DB.QueryRow(`SELECT count(*) FROM version_bindings WHERE version_id=? AND property = 'action:history' AND point_id=?`, restored, point).Scan(&copied); err != nil {
		t.Fatal(err)
	}
	if copied != 1 {
		t.Fatalf("restored version action bindings = %d, want 1", copied)
	}
	if _, err = service.DB.Exec(`UPDATE points SET archived=0 WHERE id=?`, point); err != nil {
		t.Fatal(err)
	}
	if _, err = service.RestoreDraft(context.Background(), screen.ID, first, 3); err != nil {
		t.Fatalf("restore rejected a live action point: %v", err)
	}
	if _, err = service.DB.Exec(`DELETE FROM version_bindings WHERE version_id=?`, first); err != nil {
		t.Fatal(err)
	}
	if _, err = service.RestoreDraft(context.Background(), screen.ID, first, 4); err == nil {
		t.Fatal("restore accepted a version whose action binding is missing")
	}
}

// TestPublishCheckedReturnsErrPublishWarningsForActionPoint pins the service
// contract (not just the HTTP mapping): PublishChecked returns ErrPublishWarnings
// and structured findings, and publishes nothing, when an action point is
// missing and confirmWarnings is false.
func TestPublishCheckedReturnsErrPublishWarningsForActionPoint(t *testing.T) {
	service, _ := publishTestService(t)
	point := fmt.Sprintf("%032x", 0xab01)
	screen, err := service.Create("服务层门禁画面", "service-gate", "editable")
	if err != nil {
		t.Fatal(err)
	}
	insertPublishDraft(t, service, screen.ID, strings.Repeat("e", 31)+"2", actionScene(t, "popup", point), nil)
	warnings, err := service.PublishChecked(screen.ID, 1, false)
	if !errors.Is(err, ErrPublishWarnings) || len(warnings) != 1 {
		t.Fatalf("PublishChecked warnings=%+v err=%v", warnings, err)
	}
	if warnings[0].Code != PublishWarningActionPointMissing || warnings[0].ObjectID != "obj-1" || warnings[0].PointID != point || warnings[0].Message == "" {
		t.Fatalf("unexpected warning: %+v", warnings[0])
	}
	if publishedOf(t, service.DB, screen.ID) != "" {
		t.Fatal("warning draft was published without confirmation")
	}
}
