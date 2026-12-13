package httpjson

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadBoundedAndReadOnly(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet {
			t.Errorf("unexpected method %s", r.Method)
		}
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/target", http.StatusFound)
		case "/large":
			_, _ = w.Write([]byte(strings.Repeat("0", maxBody+1)))
		case "/slow":
			time.Sleep(500 * time.Millisecond)
			_, _ = w.Write([]byte(`1`))
		default:
			_, _ = w.Write([]byte(`{"sensors":{"temperature":42.5,"counter":9223372036854775807}}`))
		}
	}))
	defer srv.Close()
	o := Options{URL: srv.URL, TimeoutMS: 1000, AllowedCIDRs: []string{"127.0.0.1/32"}, AllowInsecure: true}
	s, e := Read(context.Background(), o, Source{JSONPath: "sensors.temperature"}, "float64")
	if e != nil || s.Value != 42.5 {
		t.Fatalf("value %v %v", s, e)
	}
	s, e = Read(context.Background(), o, Source{JSONPath: "sensors.counter"}, "int64")
	if e != nil || s.Value != "9223372036854775807" {
		t.Fatalf("int64 %v %v", s, e)
	}
	before := requests.Load()
	o.URL = srv.URL + "/redirect"
	if _, e = Read(context.Background(), o, Source{}, "int32"); e == nil {
		t.Fatal("redirect accepted")
	}
	if requests.Load() != before+1 {
		t.Fatal("followed redirect")
	}
	o.URL = srv.URL + "/large"
	if _, e = Read(context.Background(), o, Source{}, "text"); e == nil {
		t.Fatal("oversized body accepted")
	}
	o.URL = srv.URL + "/slow"
	o.TimeoutMS = 100
	if _, e = Read(context.Background(), o, Source{}, "int32"); e == nil {
		t.Fatal("timeout ignored")
	}
	o.URL = srv.URL
	o.TimeoutMS = 1000
	o.AllowedCIDRs = []string{"192.0.2.0/24"}
	before = requests.Load()
	if _, e = Read(context.Background(), o, Source{}, "text"); e == nil {
		t.Fatal("unauthorized network accepted")
	}
	if requests.Load() != before {
		t.Fatal("unauthorized address contacted")
	}
}
func TestCustomCATrust(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"v":7}`))
	}))
	defer srv.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	o := Options{URL: srv.URL, TimeoutMS: 2000, AllowedCIDRs: []string{"127.0.0.1/32"}, CAPEM: string(ca)}
	s, e := Read(context.Background(), o, Source{JSONPath: "v"}, "int32")
	if e != nil || s.Value != int32(7) {
		t.Fatalf("custom CA read: %v %v", s, e)
	}
	o.CAPEM = ""
	if _, e = Read(context.Background(), o, Source{JSONPath: "v"}, "int32"); e == nil {
		t.Fatal("untrusted certificate accepted")
	}
	if e = ValidateOptions(Options{URL: "http://127.0.0.1/", TimeoutMS: 1000, AllowedCIDRs: []string{"127.0.0.1/32"}, AllowInsecure: true, CAPEM: string(ca)}); e == nil {
		t.Fatal("CA on plaintext accepted")
	}
	o.CAPEM = "not a pem"
	if _, e = Read(context.Background(), o, Source{JSONPath: "v"}, "int32"); e == nil {
		t.Fatal("invalid CA PEM accepted")
	}
}
func TestCredentialHeaders(t *testing.T) {
	var want string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want != "" && r.Header.Get("Authorization") != want {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"v":1}`))
	}))
	defer srv.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	base := Options{URL: srv.URL, TimeoutMS: 2000, AllowedCIDRs: []string{"127.0.0.1/32"}, CAPEM: string(ca)}
	want = "Bearer token-value"
	bearer := base
	bearer.AuthMode = "bearer"
	if _, e := ReadWithCredentials(context.Background(), bearer, &Credentials{Mode: "bearer", Token: "token-value"}, Source{JSONPath: "v"}, "int32"); e != nil {
		t.Fatalf("bearer: %v", e)
	}
	want = "Basic dXNlcjpwYXNz"
	basic := base
	basic.AuthMode = "basic"
	if _, e := ReadWithCredentials(context.Background(), basic, &Credentials{Mode: "basic", Username: "user", Password: "pass"}, Source{JSONPath: "v"}, "int32"); e != nil {
		t.Fatalf("basic: %v", e)
	}
	// Missing or mismatched runtime credentials fail before any request.
	if _, e := ReadWithCredentials(context.Background(), bearer, nil, Source{JSONPath: "v"}, "int32"); e == nil {
		t.Fatal("missing bearer credentials accepted")
	}
	if _, e := ReadWithCredentials(context.Background(), bearer, &Credentials{Mode: "basic", Username: "u", Password: "p"}, Source{JSONPath: "v"}, "int32"); e == nil {
		t.Fatal("mismatched credential mode accepted")
	}
	// Credentials are only permitted over HTTPS.
	if e := ValidateOptions(Options{URL: "http://127.0.0.1/", TimeoutMS: 1000, AllowedCIDRs: []string{"127.0.0.1/32"}, AllowInsecure: true, AuthMode: "bearer"}); e == nil {
		t.Fatal("plaintext credentials accepted")
	}
}

func TestValidationAndParsing(t *testing.T) {
	if e := ValidateOptions(Options{URL: "http://localhost/", TimeoutMS: 1000, AllowedCIDRs: []string{"127.0.0.1/32"}}); e == nil {
		t.Fatal("plaintext without opt-in accepted")
	}
	if e := ValidateOptions(Options{URL: "http://localhost/?token=secret", TimeoutMS: 1000, AllowedCIDRs: []string{"127.0.0.1/32"}, AllowInsecure: true}); e == nil {
		t.Fatal("query string accepted")
	}
	for _, o := range []Options{{URL: "http://localhost/", TimeoutMS: 1}, {URL: "http://user:pass@localhost/", TimeoutMS: 1, AllowedCIDRs: []string{"127.0.0.1/32"}}, {URL: "file:///etc/passwd", TimeoutMS: 1, AllowedCIDRs: []string{"127.0.0.1/32"}}, {URL: "http://localhost/", TimeoutMS: 1, AllowedCIDRs: []string{"invalid"}}} {
		if e := ValidateOptions(o); e == nil {
			t.Fatalf("accepted %+v", o)
		}
	}
	for _, payload := range []string{`{"n":null}`, `{"n":1} {"n":2}`, `{"n":1e999}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, payload) }))
		o := Options{URL: srv.URL, TimeoutMS: 1000, AllowedCIDRs: []string{"127.0.0.1/32"}, AllowInsecure: true}
		if _, e := Read(context.Background(), o, Source{JSONPath: "n"}, "float64"); e == nil {
			t.Fatalf("accepted %s", payload)
		}
		srv.Close()
	}
}
