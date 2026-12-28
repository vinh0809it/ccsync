package store

import (
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSlowServerAfterUpload: a server that takes longer than stallTime to
// accept an uploaded push (checks, hooks) must not fail it.
func TestSlowServerAfterUpload(t *testing.T) {
	testPushTo(t, "sleep 6", nil, 1, func(err error) {
		if err != nil {
			t.Fatalf("a slow but working server failed the push: %v", err)
		}
	})
}

// TestUploadStallFails: a server that stops taking the upload in the
// middle fails the push with ErrStalled.
func TestUploadStallFails(t *testing.T) {
	release := make(chan struct{}) // closed before the server, which waits for its handlers
	stopReading := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "git-receive-pack") {
				io.CopyN(io.Discard, r.Body, 1<<20) // then nothing more
				<-release
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	start := time.Now()
	testPushTo(t, "", stopReading, 40<<20, func(err error) {
		close(release)
		if !errors.Is(err, ErrStalled) {
			t.Fatalf("err = %v, want ErrStalled", err)
		}
	})
	if d := time.Since(start); d > 30*time.Second {
		t.Fatalf("took %s", d)
	}
}

// testPushTo pushes a commit of size random bytes through gitProgress to a
// git HTTP server whose pre-receive hook runs hook, its handler wrapped by
// wrap if set.
func testPushTo(t *testing.T, hook string, wrap func(http.Handler) http.Handler, size int64, check func(error)) {
	backend, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("no git exec path")
	}
	cgiPath := filepath.Join(strings.TrimSpace(string(backend)), "git-http-backend")
	if _, err := os.Stat(cgiPath); err != nil {
		t.Skip("no git-http-backend")
	}
	old := stallTime
	stallTime = 2 * time.Second
	defer func() { stallTime = old }()

	root := t.TempDir()
	bare := filepath.Join(root, "r.git")
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run(root, "init", "-q", "--bare", bare)
	run(bare, "config", "http.receivepack", "true")
	if hook != "" {
		os.WriteFile(filepath.Join(bare, "hooks", "pre-receive"), []byte("#!/bin/sh\n"+hook+"\n"), 0o755)
	}
	var h http.Handler = &cgi.Handler{Path: cgiPath, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	if wrap != nil {
		h = wrap(h)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	work := t.TempDir()
	run(work, "init", "-q")
	data := make([]byte, size)
	rand.Read(data) // incompressible, as encrypted bundles are
	os.WriteFile(filepath.Join(work, "f"), data, 0o600)
	run(work, "add", "f")
	run(work, "-c", "user.name=x", "-c", "user.email=x@x", "commit", "-qm", "x")
	g := gitTransport{s: &Store{Dir: work}}
	check(g.gitProgress(func(TransferProgress) {}, "push", "--progress", srv.URL+"/r.git", "HEAD:refs/heads/main"))
}
