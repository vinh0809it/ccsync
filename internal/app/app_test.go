package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vinh0809it/ccsync/internal/session"
	"github.com/vinh0809it/ccsync/internal/store"
	"github.com/vinh0809it/ccsync/internal/testutil"
)

const pass = "app-test-pass"

// project is a stand-in project path; transcripts only record it.
const project = "/home/alice/webapp"

// machine switches to a fresh simulated computer joined to remote.
func machine(t *testing.T, remote string) (testutil.Machine, *Client) {
	t.Helper()
	m := testutil.NewMachine(t)
	c, err := Stores{}.Add(NewStore{Name: "test", Location: remote}, pass)
	if err != nil {
		t.Fatal(err)
	}
	return m, c
}

// localSession writes a transcript for project and returns it as listed.
func localSession(t *testing.T, m testutil.Machine, id string, lines ...string) session.Session {
	t.Helper()
	lines = append([]string{testutil.CwdLine(project)}, lines...)
	file := testutil.WriteSession(t, m.Claude, session.SlugForPath(project), id, lines...)
	s, err := session.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPushRefusesActiveUnlessForced(t *testing.T) {
	m, c := machine(t, testutil.Remote(t))
	s := localSession(t, m, "77777777-aaaa-bbbb-cccc-000000000001")
	now := time.Now()
	os.Chtimes(s.File, now, now)

	if res, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil || len(res.Active) != 1 || len(res.Pushed) != 0 {
		t.Fatalf("an active session must be held back: %+v %v", res, err)
	}
	if res, err := c.Push([]session.Session{s}, "", PushOptions{IncludeActive: true}); err != nil || len(res.Pushed) != 1 {
		t.Fatalf("forced push: %+v %v", res, err)
	}
}

func TestPushSkipsUnchangedContent(t *testing.T) {
	m, c := machine(t, testutil.Remote(t))
	s := localSession(t, m, "77777777-aaaa-bbbb-cccc-000000000002", `{"type":"user","uuid":"u1"}`)

	if res, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil || len(res.Pushed) != 1 {
		t.Fatalf("first push: %+v %v", res, err)
	}
	if res, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil || len(res.Pushed) != 0 || len(res.Skipped) != 1 {
		t.Fatalf("re-push: %+v %v", res, err)
	}
	appendLine(t, s.File, `{"type":"user","uuid":"u2"}`)
	if res, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil || len(res.Pushed) != 1 {
		t.Fatalf("push after change: %+v %v", res, err)
	}
}

// TestFailedPushIsRetriedNotSkipped: when the remote rejects a push, the
// next push must deliver the session — not report it "already up to date"
// because the local clone kept the unpushed commit (bug in 0.1.0).
func TestFailedPushIsRetriedNotSkipped(t *testing.T) {
	remote := testutil.Remote(t)
	m, c := machine(t, remote)
	testutil.RejectFirstPush(t, remote)
	s := localSession(t, m, "88888888-aaaa-bbbb-cccc-000000000001")

	if _, err := c.Push([]session.Session{s}, "", PushOptions{}); err == nil {
		t.Fatal("first push should fail (remote rejects it)")
	}
	if res, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil || len(res.Pushed) != 1 {
		t.Fatalf("second push: %+v %v", res, err)
	}
	if !strings.Contains(testutil.RemoteFiles(t, remote), s.ID) {
		t.Fatal("session never reached the remote")
	}
}

// TestPushRetriesWhenAnotherMachinePushesFirst: losing the race to another
// machine is retried transparently, and both machines' sessions survive.
func TestPushRetriesWhenAnotherMachinePushesFirst(t *testing.T) {
	remote := testutil.Remote(t)
	b, clientB := machine(t, remote)
	sb := localSession(t, b, "99999999-aaaa-bbbb-cccc-00000000000b")
	a, clientA := machine(t, remote)
	sa := localSession(t, a, "99999999-aaaa-bbbb-cccc-00000000000a")

	raced := false
	beforePush = func() {
		if raced {
			return
		}
		raced = true
		b.Use(t)
		defer a.Use(t)
		if _, err := clientB.Push([]session.Session{sb}, "", PushOptions{}); err != nil {
			t.Errorf("machine B push: %v", err)
		}
	}
	t.Cleanup(func() { beforePush = func() {} })

	if res, err := clientA.Push([]session.Session{sa}, "", PushOptions{}); err != nil || len(res.Pushed) != 1 || !raced {
		t.Fatalf("push A: %+v raced=%v err=%v", res, raced, err)
	}
	files := testutil.RemoteFiles(t, remote)
	if !strings.Contains(files, sa.ID) || !strings.Contains(files, sb.ID) {
		t.Fatalf("remote lost a session:\n%s", files)
	}
}

// TestPullRelocatesWholeSession pushes a session with a subagent, a
// persisted tool result and subdirectory cwds, then pulls it on a machine
// where the project lives elsewhere.
func TestPullRelocatesWholeSession(t *testing.T) {
	remote := testutil.Remote(t)
	a, clientA := machine(t, remote)
	id := "aaaaaaaa-aaaa-bbbb-cccc-000000000001"
	sdir := filepath.Join(a.Claude, "projects", session.SlugForPath(project), id)
	testutil.WriteFile(t, filepath.Join(sdir, "subagents", "agent-x.jsonl"), testutil.CwdLine(project)+"\n")
	testutil.WriteFile(t, filepath.Join(sdir, "tool-results", "r.txt"), "output")
	s := localSession(t, a, id,
		testutil.CwdLine(project+"/api"),
		`{"content":"saved to: `+testutil.JSONString(filepath.Join(sdir, "tool-results", "r.txt"))+`"}`)
	old := time.Now().Add(-time.Hour)
	for _, f := range []string{s.File, filepath.Join(sdir, "subagents", "agent-x.jsonl"), filepath.Join(sdir, "tool-results", "r.txt")} {
		os.Chtimes(f, old, old)
	}
	s, _ = session.Load(s.File)
	if _, err := clientA.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}

	_, clientB := machine(t, remote)
	dest := filepath.Join(t.TempDir(), "webapp")
	os.MkdirAll(dest, 0o755)
	res, err := clientB.Pull("aaaaaaaa", dest, false)
	if err != nil {
		t.Fatal(err)
	}
	main, _ := os.ReadFile(res.Target)
	newDir := strings.TrimSuffix(res.Target, ".jsonl")
	for _, want := range []string{
		`"cwd":"` + testutil.JSONString(res.Dest) + `"`,
		`"cwd":"` + testutil.JSONString(res.Dest) + `/api"`,
		testutil.JSONString(filepath.Join(newDir, "tool-results", "r.txt")),
	} {
		if !strings.Contains(string(main), want) {
			t.Errorf("pulled transcript lacks %s:\n%s", want, main)
		}
	}
	if strings.Contains(string(main), project) {
		t.Errorf("old project path left in transcript:\n%s", main)
	}
	if b, err := os.ReadFile(filepath.Join(newDir, "subagents", "agent-x.jsonl")); err != nil || !strings.Contains(string(b), testutil.JSONString(res.Dest)) {
		t.Errorf("subagent transcript missing or not relocated: %s %v", b, err)
	}
	// A pull is no sign of a running session: nothing pulled looks active.
	if pulled, err := session.Load(res.Target); err != nil || IsActive(pulled) || time.Since(pulled.Mtime) < time.Minute {
		t.Errorf("pulled session looks active: %+v %v", pulled, err)
	}
	if res, err := clientB.Pull("aaaaaaaa", dest, false); err != nil || !res.Unchanged {
		t.Fatalf("re-pull: %+v %v", res, err)
	}
}

