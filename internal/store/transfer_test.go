package store

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseTransfer(t *testing.T) {
	for _, c := range []struct {
		line string
		want TransferProgress
		ok   bool
	}{
		{"Writing objects:  45% (9/20)", TransferProgress{Done: 9, Total: 20}, true},
		{"Writing objects:  61% (8/13), 36.11 MiB | 155.00 KiB/s", TransferProgress{Done: 8, Total: 13, Bytes: "36.1 MiB", Rate: "155 KiB/s"}, true},
		{"Receiving objects: 100% (3/3), 84.90 MiB | 2.01 MiB/s, done.", TransferProgress{Done: 3, Total: 3, Bytes: "84.9 MiB", Rate: "2.0 MiB/s"}, true},
		{"Receiving objects:  50% (1/2), 512.00 KiB", TransferProgress{Done: 1, Total: 2, Bytes: "512 KiB"}, true},
		{"Counting objects: 100% (5/5), done.", TransferProgress{}, false},
		{"remote: Resolving deltas: 100% (2/2)", TransferProgress{}, false},
	} {
		got, ok := parseTransfer(c.line)
		if ok != c.ok || got != c.want {
			t.Errorf("%q: %+v %v, want %+v %v", c.line, got, ok, c.want, c.ok)
		}
	}
}

// TestStalledConnectionFails: a remote that stops sending makes git fail
// with ErrStalled instead of hanging.
func TestStalledConnectionFails(t *testing.T) {
	old := stallTime
	stallTime = 2 * time.Second
	defer func() { stallTime = old }()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-release // and never send the rest
	}))
	defer srv.Close()
	defer close(release)

	g := gitTransport{s: &Store{Dir: t.TempDir()}}
	start := time.Now()
	_, err := g.git("ls-remote", srv.URL+"/repo.git")
	if !errors.Is(err, ErrStalled) {
		t.Fatalf("err = %v, want ErrStalled", err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Fatalf("took %s", d)
	}
}
