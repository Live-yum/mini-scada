package transport

import (
	"strings"
	"testing"
	"time"
)

func TestRuntimeStreamClosesOnRepublish(t *testing.T) {
	h := newViewHarness(t)
	screenID, _ := h.publishTestScreen("重发流", "republish-stream")
	_, versionID := h.bindPoint(screenID)
	conn := h.dialStream("/api/v1/runtime/republish-stream/stream?version="+versionID, "session=token")
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(6 * time.Second))
	var snapshot map[string]any
	if e := conn.ReadJSON(&snapshot); e != nil || snapshot["op"] != "snapshot" {
		t.Fatalf("snapshot: %v %v", snapshot, e)
	}
	newVersion := strings.Repeat("ab", 16)
	if _, e := h.s.db.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES(?,?,99,'{}','republished',0,'')`, newVersion, screenID); e != nil {
		t.Fatal(e)
	}
	if _, e := h.s.db.Exec(`UPDATE screens SET published_version_id=?,version=version+1 WHERE id=?`, newVersion, screenID); e != nil {
		t.Fatal(e)
	}
	var changed map[string]any
	for {
		var message map[string]any
		if e := conn.ReadJSON(&message); e != nil {
			t.Fatalf("expected version-changed before close: %v", e)
		}
		if message["op"] == "version-changed" {
			changed = message
			break
		}
	}
	if changed["code"] != "SCENE_CHANGED" || changed["version"] != versionID {
		t.Fatalf("version-changed: %v", changed)
	}
	var closed map[string]any
	if e := conn.ReadJSON(&closed); e == nil {
		t.Fatalf("stream stayed open after republish: %v", closed)
	}
}
