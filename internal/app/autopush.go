package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/vinh0809it/ccsync/internal/claudehooks"
	"github.com/vinh0809it/ccsync/internal/keychain"
	"github.com/vinh0809it/ccsync/internal/session"
	"github.com/vinh0809it/ccsync/internal/store"
)

// Auto-push: Claude Code runs `ccsync hook session-end` as a session ends.
// That only queues the session and starts a worker in the background
// (`ccsync hook run`), so closing Claude Code never waits on the network.
// The worker pushes the queue to every store with AutoPush on, unlocked
// with the passphrase saved in the system keychain, as Push would without
// overwriting: a store copy with messages this one lacks is held back for
// the GUI to show.
//
// A session leaves the queue once every store took it (or held it back).
// Whatever the worker didn't finish — the machine shut down, no network —
// stays queued, and the next session start or end (`ccsync hook
// session-start`) or the GUI starts a worker again.

// ErrAutoPushNeedsKeychain means auto-push was asked for a store whose
// passphrase isn't saved: the worker would have no way to unlock it.
var ErrAutoPushNeedsKeychain = errors.New("auto-push needs the passphrase saved on this computer — save it first (ccsync store remember, or tick Remember when unlocking)")

// AutoPushResult is what a worker run did, kept for the GUI and
// `ccsync autopush status`.
type AutoPushResult struct {
	At        time.Time      `json:"at"`
	Pushed    []AutoPushItem `json:"pushed,omitempty"`
	Unchanged int            `json:"unchanged,omitempty"` // already in the store
	// Held were not pushed: the store copy has messages this one lacks
	// (Behind, Diverged or Unknown). Push or pull them by hand.
	Held   []AutoPushItem `json:"held,omitempty"`
	Errors []string       `json:"errors,omitempty"`
	Queued int            `json:"queued"` // left for the next run
}

