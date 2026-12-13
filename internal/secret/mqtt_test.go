package secret

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestMasterKeyParsing(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	if _, err := FromBase64(key); err != nil {
		t.Fatal(err)
	}
	if _, err := FromBase64(""); !errors.Is(err, ErrMasterKeyMissing) {
		t.Fatalf("empty key: %v", err)
	}
	for _, input := range []string{key + "\n", " " + key, key[:43], strings.Repeat("a", 44), base64.StdEncoding.EncodeToString(make([]byte, 31)), strings.Repeat("!", 44), key[:42] + "B="} {
		if _, err := FromBase64(input); !errors.Is(err, ErrMasterKeyInvalid) {
			t.Fatalf("invalid key accepted or wrong error: %v", err)
		}
	}
}

func TestMQTTCredentialsBindingAndTamper(t *testing.T) {
	box, _ := FromBase64(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	other, _ := FromBase64(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32)))
	id, otherID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	creds := MQTTCredentials{Username: "测试用户", Password: "sample-password"}
	first, err := box.SealMQTT(id, creds)
	if err != nil {
		t.Fatal(err)
	}
	second, err := box.SealMQTT(id, creds)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, second) || bytes.Contains(first, []byte(creds.Password)) || bytes.Contains(first, []byte(creds.Username)) {
		t.Fatal("ciphertext repeated or contained plaintext")
	}
	opened, err := box.OpenMQTT(id, first)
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
		got, err := tc.box.OpenMQTT(tc.id, tc.data)
		if !errors.Is(err, ErrMQTTUnavailable) || got != (MQTTCredentials{}) {
			t.Fatalf("wrong key/context returned data: %v", err)
		}
	}
	for _, index := range []int{0, 1, len(first) / 2, len(first) - 1} {
		changed := append([]byte(nil), first...)
		changed[index] ^= 1
		got, err := box.OpenMQTT(id, changed)
		if !errors.Is(err, ErrMQTTUnavailable) || got != (MQTTCredentials{}) {
			t.Fatalf("tamper %d accepted: %v", index, err)
		}
	}
	// Valid ciphertext from another protocol/field cannot be moved into MQTT.
	foreign, err := box.Seal("connection:"+id+":http:credentials", []byte{1, 0, 1, 0, 1, 'a', 'b'})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = box.OpenMQTT(id, foreign); !errors.Is(err, ErrMQTTUnavailable) {
		t.Fatal("foreign protocol accepted")
	}
	foreign, err = box.Seal("connection:"+id+":mqtt:password", []byte{1, 0, 1, 0, 1, 'a', 'b'})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = box.OpenMQTT(id, foreign); !errors.Is(err, ErrMQTTUnavailable) {
		t.Fatal("foreign field accepted")
	}
	for _, format := range []string{"%v", "%+v", "%#v"} {
		if s := fmt.Sprintf(format, creds); strings.Contains(s, creds.Username) || strings.Contains(s, creds.Password) {
			t.Fatal("formatted credentials leaked")
		}
	}
}

func TestMQTTCredentialsValidation(t *testing.T) {
	box, _ := New(make([]byte, 32))
	id := strings.Repeat("a", 32)
	bad := []MQTTCredentials{{}, {Username: "u"}, {Password: "p"}, {Username: "a\x00b", Password: "p"}, {Username: string([]byte{0xff}), Password: "p"}, {Username: "u", Password: strings.Repeat("x", maxCredentialBytes+1)}}
	for _, creds := range bad {
		if _, err := box.SealMQTT(id, creds); !errors.Is(err, ErrMQTTInvalid) {
			t.Fatalf("invalid credentials accepted: %v", err)
		}
	}
	if _, err := box.SealMQTT(strings.Repeat("A", 32), MQTTCredentials{Username: "u", Password: "p"}); !errors.Is(err, ErrMQTTInvalid) {
		t.Fatal("invalid connection ID accepted")
	}
	var nilBox *Box
	if _, err := nilBox.SealMQTT(id, MQTTCredentials{Username: "u", Password: "p"}); !errors.Is(err, ErrMQTTUnavailable) {
		t.Fatal("missing key accepted")
	}
	for _, plain := range [][]byte{{}, {2, 0, 1, 0, 1, 'u', 'p'}, {1, 0, 1, 0, 2, 'u', 'p'}, {1, 0, 1, 0, 1, 0, 'p'}} {
		sealed, err := box.Seal("connection:"+id+":mqtt:credentials", plain)
		if err != nil {
			t.Fatal(err)
		}
		if value, err := box.OpenMQTT(id, sealed); !errors.Is(err, ErrMQTTUnavailable) || value != (MQTTCredentials{}) {
			t.Fatal("malformed payload accepted")
		}
	}
}
