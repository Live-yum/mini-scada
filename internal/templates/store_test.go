package templates

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"mini-scada/internal/storage"
)

const baseDocument = `{"schemaVersion":1,"objects":[{"type":"text","name":"读数标题","transform":[1,0,0,1,0,0],"geometry":{"width":80,"height":20,"text":"泵组\n状态"},"style":{"fill":"#24354c","fontFamily":"Microsoft YaHei","textVAlign":"middle","fontSize":16}}]}`

func TestNormalizeKeepsOnlyBoundedNativeVectorDocument(t *testing.T) {
	doc, canon, err := Normalize([]byte(baseDocument))
	if err != nil || len(doc.Objects) != 1 || !strings.Contains(string(canon), "textVAlign") {
		t.Fatalf("valid template: %s %v", canon, err)
	}
	for name, body := range map[string]string{
		"unexpected behavior":       strings.Replace(baseDocument, `"style":{`, `"bindings":[],"style":{`, 1),
		"point reference":           strings.Replace(baseDocument, `"style":{`, `"pointId":"test-point","style":{`, 1),
		"assets":                    strings.Replace(baseDocument, `"objects":`, `"assets":[],"objects":`, 1),
		"unknown style":             strings.Replace(baseDocument, `"fill":"#24354c"`, `"fill":"incompatible"`, 1),
		"zip-like unbounded values": strings.Replace(baseDocument, `1,0,0,1,0,0`, `1,0,0,1,100001,0`, 1),
		"singular":                  strings.Replace(baseDocument, `1,0,0,1,0,0`, `0,0,0,0,0,0`, 1),
		"future version":            strings.Replace(baseDocument, `"schemaVersion":1`, `"schemaVersion":2`, 1),
		"nonvector":                 strings.Replace(baseDocument, `"type":"text"`, `"type":"image"`, 1),
		"double JSON":               baseDocument + baseDocument,
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := Normalize([]byte(body)); !errors.Is(err, ErrInput) {
				t.Errorf("expected validation, got %v", err)
			}
		})
	}
	objects := make([]json.RawMessage, MaxObjects+1)
	for i := range objects {
		objects[i] = json.RawMessage(`{"type":"rect","transform":[1,0,0,1,0,0],"geometry":{"width":1,"height":1},"style":{}}`)
	}
	if MaxObjects != 50 {
		t.Fatalf("V1 template capacity unexpectedly changed to %d", MaxObjects)
	}
	exact, err := json.Marshal(map[string]any{"schemaVersion": 1, "objects": objects[:50]})
	if err != nil {
		t.Fatal(err)
	}
	accepted, canonical, err := Normalize(exact)
	if err != nil || len(accepted.Objects) != 50 {
		t.Fatalf("exactly 50: %v", err)
	}
	again, _, err := Normalize(canonical)
	if err != nil || len(again.Objects) != 50 {
		t.Fatalf("round-trip 50: %v", err)
	}
	raw, _ := json.Marshal(map[string]any{"schemaVersion": 1, "objects": objects})
	if _, _, err = Normalize(raw); !errors.Is(err, ErrInput) {
		t.Fatalf("scene cap: %v", err)
	}
}

func TestPersistentTemplatesRetryPageArchiveAndRestore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := Store{DB: db}
	first, err := store.Create(ctx, "  泵组标题 ", []byte(baseDocument))
	if err != nil || first.Name != "泵组标题" || first.Version != "1" || first.ObjectCount != 1 {
		t.Fatalf("create: %+v %v", first, err)
	}
	retry, err := store.Create(ctx, "泵组标题", []byte(" \n "+baseDocument))
	if err != nil || retry.ID != first.ID {
		t.Fatalf("duplicate: %+v %v", retry, err)
	}
	if _, err := store.Create(ctx, "另一标题", []byte(baseDocument)); err != nil {
		t.Fatal(err)
	}
	p1, err := store.List(ctx, false, "", 1)
	if err != nil || len(p1.Items) != 1 || p1.NextAfterID != p1.Items[0].ID {
		t.Fatalf("page: %+v %v", p1, err)
	}
	p2, err := store.List(ctx, false, p1.NextAfterID, 1)
	if err != nil || len(p2.Items) != 1 || p2.Items[0].ID == p1.Items[0].ID || p2.NextAfterID != "" {
		t.Fatalf("second page: %+v %v", p2, err)
	}
	done, err := store.SetArchived(ctx, first.ID, 1, true)
	if err != nil || !done.Archived || done.Version != "2" {
		t.Fatalf("archive: %+v %v", done, err)
	}
	if _, err := store.SetArchived(ctx, first.ID, 1, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("obsolete version: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	store.DB = next
	saved, err := store.Get(ctx, first.ID)
	if err != nil || !saved.Archived || saved.Version != "2" || string(saved.Document) != string(first.Document) {
		t.Fatalf("restart: %+v %v", saved, err)
	}
	archived, err := store.List(ctx, true, "", 30)
	if err != nil || len(archived.Items) != 1 || archived.Items[0].ID != first.ID {
		t.Fatalf("archived bucket: %+v %v", archived, err)
	}
	restored, err := store.SetArchived(ctx, first.ID, 2, false)
	if err != nil || restored.Archived || restored.Version != "3" {
		t.Fatalf("restore: %+v %v", restored, err)
	}
}
