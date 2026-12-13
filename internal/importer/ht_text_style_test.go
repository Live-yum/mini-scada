package importer

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHTTextStyleMapping(t *testing.T) {
	raw := `{"v":"1","p":{},"d":[
	 {"c":"ht.Text","i":1,"p":{"position":{"x":50,"y":20},"width":100,"height":20},"s":{"text":"主机柜","text.align":"center","text.vAlign":"middle","text.font":"bold 18px \"Arial\"","text.color":"#102030"}},
	 {"c":"ht.Text","i":2,"p":{"position":{"x":50,"y":60},"width":100,"height":20},"s":{"text":"说明","text.underline":true,"text.font":"italic 12px \"Arial\""}}
	]}`
	res, err := ConvertHT([]byte(raw), 200, 100, "editable")
	if err != nil {
		t.Fatal(err)
	}
	var scene struct {
		Objects []struct {
			Type  string         `json:"type"`
			Style map[string]any `json:"style"`
		} `json:"objects"`
	}
	if err := json.Unmarshal(res.Scene, &scene); err != nil {
		t.Fatal(err)
	}
	if len(scene.Objects) != 2 {
		t.Fatalf("objects: %d", len(scene.Objects))
	}
	first := scene.Objects[0]
	if first.Type != "text" || first.Style["textAlign"] != "center" || first.Style["textVAlign"] != "middle" || first.Style["fontWeight"] != "bold" || first.Style["fill"] != "#102030" {
		t.Fatalf("first style: %#v", first.Style)
	}
	second := scene.Objects[1]
	if second.Style["fontStyle"] != "italic" {
		t.Fatalf("second style: %#v", second.Style)
	}
	codes := map[string]int{}
	for _, d := range res.Diagnostics {
		codes[d.Code]++
	}
	if codes["TEXT_STYLE_APPROXIMATE"] != 1 {
		t.Fatalf("expected one unconverted text.* warning, got %v", res.Diagnostics)
	}
	if !strings.Contains(res.Diagnostics[0].Message, "text.underline") {
		t.Fatalf("warning should name the key: %s", res.Diagnostics[0].Message)
	}
}

func TestHTNativeTextWrapPreservesExplicitLines(t *testing.T) {
	for _, tc := range []struct {
		value   string
		mapped  bool
		warning bool
	}{
		{"false", true, false}, {"true", false, true}, {`"false"`, false, true}, {"null", false, true},
	} {
		t.Run(tc.value, func(t *testing.T) {
			raw := `{"v":"1","d":[{"c":"ht.Text","i":1,"p":{"position":{"x":40,"y":10},"width":60,"height":20},"s":{"text":"第一行\r\n第二行","text.wrap":` + tc.value + `}}]}`
			result, err := ConvertHT([]byte(raw), 100, 100, "editable")
			if err != nil {
				t.Fatal(err)
			}
			var scene struct {
				Objects []struct {
					Style    map[string]any `json:"style"`
					Geometry map[string]any `json:"geometry"`
				} `json:"objects"`
			}
			if err := json.Unmarshal(result.Scene, &scene); err != nil {
				t.Fatal(err)
			}
			object := scene.Objects[0]
			if (object.Style["textWrap"] == "none") != tc.mapped || object.Geometry["text"] != "第一行\r\n第二行" {
				t.Fatalf("unexpected layout: %+v", object)
			}
			if (len(result.Diagnostics) > 0) != tc.warning {
				t.Fatalf("unexpected diagnostics: %+v", result.Diagnostics)
			}
		})
	}
}
