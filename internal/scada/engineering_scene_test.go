package scada

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

// Reuse the shared import fixture, including fields outside the Go model.
// Every group contributes an indicator, a pipe, a value and a label.
func engineeringScene(t *testing.T, count int, hash string) []byte {
	t.Helper()
	var doc map[string]any
	for _, sample := range sceneContractCases(t) {
		if sample.Name == "import-metadata" {
			if err := json.Unmarshal(sample.Scene, &doc); err != nil {
				t.Fatal(err)
			}
		}
	}
	if doc == nil || count < 100 || count%10 != 0 {
		t.Fatal("fixture not found or unsupported size")
	}
	original := doc["objects"].([]any)[0]
	doc["canvas"] = map[string]any{"width": 6000, "height": 4500, "background": "#101820", "overflow": "auto"}
	doc["layers"] = append(doc["layers"].([]any), map[string]any{"id": "instruments", "name": "仪表", "visible": true, "locked": false})
	doc["assets"] = []any{map[string]string{"kind": "image", "hash": hash, "mime": "image/png"}}
	objects := make([]any, 0, count)
	for i := 0; i < count; i++ {
		group, slot := i/10, i%10
		row := map[string]any{"id": fmt.Sprintf("item-%d", i), "type": "rect", "layerId": "instruments", "z": i, "transform": []int{1, 0, 0, 1, 12 * slot, 20}, "geometry": map[string]int{"width": 9, "height": 20}, "style": map[string]any{"fill": "#357aab"}, "bindings": []any{}, "actions": []any{}}
		if slot != 0 {
			row["parentId"] = fmt.Sprintf("item-%d", group*10)
		}
		switch slot {
		case 0:
			row["type"] = "group"
			row["transform"] = []int{1, 0, 0, 1, 20 + (group%25)*225, 20 + (group/25)*205}
			row["geometry"] = map[string]int{"width": 210, "height": 170}
		case 1:
			row["type"] = "text"
			row["geometry"] = map[string]any{"width": 110, "height": 25, "text": "压力"}
			row["style"] = map[string]any{"fill": "#ffffff", "fontFamily": "SimSun", "fontSize": 16}
			row["bindings"] = []any{map[string]any{"op": "identity", "property": "text", "pointIds": []string{fmt.Sprintf("%032x", group+1)}}}
		case 2:
			row["type"] = "polyline"
			row["geometry"] = map[string]any{"points": [][]int{{0, 70}, {120, 70}, {120, 120}}}
			row["style"] = map[string]any{"stroke": "#94d8f7", "strokeWidth": 3}
		case 3:
			row["type"] = "ellipse"
			row["transform"] = []int{1, 0, 0, 1, 130, 0}
			row["geometry"] = map[string]int{"width": 60, "height": 60}
		case 4:
			row["type"] = "image"
			row["geometry"] = map[string]any{"width": 10, "height": 10, "assetHash": hash}
		case 9:
			if i == 9 {
				objects = append(objects, original)
				continue
			}
			row["type"] = "text"
			row["geometry"] = map[string]any{"text": fmt.Sprintf("泵组 %d", group), "width": 80, "height": 20}
		}
		objects = append(objects, row)
	}
	doc["objects"] = objects
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestEngineeringSceneRoundTrip(t *testing.T) {
	s, db := lifecycleService(t)
	_, meta := storeEngineeringImage(t, s.AssetRoot)
	seedCapacityPoints(t, db, 500)
	for _, n := range []int{100, 1000, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			raw := engineeringScene(t, n, meta.Hash)
			if !bytes.Equal(raw, engineeringScene(t, n, meta.Hash)) {
				t.Fatal("unstable fixture")
			}
			slug := fmt.Sprintf("engineering-%d", n)
			sc, err := s.Create("仪表 "+fmt.Sprint(n), slug, "hybrid")
			if err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			id, err := s.SaveDraft(sc.ID, sc.Version, raw)
			if err != nil {
				t.Fatal(err)
			}
			saved := time.Since(started)
			actual, rev, v, err := s.DraftVersion(sc.ID)
			if err != nil || rev != id || v != sc.Version+1 || !bytes.Equal(raw, actual) {
				t.Fatalf("draft round trip: %v", err)
			}
			var bound int
			if err = db.QueryRow("SELECT count(DISTINCT point_id) FROM version_bindings WHERE version_id=?", id).Scan(&bound); err != nil || bound != n/10 {
				t.Fatalf("bound=%d: %v", bound, err)
			}
			if _, err = s.SaveDraft(sc.ID, sc.Version, raw); err == nil {
				t.Fatal("stale tab replaced draft")
			}
			warnings, err := s.PublishChecked(sc.ID, v, false)
			if !errors.Is(err, ErrPublishWarnings) || len(warnings) == 0 {
				t.Fatalf("expected confirmation for static decorations, got %v", err)
			}
			for _, warning := range warnings {
				if warning.Code != "UNBOUND_OBJECT" {
					t.Fatalf("unexpected warning: %+v", warning)
				}
			}
			if _, err = s.PublishChecked(sc.ID, v, true); err != nil {
				t.Fatal(err)
			}
			pub, published, err := s.PublishedVersion(slug)
			if err != nil || published != id || !bytes.Equal(raw, pub) {
				t.Fatalf("publication: %v", err)
			}
			t.Logf("seed=v1-layout-1 objects=%d points=%d bytes=%d sha256=%x png=%s save=%s", n, bound, len(raw), sha256.Sum256(raw), meta.Hash, saved)
		})
	}
}

