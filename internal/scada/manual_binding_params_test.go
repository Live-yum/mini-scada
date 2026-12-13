package scada

import (
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestManualBindingRulePersistence(t *testing.T) {
	db, e := sql.Open("sqlite", "file:manual-rules-test?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	schema, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(schema), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	point := strings.Repeat("a", 32)
	large := strings.Repeat("b", 32)
	if _, e = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c','p','p','p','{}','float64',0,0),(?,'c','q','q','q','{}','int64',0,0)`, point, large); e != nil {
		t.Fatal(e)
	}
	s := Service{DB: db}
	screen, e := s.Create("rules", "rules", "editable")
	if e != nil {
		t.Fatal(e)
	}
	raw := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"n","type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[],"actions":[]},{"id":"e","type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[],"actions":[]},{"id":"r","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[],"actions":[]}]}`)
	if _, e = s.SaveDraft(screen.ID, 1, raw); e != nil {
		t.Fatal(e)
	}
	identity := manualBindingRequest{ExpectedVersion: 2, ObjectID: "n", PointID: large, Property: "text", Op: "identity"}
	if _, e = s.AddManualBinding(screen.ID, identity); e == nil {
		t.Fatal("unsafe int64 identity accepted")
	}
	number := manualBindingRequest{ExpectedVersion: 2, ObjectID: "n", PointID: large, Property: "text", Op: "formatNumber", Params: json.RawMessage(`{"decimals":2}`)}
	if _, e = s.AddManualBinding(screen.ID, number); e == nil {
		t.Fatal("unsafe int64 accepted")
	}
	number.PointID = point
	if _, e = s.AddManualBinding(screen.ID, number); e != nil {
		t.Fatal(e)
	}
	enum := manualBindingRequest{ExpectedVersion: 3, ObjectID: "e", PointID: large, Property: "text", Op: "enumText", Params: json.RawMessage(`{"map":{"1":"on"}}`)}
	if _, e = s.AddManualBinding(screen.ID, enum); e == nil {
		t.Fatal("unsafe int64 enum accepted")
	}
	enum.PointID = point
	if _, e = s.AddManualBinding(screen.ID, enum); e != nil {
		t.Fatal(e)
	}
	color := manualBindingRequest{ExpectedVersion: 4, ObjectID: "r", PointID: point, Property: "fill", Op: "rangeColor", Params: json.RawMessage(`{"ranges":[{"min":0,"max":10,"color":"#00aa00"}],"defaultColor":"#dddddd","unknownColor":"#777777"}`)}
	vid, e := s.AddManualBinding(screen.ID, color)
	if e != nil {
		t.Fatal(e)
	}
	var stored string
	if e = db.QueryRow(`SELECT scene_json FROM screen_versions WHERE id=?`, vid).Scan(&stored); e != nil {
		t.Fatal(e)
	}
	var scene struct {
		Objects []struct {
			Bindings []struct {
				Op     string          `json:"op"`
				Params json.RawMessage `json:"params"`
			} `json:"bindings"`
		} `json:"objects"`
	}
	if e = json.Unmarshal([]byte(stored), &scene); e != nil {
		t.Fatal(e)
	}
	for i, op := range []string{"formatNumber", "enumText", "rangeColor"} {
		if len(scene.Objects[i].Bindings) != 1 || scene.Objects[i].Bindings[0].Op != op || len(scene.Objects[i].Bindings[0].Params) == 0 {
			t.Fatalf("missing %s: %s", op, stored)
		}
	}
	var count int
	if e = db.QueryRow(`SELECT count(*) FROM version_bindings WHERE version_id=?`, vid).Scan(&count); e != nil || count != 3 {
		t.Fatal("derived binding mismatch", count, e)
	}
}

func TestManualBindingParameterContracts(t *testing.T) {
	cases := []struct {
		name, property, op, params, required string
		valid                                bool
	}{
		{"legacy identity", "text", "", "", "enum", true},
		{"legacy boolean", "visible", "", "", "bool", true},
		{"number", "text", "formatNumber", `{"decimals":2,"suffix":"℃"}`, "number", true},
		{"number integral decimal", "text", "formatNumber", `{"decimals":2.0}`, "number", true},
		{"decimal null", "text", "formatNumber", `{"decimals":null}`, "", false},
		{"decimal fractional", "text", "formatNumber", `{"decimals":1.2}`, "", false},
		{"decimal too large", "text", "formatNumber", `{"decimals":7}`, "", false},
		{"unknown text param", "text", "formatNumber", `{"decimals":2,"script":"evil"}`, "", false},
		{"oversize suffix", "text", "formatNumber", `{"decimals":2,"suffix":"` + strings.Repeat("😀", 33) + `"}`, "", false},
		{"enum", "text", "enumText", `{"map":{"0":"关闭","1":"开启"}}`, "enum", true},
		{"enum null", "text", "enumText", `{"map":{"0":null}}`, "", false},
		{"enum empty", "text", "enumText", `{"map":{}}`, "", false},
		{"unknown enum param", "text", "enumText", `{"map":{"0":"x"},"other":1}`, "", false},
		{"boolean colors", "fill", "enumColor", `{"trueColor":"#00aa00","falseColor":"#cc0000","unknownColor":"#777777"}`, "bool", true},
		{"legacy colors cannot be authored manually", "fill", "enumColor", `{"trueColor":"#00aa00","falseColor":"#cc0000"}`, "", false},
		{"equal boolean colors", "fill", "enumColor", `{"trueColor":"#00AA00","falseColor":"#00aa00","unknownColor":"#777777"}`, "", false},
		{"unknown same as false", "stroke", "enumColor", `{"trueColor":"#00aa00","falseColor":"#cc0000","unknownColor":"#CC0000"}`, "", false},
		{"executable boolean param", "fill", "enumColor", `{"trueColor":"#00aa00","falseColor":"#cc0000","unknownColor":"#777777","script":"evil"}`, "", false},
		{"invalid boolean color", "fill", "enumColor", `{"trueColor":"#00aa00","falseColor":"#ccc","unknownColor":"#777777"}`, "", false},
		{"range", "fill", "rangeColor", `{"ranges":[{"min":0,"max":10,"color":"#00aa00"}],"defaultColor":"#dddddd","unknownColor":"#777777"}`, "number", true},
		{"bad bounds", "fill", "rangeColor", `{"ranges":[{"min":10,"max":10,"color":"#00aa00"}],"defaultColor":"#dddddd","unknownColor":"#777777"}`, "", false},
		{"null bound", "fill", "rangeColor", `{"ranges":[{"min":null,"max":10,"color":"#00aa00"}],"defaultColor":"#dddddd","unknownColor":"#777777"}`, "", false},
		{"unknown same casefold", "stroke", "rangeColor", `{"ranges":[{"min":0,"max":10,"color":"#AbCdEf"}],"defaultColor":"#dddddd","unknownColor":"#aBcDeF"}`, "", false},
		{"extra range key", "fill", "rangeColor", `{"ranges":[{"min":0,"max":10,"color":"#00aa00","script":"evil"}],"defaultColor":"#dddddd","unknownColor":"#777777"}`, "", false},
		{"level", "level", "mapRange", `{"ranges":[{"min":0,"max":100,"level":0.5}],"defaultLevel":0,"unknownLevel":0.2}`, "number", true},
		{"level multiple ranges", "level", "mapRange", `{"ranges":[{"min":0,"max":10,"level":0.1},{"min":10,"max":20,"level":0.9}],"defaultLevel":0,"unknownLevel":0.2}`, "number", true},
		{"level default equals unknown", "level", "level", `{"ranges":[{"min":0,"max":100,"level":0.5}],"defaultLevel":0.2,"unknownLevel":0.2}`, "", false},
		{"level out of range", "level", "level", `{"ranges":[{"min":0,"max":100,"level":1.5}],"defaultLevel":0,"unknownLevel":0.2}`, "", false},
		{"level bad bounds", "level", "level", `{"ranges":[{"min":10,"max":10,"level":0.5}],"defaultLevel":0,"unknownLevel":0.2}`, "", false},
		{"level empty ranges", "level", "level", `{"ranges":[],"defaultLevel":0,"unknownLevel":0.2}`, "", false},
		{"level extra key", "level", "level", `{"ranges":[{"min":0,"max":100,"level":0.5,"script":"evil"}],"defaultLevel":0,"unknownLevel":0.2}`, "", false},
		{"level wrong op", "level", "identity", ``, "", false},
		{"unexpected op", "visible", "formatNumber", `{"decimals":2}`, "", false},
		{"null params", "text", "identity", `null`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var params json.RawMessage
			if tc.params != "" {
				params = json.RawMessage(tc.params)
			}
			_, _, required, e := manualParameters(manualBindingRequest{Property: tc.property, Op: tc.op, Params: params})
			if (e == nil) != tc.valid || e == nil && required != tc.required {
				t.Fatalf("required %q error %v", required, e)
			}
		})
	}
	for _, tc := range []struct {
		property, typ, geometry string
		valid                   bool
	}{{"fill", "text", `{}`, true}, {"stroke", "text", `{}`, false}, {"fill", "polyline", `{"closed":true}`, true}, {"fill", "polyline", `{"closed":false}`, false}, {"stroke", "polyline", `{}`, true}, {"fill", "group", `{}`, false}, {"level", "rect", `{}`, true}, {"level", "ellipse", `{}`, false}} {
		if got := manualPropertySupported(tc.property, tc.typ, json.RawMessage(tc.geometry)); got != tc.valid {
			t.Fatalf("%s %s: %v", tc.property, tc.typ, got)
		}
	}
}

