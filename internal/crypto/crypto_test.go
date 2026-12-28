package crypto

import (
	"bytes"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	plain := []byte(`{"type":"user","cwd":"/home/alice/project"}` + "\nsecond line with unicode: xin chào\n")
	blob, err := Encrypt("correct horse", plain)
	if err != nil {
		t.Fatal(err)
	}
	// Strings long enough that random ciphertext (age's base64 header
	// included) never holds them by chance, as it may a short one.
	if bytes.Contains(blob, []byte("/home/alice/project")) || bytes.Contains(blob, []byte("xin chào")) {
		t.Fatal("ciphertext leaks plaintext")
	}
	got, err := Decrypt("correct horse", blob)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatal("round-trip mismatch")
	}
}

func TestWrongPassphraseFails(t *testing.T) {
	blob, err := Encrypt("right", []byte("data"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Decrypt("wrong", blob); err == nil {
		t.Fatal("decrypt with wrong passphrase should fail")
	}
}

func TestKeyWrapAndEncrypt(t *testing.T) {
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := key.Wrap("store pass")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UnwrapKey("wrong", wrapped); err == nil {
		t.Fatal("wrong passphrase unwrapped the key")
	}
	again, err := UnwrapKey("store pass", wrapped)
	if err != nil {
		t.Fatal(err)
	}

	plain := []byte("transcript with API_KEY=hunter2")
	blob, err := key.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("hunter2")) {
		t.Fatal("ciphertext leaks plaintext")
	}
	got, err := again.Decrypt(blob)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("unwrapped key can't decrypt: %v", err)
	}
	other, _ := NewKey()
	if _, err := other.Decrypt(blob); err == nil {
		t.Fatal("a different key decrypted the blob")
	}
}
