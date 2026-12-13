package scada

import (
	"encoding/json"
	"testing"
)

func TestVisibleBooleanBindingSurvivesRuntimeFiltering(t *testing.T) {
	raw := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"a","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":20,"height":20},"style":{},"bindings":[{"property":"visible","pointIds":["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"],"op":"bool","params":{},"badPolicy":"placeholder","script":"evil"}],"actions":[]}]}`)
	if _, err := Validate(raw); err != nil {
		t.Fatal(err)
	}
	var scene map[string]any
	if err := json.Unmarshal(raw, &scene); err != nil {
		t.Fatal(err)
	}
	clean := cleanRuntime(scene).(map[string]any)
	object := clean["objects"].([]any)[0].(map[string]any)
	binding := object["bindings"].([]any)[0].(map[string]any)
	if binding["property"] != "visible" || binding["op"] != "bool" || binding["badPolicy"] != "placeholder" || binding["pointIds"].([]any)[0] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("binding lost: %#v", binding)
	}
	if _, ok := binding["script"]; ok {
		t.Fatal("unsafe extension survived runtime filtering")
	}
}

func TestRuntimeParametersKeepUnsupportedMarker(t *testing.T) {
	input := map[string]any{"params": map[string]any{"trueColor": "#112233", "falseColor": "#abcdef", "invert": true, "script": "secret-script"}}
	clean := cleanRuntime(input).(map[string]any)["params"].(map[string]any)
	if clean["trueColor"] != "#112233" || clean["falseColor"] != "#abcdef" || clean["_unsupported"] != true {
		t.Fatalf("unexpected parameters: %#v", clean)
	}
	if _, ok := clean["script"]; ok {
		t.Fatal("script leaked")
	}
	if _, ok := clean["invert"]; ok {
		t.Fatal("unknown parameter leaked")
	}
	if cleanRuntimeParams(nil)["_unsupported"] != true {
		t.Fatal("invalid parameters were treated as defaults")
	}
	bindings := cleanRuntime(map[string]any{"bindings": []any{map[string]any{"property": "visible", "op": "bool", "pointIds": []any{"p"}, "invert": true}}}).(map[string]any)["bindings"].([]any)
	binding := bindings[0].(map[string]any)
	if binding["params"].(map[string]any)["_unsupported"] != true {
		t.Fatal("unknown binding field lost its unsupported marker")
	}
	if _, ok := binding["invert"]; ok {
		t.Fatal("unknown binding field leaked")
	}
}

func TestRuntimeActionsDoNotBecomeSafeWhenUnknownFieldsAreFiltered(t *testing.T) {
	value := map[string]any{"actions": []any{map[string]any{"type": "navigate", "trigger": "click", "targetScreenId": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "script": "secret"}, map[string]any{"type": "navigate", "trigger": "click", "targetScreenId": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}}
	actions := cleanRuntime(value).(map[string]any)["actions"].([]any)
	first := actions[0].(map[string]any)
	second := actions[1].(map[string]any)
	if first["_unsupported"] != true || first["script"] != nil || second["_unsupported"] != nil || second["targetScreenId"] != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("unsafe filter: %#v", actions)
	}
}
