//go:build !windows

package worker

import "testing"

func TestLinuxProcStatExitedWithArbitraryProcessName(t *testing.T) {
	for _, tc := range []struct {
		stat   string
		exited bool
	}{
		{"17457 (MGP worker() with spaces) Z 1 2", true},
		{"17457 (MGP worker() with spaces) X 1 2", true},
		{"17457 (MGP worker() with spaces) S 1 2", false},
		{"17457 (MGP worker) R 1 2", false},
		{"17457 (incomplete)", false},
	} {
		if got := linuxProcStatExited(tc.stat); got != tc.exited {
			t.Errorf("%q: %t want %t", tc.stat, got, tc.exited)
		}
	}
}