func TestRemove(t *testing.T) {
	remote := testutil.Remote(t)
	m, c := machine(t, remote)
	s := localSession(t, m, "bbbbbbbb-aaaa-bbbb-cccc-000000000001")
	if _, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Remove([]string{"ffffffff"}); err == nil {
		t.Fatal("removing an unknown id should fail")
	}
	removed, err := c.Remove([]string{"bbbbbbbb"})
	if err != nil || len(removed) != 1 {
		t.Fatalf("Remove = %+v %v", removed, err)
	}
	if strings.Contains(testutil.RemoteFiles(t, remote), s.ID) {
		t.Fatal("session still in the remote")
	}
	if _, err := os.Stat(s.File); err != nil {
		t.Fatal("Remove touched the local copy")
	}
}

func TestResumeCommandQuotes(t *testing.T) {
	r := PullResult{Dest: "/home/a/my project", Meta: store.Meta{SessionID: "x"}}
	if got := r.ResumeCommand(); got != "cd '/home/a/my project' && claude --resume x" && got != `cd "/home/a/my project" && claude --resume x` {
		t.Fatalf("ResumeCommand = %s", got)
	}
}

// TestPushIsFastForwardOnly plays the git-like scenarios: an outdated copy
// can't overwrite a newer one, and a session continued on two machines is
// rejected until forced.
func TestPushIsFastForwardOnly(t *testing.T) {
	remote := testutil.Remote(t)
	id := "dddddddd-aaaa-bbbb-cccc-000000000001"
	a, clientA := machine(t, remote)
	sa := localSession(t, a, id, `{"type":"user","uuid":"u1"}`)
	if _, err := clientA.Push([]session.Session{sa}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}

	// B pulls it, continues it, pushes: a fast-forward.
	_, clientB := machine(t, remote)
	dest := filepath.Join(t.TempDir(), "webapp")
	pulled, err := clientB.Pull(id, dest, false)
	if err != nil {
		t.Fatal(err)
	}
	// Pulled to another path but not continued: nothing to push.
	sb, _ := session.Load(pulled.Target)
	if res, err := clientB.Push([]session.Session{sb}, "", PushOptions{}); err != nil || len(res.Skipped) != 1 {
		t.Fatalf("pushing an untouched pulled copy: %+v %v", res, err)
	}
	appendLine(t, pulled.Target, `{"type":"user","uuid":"u2"}`)
	sb, _ = session.Load(pulled.Target)
	if res, err := clientB.Push([]session.Session{sb}, "", PushOptions{}); err != nil || len(res.Pushed) != 1 {
		t.Fatalf("B fast-forward push: %+v %v", res, err)
	}

	// A still has the old copy: pushing it would drop u2.
	a.Use(t)
	res, err := clientA.Push([]session.Session{sa}, "", PushOptions{})
	if err != nil || len(res.Rejected) != 1 || res.Rejected[0].Relation != session.Behind {
		t.Fatalf("outdated push: %+v %v", res, err)
	}
	// A continues its old copy too: now the copies have diverged.
	appendLine(t, sa.File, `{"type":"user","uuid":"u3"}`)
	res, err = clientA.Push([]session.Session{sa}, "", PushOptions{})
	if err != nil || len(res.Rejected) != 1 || res.Rejected[0].Relation != session.Diverged {
		t.Fatalf("diverged push: %+v %v", res, err)
	}
	if res, err = clientA.Push([]session.Session{sa}, "", PushOptions{Overwrite: true}); err != nil || len(res.Pushed) != 1 {
		t.Fatalf("forced push: %+v %v", res, err)
	}
}

