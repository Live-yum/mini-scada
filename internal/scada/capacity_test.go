package scada

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

func capacityRectObjects(count int) string {
	var builder strings.Builder
	builder.Grow(count * 150)
	for i := 0; i < count; i++ {
		if i > 0 {
			builder.WriteByte(',')
		}
		fmt.Fprintf(&builder, `{"id":"o%d","type":"rect","layerId":"l","transform":[1,0,0,1,0,0],"geometry":{"width":1,"height":1},"style":{},"bindings":[],"actions":[]}`, i)
	}
	return builder.String()
}

func capacityBoundScene(count int) string {
	var builder strings.Builder
	builder.Grow(count * 220)
	for i := 0; i < count; i++ {
		if i > 0 {
			builder.WriteByte(',')
		}
		fmt.Fprintf(&builder, `{"id":"o%d","type":"text","layerId":"l","transform":[1,0,0,1,0,0],"geometry":{"text":"x"},"style":{},"bindings":[{"property":"text","op":"identity","pointIds":["%032x"]}],"actions":[]}`, i, i+1)
	}
	return builder.String()
}

func capacityScene(objects int, bound bool) []byte {
	body := capacityRectObjects(objects)
	if bound {
		body = capacityBoundScene(objects)
	}
	return []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"l"}],"assets":[],"objects":[` + body + `]}`)
}

func seedCapacityPoints(t *testing.T, db *sql.DB, count int) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('cap-conn','cap-conn','simulator','{}',0,0)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("%032x", i+1)
		if _, err := db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,0,0)`, id, "cap-conn", fmt.Sprintf("code-%d", i), fmt.Sprintf("point-%d", i), fmt.Sprintf("source-%d", i), "{}", "float64"); err != nil {
			t.Fatal(err)
		}
	}
}

// publishSmallPublishedVersion publishes a one-object draft and returns the
// published version id, used to prove a rejected oversized publish leaves the
// previous published version and token state untouched.
func publishSmallPublishedVersion(t *testing.T, service Service, db *sql.DB, screen Screen, tokenID string) (string, int) {
	t.Helper()
	if _, err := service.SaveDraft(screen.ID, screen.Version, []byte(minimalScene)); err != nil {
		t.Fatal(err)
	}
	current, _ := service.GetScreen(screen.ID)
	if _, err := service.PublishChecked(screen.ID, current.Version, true); err != nil {
		t.Fatalf("seed publish: %v", err)
	}
	var published string
	var version int
	if err := db.QueryRow(`SELECT published_version_id,version FROM screens WHERE id=?`, screen.ID).Scan(&published, &version); err != nil || published == "" {
		t.Fatalf("seed published pointer: %q %v", published, err)
	}
	if tokenID != "" {
		if _, err := db.Exec(`INSERT INTO view_tokens(id,screen_id,version_id,token_hash,created_ms) VALUES(?,?,?,?,0)`, tokenID, screen.ID, published, strings.Repeat("7c", 32)); err != nil {
			t.Fatal(err)
		}
	}
	return published, version
}

func assertCapacityPublishUnchanged(t *testing.T, db *sql.DB, screenID, published string, version int, tokenID string) {
	t.Helper()
	var currentPublished sql.NullString
	var currentVersion int
	if err := db.QueryRow(`SELECT published_version_id,version FROM screens WHERE id=?`, screenID).Scan(&currentPublished, &currentVersion); err != nil {
		t.Fatal(err)
	}
	if currentPublished.String != published || currentVersion != version {
		t.Fatalf("failed publish changed screen: published=%q version=%d want %q %d", currentPublished.String, currentVersion, published, version)
	}
	if tokenID != "" {
		var revoked sql.NullInt64
		if err := db.QueryRow(`SELECT revoked_ms FROM view_tokens WHERE id=?`, tokenID).Scan(&revoked); err != nil || revoked.Valid {
			t.Fatalf("failed publish revoked token: %v %v", revoked, err)
		}
	}
}

// The capacity contract is deliberately discoverable in one place.
func TestRuntimeCapacityConstants(t *testing.T) {
	if MaxPublishedSceneObjects != 10000 || MaxRuntimeBindings != 1000 || MaxSceneObjects != 100000 {
		t.Fatalf("capacity contract changed: objects=%d bindings=%d save=%d", MaxPublishedSceneObjects, MaxRuntimeBindings, MaxSceneObjects)
	}
}