// AutoPushItem is one session in an AutoPushResult.
type AutoPushItem struct {
	Store    string `json:"store"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Relation string `json:"relation,omitempty"` // of a held session to the store copy
}

func autoPushPaths() (queue, worker, last string, err error) {
	dir, err := store.AutoPushDir()
	if err != nil {
		return "", "", "", err
	}
	return filepath.Join(dir, "queue"), filepath.Join(dir, "worker.lock"), filepath.Join(dir, "last.json"), nil
}

// AutoPushStores lists the stores with auto-push on.
func AutoPushStores() ([]store.Entry, error) {
	reg, err := store.LoadRegistry()
	if err != nil {
		return nil, err
	}
	var on []store.Entry
	for _, e := range reg.Stores {
		if e.AutoPush {
			on = append(on, e)
		}
	}
	return on, nil
}

// Enqueue queues a session that ended in Claude Code for the worker.
func Enqueue(id, transcript string) error {
	if !session.ValidID(id) {
		return fmt.Errorf("not a session id: %q", id)
	}
	queue, _, _, err := autoPushPaths()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(queue, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(queue, id), []byte(transcript), 0o600)
}

// Queued counts the sessions waiting for the worker.
func Queued() (int, error) {
	queue, _, _, err := autoPushPaths()
	if err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(queue)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	n := 0
	for _, e := range entries {
		if session.ValidID(e.Name()) {
			n++
		}
	}
	return n, err
}

// LastAutoPush is the last worker run's result; nil before any.
func LastAutoPush() (*AutoPushResult, error) {
	_, _, last, err := autoPushPaths()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(last)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r AutoPushResult
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, nil // unreadable: as if none
	}
	return &r, nil
}

// SetAutoPush turns auto-push on or off for a store (the current one when
// name is empty), and adds Claude Code's hooks, run by bin, while any store
// has it on — or takes them out when none has.
func (m Stores) SetAutoPush(name string, on bool, bin string) error {
	reg, err := store.LoadRegistry()
	if err != nil {
		return err
	}
	e, err := reg.Get(name)
	if err != nil {
		return err
	}
	if on && !m.Remembered(e) {
		return ErrAutoPushNeedsKeychain
	}
	current := reg.Current
	e.AutoPush = on
	reg.Put(e)
	reg.Current = current // Put makes it current; this isn't a switch
	if err := syncHooks(reg, bin); err != nil {
		return err
	}
	return reg.Save()
}

// syncHooks makes Claude Code's settings hold ccsync's hooks exactly when a
// store in reg has auto-push on.
func syncHooks(reg *store.Registry, bin string) error {
	for _, e := range reg.Stores {
		if e.AutoPush {
			if bin == "" {
				return errors.New("can't tell where ccsync is installed, for Claude Code to run it")
			}
			if err := claudehooks.Install(bin); err != nil {
				return fmt.Errorf("adding ccsync's hooks to Claude Code's settings: %w", err)
			}
			return nil
		}
	}
	if err := claudehooks.Uninstall(); err != nil {
		return fmt.Errorf("taking ccsync's hooks out of Claude Code's settings: %w", err)
	}
	return nil
}

// Executable is this program's path, for Claude Code's hooks to run.
func Executable() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}

// StartAutoPush starts a worker (`bin hook run`) in the background, detached
// so it outlives the process starting it.
func StartAutoPush(bin string) error {
	cmd := exec.Command(bin, "hook", "run")
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// RunAutoPush is the worker: it pushes the queue until it is empty. While
// another worker runs it returns at once (nil result); that one picks up
// what was queued meanwhile.
func (m Stores) RunAutoPush() (*AutoPushResult, error) {
	queue, worker, last, err := autoPushPaths()
	if err != nil {
		return nil, err
	}
	var res *AutoPushResult
	for {
		unlock, ok, err := store.TryLock(worker)
		if err != nil || !ok {
			return res, err
		}
		r, err := m.autoPushOnce(queue)
		unlock()
		if err != nil {
			return res, err
		}
		if r != nil {
			res = r
			if data, err := json.MarshalIndent(r, "", "  "); err == nil {
				_ = writeFileAtomic(last, data)
			}
		}
		// Something queued while the lock was held found it taken: its own
		// worker gave up, so look again.
		if n, _ := Queued(); n == 0 || r == nil || len(r.Errors) > 0 {
			return res, nil
		}
	}
}

type queued struct {
	file  string
	mtime time.Time
	s     session.Session
}

// autoPushOnce pushes what is queued now; nil when nothing is.
func (m Stores) autoPushOnce(queue string) (*AutoPushResult, error) {
	entries, err := os.ReadDir(queue)
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(entries) == 0) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	stores, err := AutoPushStores()
	if err != nil {
		return nil, err
	}
	var items []queued
	var all []session.Session // listed once, for sessions moved since they ended
	for _, e := range entries {
		file := filepath.Join(queue, e.Name())
		fi, err := e.Info()
		if err != nil || !session.ValidID(e.Name()) || len(stores) == 0 {
			os.Remove(file) // nothing to push it to
			continue
		}
		path, _ := os.ReadFile(file)
		s, err := session.Load(string(path))
		if err != nil || s.ID != e.Name() {
			if all == nil {
				all, _ = session.ListAll()
			}
			found := false
			for _, a := range all {
				if a.ID == e.Name() {
					s, found = a, true
					break
				}
			}
			if !found { // deleted since
				os.Remove(file)
				continue
			}
		}
		items = append(items, queued{file, fi.ModTime(), s})
	}
	if len(items) == 0 {
		return nil, nil
	}
	sessions := make([]session.Session, len(items))
	for i, it := range items {
		sessions[i] = it.s
	}
	res := &AutoPushResult{At: time.Now().UTC()}
	done := true // every store took the queue
	for _, e := range stores {
		if err := m.autoPushTo(e, sessions, res); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", e.Name, err))
			done = false
		}
	}
	for _, it := range items {
		// Unless it ended again meanwhile: then that is still to push.
		if fi, err := os.Stat(it.file); done && err == nil && fi.ModTime().Equal(it.mtime) {
			os.Remove(it.file)
		}
	}
	res.Queued, _ = Queued()
	return res, nil
}

func (m Stores) autoPushTo(e store.Entry, sessions []session.Session, res *AutoPushResult) error {
	pass, ok := keychain.Get(keychainKey(e))
	if !ok {
		return ErrNoSavedPassphrase
	}
	st := m.open(e)
	unlock, err := st.Lock()
	if err != nil {
		return err
	}
	c, err := unlockStore(e, st, pass)
	unlock()
	if err != nil {
		return err
	}
	// The sessions have just ended, so they look active: push them anyway.
	r, err := c.Push(sessions, "", PushOptions{IncludeActive: true})
	if err != nil {
		return err
	}
	for _, p := range r.Pushed {
		res.Pushed = append(res.Pushed, AutoPushItem{Store: e.Name, ID: p.SessionID, Title: p.Title})
	}
	res.Unchanged += len(r.Skipped)
	for _, rej := range r.Rejected {
		res.Held = append(res.Held, AutoPushItem{Store: e.Name, ID: rej.Local.ID, Title: rej.Local.Title, Relation: rej.Relation.String()})
	}
	return nil
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
