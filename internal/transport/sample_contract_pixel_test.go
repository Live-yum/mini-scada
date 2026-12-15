package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Use a real bound V1 object and the normal publication path. A synthetic
// version_bindings row alone cannot demonstrate a rendered observation.
func publishContractMarker(t *testing.T, h viewHarness, slug, point string) (string, string, string) {
	t.Helper()
	if point == "" {
		point = strings.Repeat("cd", 16)
	}
	if _, err := h.s.db.Exec("INSERT INTO connections(id,name,protocol,options_json,enabled,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0,0)"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.db.Exec("INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c','S','S','s1','{}','float64',0,0)", point); err != nil {
		t.Fatal(err)
	}
	marker := json.RawMessage(fmt.Sprintf(`{"schemaVersion":1,"mode":"editable",
  "canvas":{"width":320,"height":200,"background":"#ffffff","fit":"none","align":"top-left","overflow":"auto"},
  "layers":[{"id":"main"}],"assets":[],"objects":[{"id":"marker","type":"rect","layerId":"main","z":0,
   "transform":[1,0,0,1,20,20],"geometry":{"width":100,"height":100},"style":{"fill":"#252525"},
   "bindings":[{"property":"fill","op":"rangeColor","pointIds":[%q],"badPolicy":"placeholder",
    "params":{"ranges":[{"min":2,"max":3,"color":"#147555"},{"min":12,"max":13,"color":"#ab2348"}],
    "unknownColor":"#252525","defaultColor":"#556677"}}],"actions":[]}]}`, point))
	creation := h.do("POST", "/api/v1/screens", map[string]any{"name": "quality contract", "slug": slug, "mode": "editable"}, true)
	if creation.Code != 200 {
		t.Fatalf("contract create HTTP %d", creation.Code)
	}
	var screen struct {
		ID      string
		Version int
	}
	h.data(creation, &screen)
	path := "/api/v1/screens/" + screen.ID
	save := h.do("PUT", path+"/draft", map[string]any{"expectedVersion": screen.Version, "scene": marker}, true)
	if save.Code != 200 {
		t.Fatalf("contract save HTTP %d %s", save.Code, save.Body)
	}
	var draft struct {
		VersionID     string
		ScreenVersion int
	}
	saved := h.do("GET", path+"/draft", nil, true)
	if saved.Code != 200 {
		t.Fatalf("contract draft HTTP %d", saved.Code)
	}
	h.data(saved, &draft)
	if draft.ScreenVersion != screen.Version+1 {
		t.Fatalf("unexpected draft version %d", draft.ScreenVersion)
	}
	pub := h.do("POST", path+"/publish", map[string]any{"expectedVersion": draft.ScreenVersion}, true)
	if pub.Code != 200 || len(draft.VersionID) != 32 {
		t.Fatalf("contract publish HTTP %d %s", pub.Code, pub.Body)
	}
	return screen.ID, point, draft.VersionID
}

func verifyContractPixel(t *testing.T, h viewHarness, screen, point, version string, value int) {
	t.Helper()
	if os.Getenv("SCADA_CONTRACT_PIXELS") != "1" {
		return
	}
	path := "/api/v1/screens/" + screen + "/tokens"
	issued := h.do("POST", path, map[string]any{"expiresInHours": 1}, true)
	if issued.Code != 200 {
		t.Fatalf("contract token HTTP %d", issued.Code)
	}
	var grant struct{ ID, Token string }
	h.data(issued, &grant)
	if len(grant.ID) != 32 || len(grant.Token) != 64 {
		t.Fatal("invalid temporary view grant")
	}
	defer func() {
		if res := h.do("DELETE", path+"/"+grant.ID, nil, true); res.Code != 200 {
			t.Errorf("temporary view revoke HTTP %d", res.Code)
		}
	}()
	input, err := json.Marshal(map[string]any{"origin": h.base, "token": grant.Token, "point": point, "version": version, "value": value})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../web/e2e/helpers/contract-pixel.mjs")
	// The one-hour grant is only sent on a local pipe, never in process
	// arguments, screenshots, traces, a test log or an artifact.
	for _, key := range []string{"PATH", "HOME", "USER", "LANG", "TMPDIR", "TEMP", "TMP", "XDG_RUNTIME_DIR", "PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH", "PLAYWRIGHT_BROWSERS_PATH", "CI"} {
		if v, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	cmd.Stdin = bytes.NewReader(input)
	output, err := cmd.Output()
	if err != nil || string(output) != "ok" {
		t.Fatalf("contract pixel for %d failed: %v", value, err)
	}
	t.Logf("same published marker and point: browser pixel for Good/%d verified", value)
}
