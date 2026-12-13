package scada

import (
	"strings"
	"testing"
)

func TestCanvasViewportRejectsExplicitNullEmptyOrNonString(t *testing.T) {
	base := string(sceneJSON(t, "[]", "[]"))
	for _, field := range []string{"fit", "align", "overflow"} {
		for _, value := range []string{`null`, `""`, `false`, `1`, `[]`, `{}`} {
			raw := strings.Replace(base, `"width":100`, `"width":100,"`+field+`":`+value, 1)
			if _, err := Validate([]byte(raw)); err == nil {
				t.Fatalf("explicit %s=%s silently defaulted", field, value)
			}
		}
	}
	if _, err := Validate([]byte(base)); err != nil {
		t.Fatalf("missing fields must remain compatible: %v", err)
	}
	valid := strings.Replace(base, `"width":100`, `"width":100,"fit":"none","align":"top-left","overflow":"auto"`, 1)
	if _, err := Validate([]byte(valid)); err != nil {
		t.Fatalf("valid explicit defaults rejected: %v", err)
	}
}
