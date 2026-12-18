package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vinh0809it/ccsync/internal/claudehooks"
	"github.com/vinh0809it/ccsync/internal/session"
	"github.com/vinh0809it/ccsync/internal/store"
	"github.com/vinh0809it/ccsync/internal/testutil"
)

const bin = "/opt/ccsync/ccsync"

func TestAutoPushNeedsSavedPassphrase(t *testing.T) {
	machine(t, testutil.Remote(t))
	m := Stores{}
	if err := m.SetAutoPush("", true, bin); !errors.Is(err, ErrAutoPushNeedsKeychain) {
		t.Fatalf("without a saved passphrase: %v", err)
	}
	if ok, _ := claudehooks.Installed(bin); ok {
		t.Fatal("hooks added anyway")
	}
}

// TestAutoPush: sessions queued as they end go to the store; one whose
// store copy has moved on is held back; turning it off takes the hooks out.
func TestAutoPush(t *testing.T) {
	remote := testutil.Remote(t)
	ma, a := machine(t, remote)
	m := Stores{}
	if err := m.Remember("", pass, true); err != nil {
		t.Fatal(err)
	}
	if err := m.SetAutoPush("", true, bin); err != nil {
		t.Fatal(err)
	}
	if ok, err := claudehooks.Installed(bin); !ok || err != nil {
		t.Fatalf("hooks not added: %v %v", ok, err)
	}
	if res, err := m.RunAutoPush(); res != nil || err != nil {
		t.Fatalf("an empty queue: %+v %v", res, err)
	}

	s1 := localSession(t, ma, "75757575-aaaa-bbbb-cccc-000000000001", `{"type":"user","uuid":"u1","message":{"content":"one"}}`)
	s2 := localSession(t, ma, "75757575-aaaa-bbbb-cccc-000000000002", `{"type":"user","uuid":"v1","message":{"content":"two"}}`)
	// Just ended: written a moment ago, which Push alone would hold back.
	for _, s := range []session.Session{s1, s2} {
		if err := Enqueue(s.ID, s.File); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := Queued(); n != 2 {
		t.Fatalf("queued %d", n)
	}
	res, err := m.RunAutoPush()
	if err != nil || res == nil || len(res.Pushed) != 2 || len(res.Errors) != 0 || res.Queued != 0 {
		t.Fatalf("run: %+v %v", res, err)
	}
	if last, _ := LastAutoPush(); last == nil || len(last.Pushed) != 2 {
		t.Fatalf("last result: %+v", last)
	}

	// Another machine continues s1; this one only rewinds it.
	b, clientB := machine(t, remote)
	pulled, err := clientB.Pull(s1.ID, filepath.Join(t.TempDir(), "webapp"), false)
	if err != nil {
		t.Fatal(err)
	}
	appendLine(t, pulled.Target, `{"type":"user","uuid":"u2","message":{"content":"more"}}`)
	sb, _ := session.Load(pulled.Target)
	if _, err := clientB.Push([]session.Session{sb}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	_ = b
	ma.Use(t)
	appendLine(t, s1.File, `{"type":"user","uuid":"u3","message":{"content":"other"}}`)
	Enqueue(s1.ID, s1.File)
	res, err = m.RunAutoPush()
	if err != nil || len(res.Held) != 1 || res.Held[0].Relation != "diverged" || len(res.Pushed) != 0 || res.Queued != 0 {
		t.Fatalf("diverged: %+v %v", res, err)
	}

	// A session moved since it ended is found by its id; one deleted is
	// dropped.
	Enqueue(s2.ID, "/gone/"+s2.ID+".jsonl")
	appendLine(t, s2.File, `{"type":"user","uuid":"v2","message":{"content":"again"}}`)
	Enqueue("75757575-aaaa-bbbb-cccc-000000000009", "/gone/x.jsonl")
	res, err = m.RunAutoPush()
	if err != nil || len(res.Pushed) != 1 || res.Pushed[0].ID != s2.ID || res.Queued != 0 {
		t.Fatalf("moved and deleted: %+v %v", res, err)
	}

	// Not saved any more: auto-push goes off, and the hooks with it.
	if err := m.Remember("", "", false); err != nil {
		t.Fatal(err)
	}
	reg, _ := store.LoadRegistry()
	if reg.Stores[0].AutoPush {
		t.Fatal("auto-push still on without a saved passphrase")
	}
	data, _ := os.ReadFile(filepath.Join(ma.Claude, "settings.json"))
	if strings.Contains(string(data), "ccsync") {
		t.Fatalf("hooks left: %s", data)
	}
	_ = a
}

// TestAutoPushKeepsWhatFailed: a store that can't be reached keeps the
// queue for the next run.
func TestAutoPushKeepsWhatFailed(t *testing.T) {
	remote := testutil.Remote(t)
	m0, _ := machine(t, remote)
	m := Stores{}
	m.Remember("", pass, true)
	if err := m.SetAutoPush("", true, bin); err != nil {
		t.Fatal(err)
	}
	s := localSession(t, m0, "76767676-aaaa-bbbb-cccc-000000000001", `{"type":"user","uuid":"u1","message":{"content":"one"}}`)
	Enqueue(s.ID, s.File)
	if err := os.RemoveAll(testutil.RemoteDir(remote)); err != nil { // offline, say
		t.Fatal(err)
	}
	res, err := m.RunAutoPush()
	if err != nil || len(res.Errors) != 1 || res.Queued != 1 {
		t.Fatalf("unreachable store: %+v %v", res, err)
	}
}