// appendLine appends a transcript line and backdates the file so the
// session doesn't count as active.
func appendLine(t *testing.T, file, line string) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	testutil.WriteFile(t, file, string(data)+line+"\n")
}

func TestPushOverUnreadableStoreCopy(t *testing.T) {
	m, c := machine(t, testutil.Remote(t))
	bad := localSession(t, m, "cdcdcdcd-aaaa-bbbb-cccc-000000000001", `{"type":"user","uuid":"u1"}`)
	good := localSession(t, m, "cdcdcdcd-aaaa-bbbb-cccc-000000000002", `{"type":"user","uuid":"u1"}`)
	if _, err := c.Push([]session.Session{bad}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	// Corrupt the store copy's bundle (and publish the corruption).
	os.WriteFile(filepath.Join(c.Entry.Dir, "sessions", bad.ID, "data.age"), []byte("garbage"), 0o644)
	testutil.Git(t, c.Entry.Dir, "add", "--sparse", "sessions/"+bad.ID+"/data.age") // outside the checkout
	testutil.Git(t, c.Entry.Dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "corrupt")
	testutil.Git(t, c.Entry.Dir, "push", "-q")
	appendLine(t, bad.File, `{"type":"user","uuid":"u2"}`)

	// The metadata says the local copy is ahead, so the broken bundle is
	// simply replaced; the bundle itself never had to be read.
	res, err := c.Push([]session.Session{bad, good}, "", PushOptions{})
	if err != nil || len(res.Rejected) != 0 || len(res.Pushed) != 2 {
		t.Fatalf("push over a broken bundle: %+v %v", res, err)
	}
	if _, err := c.Preview(bad.ID); err != nil {
		t.Fatal(err)
	}
	if res, err := c.Pull(bad.ID, t.TempDir(), true); err != nil || res.Target == "" {
		t.Fatalf("pull after the repair: %+v %v", res, err)
	}
}

// TestPullGuards: a session open in Claude Code isn't replaced, and a
// forced pull keeps the local transcript and companion files.
func TestPullGuards(t *testing.T) {
	remote := testutil.Remote(t)
	a, ca := machine(t, remote)
	id := "efefefef-aaaa-bbbb-cccc-000000000001"
	s := localSession(t, a, id, `{"type":"user","uuid":"u1"}`)
	if _, err := ca.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}

	_, cb := machine(t, remote)
	dest := t.TempDir()
	res, err := cb.Pull(id, dest, false)
	if err != nil {
		t.Fatal(err)
	}
	// Continue it here (diverging from the store), with a subagent file,
	// and leave it "open": just modified.
	companion := strings.TrimSuffix(res.Target, ".jsonl")
	testutil.WriteFile(t, filepath.Join(companion, "subagents", "local.jsonl"), "mine\n")
	data, _ := os.ReadFile(res.Target)
	os.WriteFile(res.Target, append(data, []byte(`{"type":"user","uuid":"local"}`+"\n")...), 0o600)

	if _, err := cb.Pull(id, dest, false); err == nil || !strings.Contains(err.Error(), "open in Claude Code") {
		t.Fatalf("pull over an open session: %v", err)
	}
	forced, err := cb.Pull(id, dest, true)
	if err != nil || forced.Backup == "" {
		t.Fatalf("forced pull: %+v %v", forced, err)
	}
	bak := companion + strings.TrimPrefix(forced.Backup, res.Target)
	if b, err := os.ReadFile(filepath.Join(bak, "subagents", "local.jsonl")); err != nil || string(b) != "mine\n" {
		t.Fatalf("companion files not backed up at %s: %v", bak, err)
	}
}