func TestManualAnimationAuthoringMatchesRuntimeContract(t *testing.T) {
	for _, tc := range []struct {
		property, op, params, required string
	}{
		{"blink", "bool", "", "bool"},
		{"flow", "bool", "{}", "bool"},
		{"flow", "bool", "{\"unexpected\":1}", ""},
		{"rotation", "bool", "", ""},
		{"rotation", "mapRange", `{"ranges":[{"min":0,"max":100,"degrees":90}],"defaultDegrees":0,"unknownDegrees":45}`, "number"},
		{"rotation", "mapRange", `{"ranges":[{"min":0,"max":100,"degrees":3601}],"defaultDegrees":0,"unknownDegrees":45}`, ""},
		{"rotation", "mapRange", `{"ranges":[{"min":0,"max":100,"degrees":91,"degrees":90}],"defaultDegrees":0,"unknownDegrees":45}`, ""},
		{"rotation", "mapRange", `{"ranges":[{"min":0,"max":100,"degrees":90}],"defaultDegrees":null,"unknownDegrees":45}`, ""},
		{"opacity", "mapRange", `{"ranges":[{"min":0,"max":100,"opacity":1}],"defaultOpacity":0.6,"unknownOpacity":0.3}`, "number"},
		{"opacity", "mapRange", `{"ranges":[{"min":0,"max":100,"opacity":null}],"defaultOpacity":0.6,"unknownOpacity":0.3}`, ""},
		{"opacity", "mapRange", `{"ranges":[{"min":0,"max":100,"opacity":1.2}],"defaultOpacity":0.6,"unknownOpacity":0.3}`, ""},
		{"level", "mapRange", `{"ranges":[{"min":null,"max":100,"level":0.5}],"defaultLevel":0,"unknownLevel":0.3}`, ""},
	} {
		t.Run(tc.property+tc.params, func(t *testing.T) {
			_, _, required, err := manualParameters(manualBindingRequest{Property: tc.property, Op: tc.op, Params: json.RawMessage(tc.params)})
			if (err == nil) != (tc.required != "") || required != tc.required {
				t.Fatalf("got (%q,%v), required type %q", required, err, tc.required)
			}
		})
	}
	if !manualPropertySupported("flow", "polyline", nil) || manualPropertySupported("flow", "rect", nil) || !manualPropertySupported("blink", "group", nil) || !manualPropertySupported("opacity", "image", nil) {
		t.Fatal("invalid shape support for motion")
	}
}

