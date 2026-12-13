package scada

import (
	"encoding/json"
	"testing"
)

func TestCleanRuntimeFlowAppearance(t *testing.T) {
	style := func(rate any, reverse any) map[string]any {
		v := cleanRuntime(map[string]any{"style": map[string]any{"flowRate": rate, "flowReverse": reverse}})
		return v.(map[string]any)["style"].(map[string]any)
	}
	for _, rate := range []any{float64(2), json.Number("2")} {
		if got := style(rate, true); got["flowRate"] != float64(2) || got["flowReverse"] != true {
			t.Fatalf("valid style not retained: %#v", got)
		}
	}
	for _, rate := range []any{"2", nil, float64(0), float64(5), json.Number("NaN")} {
		if got := style(rate, "true"); len(got) != 0 {
			t.Fatalf("invalid appearance not stripped: %#v", got)
		}
	}
}
