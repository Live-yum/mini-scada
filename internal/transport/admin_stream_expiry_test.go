package transport

import (
	"testing"
	"time"
)

func TestAdminStreamWriteDeadlineBound(t *testing.T) {
	at := time.Unix(1760000000, 123000000)
	for _, test := range []struct {
		name              string
		remaining, budget time.Duration
		valid             bool
	}{
		{"normal", time.Minute, streamWriteTimeout, true},
		{"earlier authorization expiry", 120 * time.Millisecond, 120 * time.Millisecond, true},
		{"exact expiry", 0, 0, false},
		{"past expiry", -time.Millisecond, 0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, valid := adminStreamWriteDeadline(at, at.Add(test.remaining))
			if valid != test.valid || valid && !got.Equal(at.Add(test.budget)) || !valid && !got.IsZero() {
				t.Fatalf("deadline=%s valid=%v", got, valid)
			}
		})
	}
}
