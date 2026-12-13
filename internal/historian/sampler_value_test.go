package historian

import (
	"context"
	"strings"
	"testing"
)

// sampleValueRequest builds a valid interval sample for quality/value validation.
func sampleValueRequest(quality string, value any) SampleRequest {
	return SampleRequest{
		Sample: Sample{PointID: "0123456789abcdef0123456789abcdef", Type: "float64", TimeMS: 1000, ReceivedMS: 1000, SourceKind: 0, Quality: quality, Value: value},
		Policy: Policy{Mode: "interval", IntervalMS: 1000},
	}
}

// TestValidateSampleQualityValueRule pins F5: good requires a value, uncertain
// may carry one or not, and bad/stale/unknown must never carry one. A bad
// quality sample with a value would otherwise reach the outbox and let history
// expose a reading that the live path already cleared.
func TestValidateSampleQualityValueRule(t *testing.T) {
	policy := Policy{Mode: "interval", IntervalMS: 1000}
	cases := []struct {
		name    string
		quality string
		value   any
		wantErr bool
	}{
		{name: "good with value", quality: "good", value: 1.5},
		{name: "good without value", quality: "good", value: nil, wantErr: true},
		{name: "uncertain with value", quality: "uncertain", value: 1.5},
		{name: "uncertain without value", quality: "uncertain", value: nil},
		{name: "bad without value", quality: "bad", value: nil},
		{name: "bad with value", quality: "bad", value: 1.5, wantErr: true},
		{name: "stale without value", quality: "stale", value: nil},
		{name: "stale with value", quality: "stale", value: 1.5, wantErr: true},
		{name: "unknown without value", quality: "unknown", value: nil},
		{name: "unknown with value", quality: "unknown", value: 1.5, wantErr: true},
		{name: "bad with text value", quality: "bad", value: "1.5", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSample(sampleValueRequest(tc.quality, tc.value).Sample, policy)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected validation error for %s value=%#v", tc.quality, tc.value)
				}
				if tc.value != nil && !strings.Contains(err.Error(), "must not carry a value") {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestSamplerRejectsBadQualityValue confirms the sampler rejects the invalid
// sample as a per-request error and enqueues nothing.
func TestSamplerRejectsBadQualityValue(t *testing.T) {
	db := batchDB(t)
	defer db.Close()
	s := Sampler{Queue: Queue{DB: db, MaxRows: 10, MaxBytes: 10000}}
	ctx := context.Background()
	if accepted, err := s.Accept(ctx, sampleValueRequest("bad", 1.5).Sample, Policy{Mode: "interval", IntervalMS: 1000}); err == nil || accepted {
		t.Fatalf("bad with value accepted=%v err=%v", accepted, err)
	}
	if accepted, err := s.Accept(ctx, sampleValueRequest("bad", nil).Sample, Policy{Mode: "interval", IntervalMS: 1000}); err != nil || !accepted {
		t.Fatalf("bad without value accepted=%v err=%v", accepted, err)
	}
	if accepted, err := s.Accept(ctx, sampleValueRequest("uncertain", 2.5).Sample, Policy{Mode: "interval", IntervalMS: 1000}); err != nil || !accepted {
		t.Fatalf("uncertain with value accepted=%v err=%v", accepted, err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&count); err != nil || count != 2 {
		t.Fatalf("outbox count=%d err=%v", count, err)
	}
	var raw string
	if err := db.QueryRow("SELECT sample_json FROM history_outbox ORDER BY id DESC LIMIT 1").Scan(&raw); err != nil || !strings.Contains(raw, "uncertain") || !strings.Contains(raw, "2.5") {
		t.Fatalf("uncertain archive=%s err=%v", raw, err)
	}
}
