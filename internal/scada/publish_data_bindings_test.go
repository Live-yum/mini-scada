package scada

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

func publishDataScene(t *testing.T, pointID string) []byte {
	t.Helper()
	return sceneJSON(t, `[{"id":"tag","type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"text":"PV"},"style":{},"bindings":[{"property":"text","op":"identity","pointIds":["`+pointID+`"]}]}]`, "")
}

func TestPublishRejectsDataBindingDriftEvenWithConfirmation(t *testing.T) {
	const live = "11111111111111111111111111111111"
	const extra = "22222222222222222222222222222222"
	const missing = "33333333333333333333333333333333"
	for _, tc := range []struct {
		name       string
		point      string
		extraIndex bool
		want       string
	}{
		{"missing-index", live, false, "缺少测点"},
		{"stale-index", live, true, "草稿未声明"},
		{"missing-point", missing, false, "不存在的测点"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, router := publishTestService(t)
			insertGatedPoint(t, service.DB, live, 0)
			insertGatedPoint(t, service.DB, extra, 0)
			screen, err := service.Create("数据引用门禁", "data-binding-gate", "editable")
			if err != nil {
				t.Fatal(err)
			}
			original, err := service.SaveDraft(screen.ID, screen.Version, sceneJSON(t, "", ""))
			if err != nil {
				t.Fatal(err)
			}
			if err = service.Publish(screen.ID, screen.Version+1); err != nil {
				t.Fatal(err)
			}
			if _, err = service.DB.Exec(`INSERT INTO view_tokens(id,screen_id,version_id,token_hash,created_ms) VALUES('prev-token',?,?,'prev-hash',0)`, screen.ID, original); err != nil {
				t.Fatal(err)
			}

			const badVersion = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			if _, err = service.DB.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms) VALUES(?,?,2,?,?,0)`, badVersion, screen.ID, string(publishDataScene(t, tc.point)), strings.Repeat("0", 64)); err != nil {
				t.Fatal(err)
			}
			if tc.extraIndex {
				for _, point := range []string{live, extra} {
					if _, err = service.DB.Exec(`INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES(?,'tag','text',?)`, badVersion, point); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err = service.DB.Exec(`UPDATE screens SET draft_version_id=?,version=version+1 WHERE id=?`, badVersion, screen.ID); err != nil {
				t.Fatal(err)
			}
			wantVersion := screen.Version + 3
			// Fatal data integrity errors are not bypassed by warning confirmation.
			w := publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": wantVersion, "confirmWarnings": true})
			body := w.Body.String()
			if w.Code != 400 || !strings.Contains(body, tc.want) || !strings.Contains(body, "tag") {
				t.Fatalf("fatal response: %d %s", w.Code, body)
			}
			var revoked sql.NullInt64
			if err = service.DB.QueryRow(`SELECT revoked_ms FROM view_tokens WHERE id='prev-token'`).Scan(&revoked); err != nil || revoked.Valid {
				t.Fatalf("active view token changed after rejection: %v %v", revoked, err)
			}
			current, err := service.GetScreen(screen.ID)
			if err != nil || current.PublishedVersionID != original || current.DraftVersionID != badVersion || current.Version != wantVersion {
				t.Fatalf("state changed after rejected publish: %+v %v", current, err)
			}
		})
	}
}

func TestPublishReportsArchivedDataBindingAsConfirmable(t *testing.T) {
	const point = "11111111111111111111111111111111"
	service, router := publishTestService(t)
	insertGatedPoint(t, service.DB, point, 0)
	screen, err := service.Create("待恢复数据引用", "archived-data-binding", "editable")
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDraft(screen.ID, screen.Version, publishDataScene(t, point))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.DB.Exec(`UPDATE points SET archived=1 WHERE id=?`, point); err != nil {
		t.Fatal(err)
	}
	w := publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": screen.Version + 1})
	body := w.Body.String()
	if w.Code != 409 || !strings.Contains(body, PublishWarningBindingPointArchived) || !strings.Contains(body, point) ||
		!strings.Contains(body, `"objectId":"tag"`) || publishedOf(t, service.DB, screen.ID) != "" {
		t.Fatalf("unconfirmed warning: %d %s", w.Code, body)
	}
	w = publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": screen.Version + 1, "confirmWarnings": true})
	if w.Code != 200 || !strings.Contains(w.Body.String(), PublishWarningBindingPointArchived) || publishedOf(t, service.DB, screen.ID) != draft {
		t.Fatalf("confirmed warning: %d %s", w.Code, w.Body)
	}
}

func TestPublishCASRequiresPreflightDraftIdentity(t *testing.T) {
	service, _ := publishTestService(t)
	screen, err := service.Create("固定预检版本", "pinned-publish", "editable")
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.SaveDraft(screen.ID, screen.Version, sceneJSON(t, "", ""))
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.SaveDraft(screen.ID, screen.Version+1, sceneJSON(t, "", ""))
	if err != nil {
		t.Fatal(err)
	}
	// Even with the now-current optimistic version, it is unsafe to commit a
	// different draft than the exact one preflight checked.
	if err := service.publish(screen.ID, screen.Version+2, first); !errors.Is(err, ErrConflict) || publishedOf(t, service.DB, screen.ID) != "" {
		t.Fatalf("publish accepted unchecked draft: %v", err)
	}
	if err := service.Publish(screen.ID, screen.Version+2); err != nil || publishedOf(t, service.DB, screen.ID) != second {
		t.Fatalf("checked current draft failed: %v", err)
	}
}

func TestPublishPointTypeMismatchIsLocatedAndRequiresConfirmation(t *testing.T) {
	const point = "11111111111111111111111111111111"
	service, router := publishTestService(t)
	insertGatedPoint(t, service.DB, point, 0)
	if _, err := service.DB.Exec("UPDATE points SET type='float64' WHERE id=?", point); err != nil {
		t.Fatal(err)
	}
	screen, err := service.Create("绑定类型检查", "binding-types", "editable")
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDraft(screen.ID, screen.Version, sceneJSON(t, `[{"id":"pipe-switch","type":"polyline","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"points":[[0,0],[10,10]]},"style":{},"bindings":[{"property":"flow","op":"bool","pointIds":["`+point+`"]}]}]`, ""))
	if err != nil {
		t.Fatal(err)
	}
	request := map[string]any{"expectedVersion": screen.Version + 1}
	w := publishHTTP(t, router, screen.ID, request)
	if w.Code != 409 || !strings.Contains(w.Body.String(), PublishWarningBindingPointType) || !strings.Contains(w.Body.String(), `"objectId":"pipe-switch"`) || !strings.Contains(w.Body.String(), `"pointId":"`+point+`"`) || publishedOf(t, service.DB, screen.ID) != "" {
		t.Fatalf("missing located validation: %d %s", w.Code, w.Body)
	}
	request["confirmWarnings"] = true
	w = publishHTTP(t, router, screen.ID, request)
	if w.Code != 200 || publishedOf(t, service.DB, screen.ID) != draft {
		t.Fatalf("explicit compatible publication: %d %s", w.Code, w.Body)
	}
	if _, err := service.DB.Exec("UPDATE points SET type='bool' WHERE id=?", point); err != nil {
		t.Fatal(err)
	}
	warnings, err := service.dataBindingPublishWarnings(context.Background(), draft, &Scene{Objects: []Object{{ID: "pipe-switch", Bindings: []Binding{{Property: "flow", Op: "bool", PointIDs: []string{point}}}}}})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("compatible binding warned: %v %v", warnings, err)
	}
}

func TestPublishPointKindMatchesSupportedRuntimeInputs(t *testing.T) {
	for _, tc := range []struct {
		property, op, typ string
		want              bool
	}{
		{"text", "formatNumber", "float32", true},
		{"text", "formatNumber", "int64", false},
		{"rotation", "mapRange", "int32", true},
		{"opacity", "mapRange", "string", false},
		{"stroke", "enumColor", "bool", true},
		{"fill", "rangeColor", "bool", false},
		{"visible", "bool", "float64", false},
		{"visible", "compare", "float64", true}, // Older operation: no new claim.
	} {
		got := supportsPublishKind(tc.typ, publishPointKind(Binding{Property: tc.property, Op: tc.op}))
		if got != tc.want {
			t.Errorf("%s/%s with %s = %t", tc.property, tc.op, tc.typ, got)
		}
	}
}
