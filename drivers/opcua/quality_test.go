package opcua

import (
	"testing"

	"github.com/gopcua/opcua/ua"
)

func TestStatusQualitySeverity(t *testing.T) {
	cases := []struct {
		status ua.StatusCode
		want   string
	}{
		{ua.StatusOK, "good"},
		{ua.StatusGood, "good"},
		{ua.StatusUncertain, "uncertain"},
		{ua.StatusBad, "bad"},
		{ua.StatusBadTimeout, "bad"},
		{ua.StatusUncertainLastUsableValue, "uncertain"},
	}
	for _, tc := range cases {
		if got := statusQuality(tc.status); got != tc.want {
			t.Fatalf("status %v -> %q, want %q", tc.status, got, tc.want)
		}
	}
}
