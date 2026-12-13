package mqtt

import (
	"strings"
	"testing"
)

func TestTopicFilterValidationAndMatching(t *testing.T) {
	for _, ok := range []string{"plant/line1/temp", "plant/+/temp", "plant/#", "+/line1/+", "#", "a/b/c/d/e/f/g/h"} {
		if e := ValidateSource(Source{Topic: ok}); e != nil {
			t.Errorf("%q rejected: %v", ok, e)
		}
	}
	for _, bad := range []string{"", "a/#/b", "a/b#", "a/+b", "a/+/+/#", "+/+/+", "#/a", strings.Repeat("a/", 9) + "b"} {
		if e := ValidateSource(Source{Topic: bad}); e == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	cases := []struct {
		filter, topic string
		want          bool
	}{
		{"a/b", "a/b", true},
		{"a/b", "a/b/c", false},
		{"a/+", "a/b", true},
		{"a/+", "a/b/c", false},
		{"a/#", "a", true},
		{"a/#", "a/b/c", true},
		{"+/b", "a/b", true},
		{"+/b", "a/c", false},
		{"#", "x/y", true},
		{"a/+/c", "a//c", true},
		{"a/b", "A/B", false},
	}
	for _, tc := range cases {
		if got := MatchTopic(tc.filter, tc.topic); got != tc.want {
			t.Errorf("MatchTopic(%q,%q)=%v want %v", tc.filter, tc.topic, got, tc.want)
		}
	}
}

func TestExtract(t *testing.T) {
	cases := []struct {
		payload, path, typ string
		want               any
		bad                bool
	}{
		{`{"nested":{"v":42.5}}`, "nested.v", "float64", float64(42.5), false},
		{`{"v":9223372036854775807}`, "v", "int64", "9223372036854775807", false},
		{`{"v":9223372036854775808}`, "v", "int64", nil, true},
		{`{"v":"false"}`, "v", "bool", nil, true},
		{`hello`, "", "text", "hello", false},
		{`{"v":null}`, "v", "float64", nil, true},
		{`{"v":3} {}`, "v", "int32", nil, true},
	}
	for _, tc := range cases {
		value, err := Extract([]byte(tc.payload), Source{Topic: "test/topic", JSONPath: tc.path}, tc.typ)
		if (err != nil) != tc.bad || (!tc.bad && value != tc.want) {
			t.Errorf("%q: %v %v", tc.payload, value, err)
		}
	}
	if ValidateOptions(Options{Broker: "tcp://u:p@localhost:1883", TimeoutMS: 1000, AllowInsecure: true}) == nil {
		t.Fatal("credentials accepted")
	}
}
