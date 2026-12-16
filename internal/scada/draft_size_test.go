package scada

import (
	"fmt"
	"strings"
	"testing"
)

// Unlike the HTTP test, SaveDraft receives the unwrapped scene bytes.
func TestDraftServiceSceneSizeBoundary(t *testing.T) {
	s, db := lifecycleService(t)
	screen := mustScreen(t, s, "场景字节边界", "scene-byte-limit")
	token := strings.Repeat("ab", 16)
	published, version := publishSmallPublishedVersion(t, s, db, screen, token)
	type state struct {
		draft       string
		rows, bytes int
	}
	read := func() state {
		t.Helper()
		var a state
		if err := db.QueryRow(`SELECT v.id,length(CAST(v.scene_json AS BLOB)),
            (SELECT COUNT(*) FROM screen_versions WHERE screen_id=s.id)
            FROM screens s JOIN screen_versions v ON s.draft_version_id=v.id WHERE s.id=?`, screen.ID).Scan(&a.draft, &a.bytes, &a.rows); err != nil {
			t.Fatal(err)
		}
		return a
	}
	for _, delta := range []int{-1, 0, 1} {
		before := read()
		n := MaxSceneBytes + delta
		raw := []byte("{" + strings.Repeat(" ", n-len(minimalScene)) + minimalScene[1:])
		id, err := s.SaveDraft(screen.ID, version, raw)
		after := read()
		if delta > 0 {
			if err == nil || !strings.Contains(err.Error(), "scene exceeds 32 MiB") || id != "" || before != after {
				t.Fatalf("oversize scene changed draft: %v %+v -> %+v", err, before, after)
			}
		} else {
			if err != nil || id == "" || id != after.draft || before.draft == id || after.bytes != n || after.rows != before.rows+1 {
				t.Fatalf("scene size %d: %v %+v -> %+v", n, err, before, after)
			}
			version++
		}
		assertCapacityPublishUnchanged(t, db, screen.ID, published, version, token)
		t.Logf("raw bytes=%d version=%d error=%v", len(raw), version, err)
	}
}

func TestPublishCapacityJustBelowLimit(t *testing.T) {
	for _, tc := range []struct {
		n     int
		bound bool
	}{{MaxPublishedSceneObjects - 1, false}, {MaxRuntimeBindings - 1, true}} {
		t.Run(fmt.Sprint(tc.n), func(t *testing.T) {
			s, db := lifecycleService(t)
			if tc.bound {
				seedCapacityPoints(t, db, tc.n)
			}
			screen := mustScreen(t, s, "容量下界", "below-capacity")
			if _, err := s.SaveDraft(screen.ID, screen.Version, capacityScene(tc.n, tc.bound)); err != nil {
				t.Fatal(err)
			}
			if _, err := s.PublishChecked(screen.ID, screen.Version+1, true); err != nil {
				t.Fatal(err)
			}
		})
	}
}