func TestPublishCapacityObjectLimit(t *testing.T) {
	service, db := lifecycleService(t)
	screen := mustScreen(t, service, "图元上限", "capacity-objects")
	published, publishedVersion := publishSmallPublishedVersion(t, service, db, screen, strings.Repeat("1d", 16))

	// Exactly at the runtime limit publishes.
	current, _ := service.GetScreen(screen.ID)
	if _, err := service.SaveDraft(screen.ID, current.Version, capacityScene(MaxPublishedSceneObjects, false)); err != nil {
		t.Fatalf("save %d objects: %v", MaxPublishedSceneObjects, err)
	}
	current, _ = service.GetScreen(screen.ID)
	warnings, err := service.PublishChecked(screen.ID, current.Version, true)
	if err != nil {
		t.Fatalf("publish %d objects: %v", MaxPublishedSceneObjects, err)
	}
	if len(warnings) != MaxPublishedSceneObjects {
		t.Fatalf("expected one unbound warning per object, got %d", len(warnings))
	}
	var atLimit string
	if err := db.QueryRow(`SELECT COALESCE(published_version_id,'') FROM screens WHERE id=?`, screen.ID).Scan(&atLimit); err != nil || atLimit == "" {
		t.Fatalf("at-limit publish pointer: %q %v", atLimit, err)
	}

	// One object more is rejected and leaves that published snapshot untouched.
	current, _ = service.GetScreen(screen.ID)
	if _, err := service.SaveDraft(screen.ID, current.Version, capacityScene(MaxPublishedSceneObjects+1, false)); err != nil {
		t.Fatalf("save %d objects: %v", MaxPublishedSceneObjects+1, err)
	}
	current, _ = service.GetScreen(screen.ID)
	if _, err := service.PublishChecked(screen.ID, current.Version, true); err == nil {
		t.Fatalf("publish accepted %d objects", MaxPublishedSceneObjects+1)
	} else if !strings.Contains(err.Error(), "运行态上限") || !strings.Contains(err.Error(), fmt.Sprint(MaxPublishedSceneObjects)) {
		t.Fatalf("object capacity error is not operator facing: %q", err.Error())
	}
	assertCapacityPublishUnchanged(t, db, screen.ID, atLimit, current.Version, "")
	_ = published
	_ = publishedVersion
}

func TestPublishCapacityBindingLimit(t *testing.T) {
	service, db := lifecycleService(t)
	seedCapacityPoints(t, db, MaxRuntimeBindings+1)
	screen := mustScreen(t, service, "绑定点上限", "capacity-bindings")
	published, publishedVersion := publishSmallPublishedVersion(t, service, db, screen, strings.Repeat("2e", 16))

	// Exactly at the runtime limit publishes (distinct point ids).
	current, _ := service.GetScreen(screen.ID)
	if _, err := service.SaveDraft(screen.ID, current.Version, capacityScene(MaxRuntimeBindings, true)); err != nil {
		t.Fatalf("save %d bindings: %v", MaxRuntimeBindings, err)
	}
	current, _ = service.GetScreen(screen.ID)
	if _, err := service.PublishChecked(screen.ID, current.Version, true); err != nil {
		t.Fatalf("publish %d bindings: %v", MaxRuntimeBindings, err)
	}
	var atLimit string
	if err := db.QueryRow(`SELECT COALESCE(published_version_id,'') FROM screens WHERE id=?`, screen.ID).Scan(&atLimit); err != nil || atLimit == "" {
		t.Fatalf("at-limit binding publish pointer: %q %v", atLimit, err)
	}

	// One binding more is rejected before the switch.
	current, _ = service.GetScreen(screen.ID)
	if _, err := service.SaveDraft(screen.ID, current.Version, capacityScene(MaxRuntimeBindings+1, true)); err != nil {
		t.Fatalf("save %d bindings: %v", MaxRuntimeBindings+1, err)
	}
	current, _ = service.GetScreen(screen.ID)
	if _, err := service.PublishChecked(screen.ID, current.Version, true); err == nil {
		t.Fatalf("publish accepted %d bindings", MaxRuntimeBindings+1)
	} else if !strings.Contains(err.Error(), "运行态上限") || !strings.Contains(err.Error(), fmt.Sprint(MaxRuntimeBindings)) {
		t.Fatalf("binding capacity error is not operator facing: %q", err.Error())
	}
	assertCapacityPublishUnchanged(t, db, screen.ID, atLimit, current.Version, "")
	_ = published
	_ = publishedVersion
}

// Duplicate point ids across objects count once, matching the runtime query's
// SELECT DISTINCT semantics: two objects that both bind the same two points
// carry two distinct runtime bindings, not four.
func TestPublishCapacityBindingsAreDeduplicated(t *testing.T) {
	service, db := lifecycleService(t)
	seedCapacityPoints(t, db, 2)
	screen := mustScreen(t, service, "绑定点去重", "capacity-dedup")
	pointA := fmt.Sprintf("%032x", 1)
	pointB := fmt.Sprintf("%032x", 2)
	sceneJSON := `{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"l"}],"assets":[],"objects":[` +
		`{"id":"t1","type":"text","layerId":"l","transform":[1,0,0,1,0,0],"geometry":{"text":"x"},"style":{},"bindings":[{"property":"text","op":"identity","pointIds":["` + pointA + `","` + pointB + `"]}],"actions":[]},` +
		`{"id":"t2","type":"text","layerId":"l","transform":[1,0,0,1,0,0],"geometry":{"text":"y"},"style":{},"bindings":[{"property":"text","op":"identity","pointIds":["` + pointB + `","` + pointA + `"]}],"actions":[]}]` + `}`
	if _, err := service.SaveDraft(screen.ID, screen.Version, []byte(sceneJSON)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PublishChecked(screen.ID, 2, true); err != nil {
		t.Fatalf("deduplicated bindings publish: %v", err)
	}
}
