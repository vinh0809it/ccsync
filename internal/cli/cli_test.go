package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/vinh0809it/ccsync/internal/session"
	"github.com/vinh0809it/ccsync/internal/testutil"
)

// run executes a command line and returns exit code, stdout and stderr.
func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	c := &cli{out: &out, err: &errOut, ver: "test"}
	return c.run(args), out.String(), errOut.String()
}

func TestUsageAndExitCodes(t *testing.T) {
	if code, out, _ := run(t, "--help"); code != exitOK || !strings.Contains(out, "ccsync rm") {
		t.Fatalf("help: code=%d out=%q", code, out)
	}
	if code, _, errOut := run(t, "frobnicate"); code != exitUsage || !strings.Contains(errOut, "unknown command") {
		t.Fatalf("unknown: code=%d err=%q", code, errOut)
	}
	if code, _, errOut := run(t, "pull", "abc", "--all"); code != exitUsage || !strings.Contains(errOut, "usage: ccsync pull") {
		t.Fatalf("bad pull args: code=%d err=%q", code, errOut)
	}
	if code, out, _ := run(t, "--version"); code != exitOK || out != "ccsync test\n" {
		t.Fatalf("version: code=%d out=%q", code, out)
	}
}

func TestReorderArgs(t *testing.T) {
	got := reorderArgs([]string{"abc", "--project", "/p", "--force", "def", "--to=/x", "--", "-weird"}, "project")
	want := []string{"--project", "/p", "--force", "--to=/x", "--", "abc", "def", "-weird"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestSelectSessions(t *testing.T) {
	locals := []session.Session{{ID: "aaaa1111"}, {ID: "aaaa2222"}, {ID: "bbbb0000"}}
	if got, err := selectSessions(locals, []string{"bbbb", "bbbb0000"}); err != nil || len(got) != 1 {
		t.Fatalf("duplicate prefixes: %v %v", got, err)
	}
	for _, bad := range []string{"aaaa", "cccc", ""} {
		if _, err := selectSessions(locals, []string{bad}); err == nil {
			t.Errorf("prefix %q accepted", bad)
		}
	}
}

// TestCommandsEndToEnd runs the CLI the way a user does across two
// machines: init, push, ls, pull, rm.
func TestCommandsEndToEnd(t *testing.T) {
	t.Setenv("CCSYNC_PASSPHRASE", "cli-test-pass")
	remote := testutil.Remote(t)
	project := filepath.Join(t.TempDir(), "webapp")
	os.MkdirAll(project, 0o755)
	project, _ = session.ResolveProject(project)
	id := "cccccccc-aaaa-bbbb-cccc-000000000001"

	testutil.NewMachine(t)
	mustRun(t, "init", remote)
	testutil.WriteSession(t, os.Getenv("CLAUDE_CONFIG_DIR"), session.SlugForPath(project), id,
		testutil.TitleLine("cli-flow"), testutil.CwdLine(project))
	if out := mustRun(t, "sessions", "--project", project); !strings.Contains(out, "cli-flow") {
		t.Fatalf("sessions: %q", out)
	}
	if out := mustRun(t, "push", "cccc", "--project", project); !strings.Contains(out, "pushed 1, already up to date 0, rejected 0, active 0") {
		t.Fatalf("push: %q", out)
	}

	testutil.NewMachine(t)
	mustRun(t, "init", remote)
	if out := mustRun(t, "ls"); !strings.Contains(out, id) || !strings.Contains(out, "cli-flow") {
		t.Fatalf("ls: %q", out)
	}
	dest := filepath.Join(t.TempDir(), "elsewhere")
	if out := mustRun(t, "pull", "cccc", "--to", dest); !strings.Contains(out, "claude --resume "+id) {
		t.Fatalf("pull: %q", out)
	}
	if out := mustRun(t, "rm", id); !strings.Contains(out, "removed "+id) {
		t.Fatalf("rm: %q", out)
	}
	if out := mustRun(t, "ls"); !strings.Contains(out, "store is empty") {
		t.Fatalf("ls after rm: %q", out)
	}
}

func mustRun(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errOut := run(t, args...)
	if code != exitOK {
		t.Fatalf("ccsync %s: exit %d\n%s%s", strings.Join(args, " "), code, out, errOut)
	}
	return out
}

func TestNameFromURL(t *testing.T) {
	for url, want := range map[string]string{
		"git@github.com:me/My.Sessions.git":      "my-sessions",
		"https://github.com/me/work-store/":      "work-store",
		`C:\repos\personal.git`:                  "personal",
		"https://example.com/":                   "example-com",
		"file:///tmp/" + strings.Repeat("a", 40): strings.Repeat("a", 32),
		"???":                                    "default",
	} {
		if got := nameFromURL(url); got != want {
			t.Errorf("nameFromURL(%q) = %q, want %q", url, got, want)
		}
	}
}

// TestStoreCommands: two stores, selection by --store and `store use`,
// and `store forget`.
func TestStoreCommands(t *testing.T) {
	t.Setenv("CCSYNC_PASSPHRASE", "cli-test-pass")
	testutil.NewMachine(t)
	work, home := testutil.Remote(t), testutil.Remote(t)
	mustRun(t, "init", work, "--name", "work")
	mustRun(t, "init", home, "--name", "home")

	out := mustRun(t, "store", "list")
	if !strings.Contains(out, "* home") || !strings.Contains(out, "  work") {
		t.Fatalf("store list:\n%s", out)
	}
	mustRun(t, "store", "use", "work")
	if out := mustRun(t, "store"); !strings.Contains(out, "* work") {
		t.Fatalf("after use:\n%s", out)
	}
	if out := mustRun(t, "--store", "home", "ls"); !strings.Contains(out, "store is empty") {
		t.Fatalf("--store home ls: %q", out)
	}
	if code, _, errOut := run(t, "--store", "nope", "ls"); code != exitError || !strings.Contains(errOut, "no store named") {
		t.Fatalf("unknown store: %d %q", code, errOut)
	}
	mustRun(t, "store", "forget", "work")
	if out := mustRun(t, "store", "list"); strings.Contains(out, "work") || !strings.Contains(out, "* home") {
		t.Fatalf("after forget:\n%s", out)
	}
}

// TestStoreRemember: a saved passphrase replaces the prompt (no
// $CCSYNC_PASSPHRASE and no terminal here: without it, ls fails).
func TestStoreRemember(t *testing.T) {
	t.Setenv("CCSYNC_PASSPHRASE", "cli-test-pass")
	testutil.NewMachine(t)
	mustRun(t, "init", testutil.Remote(t), "--name", "work")
	mustRun(t, "store", "remember")
	t.Setenv("CCSYNC_PASSPHRASE", "")
	if out := mustRun(t, "ls"); !strings.Contains(out, "store is empty") {
		t.Fatalf("ls with the saved passphrase: %q", out)
	}
	mustRun(t, "store", "unremember", "work")
	if code, _, errOut := run(t, "ls"); code == exitOK || !strings.Contains(errOut, "CCSYNC_PASSPHRASE") {
		t.Fatalf("ls after unremember: %d %q", code, errOut)
	}
}

func TestInitFolderStore(t *testing.T) {
	t.Setenv("CCSYNC_PASSPHRASE", "cli-test-pass")
	testutil.NewMachine(t)
	folder := filepath.Join(t.TempDir(), "Dropbox", "claude")
	if out := mustRun(t, "init", "--folder", folder, "--name", "box"); !strings.Contains(out, `"box"`) {
		t.Fatalf("init --folder: %q", out)
	}
	if out := mustRun(t, "store", "list"); !strings.Contains(out, "folder") || !strings.Contains(out, folder) {
		t.Fatalf("store list: %q", out)
	}
	if code, _, _ := run(t, "init", "--folder", folder, "--github", "x"); code != exitUsage {
		t.Fatalf("two locations accepted: %d", code)
	}
}

// TestPullAll moves every session to a machine whose projects live
// elsewhere: without --map it stops and suggests one; --dry-run shows the
// plan; --map installs everything.
func TestPullAll(t *testing.T) {
	t.Setenv("CCSYNC_PASSPHRASE", "cli-test-pass")
	remote := testutil.Remote(t)
	a := testutil.NewMachine(t)
	mustRun(t, "init", remote, "--name", "s")
	for i, proj := range []string{"/home/zz-ghost/dev/web", "/home/zz-ghost/dev/api"} {
		testutil.WriteSession(t, a.Claude, session.SlugForPath(proj), fmt.Sprintf("dddd0000-aaaa-bbbb-cccc-00000000000%d", i),
			testutil.CwdLine(proj), fmt.Sprintf(`{"type":"user","uuid":"u%d"}`, i))
	}
	mustRun(t, "push", "--all-projects")

	testutil.NewMachine(t)
	mustRun(t, "init", remote, "--name", "s")
	code, _, errOut := run(t, "pull", "--all")
	if code != exitError || !strings.Contains(errOut, "--map /home/zz-ghost=") {
		t.Fatalf("pull --all without --map: %d %q", code, errOut)
	}
	dest, _ := session.ResolveProject(filepath.Join(t.TempDir(), "code"))
	plan := mustRun(t, "pull", "--all", "--dry-run", "--map", "/home/zz-ghost/dev="+dest)
	if !strings.Contains(plan, filepath.Join(dest, "web")) || !strings.Contains(plan, filepath.Join(dest, "api")) {
		t.Fatalf("dry run:\n%s", plan)
	}
	if out := mustRun(t, "pull", "--all", "--map", "/home/zz-ghost/dev="+dest); !strings.Contains(out, "pulled 2, already up to date 0, failed 0") {
		t.Fatalf("pull --all:\n%s", out)
	}
	if out := mustRun(t, "pull", "--all", "--map", "/home/zz-ghost/dev="+dest); !strings.Contains(out, "pulled 0, already up to date 2") {
		t.Fatalf("second pull --all:\n%s", out)
	}
	if code, _, _ := run(t, "pull", "--all", "--to", dest); code != exitUsage {
		t.Fatal("--all with --to accepted")
	}
}

// TestMirrorCommand: without --yes only the plan is shown.
func TestMirrorCommand(t *testing.T) {
	t.Setenv("CCSYNC_PASSPHRASE", "cli-test-pass")
	m := testutil.NewMachine(t)
	mustRun(t, "init", testutil.Remote(t), "--name", "work")
	testutil.WriteSession(t, m.Claude, session.SlugForPath("/home/alice/web"), "4e000000-aaaa-bbbb-cccc-000000000001",
		testutil.CwdLine("/home/alice/web"), `{"type":"user","uuid":"u1"}`)

	if code, _, _ := run(t, "mirror"); code != exitUsage {
		t.Fatalf("mirror with no direction: %d", code)
	}
	code, out, _ := run(t, "mirror", "--to-store")
	if code != exitUsage || !strings.Contains(out, "Copy to the store (1)") {
		t.Fatalf("plan only: %d %q", code, out)
	}
	if out := mustRun(t, "ls"); strings.Contains(out, "4e000000") {
		t.Fatal("pushed without --yes")
	}
	if out := mustRun(t, "mirror", "--to-store", "--yes"); !strings.Contains(out, "Pushed 1") {
		t.Fatalf("mirror --yes: %q", out)
	}
	if out := mustRun(t, "mirror", "--from-store"); !strings.Contains(out, "Nothing to do") {
		t.Fatalf("in sync: %q", out)
	}
}

// TestAutoPushHooks: with auto-push on, the SessionEnd hook queues the
// session and starts the worker, which pushes it; the SessionStart hook
// starts it again for what is left over. The hooks print nothing.
func TestAutoPushHooks(t *testing.T) {
	t.Setenv("CCSYNC_PASSPHRASE", "cli-test-pass")
	m := testutil.NewMachine(t)
	mustRun(t, "init", testutil.Remote(t), "--name", "work")
	if code, _, errOut := run(t, "autopush", "on"); code == exitOK || !strings.Contains(errOut, "remember") {
		t.Fatalf("on without a saved passphrase: %d %q", code, errOut)
	}
	mustRun(t, "store", "remember")
	t.Setenv("CCSYNC_PASSPHRASE", "")
	mustRun(t, "autopush", "on")

	workers := 0
	old := startWorker
	startWorker = func() error { workers++; return nil }
	defer func() { startWorker = old }()
	hook := func(event, input string) {
		t.Helper()
		var out, errOut strings.Builder
		c := &cli{out: &out, err: &errOut}
		if code := c.hook([]string{event}, strings.NewReader(input)); code != exitOK || out.Len() > 0 {
			t.Fatalf("hook %s: %d %q %q", event, code, out.String(), errOut.String())
		}
	}
	hook("session-start", "{}")
	if workers != 0 {
		t.Fatal("a worker for an empty queue")
	}
	const id = "dddd1111-aaaa-bbbb-cccc-000000000001"
	file := testutil.WriteSession(t, m.Claude, session.SlugForPath("/home/zz/web"), id,
		testutil.CwdLine("/home/zz/web"), `{"type":"user","uuid":"u1","message":{"content":"hi"}}`)
	hook("session-end", fmt.Sprintf(`{"session_id":%q,"transcript_path":%q,"reason":"prompt_input_exit"}`, id, file))
	if workers != 1 {
		t.Fatalf("workers started: %d", workers)
	}
	hook("session-start", "{}") // still queued: start one again
	if workers != 2 {
		t.Fatalf("workers started: %d", workers)
	}
	hook("run", "")
	if out := mustRun(t, "ls"); !strings.Contains(out, id[:8]) {
		t.Fatalf("not pushed: %q", out)
	}
	if out := mustRun(t, "autopush", "status"); !strings.Contains(out, "on for work") || !strings.Contains(out, "1 pushed") {
		t.Fatalf("status: %q", out)
	}
	mustRun(t, "autopush", "off")
	hook("session-end", fmt.Sprintf(`{"session_id":%q,"transcript_path":%q}`, id, file))
	if workers != 2 {
		t.Fatal("a worker with auto-push off")
	}
}
