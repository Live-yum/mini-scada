package collector

import (
	"testing"
	"time"

	"mini-scada/internal/historian"
)

// TestSubscriptionFreshnessPolicy pins the D01 rule that polled reads, MQTT
// silence and OPC UA change subscriptions use different freshness strategies.
func TestSubscriptionFreshnessPolicy(t *testing.T) {
	// Derived verification period: follows the fastest point scan, bounded to
	// [1s, 30s].
	for _, tc := range []struct {
		scan int64
		want time.Duration
	}{
		{0, time.Second},
		{100, time.Second},
		{1000, time.Second},
		{5000, 5 * time.Second},
		{60000, 30 * time.Second},
	} {
		got := subscriptionVerifyInterval(Options{}, []point{{ScanMS: tc.scan}})
		if got != tc.want {
			t.Errorf("scan=%d: verify interval %v, want %v", tc.scan, got, tc.want)
		}
	}
	// Fastest point wins, not the slowest.
	if got := subscriptionVerifyInterval(Options{}, []point{{ScanMS: 5000}, {ScanMS: 2000}}); got != 2*time.Second {
		t.Errorf("fastest scan verify interval = %v, want 2s", got)
	}
	// Explicit connection option overrides the derived period.
	if got := subscriptionVerifyInterval(Options{SubscriptionVerifyMS: 2000}, []point{{ScanMS: 1000}}); got != 2*time.Second {
		t.Errorf("explicit verify interval = %v, want 2s", got)
	}
	if got := subscriptionVerifyInterval(Options{SubscriptionVerifyMS: 1}, nil); got != 100*time.Millisecond {
		t.Errorf("clamped verify interval = %v, want 100ms", got)
	}

	// A subscription only goes stale after 3 verification periods.
	for _, tc := range []struct {
		verify time.Duration
		want   time.Duration
	}{{100 * time.Millisecond, 3 * time.Second}, {time.Second, 3 * time.Second}, {5 * time.Second, 15 * time.Second}} {
		if got := subscriptionStaleThreshold(tc.verify); got != tc.want {
			t.Errorf("verify=%v: stale threshold %v, want %v", tc.verify, got, tc.want)
		}
	}

	// The same slow scan interval yields a different window per policy: a polled
	// point ages with its scan, a change subscription with its verification.
	polled := config{Protocol: "opcua", Options: Options{SampleMode: "poll"}, Points: []point{{ScanMS: 10000}}}
	if got := pointStaleThreshold(polled, point{ScanMS: 10000}); got != 30*time.Second {
		t.Errorf("polled stale threshold = %v, want 30s", got)
	}
	subscribed := config{Protocol: "opcua", Options: Options{SampleMode: "subscription", SubscriptionVerifyMS: 1000}, Points: []point{{ScanMS: 10000}}}
	if got := pointStaleThreshold(subscribed, point{ScanMS: 10000}); got != 3*time.Second {
		t.Errorf("subscription stale threshold = %v, want 3s", got)
	}
	mqttSilence := config{Protocol: "mqtt", Points: []point{{ScanMS: 10000}}}
	if got := pointStaleThreshold(mqttSilence, point{ScanMS: 10000, History: historian.Policy{MaxSilenceMS: 60000}}); got != 60*time.Second {
		t.Errorf("mqtt stale threshold = %v, want 60s", got)
	}
}
