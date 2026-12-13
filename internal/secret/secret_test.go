package secret

import (
	"bytes"
	"testing"
)

func TestAuthenticatedEncryption(t *testing.T) {
	box, err := New(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("example username and password")
	first, err := box.Seal("connection:123:credentials", plain)
	if err != nil {
		t.Fatal(err)
	}
	second, err := box.Seal("connection:123:credentials", plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, second) || bytes.Contains(first, plain) {
		t.Fatal("ciphertext leaks or repeats plaintext")
	}
	decoded, err := box.Open("connection:123:credentials", first)
	if err != nil || !bytes.Equal(decoded, plain) {
		t.Fatalf("round trip failed: %v", err)
	}
	if _, err = box.Open("connection:other:credentials", first); err == nil {
		t.Fatal("different context accepted")
	}
	other, _ := New(bytes.Repeat([]byte{2}, 32))
	if _, err = other.Open("connection:123:credentials", first); err == nil {
		t.Fatal("wrong key accepted")
	}
	for _, at := range []int{0, 1, len(first) - 1} {
		altered := append([]byte(nil), first...)
		altered[at] ^= 1
		if _, err = box.Open("connection:123:credentials", altered); err == nil {
			t.Fatalf("alteration at %d accepted", at)
		}
	}
	for i := 0; i < len(first); i++ {
		if _, err = box.Open("connection:123:credentials", first[:i]); err == nil {
			t.Fatalf("truncation at %d accepted", i)
		}
	}
}

func TestRejectInvalidInputs(t *testing.T) {
	if _, err := New(make([]byte, 31)); err == nil {
		t.Fatal("invalid key accepted")
	}
	box, _ := New(make([]byte, 32))
	if _, err := box.Seal("", []byte("secret")); err == nil {
		t.Fatal("empty context accepted")
	}
	if _, err := box.Seal("context", make([]byte, maxSecretSize+1)); err == nil {
		t.Fatal("oversized secret accepted")
	}
	if _, err := box.Open("context", make([]byte, maxSecretSize+100)); err == nil {
		t.Fatal("oversized ciphertext accepted")
	}
}
