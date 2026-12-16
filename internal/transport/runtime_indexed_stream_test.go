package transport

import (
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func TestIndexedRuntimeDisplayKeepsOldClientAndSlowReaderSemantics(t *testing.T) {
	h := newViewHarness(t)
	const slug = "indexed-negotiation"
	screen, _ := h.publishTestScreen("indexed negotiation", slug)
	id, v := h.bindPoint(screen)
	issue := h.do("POST", "/api/v1/screens/"+screen+"/tokens", map[string]any{}, true)
	var token struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	h.data(issue, &token)
	exchange := h.do("POST", "/api/v1/runtime/"+slug+"/exchange", map[string]any{"token": token.Token}, false)
	if exchange.Code != 200 {
		t.Fatal("view token exchange")
	}
	cookie := exchange.Result().Cookies()[0].String()
	p := "/api/v1/runtime/" + slug + "/stream?version=" + v
	indexed := h.dialStream(p+"&samples=indexed-v1", cookie)
	defer indexed.Close()
	legacy := h.dialStream(p, cookie)
	defer legacy.Close()
	read := func(c *websocket.Conn, kind string) map[string]any {
		t.Helper()
		if e := c.SetReadDeadline(time.Now().Add(3 * time.Second)); e != nil {
			t.Fatal(e)
		}
		var m map[string]any
		if e := c.ReadJSON(&m); e != nil || m["op"] != kind {
			t.Fatalf("expected %s: %v", kind, e)
		}
		return m
	}
	check := func(m map[string]any, packed, full bool, quality string) {
		t.Helper()
		rows, ok := m["samples"].([]any)
		if !ok || len(rows) != 1 {
			t.Fatal("sample array")
		}
		row := rows[0].(map[string]any)
		if packed {
			if m["sampleEncoding"] != runtimeIndexedEncoding {
				t.Fatal("negotiation")
			}
			roster, has := row["r"]
			if full != has || full && (len(roster.([]any)) != 1 || roster.([]any)[0] != id) {
				t.Fatal("immutable authorized roster")
			}
			opaque := row["o"].([]any)
			if len(opaque) != 1 {
				t.Fatal("authorized sample coverage")
			}
			row = opaque[0].(map[string]any)
		} else if m["sampleEncoding"] != nil {
			t.Fatal("legacy encoding changed")
		}
		if row["pointId"] != id || row["quality"] != quality {
			t.Fatal("point or quality changed")
		}
	}
	check(read(indexed, "snapshot"), true, true, "unknown")
	check(read(legacy, "snapshot"), false, true, "unknown")
	ts := time.Now().UTC().Format(time.RFC3339Nano)
	set := func(quality string, value any) {
		h.s.mu.Lock()
		h.s.values[id] = gin.H{"pointId": id, "quality": quality, "value": value, "receivedTime": ts}
		h.s.values["ffffffffffffffffffffffffffffffff"] = gin.H{"pointId": "ffffffffffffffffffffffffffffffff", "quality": "good", "value": 99, "receivedTime": ts}
		h.s.mu.Unlock()
	}
	// The indexed peer deliberately doesn't read while the legacy peer advances.
	// Both transitions must subsequently remain visible in stream order.
	set("good", 7.0)
	fastGood := read(legacy, "delta")
	check(fastGood, false, false, "good")
	set("bad", nil)
	fastBad := read(legacy, "delta")
	check(fastBad, false, false, "bad")
	slowGood := read(indexed, "delta")
	check(slowGood, true, false, "good")
	slowBad := read(indexed, "delta")
	check(slowBad, true, false, "bad")
	if slowBad["seq"].(float64) != slowGood["seq"].(float64)+1 ||
		fastBad["seq"].(float64) != fastGood["seq"].(float64)+1 {
		t.Fatal("sequence continuity")
	}
	if e := indexed.WriteJSON(map[string]any{"op": "resync", "requestId": "confirm-roster"}); e != nil {
		t.Fatal(e)
	}
	check(read(indexed, "snapshot"), true, true, "bad")
	if e := indexed.Close(); e != nil {
		t.Fatal(e)
	}
	rejoin := h.dialStream(p+"&samples=indexed-v1", cookie)
	defer rejoin.Close()
	fresh := read(rejoin, "snapshot")
	check(fresh, true, true, "bad")
	if fresh["seq"] != float64(1) {
		t.Fatal("new generation sequence")
	}
	if result := h.do("DELETE", "/api/v1/screens/"+screen+"/tokens/"+token.ID, nil, true); result.Code != 200 {
		t.Fatal("revoke")
	}
	if e := rejoin.SetReadDeadline(time.Now().Add(3 * time.Second)); e != nil {
		t.Fatal(e)
	}
	var closed map[string]any
	if e := rejoin.ReadJSON(&closed); e == nil {
		t.Fatal("revoked indexed viewer not closed")
	}
}
