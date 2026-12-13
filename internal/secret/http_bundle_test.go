package secret

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func bundleBox(t *testing.T) *Box {
	t.Helper()
	box, e := New(bytes.Repeat([]byte{3}, 32))
	if e != nil {
		t.Fatal(e)
	}
	return box
}

// D02: the version-2 envelope round-trips credentials plus sensitive header
// values and stays bound to the connection id.
func TestHTTPBundleRoundTrip(t *testing.T) {
	box := bundleBox(t)
	id := strings.Repeat("a", 32)
	cases := []HTTPBundle{
		{Headers: []HTTPHeader{{Name: "X-API-KEY", Value: "v1"}, {Name: "X-Auth-Token", Value: "v2"}}},
		{Credentials: HTTPCredentials{Mode: "bearer", Token: "t"}, Headers: []HTTPHeader{{Name: "X-API-KEY", Value: "v"}}},
		{Credentials: HTTPCredentials{Mode: "basic", Username: "u", Password: "p"}, Headers: []HTTPHeader{{Name: "X-Secret", Value: "s"}}},
	}
	for _, in := range cases {
		sealed, e := box.SealHTTPBundle(id, in)
		if e != nil {
			t.Fatalf("seal %+v: %v", in, e)
		}
		got, e := box.OpenHTTPBundle(id, sealed)
		if e != nil {
			t.Fatalf("open: %v", e)
		}
		if !reflect.DeepEqual(got, in) {
			t.Fatalf("round trip: %+v != %+v", got, in)
		}
		if _, e = box.OpenHTTPBundle(strings.Repeat("b", 32), sealed); e == nil {
			t.Fatal("bundle opened under another connection id")
		}
		sealed[len(sealed)-1] ^= 1
		if _, e = box.OpenHTTPBundle(id, sealed); e == nil {
			t.Fatal("tampered bundle accepted")
		}
	}
}

// D02: a credential-only bundle keeps the version-1 layout so existing databases
// keep opening, and the legacy accessor cannot silently drop header values.
func TestHTTPBundleVersionCompatibility(t *testing.T) {
	box := bundleBox(t)
	id := strings.Repeat("c", 32)
	legacy, e := box.SealHTTP(id, HTTPCredentials{Mode: "bearer", Token: "t"})
	if e != nil {
		t.Fatal(e)
	}
	got, e := box.OpenHTTPBundle(id, legacy)
	if e != nil {
		t.Fatalf("v1 bundle: %v", e)
	}
	if got.Credentials.Token != "t" || len(got.Headers) != 0 {
		t.Fatalf("v1 projection: %+v", got)
	}
	credentials, e := box.OpenHTTP(id, legacy)
	if e != nil || credentials.Token != "t" {
		t.Fatalf("legacy open: %+v %v", credentials, e)
	}
	headers, e := box.SealHTTPBundle(id, HTTPBundle{Headers: []HTTPHeader{{Name: "X-API-KEY", Value: "v"}}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = box.OpenHTTP(id, headers); e == nil {
		t.Fatal("legacy accessor silently dropped header values")
	}
}

// D02: the HTTP bundle envelope stays separate from the MQTT/OPC UA contexts.
func TestHTTPBundleCrossProtocolIsolation(t *testing.T) {
	box := bundleBox(t)
	id := strings.Repeat("d", 32)
	bundle, e := box.SealHTTPBundle(id, HTTPBundle{Headers: []HTTPHeader{{Name: "X-API-KEY", Value: "v"}}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = box.OpenMQTT(id, bundle); e == nil {
		t.Fatal("HTTP bundle opened as MQTT credentials")
	}
	mqttSealed, e := box.SealMQTT(id, MQTTCredentials{Username: "u", Password: "p"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = box.OpenHTTPBundle(id, mqttSealed); e == nil {
		t.Fatal("MQTT payload opened as HTTP bundle")
	}
}

// D02: malformed bundles are rejected before anything can be stored.
func TestHTTPBundleValidation(t *testing.T) {
	box := bundleBox(t)
	id := strings.Repeat("e", 32)
	tooMany := HTTPBundle{}
	for i := 0; i < maxHTTPHeaderCount+1; i++ {
		tooMany.Headers = append(tooMany.Headers, HTTPHeader{Name: "X-H-" + string(rune(65+i)), Value: "v"})
	}
	for _, bad := range []HTTPBundle{
		{},
		tooMany,
		{Headers: []HTTPHeader{{Name: "X-API-KEY", Value: "a"}, {Name: "x-api-key", Value: "b"}}},
		{Headers: []HTTPHeader{{Name: "X-API-KEY", Value: "a\r\nb"}}},
		{Headers: []HTTPHeader{{Name: "X API KEY", Value: "a"}}},
		{Credentials: HTTPCredentials{Mode: "bearer", Token: ""}, Headers: []HTTPHeader{{Name: "X-API-KEY", Value: "v"}}},
	} {
		if _, e := box.SealHTTPBundle(id, bad); e == nil {
			t.Fatalf("invalid bundle accepted: %+v", bad)
		}
	}
	if _, e := (*Box)(nil).SealHTTPBundle(id, HTTPBundle{Headers: []HTTPHeader{{Name: "X-API-KEY", Value: "v"}}}); e == nil {
		t.Fatal("nil box accepted")
	}
}
