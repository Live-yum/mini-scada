package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"mini-scada/migrations"

	opcserver "github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
)

func TestOPCUAIoTDBPublishedHistory(t *testing.T) {
	iotPort := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if iotPort == "" {
		t.Skip("MINISCADA_TEST_IOTDB_PORT not set")
	}
	t.Setenv("MINISCADA_IOTDB_HOST", "127.0.0.1")
	t.Setenv("MINISCADA_IOTDB_PORT", iotPort)
	t.Setenv("MINISCADA_IOTDB_USER", "root")
	t.Setenv("MINISCADA_IOTDB_PASSWORD", "root")

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	const nsURI = "urn:mini-scada-published-history"
	simulator := opcserver.New(opcserver.EndPoint("127.0.0.1", port), opcserver.EnableSecurity("None", ua.MessageSecurityModeNone), opcserver.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := opcserver.NewMapNamespace(simulator, nsURI)
	ns.Data["Temperature"] = float64(42.5)
	if err := simulator.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = simulator.Close() })

	h := newHeaderHarness(t)
	// The header harness creates only the initial schema. Publishing a scene
	// also records its version in the publication ledger.
	if _, err := h.db.Exec(migrations.ScreenPublications); err != nil {
		t.Fatal(err)
	}
	history, err := startHistory(context.Background(), h.s)
	if err != nil {
		t.Fatal(err)
	}
	h.s.history = history
	t.Cleanup(func() { h.s.collector.Close(); history.Close() })

	must := func(res *httptest.ResponseRecorder) {
		t.Helper()
		if res.Code != http.StatusOK {
			t.Fatalf("API %d: %s", res.Code, res.Body)
		}
	}
	create := func(path string, body any, out any) {
		t.Helper()
		res := h.do("POST", "/api/v1"+path, body)
		must(res)
		if out != nil {
			h.data(res, out)
		}
	}
	var conn, point, screen struct{ ID string }
	create("/connections", map[string]any{"name": "local temperature simulator", "protocol": "opcua", "options": map[string]any{"endpoint": "opc.tcp://127.0.0.1:" + strconv.Itoa(port), "timeoutMs": 2500, "allowInsecure": true}}, &conn)
	create("/points", map[string]any{"connectionId": conn.ID, "code": "opc-published-temperature", "name": "Temperature", "type": "float64", "scanMs": 100, "historyMode": "all", "historyMs": 100,
		"source": map[string]any{"namespaceUri": nsURI, "identifier": "s=Temperature"}}, &point)
	const slug = "opcua-iotdb-published"
	create("/screens", map[string]any{"name": "Local test drawing", "slug": slug, "mode": "editable"}, &screen)
	scene := json.RawMessage(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":320,"height":200},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"temperature","type":"text","layerId":"main","transform":[1,0,0,1,15,20],"geometry":{"width":100,"height":32,"text":"Waiting"},"style":{"fill":"#ffffff"},"bindings":[{"property":"text","op":"formatNumber","pointIds":[%q],"params":{"decimals":2},"badPolicy":"placeholder"}],"actions":[]}]}`, point.ID))
	saved := h.do("PUT", "/api/v1/screens/"+screen.ID+"/draft", map[string]any{"expectedVersion": 1, "scene": scene})
	must(saved)
	var draft struct{ VersionID string }
	h.data(saved, &draft)
	if len(draft.VersionID) != 32 {
		t.Fatalf("invalid draft version %q", draft.VersionID)
	}
	create("/screens/"+screen.ID+"/publish", map[string]any{"expectedVersion": 2, "confirmWarnings": true}, nil)
	create("/connections/"+conn.ID+"/start", map[string]any{}, nil)

	runtime := "/api/v1/runtime/" + slug
	published := h.do("GET", runtime+"/scene", nil)
	must(published)
	if got := published.Header().Get("X-Scene-Version"); got != draft.VersionID {
		t.Fatalf("published scene version %q", got)
	}

	type livePoint struct {
		PointID      string
		Quality      string
		Value        *float64
		SourceTime   time.Time
		ReceivedTime time.Time
	}
	type historicalPoint struct {
		TimeMS  int64
		Quality string
		Value   *float64
	}
	query := "?version=" + draft.VersionID
	findLive := func(want float64) livePoint {
		t.Helper()
		end := time.Now().Add(8 * time.Second)
		var last []livePoint
		for time.Now().Before(end) {
			res := h.do("GET", runtime+"/values"+query, nil)
			must(res)
			var out struct{ Items []livePoint }
			h.data(res, &out)
			last = out.Items
			if len(last) == 1 && last[0].PointID == point.ID && last[0].Quality == "good" && last[0].Value != nil && *last[0].Value == want && !last[0].ReceivedTime.IsZero() {
				return last[0]
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatalf("published point did not report Good(%v): %+v", want, last)
		return livePoint{}
	}
	checkStored := func(live livePoint) {
		t.Helper()
		expectedTime := live.SourceTime
		if expectedTime.IsZero() {
			expectedTime = live.ReceivedTime
		}
		end := time.Now().Add(14 * time.Second)
		var last []historicalPoint
		for time.Now().Before(end) {
			res := h.do("GET", runtime+"/history"+query+"&objectId=temperature", nil)
			must(res)
			var out struct {
				VersionID, PointID string
				Samples            []historicalPoint
			}
			h.data(res, &out)
			if out.VersionID != draft.VersionID || out.PointID != live.PointID {
				t.Fatalf("history scope %+v", out)
			}
			last = out.Samples
			for _, actual := range last {
				if actual.TimeMS == expectedTime.UnixMilli() && actual.Quality == live.Quality && actual.Value != nil && *actual.Value == *live.Value {
					return
				}
			}
			time.Sleep(150 * time.Millisecond)
		}
		t.Fatalf("missing exact persisted sample time=%d value=%v quality=%q (last %d rows)", expectedTime.UnixMilli(), *live.Value, live.Quality, len(last))
	}

	first := findLive(42.5)
	checkStored(first)
	ns.SetValue("Temperature", float64(67.25))
	second := findLive(67.25)
	checkStored(second)
}
