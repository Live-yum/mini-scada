package importer

import (
	"encoding/json"
	"testing"
)

func TestMGPSymbolIdentityRequiresExactUnambiguousSource(t *testing.T) {
	scene := json.RawMessage(`{"objects":[{"id":"a","type":"group","compat":{"source":{"a":{"mgp.id":2,"mgp.type":33}}}},{"id":"b","type":"group","compat":{"source":{"a":{"mgp.id":2,"mgp.type":33}}}}]}`)
	inventory := json.RawMessage(`{"objects":[{"path":"objects/0","objectId":2,"type":33,"name":"A","libraryName":"Library"}]}`)
	detail := func(target string) Diagnostic {
		raw, _ := json.Marshal(map[string]any{"sourcePath": "objects/0", "sourceType": 33, "targetObjectIds": []string{target}})
		return Diagnostic{Code: "MODEL_WARNING", Details: raw}
	}
	out, err := applyMGPSymbolIdentity(scene, inventory, []Diagnostic{detail("a")})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Objects []struct {
			Compat map[string]json.RawMessage `json:"compat"`
		} `json:"objects"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Objects[0].Compat["mgpSymbol"]) == 0 || len(got.Objects[1].Compat["mgpSymbol"]) != 0 {
		t.Fatal("identity was attached by repeated source ID instead of exact target")
	}
	ambiguous, err := applyMGPSymbolIdentity(scene, inventory, []Diagnostic{detail("a"), detail("b")})
	if err != nil {
		t.Fatal(err)
	}
	if string(ambiguous) != string(scene) {
		t.Fatal("ambiguous diagnostic target must not be guessed")
	}
}

func TestMGPSymbolRejectsConflictingSourcePaths(t *testing.T) {
	scene := json.RawMessage(`{"objects":[{"id":"a","type":"group","compat":{"source":{"a":{"mgp.id":2,"mgp.type":33}}}}]}`)
	inventory := json.RawMessage(`{"objects":[{"path":"p","objectId":2,"type":33,"name":"A","libraryName":"L"},{"path":"q","objectId":2,"type":33,"name":"B","libraryName":"L"}]}`)
	a := Diagnostic{Code: "MODEL_WARNING", Details: json.RawMessage(`{"sourcePath":"p","sourceType":33,"targetObjectIds":["a"]}`)}
	b := Diagnostic{Code: "MODEL_WARNING", Details: json.RawMessage(`{"sourcePath":"q","sourceType":33,"targetObjectIds":["a"]}`)}
	multi := Diagnostic{Code: "MODEL_WARNING", Details: json.RawMessage(`{"sourcePath":"p","sourceType":33,"targetObjectIds":["a","b"]}`)}
	for _, ds := range [][]Diagnostic{{a, b, a}, {b, a}, {a, multi}} {
		out, err := applyMGPSymbolIdentity(scene, inventory, ds)
		if err != nil || string(out) != string(scene) {
			t.Fatalf("ambiguous identity changed scene: %v", err)
		}
	}
}
