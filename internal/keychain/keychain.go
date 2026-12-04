// Package keychain keeps store passphrases in the OS's credential store:
// the login Keychain on macOS, Credential Manager on Windows, and the
// Secret Service (GNOME Keyring, KWallet) on Linux.
//
// Saving is opt-in. Where there is no credential store (a Linux machine
// without a desktop session, say) nothing is saved and every lookup misses.
package keychain

import (
	"errors"
	"testing"

	"github.com/zalando/go-keyring"
)

// service names ccsync's entries; each entry's user is a store name.
const service = "ccsync"

func init() {
	// Tests never touch the real keychain.
	if testing.Testing() {
		keyring.MockInit()
	}
}

// Available reports whether this machine has a credential store to use.
func Available() bool {
	_, err := keyring.Get(service, "ccsync-probe")
	return err == nil || errors.Is(err, keyring.ErrNotFound)
}

// Get returns the passphrase saved for a store; ok is false when there is
// none or the credential store can't be reached.
func Get(store string) (passphrase string, ok bool) {
	p, err := keyring.Get(service, store)
	return p, err == nil && p != ""
}

// Set saves a store's passphrase.
func Set(store, passphrase string) error {
	if err := keyring.Set(service, store, passphrase); err != nil {
		return errors.New("couldn't save the passphrase in the system keychain: " + err.Error())
	}
	return nil
}

// Delete removes a store's saved passphrase, if any.
func Delete(store string) error {
	if err := keyring.Delete(service, store); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return err
	}
	return nil
}
