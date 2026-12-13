package importer

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestHTMGPTextLayoutMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, attrs string
		applied     bool
	}{
		{"complete", `"mgp.id":1292,"mgp.type":31,"mgp.textLayout":{"auto_scale":1,"format_flags":0,"scale_ratio":0.8703663349151611,"font_unit":1,"font_style":0,"auto_size":0,"horizontal":1,"vertical":0,"trimming":1}`, true},
		{"missing layout", `"mgp.id":1292,"mgp.type":31`, false},
		{"unsupported flags", `"mgp.type":31,"mgp.textLayout":{"auto_scale":1,"format_flags":2,"scale_ratio":0.8}`, false},
		{"invalid ratio", `"mgp.type":31,"mgp.textLayout":{"auto_scale":1,"format_flags":0,"scale_ratio":0}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{"v":"1","d":[{"c":"ht.Text","i":1,"p":{"position":{"x":50,"y":20},"width":80,"height":20},"s":{"text":"变频器复位","text.font":"16px 宋体","text.align":"center","text.vAlign":"top"},"a":{` + tc.attrs + `}}]}`)
			result, err := ConvertHT(raw, 200, 100, "editable")
			if err != nil {
				t.Fatal(err)
			}
			var scene struct {
				Objects []struct {
					Style map[string]any `json:"style"`
				} `json:"objects"`
			}
			if err := json.Unmarshal(result.Scene, &scene); err != nil {
				t.Fatal(err)
			}
			style := scene.Objects[0].Style
			if (style["textWrap"] == "none") != tc.applied {
				t.Fatalf("style = %v", style)
			}
			if tc.applied && (style["textScaleX"] != 0.8703663349151611 || style["textLineHeight"] != float64(1)) {
				t.Fatalf("layout = %v", style)
			}
		})
	}
}

// An optional real-sample check compares the same source objects through the
// Python HT exporter and the Go MGP path without treating IDs as global keys.
func TestHTAndMGPTextLayoutReal(t *testing.T) {
	htPath, mgpPath := os.Getenv("MINISCADA_HT_MGP_PARITY_HT"), os.Getenv("MINISCADA_HT_MGP_PARITY_MGP")
	if htPath == "" || mgpPath == "" {
		t.Skip("real MGP and HT paths not configured")
	}
	ht, err := os.ReadFile(htPath)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(mgpPath)
	if err != nil {
		t.Fatal(err)
	}
	h, err := ConvertHT(ht, 0, 0, "editable")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINISCADA_MGP_ISOLATION", "inproc")
	m, err := runMGPWithGo(context.Background(), raw, "editable", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	type item struct {
		Geometry map[string]any `json:"geometry"`
		Style    map[string]any `json:"style"`
		Compat   struct {
			Source struct {
				A map[string]any `json:"a"`
			} `json:"source"`
		} `json:"compat"`
	}
	names := []string{"井口", "变频器复位", "给定频率设定", "一键降频使能", "变频器启停", "输出频率", "运行电流", "运行电压", "吸入口压力", "泵出口压力", "吸入口温度", "电机温度", "X轴震动", "工作电流", "模块温度", "正弦温度", "机组操作状态", "接触器通断\r\n（暂时没有）"}
	wanted := map[string]bool{}
	for _, name := range names {
		wanted[name] = true
	}
	extract := func(scene []byte) map[string][]map[string]any {
		var d struct {
			Objects []item `json:"objects"`
		}
		if err := json.Unmarshal(scene, &d); err != nil {
			t.Fatal(err)
		}
		out := map[string][]map[string]any{}
		for _, o := range d.Objects {
			text, _ := o.Geometry["text"].(string)
			if wanted[text] {
				out[text] = append(out[text], o.Style)
			}
		}
		return out
	}
	a, b := extract(h.Scene), extract(m.Result.Scene)
	if zipPath := os.Getenv("MINISCADA_HT_MGP_PARITY_ZIP"); zipPath != "" {
		zipBytes, err := os.ReadFile(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		archive, err := ReadZIP(zipBytes, "editable")
		if err != nil {
			t.Fatal(err)
		}
		if len(archive.Screens) != 1 {
			t.Fatalf("ZIP screens: %d", len(archive.Screens))
		}
		if z := extract(archive.Screens[0].Result.Scene); !reflect.DeepEqual(a, z) {
			t.Fatal("ZIP and standalone HT layouts differ")
		}
	}
	for _, name := range names {
		if len(a[name]) != 1 || len(b[name]) != 1 {
			t.Fatalf("%s ambiguous: HT=%d MGP=%d", name, len(a[name]), len(b[name]))
		}
		for _, key := range []string{"textWrap", "textScaleX", "textLineHeight"} {
			if !reflect.DeepEqual(a[name][0][key], b[name][0][key]) {
				t.Errorf("%s %s: HT=%v MGP=%v", name, key, a[name][0][key], b[name][0][key])
			}
		}
	}
}