func TestRuntimeAnimationProjectionKeepsValidRangesAndFailsClosed(t *testing.T) {
	types := []struct{ property, params string }{
		{"rotation", `{"ranges":[{"min":0,"max":100,"degrees":90}],"defaultDegrees":0,"unknownDegrees":45}`},
		{"opacity", `{"ranges":[{"min":0,"max":100,"opacity":1}],"defaultOpacity":0.6,"unknownOpacity":0.3}`},
		{"level", `{"ranges":[{"min":0,"max":100,"level":0.5}],"defaultLevel":0,"unknownLevel":0.3}`},
	}
	for _, tc := range types {
		var payload any
		json.Unmarshal([]byte(tc.params), &payload)
		binding := map[string]any{"property": tc.property, "op": "mapRange", "params": payload}
		out := cleanRuntimeBindings([]any{binding})[0].(map[string]any)
		actual, _ := json.Marshal(out["params"])
		expected, _ := json.Marshal(payload)
		if string(actual) != string(expected) {
			t.Fatalf("%s range changed: %s", tc.property, actual)
		}
		payload.(map[string]any)["unexpected"] = "must not leak"
		out = cleanRuntimeBindings([]any{binding})[0].(map[string]any)
		actual, _ = json.Marshal(out["params"])
		if string(actual) != `{"_unsupported":true}` {
			t.Fatalf("%s invalid rule exposed: %s", tc.property, actual)
		}
	}
}
