package scada

import (
	"context"
	"strings"
	"testing"
)

func TestRuntimePublicationScopeContract(t *testing.T) {
	v1, v2 := strings.Repeat("a", 32), strings.Repeat("b", 32)
	admin := context.Background()
	view := WithRuntimeViewVersion(admin, v1)
	if !RuntimeVersionAllowed(admin, v1) || !RuntimeVersionAllowed(admin, v2) {
		t.Fatal("administrator publication policy changed")
	}
	if !RuntimeVersionAllowed(view, v1) || RuntimeVersionAllowed(view, v2) {
		t.Fatal("scoped view did not retain its exact publication")
	}
	if RuntimeVersionAllowed(WithRuntimeViewVersion(admin, ""), "") {
		t.Fatal("an empty scoped publication is not authorized")
	}
}