// TestPullMany moves every session of one machine to another whose
// projects live elsewhere, then re-runs it: nothing changes, and a session
// continued here meanwhile is reported instead of overwritten.
func TestPullMany(t *testing.T) {
	remote := testutil.Remote(t)
	a, ca := machine(t, remote)
	var sessions []session.Session
	for i, proj := range []string{"/home/alice/dev/web", "/home/alice/dev/api", "/home/alice/dev/api"} {
		id := fmt.Sprintf("12340000-aaaa-bbbb-cccc-00000000000%d", i)
		file := testutil.WriteSession(t, a.Claude, session.SlugForPath(proj), id,
			testutil.CwdLine(proj), fmt.Sprintf(`{"type":"user","uuid":"u%d"}`, i))
		s, _ := session.Load(file)
		sessions = append(sessions, s)
	}
	if _, err := ca.Push(sessions, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}

	_, cb := machine(t, remote)
	// Resolved like Claude Code does (macOS /var symlink, Windows short names).
	code, _ := session.ResolveProject(filepath.Join(t.TempDir(), "code"))
	m := PathMap{{From: "/home/alice/dev", To: code}}
	plan, err := cb.PlanPull(nil, m)
	if err != nil || len(plan) != 3 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	for _, p := range plan {
		if filepath.Dir(p.Dest) != code || p.LocalExists {
			t.Errorf("planned %s -> %s (local=%v)", p.Meta.OriginalCwd, p.Dest, p.LocalExists)
		}
	}

	res, err := cb.PullMany(nil, m, false)
	if err != nil || len(res.Pulled) != 3 || len(res.Failed) != 0 {
		t.Fatalf("first pull: %+v %v", res, err)
	}
	for _, r := range res.Pulled {
		if r.Dest != filepath.Join(code, filepath.Base(r.Meta.OriginalCwd)) {
			t.Errorf("%s installed for %s", r.Meta.SessionID, r.Dest)
		}
	}

	// Continue one here (newer than the store copy), then pull all again.
	diverged := res.Pulled[0]
	data, _ := os.ReadFile(diverged.Target)
	testutil.WriteFile(t, diverged.Target, string(data)+`{"type":"user","uuid":"here"}`+"\n")
	again, err := cb.PullMany(nil, m, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Unchanged) != 2 || len(again.Failed) != 1 || again.Failed[0].ID != diverged.Meta.SessionID ||
		!strings.Contains(again.Failed[0].Err.Error(), "has messages the store copy lacks") {
		t.Fatalf("second pull: pulled=%d unchanged=%d failed=%v", len(again.Pulled), len(again.Unchanged), again.Failed[0].Err)
	}

	// Selected ids only.
	sel, err := cb.PullMany([]string{"12340000-aaaa-bbbb-cccc-000000000002"}, m, false)
	if err != nil || len(sel.Unchanged) != 1 || len(sel.Pulled)+len(sel.Failed) != 0 {
		t.Fatalf("selected pull: %+v %v", sel, err)
	}
}

