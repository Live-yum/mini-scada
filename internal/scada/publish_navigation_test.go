package scada

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

type countedNavigationReads struct {
	*sql.DB
	batches []int
}

func (q *countedNavigationReads) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	q.batches = append(q.batches, len(args))
	return q.DB.QueryContext(ctx, query, args...)
}

func insertNavigationScreens(t testing.TB, db *sql.DB, count int) []string {
	t.Helper()
	ids := make([]string, count)
	for i := range ids {
		ids[i] = fmt.Sprintf("%032x", i+1)
		name := fmt.Sprintf("nav-%03d", i)
		if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES(?,?,?,?,'editable',0,0)`, ids[i], name, name, name); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

func TestPublishNavigationPreflightDeduplicatesAndKeepsDraftOrder(t *testing.T) {
	service, _ := publishTestService(t)
	targets := insertNavigationScreens(t, service.DB, 259)
	if _, err := service.SaveDraft(targets[0], 1, sceneJSON(t, "", "")); err != nil {
		t.Fatal(err)
	}
	if err := service.Publish(targets[0], 2); err != nil {
		t.Fatal(err)
	}
	scene := &Scene{Objects: make([]Object, 4050)}
	for i := range scene.Objects {
		scene.Objects[i] = Object{ID: fmt.Sprintf("nav-%04d", i), Actions: []Action{{Type: "navigate", TargetScreenID: targets[i%len(targets)]}}}
	}
	ctx := context.Background()
	q := &countedNavigationReads{DB: service.DB}
	warnings, err := navigationPublishWarnings(ctx, q, scene)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(q.batches) != "[128 128 3]" {
		t.Fatalf("want three bounded queries, got batch sizes %v", q.batches)
	}
	k := 0
	for i, obj := range scene.Objects {
		if i%len(targets) == 0 {
			continue
		}
		if k >= len(warnings) || warnings[k].ObjectID != obj.ID || warnings[k].Code != "UNPUBLISHED_NAVIGATE_TARGET" {
			t.Fatalf("lost original warning order or identity at object %s, warning index %d", obj.ID, k)
		}
		k++
	}
	if k != len(warnings) {
		t.Fatalf("expected %d findings, got %d", k, len(warnings))
	}
	// A missing target must reject publication even when other findings are
	// merely warnings, naming the first affected object in the draft.
	missing := strings.Repeat("f", 32)
	scene.Objects[1].Actions[0].TargetScreenID = missing
	scene.Objects[99].Actions[0].TargetScreenID = missing
	warnings, err = navigationPublishWarnings(ctx, q, scene)
	if warnings != nil || err == nil || !strings.Contains(err.Error(), "nav-0001") || !strings.Contains(err.Error(), missing) {
		t.Fatalf("missing target must be fatal, got warnings=%d err=%v", len(warnings), err)
	}
	q.batches = nil
	warnings, err = navigationPublishWarnings(ctx, q, &Scene{Objects: []Object{{Actions: []Action{{Type: "history"}}}}})
	if err != nil || warnings == nil || len(warnings) != 0 || len(q.batches) != 0 {
		t.Fatalf("unrelated actions should produce empty diagnostics without SQL, got %+v %v %v", warnings, err, q.batches)
	}
}

func BenchmarkPublishNavigationPreflightFiveThousandLinks(b *testing.B) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`CREATE TABLE screens(id TEXT PRIMARY KEY, name TEXT, name_norm TEXT, slug TEXT, mode TEXT, created_ms INTEGER, updated_ms INTEGER, published_version_id TEXT)`); err != nil {
		b.Fatal(err)
	}
	ids := insertNavigationScreens(b, db, 12)
	scene := &Scene{Objects: make([]Object, 5000)}
	for i := range scene.Objects {
		scene.Objects[i] = Object{ID: fmt.Sprintf("nav-%d", i), Actions: []Action{{Type: "navigate", TargetScreenID: ids[i%len(ids)]}}}
	}
	ctx := context.Background()
	b.Run("per_link_reference", func(b *testing.B) {
		for range b.N {
			warnings := make([]PublishWarning, 0)
			for _, obj := range scene.Objects {
				var count int
				var published sql.NullString
				if err := db.QueryRowContext(ctx, `SELECT count(*),MAX(published_version_id) FROM screens WHERE id=?`, obj.Actions[0].TargetScreenID).Scan(&count, &published); err != nil {
					b.Fatal(err)
				}
				if count != 1 {
					b.Fatal("target is missing")
				}
				if !published.Valid {
					warnings = append(warnings, PublishWarning{Code: "UNPUBLISHED_NAVIGATE_TARGET", Message: "跳转目标尚未发布，确认后可发布但链接暂时不可用", ObjectID: obj.ID})
				}
			}
			if len(warnings) != len(scene.Objects) {
				b.Fatal("incorrect reference findings")
			}
		}
	})
	b.Run("bounded_lookup", func(b *testing.B) {
		for range b.N {
			warnings, err := navigationPublishWarnings(ctx, db, scene)
			if err != nil || len(warnings) != len(scene.Objects) {
				b.Fatalf("invalid findings: %d, %v", len(warnings), err)
			}
		}
	})
}
