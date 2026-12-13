package scada

import (
	"encoding/json"
	"testing"
)

func TestExplicitTextWrapSurvivesSavePublishAndRuntimeCleaning(t *testing.T) {
	service, _ := publishTestService(t)
	screen, err := service.Create("源文字布局", "source-text-layout", "editable")
	if err != nil {
		t.Fatal(err)
	}
	raw := sceneJSON(t, `[{"id":"text-1","type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":27.5,"height":16.5,"text":"RUN\nSTOP"},"style":{"fontSize":14.667,"textWrap":"none","textScaleX":0.8,"textLineHeight":1,"textAnchorInset":0.16666666666666666,"script":"must-not-leak"},"bindings":[],"actions":[],"compat":{"source":{"auto_scale":1}}}]`, `[]`)
	if _, err := service.SaveDraft(screen.ID, 1, raw); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PublishChecked(screen.ID, 2, true); err != nil {
		t.Fatal(err)
	}
	saved, err := service.Draft(screen.ID)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(saved, &document); err != nil {
		t.Fatal(err)
	}
	clean := cleanRuntime(document).(map[string]any)
	object := clean["objects"].([]any)[0].(map[string]any)
	style := object["style"].(map[string]any)
	geometry := object["geometry"].(map[string]any)
	if style["textWrap"] != "none" || style["textScaleX"] != 0.8 || style["textLineHeight"] != float64(1) || style["textAnchorInset"] != 1.0/6.0 || geometry["text"] != "RUN\nSTOP" || geometry["width"] != 27.5 || geometry["height"] != 16.5 {
		t.Fatalf("functional layout was lost: %v", object)
	}
	if style["script"] != nil || object["compat"] != nil {
		t.Fatal("source metadata leaked into the runtime scene")
	}
}
