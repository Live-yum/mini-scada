package collector

import (
	"testing"

	"mini-scada/drivers/opcua"
)

func TestOPCSubscriptionQualityIsNeverUpgraded(t *testing.T) {
	p := point{Type: "float32"}
	cases := []struct{ status, want string }{{"good", "good"}, {"uncertain", "uncertain"}, {"bad", "bad"}}
	for _, tc := range cases {
		entry := opcua.SubscriptionSample{Sample: opcua.Sample{Value: float32(1.5), ValueType: "float32", Quality: tc.status, RawQuality: tc.status}}
		_, quality, err := opcSubscriptionSample(entry, p)
		if err != nil || quality != tc.want {
			t.Fatalf("status %q -> quality %q err %v", tc.status, quality, err)
		}
	}
	// A non-good status wins over a successful conversion.
	entry := opcua.SubscriptionSample{Sample: opcua.Sample{Value: float32(2), ValueType: "float32", Quality: "bad", RawQuality: "Bad"}}
	if _, quality, err := opcSubscriptionSample(entry, p); err != nil || quality != "bad" {
		t.Fatalf("bad convertible value: %q %v", quality, err)
	}
	// Conversion/type errors are still bad, even with a good status.
	entry = opcua.SubscriptionSample{Sample: opcua.Sample{Value: int32(2), ValueType: "int32", Quality: "good"}}
	if _, quality, err := opcSubscriptionSample(entry, p); err == nil || quality != "bad" {
		t.Fatalf("type mismatch: %q %v", quality, err)
	}
}