func TestEngineeringSceneRejectionKeepsPointers(t *testing.T) {
	s, db := lifecycleService(t)
	_, meta := storeEngineeringImage(t, s.AssetRoot)
	seedCapacityPoints(t, db, 10)
	sc, err := s.Create("故障对照", "engineering-rejections", "hybrid")
	if err != nil {
		t.Fatal(err)
	}
	raw := engineeringScene(t, 100, meta.Hash)
	id, err := s.SaveDraft(sc.ID, sc.Version, raw)
	if err != nil {
		t.Fatal(err)
	}
	v := sc.Version + 1
	for _, bad := range []struct{ name, from, to string }{
		{"version", `"schemaVersion":1`, `"schemaVersion":2`},
		{"parent", `"parentId":"item-0"`, `"parentId":"missing"`},
		{"missing-image", meta.Hash, fmt.Sprintf("%064x", 2)},
	} {
		broken := bytes.ReplaceAll(raw, []byte(bad.from), []byte(bad.to))
		if bytes.Equal(broken, raw) {
			t.Fatalf("failed to inject %s", bad.name)
		}
		if _, err := s.SaveDraft(sc.ID, v, broken); err == nil {
			t.Fatalf("accepted %s", bad.name)
		}
		saved, rev, version, err := s.DraftVersion(sc.ID)
		if err != nil || rev != id || v != version || !bytes.Equal(raw, saved) {
			t.Fatalf("%s changed the draft: %v", bad.name, err)
		}
	}
	if _, err = db.Exec("UPDATE points SET archived=1 WHERE id=?", fmt.Sprintf("%032x", 1)); err != nil {
		t.Fatal(err)
	}
	warnings, err := s.PublishChecked(sc.ID, v, false)
	archived := 0
	for _, warning := range warnings {
		switch warning.Code {
		case PublishWarningBindingPointArchived:
			if warning.PointID != fmt.Sprintf("%032x", 1) || warning.ObjectID != "item-1" {
				t.Fatalf("archived binding: %+v", warning)
			}
			archived++
		case "UNBOUND_OBJECT":
		default:
			t.Fatalf("unexpected warning: %+v", warning)
		}
	}
	if !errors.Is(err, ErrPublishWarnings) || archived != 1 || publishedOf(t, db, sc.ID) != "" {
		t.Fatalf("archived point must require confirmation: %v count=%d", err, archived)
	}
}