func TestPushReportsProgress(t *testing.T) {
	m, c := machine(t, testutil.Remote(t))
	a := localSession(t, m, "77777777-aaaa-bbbb-cccc-0000000000a1", `{"type":"user","uuid":"a1"}`)
	b := localSession(t, m, "77777777-aaaa-bbbb-cccc-0000000000a2", `{"type":"user","uuid":"b1"}`)
	var steps []Progress
	c.OnProgress = func(p Progress) { steps = append(steps, p) }

	if _, err := c.Push([]session.Session{a, b}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	sized := false
	for i, p := range steps {
		// "Uploading files — 1.2 KiB · 3 MiB/s": the bytes as git counts them.
		if step, size, ok := strings.Cut(p.Step, " — "); ok {
			sized = sized || strings.Contains(size, "B")
			p.Step = step
			steps[i] = p
		}
		seen[p.Step] = true
		switch {
		case p.Step == "Encrypting" && (p.Total != 2 || p.Done < 0 || p.Done >= p.Total),
			p.Step == "Uploading files" && (p.Done < 0 || p.Done > p.Total):
			t.Errorf("bad count: %+v", p)
		}
	}
	// Two steps after the sync: encrypt everything, then upload it once.
	order := []string{}
	for _, p := range steps {
		if p.Step != "" && (len(order) == 0 || order[len(order)-1] != p.Step) {
			order = append(order, p.Step)
		}
	}
	if fmt.Sprint(order) != "[Syncing with the store Checking Encrypting Uploading files]" {
		t.Errorf("steps = %v", order)
	}
	for _, step := range []string{"Syncing with the store", "Checking", "Encrypting", "Uploading files"} {
		if !seen[step] {
			t.Errorf("no %q step in %+v", step, steps)
		}
	}
	if !sized {
		t.Errorf("no upload size reported: %+v", steps)
	}
	if last := steps[len(steps)-1]; last != (Progress{}) {
		t.Errorf("the operation must end with the zero Progress, got %+v", last)
	}
	// Pushing again with one session changed encrypts only that one.
	appendLine(t, a.File, `{"type":"user","uuid":"more"}`)
	steps = nil
	if _, err := c.Push([]session.Session{a, b}, "", PushOptions{IncludeActive: true}); err != nil {
		t.Fatal(err)
	}
	for _, p := range steps {
		if (p.Step == "Encrypting" && p.Total != 1) || (p.Step == "Checking" && p.Total != 2) {
			t.Errorf("second push: %+v", p)
		}
	}
}

func TestStatus(t *testing.T) {
	m, c := machine(t, testutil.Remote(t))
	id := "77777777-aaaa-bbbb-cccc-0000000000b1"
	s := localSession(t, m, id, `{"type":"user","uuid":"u1"}`)
	status := func(want session.Relation, present bool) {
		t.Helper()
		s, err := session.Load(s.File)
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.Status(context.Background(), []session.Session{s})
		if err != nil {
			t.Fatal(err)
		}
		if rel, ok := got[id]; ok != present || (present && rel != want) {
			t.Fatalf("status = %v (present %v), want %v (present %v)", rel, ok, want, present)
		}
	}
	status(0, false) // not in the store

	if _, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	status(session.Same, true)

	appendLine(t, s.File, `{"type":"user","uuid":"u2"}`)
	status(session.Ahead, true)

	// The store moves on (u1, u2, u3); this machine rewinds to u1 only.
	appendLine(t, s.File, `{"type":"user","uuid":"u3"}`)
	if res, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil || len(res.Pushed) != 1 {
		t.Fatalf("push: %+v %v", res, err)
	}
	rewrite := func(lines ...string) {
		lines = append([]string{testutil.CwdLine(project)}, lines...)
		testutil.WriteFile(t, s.File, strings.Join(lines, "\n")+"\n")
	}
	rewrite(`{"type":"user","uuid":"u1"}`)
	status(session.Behind, true)

	rewrite(`{"type":"user","uuid":"u1"}`, `{"type":"user","uuid":"u4"}`)
	status(session.Diverged, true)
	// A cancelled request (the GUI switching store) stops early.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Status(ctx, []session.Session{s}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled status: err = %v", err)
	}
}

