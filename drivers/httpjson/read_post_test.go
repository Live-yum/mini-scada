package httpjson

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadOnlyPostWithBodyAndHeaders(t *testing.T) {
	var gotMethod, gotBody, gotProject string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		gotProject = r.Header.Get("X-ProjectID")
		_, _ = w.Write([]byte(`{"v":123}`))
	}))
	defer srv.Close()
	o := Options{
		URL:           srv.URL,
		Method:        "POST",
		Body:          `{"query":{"point":"temp"}}`,
		Headers:       []Header{{Name: "X-ProjectID", Value: "iotopo"}},
		TimeoutMS:     1000,
		AllowedCIDRs:  []string{"127.0.0.1/32"},
		AllowInsecure: true,
	}
	s, e := Read(context.Background(), o, Source{JSONPath: "v"}, "int32")
	if e != nil || s.Value != int32(123) {
		t.Fatalf("read: %v %v", s, e)
	}
	if gotMethod != "POST" || gotBody != `{"query":{"point":"temp"}}` || gotProject != "iotopo" {
		t.Fatalf("request mismatch: method=%q body=%q project=%q", gotMethod, gotBody, gotProject)
	}
}

func TestValidateMethodBodyHeaders(t *testing.T) {
	valid := Options{URL: "http://127.0.0.1/", TimeoutMS: 1000, AllowedCIDRs: []string{"127.0.0.1/32"}, AllowInsecure: true}
	// Method must be GET or POST.
	bad := valid
	bad.Method = "PUT"
	if e := ValidateOptions(bad); e == nil {
		t.Fatal("PUT accepted")
	}
	// A body requires POST.
	bad = valid
	bad.Body = `{"a":1}`
	if e := ValidateOptions(bad); e == nil {
		t.Fatal("GET body accepted")
	}
	// Body must be valid JSON.
	bad = valid
	bad.Method = "POST"
	bad.Body = "not json"
	if e := ValidateOptions(bad); e == nil {
		t.Fatal("invalid JSON body accepted")
	}
	// Reserved headers are rejected.
	for _, name := range []string{"Authorization", "Host", "Content-Type", "Accept", "Cookie", "Content-Length"} {
		bad = valid
		bad.Headers = []Header{{Name: name, Value: "x"}}
		if e := ValidateOptions(bad); e == nil {
			t.Fatalf("reserved header %q accepted", name)
		}
	}
	// CRLF injection is rejected.
	bad = valid
	bad.Headers = []Header{{Name: "X-Test", Value: "a\r\nb"}}
	if e := ValidateOptions(bad); e == nil {
		t.Fatal("CRLF header value accepted")
	}
	// Invalid header name is rejected.
	bad = valid
	bad.Headers = []Header{{Name: "X Bad Name", Value: "x"}}
	if e := ValidateOptions(bad); e == nil {
		t.Fatal("invalid header name accepted")
	}
	// A normal application header is accepted.
	good := valid
	good.Headers = []Header{{Name: "X-ProjectID", Value: "iotopo"}}
	if e := ValidateOptions(good); e != nil {
		t.Fatalf("valid header rejected: %v", e)
	}
}

func TestPostBodyBounded(t *testing.T) {
	valid := Options{URL: "http://127.0.0.1/", Method: "POST", TimeoutMS: 1000, AllowedCIDRs: []string{"127.0.0.1/32"}, AllowInsecure: true}
	bad := valid
	bad.Body = `{"v":"` + strings.Repeat("a", 70000) + `"}`
	if e := ValidateOptions(bad); e == nil {
		t.Fatal("oversized body accepted")
	}
}
