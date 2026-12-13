package historian

import (
	"context"
	"testing"
)

func intervalRequest(ms int64, quality string, value any) SampleRequest {
	return SampleRequest{
		Sample: Sample{PointID: "0123456789abcdef0123456789abcdef", Type: "float64", TimeMS: ms, ReceivedMS: ms, Quality: quality, Value: value},
		Policy: Policy{Mode: "interval", IntervalMS: 1000},
	}
}

// TestIntervalPolicyOnlyArchivesNewSamples checks the contract wording: an
// interval sample is archived at most once per period, and a rejected sample
// must not move the interval window forward or re-label an old value as new.
func TestIntervalPolicyOnlyArchivesNewSamples(t *testing.T) {
	db := batchDB(t)
	defer db.Close()
	s := Sampler{Queue: Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}}
	cases := []struct {
		ms      int64
		quality string
		value   any
		want    bool
		why     string
	}{
		{1000, "good", 1.0, true, "first sample"},
		{1500, "good", 1.0, false, "inside the interval"},
		{1999, "good", 1.0, false, "still inside the interval"},
		{2000, "good", 2.0, true, "period elapsed"},
		{2000, "bad", nil, true, "quality change is always archived"},
		{2100, "good", 3.0, true, "quality recovered"},
		{2200, "good", 3.0, false, "inside the new interval"},
	}
	for _, tc := range cases {
		result, e := s.Accept(context.Background(), intervalRequest(tc.ms, tc.quality, tc.value).Sample, Policy{Mode: "interval", IntervalMS: 1000})
		if e != nil {
			t.Fatalf("%s: %v", tc.why, e)
		}
		if result != tc.want {
			t.Fatalf("%s at %dms: accepted=%v want %v", tc.why, tc.ms, result, tc.want)
		}
	}
}

func TestIntervalZeroValueAndOffPolicy(t *testing.T) {
	db := batchDB(t)
	defer db.Close()
	s := Sampler{Queue: Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}}
	// off never archives, even for a valid sample.
	if accepted, e := s.Accept(context.Background(), intervalRequest(1000, "good", 1.0).Sample, Policy{Mode: "off"}); e != nil || accepted {
		t.Fatalf("off: accepted=%v err=%v", accepted, e)
	}
	// all archives every sample regardless of value or interval.
	p := Policy{Mode: "all", IntervalMS: 1000}
	for i, ms := range []int64{1000, 1001, 1002} {
		accepted, e := s.Accept(context.Background(), intervalRequest(ms, "good", 1.0).Sample, p)
		if e != nil || !accepted {
			t.Fatalf("all sample %d: accepted=%v err=%v", i, accepted, e)
		}
	}
}