// TestPreviewFromMetadata: a push records the last messages in the
// metadata, and a store preview reads them from there.
func TestPreviewFromMetadata(t *testing.T) {
	m, c := machine(t, testutil.Remote(t))
	s := localSession(t, m, "70707070-aaaa-bbbb-cccc-000000000001",
		`{"type":"user","uuid":"u1","message":{"content":"how do I sync?"}}`)
	if _, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	meta, found, err := c.store.Lookup(c.key, s.ID)
	if err != nil || !found || len(meta.Preview) != 1 || meta.Preview[0].Text != "how do I sync?" {
		t.Fatalf("meta preview = %+v (%v %v)", meta.Preview, found, err)
	}
	// The bundle isn't needed for it.
	os.RemoveAll(filepath.Join(c.Entry.Dir, ".git", "objects"))
	if msgs, err := c.Preview(s.ID); err != nil || len(msgs) != 1 {
		t.Fatalf("preview = %+v %v", msgs, err)
	}
}

// TestPushBackfillsMetadata: an in-sync store copy pushed before
// fingerprints and previews existed gets them, without a new bundle.
func TestPushBackfillsMetadata(t *testing.T) {
	m, c := machine(t, testutil.Remote(t))
	s := localSession(t, m, "71717171-aaaa-bbbb-cccc-000000000001",
		`{"type":"user","uuid":"u1","message":{"content":"old push"}}`)
	if _, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	meta, _, _ := c.store.Lookup(c.key, s.ID)
	meta.Entries, meta.EntrySet, meta.Preview, meta.Version = "", "", nil, 0 // as an older ccsync pushed it
	if err := c.store.PutMeta(c.key, meta); err != nil {
		t.Fatal(err)
	}
	if err := c.store.Commit("old"); err != nil {
		t.Fatal(err)
	}
	if err := c.store.Push(); err != nil {
		t.Fatal(err)
	}
	bundle := testutil.Git(t, c.Entry.Dir, "rev-parse", "HEAD:sessions/"+s.ID+"/data.age")

	res, err := c.Push([]session.Session{s}, "", PushOptions{})
	if err != nil || len(res.Pushed) != 0 || len(res.Skipped) != 1 {
		t.Fatalf("push = %+v %v", res, err)
	}
	meta, _, _ = c.store.Lookup(c.key, s.ID)
	if meta.Entries == "" || len(meta.Preview) != 1 {
		t.Fatalf("metadata not backfilled: %+v", meta)
	}
	if testutil.Git(t, c.Entry.Dir, "rev-parse", "HEAD:sessions/"+s.ID+"/data.age") != bundle {
		t.Fatal("the bundle was rewritten")
	}
	if remote := testutil.Git(t, c.Entry.Dir, "rev-parse", "@{u}"); remote != testutil.Git(t, c.Entry.Dir, "rev-parse", "HEAD") {
		t.Fatal("backfill not published")
	}
}

