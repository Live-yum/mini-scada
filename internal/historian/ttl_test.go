package historian

import "testing"

func TestParseTTL(t *testing.T) {
	cases := []struct {
		raw  string
		want int64
	}{
		{"31536000000", 31536000000},
		{"INF", -1},
		{"inf", -1},
		{" Inf ", -1},
		{"0", 0},
		{"", -1},
		{"-5", -1},
		{"abc", -1},
		{"9223372036854775807", 9223372036854775807},
	}
	for _, tc := range cases {
		if got := parseTTL(tc.raw); got != tc.want {
			t.Errorf("parseTTL(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}

func TestClassifyTTL(t *testing.T) {
	cases := []struct {
		name  string
		found bool
		ttl   int64
		want  string
	}{
		{"matching", true, DefaultRetentionMS, "matching"},
		{"custom finite", true, 30 * 24 * 60 * 60 * 1000, "custom"},
		{"custom unlimited", true, -1, "custom"},
		{"not found", false, 0, "unconfigured"},
	}
	for _, tc := range cases {
		if got := classifyTTL(tc.found, tc.ttl, DefaultRetentionMS); got != tc.want {
			t.Errorf("%s: classifyTTL(%v,%d) = %q, want %q", tc.name, tc.found, tc.ttl, got, tc.want)
		}
	}
	// A configured retention other than the compiled default also matches.
	configured := int64(90) * 24 * 60 * 60 * 1000
	if got := classifyTTL(true, configured, configured); got != "matching" {
		t.Fatalf("configured retention: %q", got)
	}
	if got := classifyTTL(true, DefaultRetentionMS, configured); got != "custom" {
		t.Fatalf("default rule against configured retention: %q", got)
	}
}
