package secret

import (
	"bytes"
	"strings"
	"testing"
)

func TestHTTPRejectsCrossProtocolPayload(t *testing.T) {
	box, e := New(bytes.Repeat([]byte{9}, 32))
	if e != nil {
		t.Fatal(e)
	}
	id := strings.Repeat("c", 32)
	mqttSealed, e := box.SealMQTT(id, MQTTCredentials{Username: "u", Password: "p"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = box.OpenHTTP(id, mqttSealed); e == nil {
		t.Fatal("MQTT payload opened as HTTP credentials")
	}
	httpSealed, e := box.SealHTTP(id, HTTPCredentials{Mode: "bearer", Token: "t"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = box.OpenMQTT(id, httpSealed); e == nil {
		t.Fatal("HTTP payload opened as MQTT credentials")
	}
}

func TestHTTPCredentialsRoundTripAndBinding(t *testing.T) {
	box, e := New(bytes.Repeat([]byte{7}, 32))
	if e != nil {
		t.Fatal(e)
	}
	id := strings.Repeat("a", 32)
	for _, in := range []HTTPCredentials{
		{Mode: "bearer", Token: "token-value"},
		{Mode: "basic", Username: "user", Password: "pass"},
	} {
		sealed, e := box.SealHTTP(id, in)
		if e != nil {
			t.Fatal(e)
		}
		got, e := box.OpenHTTP(id, sealed)
		if e != nil || got != in {
			t.Fatalf("round trip %+v: %+v %v", in, got, e)
		}
		// A different connection ID must not authenticate the payload.
		if _, e = box.OpenHTTP(strings.Repeat("b", 32), sealed); e == nil {
			t.Fatal("payload opened under another connection id")
		}
		sealed[len(sealed)-1] ^= 1
		if _, e = box.OpenHTTP(id, sealed); e == nil {
			t.Fatal("tampered payload accepted")
		}
	}
	for _, bad := range []HTTPCredentials{
		{Mode: "bearer"},
		{Mode: "bearer", Token: ""},
		{Mode: "basic", Username: "u"},
		{Mode: "basic", Username: "u", Password: "p", Token: "t"},
		{Mode: "digest", Token: "t"},
	} {
		if _, e := box.SealHTTP(id, bad); e == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
