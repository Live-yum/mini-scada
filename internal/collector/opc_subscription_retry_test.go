package collector

import (
	"testing"
	"time"
)

func TestOPCSessionRetryRequiresFullVerificationAndCapsDelay(t *testing.T) {
	var retry opcSessionRetry
	check := func(base time.Duration) {
		t.Helper()
		got := retry.next()
		if got < base || got > base+base/4 || got < time.Second || got > 30*time.Second {
			t.Fatalf("delay=%v, want [%v,%v]", got, base, base+base/4)
		}
	}
	for _, n := range []int{1, 2, 4, 8, 16, 24, 24} {
		check(time.Duration(n) * time.Second)
	}
	// Neither a partial response nor a tail carried across two sessions counts.
	for i := 0; i < 900; i++ {
		retry.observed(i, 1000)
	}
	check(24 * time.Second)
	for i := 900; i < 1000; i++ {
		retry.observed(i, 1000)
	}
	check(24 * time.Second)
	for _, i := range []int{-1, 0, 2, 3} {
		retry.observed(i, 3)
	}
	check(24 * time.Second)
	for i := 0; i < 1000; i++ {
		retry.observed(i, 1000)
	}
	// A later interrupted verification must not erase the verified session.
	retry.observed(0, 1000)
	check(time.Second)
	check(2 * time.Second)
	retry.observed(0, 1)
	check(time.Second)
	check(2 * time.Second)
	var independent opcSessionRetry
	if got := independent.next(); got < time.Second || got > 1250*time.Millisecond {
		t.Fatalf("leaked retry state: %s", got)
	}
}