// TestStatusDownloadsNothing: status relates changed copies from the
// metadata alone; the clone fetches no bundle for it.
func TestStatusDownloadsNothing(t *testing.T) {
	remote := testutil.Remote(t)
	a, clientA := machine(t, remote)
	id := "72727272-aaaa-bbbb-cccc-000000000001"
	s := localSession(t, a, id, `{"type":"user","uuid":"u1"}`)
	if _, err := clientA.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}

	b, clientB := machine(t, remote)
	local := localSession(t, b, id, `{"type":"user","uuid":"u1"}`, `{"type":"user","uuid":"u2"}`)
	missing := testutil.MissingObjects(t, clientB.Entry.Dir)
	if missing == 0 {
		t.Fatal("clone is not partial")
	}
	rels, err := clientB.Status(context.Background(), []session.Session{local})
	if err != nil || rels[id] != session.Ahead {
		t.Fatalf("status = %v %v", rels, err)
	}
	if got := testutil.MissingObjects(t, clientB.Entry.Dir); got != missing {
		t.Fatalf("status downloaded %d object(s)", missing-got)
	}
}

// TestBackfillOnceAndStatusUpdates: after the backfill, status sees the
// copy in sync (no stale cached "?"), and later pushes leave it alone even
// when it has nothing to preview.
func TestBackfillOnceAndStatusUpdates(t *testing.T) {
	m, c := machine(t, testutil.Remote(t))
	s := localSession(t, m, "73737373-aaaa-bbbb-cccc-000000000001", `{"type":"user","uuid":"u1"}`) // no text
	if _, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	meta, _, _ := c.store.Lookup(c.key, s.ID)
	meta.Entries, meta.EntrySet, meta.Preview, meta.Version = "", "", nil, 0 // as an older ccsync pushed it
	c.store.PutMeta(c.key, meta)
	c.store.Commit("old")
	c.store.Push()
	if rels, _ := c.Status(context.Background(), []session.Session{s}); rels[s.ID] != session.Unknown {
		t.Fatalf("before backfill: %v", rels[s.ID])
	}
	if _, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	if rels, _ := c.Status(context.Background(), []session.Session{s}); rels[s.ID] != session.Same {
		t.Fatalf("after backfill: %v", rels[s.ID])
	}
	head := testutil.Git(t, c.Entry.Dir, "rev-parse", "HEAD")
	if _, err := c.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	if testutil.Git(t, c.Entry.Dir, "rev-parse", "HEAD") != head {
		t.Fatal("a push of an in-sync session committed again")
	}
}

