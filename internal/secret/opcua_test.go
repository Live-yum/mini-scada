package secret

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestOPCUACredentialsBindingAndTamper(t *testing.T) {
	box, _ := FromBase64(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	other, _ := FromBase64(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32)))
	id, otherID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	creds := OPCUACredentials{Username: "opc-user", Password: "sample-password", ClientKey: "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----\n"}
	first, err := box.SealOPCUA(id, creds)
	if err != nil {
		t.Fatal(err)
	}
	second, err := box.SealOPCUA(id, creds)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, second) || bytes.Contains(first, []byte(creds.Password)) || bytes.Contains(first, []byte(creds.Username)) {
		t.Fatal("ciphertext repeated or contained plaintext")
	}
	opened, err := box.OpenOPCUA(id, first)
	if err != nil || opened != creds {
		t.Fatalf("round trip failed: %v", err)
	}
	for _, tc := range []struct {
		box  *Box
		id   string
		data []byte
	}{
		{box, otherID, first}, {other, id, first}, {nil, id, first}, {box, "bad-id", first},
	} {
		got, err := tc.box.OpenOPCUA(tc.id, tc.data)
		if !errors.Is(err, ErrOPCUAUnavailable) || got != (OPCUACredentials{}) {
			t.Fatalf("wrong key/context returned data: %v", err)
		}
	}
	for _, index := range []int{0, 1, len(first) / 2, len(first) - 1} {
		changed := append([]byte(nil), first...)
		changed[index] ^= 1
		got, err := box.OpenOPCUA(id, changed)
		if !errors.Is(err, ErrOPCUAUnavailable) || got != (OPCUACredentials{}) {
			t.Fatalf("tamper %d accepted: %v", index, err)
		}
	}
	// Valid ciphertext from another protocol cannot be moved into OPC UA.
	foreign, err := box.Seal("connection:"+id+":mqtt:credentials", []byte{1, 0, 1, 0, 1, 'a', 'b'})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = box.OpenOPCUA(id, foreign); !errors.Is(err, ErrOPCUAUnavailable) {
		t.Fatal("foreign protocol accepted")
	}
	for _, format := range []string{"%v", "%+v", "%#v"} {
		if s := fmt.Sprintf(format, creds); strings.Contains(s, creds.Username) || strings.Contains(s, creds.Password) {
			t.Fatal("formatted credentials leaked")
		}
	}
}

func TestOPCUACredentialsValidation(t *testing.T) {
	box, _ := New(make([]byte, 32))
	id := strings.Repeat("a", 32)
	bad := []OPCUACredentials{{}, {Username: "u"}, {Password: "p"}, {Username: "a\x00b", Password: "p"}, {Username: string([]byte{0xff}), Password: "p"}, {Username: "u", Password: strings.Repeat("x", maxCredentialBytes+1)}}
	for _, creds := range bad {
		if _, err := box.SealOPCUA(id, creds); !errors.Is(err, ErrOPCUAInvalid) {
			t.Fatalf("invalid credentials accepted: %v", err)
		}
	}
	if _, err := box.SealOPCUA(strings.Repeat("A", 32), OPCUACredentials{Username: "u", Password: "p"}); !errors.Is(err, ErrOPCUAInvalid) {
		t.Fatal("invalid connection ID accepted")
	}
	var nilBox *Box
	if _, err := nilBox.SealOPCUA(id, OPCUACredentials{Username: "u", Password: "p"}); !errors.Is(err, ErrOPCUAUnavailable) {
		t.Fatal("missing key accepted")
	}
}
