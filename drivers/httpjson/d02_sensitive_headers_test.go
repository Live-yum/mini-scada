package httpjson

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sensitiveTestOptions(url string) Options {
	return Options{URL: url, TimeoutMS: 1000, AllowedCIDRs: []string{"127.0.0.1/32"}}
}

// D02: credential-shaped header names are sensitive case-insensitively and an
// explicit marker can promote any header.
func TestSensitiveHeaderClassification(t *testing.T) {
	for _, name := range []string{"X-API-KEY", "x-api-key", "Authorization", "X-Auth-Token", "X-Client-Secret", "X-Password", "Cookie", "X-Credential-Id"} {
		if !IsSensitiveHeaderName(name) {
			t.Fatalf("%q not classified sensitive", name)
		}
	}
	for _, name := range []string{"X-ProjectID", "X-Request-ID", "X-Trace"} {
		if IsSensitiveHeaderName(name) {
			t.Fatalf("%q wrongly classified sensitive", name)
		}
	}
	if !IsSensitiveHeader(Header{Name: "X-ProjectID", Secret: true}) {
		t.Fatal("explicit secret marker not honored")
	}
}

// D02: a persisted sensitive value is rejected; it may only be stored with the
// secret marker and no value, and only over HTTPS.
func TestSensitiveHeaderStoredValidation(t *testing.T) {
	https := sensitiveTestOptions("https://127.0.0.1:8443/")
	plaintext := https
	plaintext.Headers = []Header{{Name: "X-API-KEY", Value: "synthetic-sentinel"}}
	if e := ValidateOptions(plaintext); e == nil {
		t.Fatal("plaintext sensitive header accepted by stored validation")
	}
	stored := https
	stored.Headers = []Header{{Name: "X-API-KEY", Secret: true}}
	if e := ValidateOptions(stored); e != nil {
		t.Fatalf("encrypted sensitive header rejected: %v", e)
	}
	plainHTTP := sensitiveTestOptions("http://127.0.0.1:8080/")
	plainHTTP.AllowInsecure = true
	plainHTTP.Headers = stored.Headers
	if e := ValidateOptions(plainHTTP); e == nil {
		t.Fatal("sensitive header accepted over plaintext HTTP")
	}
	// Input validation allows the write-only plaintext on the request side.
	input := https
	input.Headers = []Header{{Name: "X-API-KEY", Value: "write-only-value"}}
	if e := ValidateInputOptions(input); e != nil {
		t.Fatalf("input sensitive header rejected: %v", e)
	}
	inputHTTP := plainHTTP
	inputHTTP.Headers = []Header{{Name: "X-API-KEY", Value: "write-only-value"}}
	if e := ValidateInputOptions(inputHTTP); e == nil {
		t.Fatal("input sensitive header accepted over plaintext HTTP")
	}
	dup := https
	dup.Headers = []Header{{Name: "X-API-KEY", Secret: true}, {Name: "x-api-key", Secret: true}}
	if e := ValidateOptions(dup); e == nil {
		t.Fatal("duplicate header names accepted")
	}
}

// D02: the stored projection drops the value and reports hasSecret on reads.
func TestSensitiveHeaderStoredProjection(t *testing.T) {
	in := sensitiveTestOptions("https://127.0.0.1:8443/")
	in.Headers = []Header{{Name: "X-API-KEY", Value: "synthetic-sentinel"}, {Name: "X-ProjectID", Value: "p"}}
	stored := NormalizeStoredOptions(in)
	if len(stored.Headers) != 2 || stored.Headers[0].Name != "X-API-KEY" || stored.Headers[0].Secret != true || stored.Headers[0].Value != "" {
		t.Fatalf("stored projection: %+v", stored.Headers)
	}
	if stored.Headers[1].Secret {
		t.Fatalf("ordinary header marked secret: %+v", stored.Headers[1])
	}
	encoded := mustJSON(t, stored)
	if strings.Contains(encoded, "synthetic-sentinel") {
		t.Fatal("stored projection leaked the value")
	}
	redacted := RedactOptionHeaders(stored, func(name string) bool { return strings.EqualFold(name, "X-API-KEY") })
	if !redacted.Headers[0].HasSecret {
		t.Fatalf("hasSecret not projected: %+v", redacted.Headers)
	}
	if redacted.Headers[1].HasSecret {
		t.Fatal("ordinary header reported hasSecret")
	}
}

// D02: the TLS request carries the real sealed header value and the driver
// refuses undeclared or missing header credentials.
func TestSensitiveHeaderSentOverTLS(t *testing.T) {
	var gotKey, gotProject, gotAuth string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-KEY")
		gotProject = r.Header.Get("X-ProjectID")
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"v":7}`))
	}))
	defer srv.Close()
	var certPEM strings.Builder
	if e := pem.Encode(&certPEM, &pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}); e != nil {
		t.Fatal(e)
	}
	o := Options{URL: srv.URL, TimeoutMS: 2000, AllowedCIDRs: []string{"127.0.0.1/32"}, CAPEM: certPEM.String(), Headers: []Header{{Name: "X-ProjectID", Value: "p"}, {Name: "X-API-KEY", Secret: true}}}
	credentials := &Credentials{Headers: []Header{{Name: "X-API-KEY", Value: "sealed-value"}}}
	s, e := ReadWithCredentials(context.Background(), o, credentials, Source{JSONPath: "v"}, "int32")
	if e != nil || s.Value != int32(7) {
		t.Fatalf("read: %v %v", s, e)
	}
	if gotKey != "sealed-value" || gotProject != "p" || gotAuth != "" {
		t.Fatalf("request headers: key=%q project=%q auth=%q", gotKey, gotProject, gotAuth)
	}
	// A declared secret header without a credential value must fail, not silently
	// send a request with the credential missing.
	if _, e = ReadWithCredentials(context.Background(), o, nil, Source{JSONPath: "v"}, "int32"); e == nil {
		t.Fatal("missing secret header credential accepted")
	}
	// Credentials for an undeclared header are refused.
	if _, e = ReadWithCredentials(context.Background(), o, &Credentials{Headers: []Header{{Name: "X-Else", Value: "v"}}}, Source{JSONPath: "v"}, "int32"); e == nil {
		t.Fatal("undeclared header credential accepted")
	}
	// The stored options never expose the secret to a plain GET payload.
	if strings.Contains(mustJSON(t, o), "sealed-value") {
		t.Fatal("stored options contained the secret value")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