// TestOpenedElsewhereIsNotDiverged: a session continued on one machine and
// only opened on another is behind there, not diverged — also against a
// store copy whose metadata counted Claude Code's bookkeeping.
func TestOpenedElsewhereIsNotDiverged(t *testing.T) {
	remote := testutil.Remote(t)
	a, clientA := machine(t, remote)
	const id = "74747474-aaaa-bbbb-cccc-000000000001"
	sa := localSession(t, a, id, `{"type":"user","uuid":"u1","message":{"content":"hi"}}`, `{"type":"assistant","uuid":"a1"}`)
	if _, err := clientA.Push([]session.Session{sa}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	b, clientB := machine(t, remote)
	pulled, err := clientB.Pull(id, filepath.Join(t.TempDir(), "webapp"), false)
	if err != nil {
		t.Fatal(err)
	}
	// B only opens and closes it.
	appendLine(t, pulled.Target, `{"type":"attachment","uuid":"o1","attachment":{"type":"hook_success"}}`)
	appendLine(t, pulled.Target, `{"type":"user","uuid":"o2","message":{"content":"<command-name>/exit</command-name>"}}`)
	sb, _ := session.Load(pulled.Target)
	if rels, _ := clientB.Status(context.Background(), []session.Session{sb}); rels[id] != session.Same {
		t.Fatalf("only opened: %v, want same", rels[id])
	}
	// A continues and pushes.
	a.Use(t)
	appendLine(t, sa.File, `{"type":"user","uuid":"u2","message":{"content":"more"}}`)
	sa, _ = session.Load(sa.File)
	if res, err := clientA.Push([]session.Session{sa}, "", PushOptions{}); err != nil || len(res.Pushed) != 1 {
		t.Fatalf("push from A: %+v %v", res, err)
	}
	b.Use(t)
	check := func(what string) {
		t.Helper()
		if _, _, err := clientB.List(); err != nil { // sync, as the GUI does first
			t.Fatal(err)
		}
		rels, err := clientB.Status(context.Background(), []session.Session{sb})
		if err != nil || rels[id] != session.Behind {
			t.Fatalf("%s: %v %v, want behind", what, rels[id], err)
		}
	}
	check("current metadata")
	// The same store copy as ccsync 0.3 recorded it.
	a.Use(t)
	meta, _, err := clientA.store.Lookup(clientA.key, id)
	if err != nil {
		t.Fatal(err)
	}
	tr, _ := os.ReadFile(sa.File)
	meta.Version, meta.Entries, meta.EntrySet = 1, session.LegacyFingerprint(tr), session.LegacyEntrySet(tr)
	if err := clientA.store.PutMeta(clientA.key, meta); err != nil {
		t.Fatal(err)
	}
	clientA.store.Commit("old")
	clientA.store.Push()
	b.Use(t)
	check("legacy metadata")

	// Pushing from B changes nothing; pulling updates it without force.
	if res, err := clientB.Push([]session.Session{sb}, "", PushOptions{}); err != nil || len(res.Pushed) != 0 {
		t.Fatalf("push from B: %+v %v", res, err)
	}
	if _, err := clientB.Pull(id, filepath.Join(t.TempDir(), "webapp"), false); err != nil {
		t.Fatalf("pull onto an opened copy: %v", err)
	}
}

// TestPullReportsDownload: pulling downloads the bundle first, reporting
// how much came.
func TestPullReportsDownload(t *testing.T) {
	remote := testutil.Remote(t)
	a, clientA := machine(t, remote)
	const id = "78787878-aaaa-bbbb-cccc-000000000001"
	s := localSession(t, a, id, `{"type":"user","uuid":"u1","message":{"content":"hi"}}`)
	if _, err := clientA.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	_, clientB := machine(t, remote)
	var steps []string
	clientB.OnProgress = func(p Progress) { steps = append(steps, p.Step) }
	if _, err := clientB.Pull(id, filepath.Join(t.TempDir(), "webapp"), false); err != nil {
		t.Fatal(err)
	}
	for _, step := range steps {
		if strings.HasPrefix(step, "Downloading — ") && strings.Contains(step, "B") {
			return
		}
	}
	t.Fatalf("no download size reported: %q", steps)
}

// TestPullFailsOnStalledConnection: a store connection that stops sending
// ends the pull with store.ErrStalled, once, instead of hanging.
func TestPullFailsOnStalledConnection(t *testing.T) {
	defer store.SetStallTime(2 * time.Second)()
	var stall atomic.Bool
	url := testutil.HTTPRemote(t, testutil.Remote(t), &stall)
	a, clientA := machine(t, url)
	const id = "79797979-aaaa-bbbb-cccc-000000000001"
	s := localSession(t, a, id, `{"type":"user","uuid":"u1","message":{"content":"hi"}}`)
	if _, err := clientA.Push([]session.Session{s}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	_, clientB := machine(t, url) // clones the metadata only
	stall.Store(true)
	start := time.Now()
	_, err := clientB.PullMany([]string{id}, PathMap{}, false)
	if !errors.Is(err, store.ErrStalled) {
		t.Fatalf("err = %v, want ErrStalled", err)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("took %s: stalled more than once", d)
	}
}
