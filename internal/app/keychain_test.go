package app

import (
	"errors"
	"testing"

	"github.com/vinh0809it/ccsync/internal/crypto"
	"github.com/vinh0809it/ccsync/internal/testutil"
)

// TestSavedPassphrase: a store opens with the passphrase saved in the
// keychain (a test double here); a stale one is dropped, and forgetting
// the store drops it too.
func TestSavedPassphrase(t *testing.T) {
	remote := testutil.Remote(t)
	_, c := machine(t, remote)
	m := Stores{}
	if _, err := m.UnlockSaved(""); !errors.Is(err, ErrNoSavedPassphrase) {
		t.Fatalf("nothing saved yet: %v", err)
	}
	if err := m.Remember("", pass, true); err != nil {
		t.Fatal(err)
	}
	if !m.Remembered(c.Entry) {
		t.Fatal("not remembered after saving")
	}
	if _, err := m.UnlockSaved("test"); err != nil {
		t.Fatalf("unlock with the saved passphrase: %v", err)
	}

	// A saved passphrase that no longer opens the store is removed.
	if err := m.Remember("", "stale", true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.UnlockSaved(""); !errors.Is(err, crypto.ErrWrongPassphrase) {
		t.Fatalf("stale saved passphrase: %v", err)
	}
	if m.Remembered(c.Entry) {
		t.Fatal("a stale saved passphrase was kept")
	}

	// Remember(off) and Forget delete it.
	m.Remember("", pass, true)
	if m.Remember("", "", false); m.Remembered(c.Entry) {
		t.Fatal("still remembered after turning it off")
	}
	m.Remember("", pass, true)
	if err := m.Forget("test"); err != nil {
		t.Fatal(err)
	}
	if m.Remembered(c.Entry) {
		t.Fatal("still remembered after forgetting the store")
	}
}
