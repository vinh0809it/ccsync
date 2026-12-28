package store

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// gitTransport keeps the store in a git repo; Store.Dir is a local clone
// that is reset to the remote before every operation.
type gitTransport struct{ s *Store }

// git runs git in the clone.
func (g gitTransport) git(args ...string) (string, error) {
	return g.gitIn(g.s.Dir, args...)
}

func (g gitTransport) gitIn(dir string, args ...string) (string, error) {
	cmd, err := g.authed(g.command(dir, args...))
	if err != nil {
		return "", err
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", stalled(fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out))))
	}
	return strings.TrimSpace(string(out)), nil
}

// authed makes cmd authenticate as the store's GitHub account, if it has
// one: for github.com only, git's own credential helpers are replaced by
// one answering with that account's token, handed over in the environment
// (never written anywhere). Other hosts never see the token.
func (g gitTransport) authed(cmd *exec.Cmd) (*exec.Cmd, error) {
	if g.s.account == "" {
		return cmd, nil
	}
	if g.s.token == "" {
		if TokenFor == nil {
			return nil, fmt.Errorf("no way to get a token for the GitHub account %s", g.s.account)
		}
		token, err := TokenFor(g.s.account)
		if err != nil {
			return nil, err
		}
		g.s.token = token
	}
	helper := `!f() { test "$1" = get && echo username=x-access-token && echo "password=$CCSYNC_GIT_TOKEN"; }; f`
	const key = "credential.https://github.com.helper"
	cmd.Args = append(cmd.Args[:1], append([]string{"-c", key + "=", "-c", key + "=" + helper}, cmd.Args[1:]...)...)
	cmd.Env = append(cmd.Env, "CCSYNC_GIT_TOKEN="+g.s.token)
	return cmd, nil
}

// command prepares git to run in dir with the store's settings.
func (g gitTransport) command(dir string, args ...string) *exec.Cmd {
	full := append([]string{"-C", dir,
		"-c", "user.name=ccsync", "-c", "user.email=ccsync@localhost",
		// A global signing setup would prompt or fail on store commits.
		"-c", "commit.gpgsign=false",
		// Blobs are binary; never let line-ending conversion touch them.
		"-c", "core.autocrlf=false",
		// The user's global hooks are for their code, not this clone.
		"-c", "core.hooksPath=" + os.DevNull}, args...)
	if !slices.Contains(args, "push") {
		// A download that stalls fails (see stalled) instead of hanging.
		// Not a push: after the upload the server may rightly take its
		// time (checks, hooks) while sending next to nothing; gitProgress
		// watches the upload itself.
		full = append(full[:len(full)-len(args)], append([]string{
			"-c", fmt.Sprintf("http.lowSpeedLimit=%d", stallBytes),
			"-c", fmt.Sprintf("http.lowSpeedTime=%d", int(stallTime.Seconds()))}, args...)...)
	}
	cmd := exec.Command("git", full...)
	// English messages: push recognizes a lost race by git's wording.
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	if !g.s.Interactive {
		cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
	}
	return cmd
}

// open clones repoURL (or adopts an existing clone of it) and brings it up
// to date:
//   - a store upstream: sync;
//   - another non-empty repo (e.g. created with a README): fast-forward to
//     it, keeping its files, and build the store on top;
//   - no upstream: the remote must be empty, and whatever an earlier init
//     left locally (its first push may have been rejected) never reached
//     it, so it is discarded.
func (g gitTransport) open(repoURL string) error {
	if _, err := os.Stat(g.s.path(".git")); err != nil {
		if err := os.MkdirAll(filepath.Dir(g.s.Dir), 0o700); err != nil {
			return err
		}
		// A partial clone checking out no bundle (see lazy): only the
		// metadata is downloaded now. Hosts without partial-clone support
		// send everything, as before.
		if _, err := g.gitIn(".", "clone", "--quiet", "--no-checkout", "--filter=blob:none", "--", repoURL, g.s.Dir); err != nil {
			return err
		}
		if err := g.lazy(); err != nil {
			return err
		}
		if _, err := g.git("rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
			if _, err := g.git("reset", "--hard", "--quiet", "HEAD"); err != nil {
				return err
			}
		}
	} else {
		// The clone must track the same remote, or every later push would
		// silently land in the old repo.
		current, err := g.git("remote", "get-url", "origin")
		if err != nil {
			return err
		}
		if current != repoURL {
			return fmt.Errorf("store clone %s tracks %s, not %s — forget that store first", g.s.Dir, current, repoURL)
		}
	}
	if _, err := g.git("rev-parse", "--verify", "--quiet", "@{u}"); err == nil {
		if _, err := g.git("fetch", "--quiet", "origin"); err != nil {
			return err
		}
		if g.upstreamIsStore() {
			return g.sync()
		}
		_, err := g.git("merge", "--ff-only", "--quiet", "@{u}")
		return err
	}
	heads, err := g.git("ls-remote", "--heads", "origin")
	if err != nil {
		return err
	}
	if heads != "" {
		return fmt.Errorf("store clone %s is out of step with the remote — forget that store and set it up again", g.s.Dir)
	}
	_, _ = g.git("update-ref", "-d", "HEAD")
	for _, f := range []string{markerFile, checkFile, keyFile} {
		_ = os.Remove(g.s.path(f))
	}
	return nil
}

// sync makes the clone an exact copy of the remote, discarding anything a
// failed or interrupted run left behind.
func (g gitTransport) sync() error {
	for _, d := range []string{"rebase-merge", "rebase-apply"} {
		if _, err := os.Stat(g.s.path(".git", d)); err == nil {
			_, _ = g.git("rebase", "--abort")
		}
	}
	if _, err := g.git("fetch", "--quiet", "origin"); err != nil {
		return err
	}
	if err := g.lazy(); err != nil {
		return err
	}
	// sync discards local changes: be sure this is a ccsync store first.
	if !g.upstreamIsStore() {
		return fmt.Errorf("%s does not track a ccsync store (no %s upstream) — forget it (ccsync store forget) and set it up again", g.s.Dir, markerFile)
	}
	if _, err := g.git("reset", "--hard", "--quiet", "@{u}"); err != nil {
		return err
	}
	if _, err := g.git("clean", "-fdq"); err != nil {
		return err
	}
	return g.dropStrayParts()
}

// upstreamIsStore reports whether the fetched upstream holds a store marker.
func (g gitTransport) upstreamIsStore() bool {
	_, err := g.git("cat-file", "-e", "@{u}:"+markerFile)
	return err == nil
}

// commit commits the store's files. Only the sessions tree and the key
// files are committed — a stray plaintext file elsewhere in the clone must
// never end up in the remote.
func (g gitTransport) commit(message string) error {
	paths, err := g.storePaths()
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return ErrNothingToCommit
	}
	// Bundles are staged by stageParts; they are outside the checkout.
	exclude := ":(exclude,glob)" + sessionsDir + "/*/data.age*"
	if _, err := g.git(append(append([]string{"add", "-A", "--"}, paths...), exclude)...); err != nil {
		return err
	}
	if err := g.stageParts(); err != nil {
		return err
	}
	out, err := g.git("diff", "--cached", "--name-only")
	if err != nil {
		return err
	}
	if out == "" {
		return ErrNothingToCommit
	}
	_, err = g.git("commit", "--quiet", "-m", message)
	return err
}

// storePaths returns the store's top-level paths that exist on disk or in
// the index; git rejects a pathspec that matches neither.
func (g gitTransport) storePaths() ([]string, error) {
	all := []string{sessionsDir, markerFile, checkFile, keyFile}
	tracked, err := g.git(append([]string{"ls-files", "--"}, all...)...)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range all {
		_, statErr := os.Stat(g.s.path(p))
		if statErr == nil || containsPath(tracked, p) {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// containsPath reports whether the newline-separated file list has p or a
// file under p.
func containsPath(list, p string) bool {
	for _, f := range strings.Split(list, "\n") {
		if f == p || strings.HasPrefix(f, p+"/") {
			return true
		}
	}
	return false
}

// push publishes the current branch with an explicit refspec (independent
// of the user's push.default) and sets its upstream.
//
// With progress set, the unpublished commits go up pushCommits at a time,
// so one push never carries more than a few batches of data; each push
// that succeeds stays published even if a later one fails.
func (g gitTransport) push(progress func(TransferProgress)) error {
	if progress == nil {
		// Through gitProgress all the same, for its watch on the upload.
		return remoteMoved(g.gitProgress(func(TransferProgress) {}, "push", "--progress", "-u", "origin", "HEAD"))
	}
	ends := []string{"HEAD"}
	upstream, err := g.git("rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	branch, ok := strings.CutPrefix(upstream, "origin/")
	if err == nil && ok {
		list, err := g.git("rev-list", "--reverse", "@{u}..HEAD")
		if err != nil {
			return err
		}
		commits := strings.Fields(list)
		ends = nil
		for i := pushCommits; i < len(commits); i += pushCommits {
			ends = append(ends, commits[i-1]+":refs/heads/"+branch)
		}
		ends = append(ends, "HEAD")
	}
	for i, end := range ends {
		err := g.gitProgress(func(p TransferProgress) {
			p.Part, p.Parts = i+1, len(ends)
			progress(p)
		}, "push", "--progress", "-u", "origin", end)
		if err != nil {
			return remoteMoved(err)
		}
	}
	return nil
}

// pushCommits is how many commits one push carries at most.
const pushCommits = 5

// TransferProgress is how far an upload or download is: part Part of
// Parts (uploads only), Done of Total files (git objects) in this part,
// and as git reports them, the bytes moved so far and the speed ("36.1
// MiB", "155 KiB/s"; empty until git tells).
type TransferProgress struct {
	Part, Parts, Done, Total int
	Bytes, Rate              string
}

// A download moving fewer than stallBytes a second for stallTime fails, as
// does an upload that moves nothing for stallTime: the connection is taken
// for dead rather than waited on forever.
const stallBytes = 1000

var stallTime = 60 * time.Second

// SetStallTime changes how long a transfer may stall, for tests; the
// returned function restores it.
func SetStallTime(d time.Duration) (restore func()) {
	old := stallTime
	stallTime = d
	return func() { stallTime = old }
}

// ErrStalled means the connection to a git store stopped moving data.
var ErrStalled = errors.New("the connection to the store stalled (almost no data for a minute) — check the network and try again")

// stalled turns git's report of a transfer that fell below the speed limit
// into ErrStalled.
func stalled(err error) error {
	if err != nil && (strings.Contains(err.Error(), "Operation too slow") || strings.Contains(err.Error(), "curl 28")) {
		return fmt.Errorf("%w (%v)", ErrStalled, err)
	}
	return err
}

// remoteMoved marks a push rejected because another machine pushed first.
func remoteMoved(err error) error {
	if err != nil && (strings.Contains(err.Error(), "fetch first") ||
		strings.Contains(err.Error(), "non-fast-forward")) {
		return fmt.Errorf("%w: %v", ErrRemoteMoved, err)
	}
	return err
}

// History is how much a git store's history holds. A partial clone holds
// only part of it locally, so its size is unknown (-1) there.
func (g gitTransport) history() (History, error) {
	count, err := g.git("rev-list", "--count", "HEAD")
	if err != nil {
		return History{}, err
	}
	n, err := strconv.Atoi(count)
	if err != nil {
		return History{}, err
	}
	size, err := g.historySize()
	return History{Commits: n, Bytes: size}, err
}

// transferLine matches git's upload and download progress: "Writing
// objects:  45% (9/20), 36.11 MiB | 155.00 KiB/s" ("Receiving" when
// downloading; the sizes come once git has measured them).
var transferLine = regexp.MustCompile(`(?:Writing|Receiving) objects:\s+\d+% \((\d+)/(\d+)\)(?:, ([\d.]+) ([^\s,|]+)(?: \| ([\d.]+) ([^\s,]+))?)?,?\s*(?:done\.)?$`)

// parseTransfer reads one progress line; ok is false for other lines.
func parseTransfer(line string) (p TransferProgress, ok bool) {
	m := transferLine.FindStringSubmatch(line)
	if m == nil {
		return p, false
	}
	p.Done, _ = strconv.Atoi(m[1])
	p.Total, _ = strconv.Atoi(m[2])
	if m[3] != "" {
		p.Bytes = shortNumber(m[3]) + " " + m[4]
	}
	if m[5] != "" {
		p.Rate = shortNumber(m[5]) + " " + m[6]
	}
	return p, true
}

// shortNumber drops digits that don't matter: "36.11" -> "36.1",
// "155.00" -> "155".
func shortNumber(s string) string {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return s
	}
	if v >= 100 {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

// gitProgress runs git like git(), reporting its upload or download
// progress as it streams by. While git uploads, it watches the bytes sent:
// none for stallTime, and git is stopped with ErrStalled. Once the upload
// is done the server may take as long as it needs to answer.
func (g gitTransport) gitProgress(progress func(TransferProgress), args ...string) error {
	cmd, err := g.authed(g.command(g.s.Dir, args...))
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		return err
	}
	var mu sync.Mutex
	var uploading, killed bool
	var moved time.Time
	var last TransferProgress
	limit := stallTime // read once, before the watcher starts
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(limit / 8)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				mu.Lock()
				if uploading && time.Since(moved) > limit && !killed {
					killed = true
					_ = cmd.Process.Kill()
					// git's helpers (git-remote-https, stuck on the dead
					// connection) hold the pipe open too: stop reading.
					_ = stderr.Close()
				}
				mu.Unlock()
			}
		}
	}()
	var out strings.Builder
	sc := bufio.NewScanner(stderr)
	sc.Split(scanCRLF) // progress lines end in \r
	for sc.Scan() {
		line := sc.Text()
		if p, ok := parseTransfer(line); ok {
			if strings.HasPrefix(strings.TrimSpace(line), "Writing objects") {
				mu.Lock()
				if !uploading || p.Done != last.Done || p.Bytes != last.Bytes {
					moved = time.Now()
				}
				uploading, last = !strings.HasSuffix(line, "done."), p
				mu.Unlock()
			}
			progress(p)
			continue
		}
		out.WriteString(line + "\n")
	}
	err = cmd.Wait()
	mu.Lock()
	defer mu.Unlock()
	if killed {
		return fmt.Errorf("%w (nothing uploaded for %s)", ErrStalled, limit)
	}
	if err != nil {
		return stalled(fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(out.String())))
	}
	return nil
}

// scanCRLF splits at \r or \n.
func scanCRLF(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// compact pushes a parentless commit of the current tree in place of the
// remote branch. The push is leased on the commit the clone was synced to,
// so a push another machine made meanwhile is never overwritten. The
// clone's old objects are then pruned.
func (g gitTransport) compact() (CompactResult, error) {
	var r CompactResult
	upstream, err := g.git("rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	if err != nil {
		return r, err
	}
	branch, ok := strings.CutPrefix(upstream, "origin/")
	if !ok {
		return r, fmt.Errorf("store clone tracks %s, not a branch of origin", upstream)
	}
	old, err := g.git("rev-parse", "HEAD")
	if err != nil {
		return r, err
	}
	count, err := g.git("rev-list", "--count", "HEAD")
	if err != nil {
		return r, err
	}
	if r.Commits, err = strconv.Atoi(count); err != nil {
		return r, err
	}
	if r.Before, err = g.historySize(); err != nil {
		return r, err
	}
	if r.Commits <= 1 {
		r.After = r.Before
		return r, nil
	}
	fresh, err := g.git("commit-tree", "HEAD^{tree}", "-m", "ccsync: compact history")
	if err != nil {
		return r, err
	}
	ref := "refs/heads/" + branch
	err = g.gitProgress(func(TransferProgress) {}, "push", "--progress", "--force-with-lease="+ref+":"+old, "origin", fresh+":"+ref)
	if err != nil {
		if strings.Contains(err.Error(), "stale info") || strings.Contains(err.Error(), "fetch first") ||
			strings.Contains(err.Error(), "non-fast-forward") {
			return r, fmt.Errorf("%w: %v", ErrRemoteMoved, err)
		}
		return r, err
	}
	if _, err := g.git("reset", "--hard", "--quiet", fresh); err != nil {
		return r, err
	}
	// The remote is done; shrinking this clone is a bonus.
	if _, err := g.git("reflog", "expire", "--expire=now", "--all"); err == nil {
		_, _ = g.git("gc", "--quiet", "--prune=now")
	}
	r.After, err = g.historySize()
	return r, err
}

// historySize is how many bytes the clone's git objects take; -1 for a
// partial clone, which holds only part of the history.
func (g gitTransport) historySize() (int64, error) {
	if partial, _ := g.git("config", "--get", "remote.origin.promisor"); partial == "true" {
		return -1, nil
	}
	out, err := g.git("count-objects", "-v")
	if err != nil {
		return 0, err
	}
	var kib int64
	for _, line := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(line, ": ")
		if k == "size" || k == "size-pack" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return 0, err
			}
			kib += n
		}
	}
	return kib << 10, nil
}

// forget removes the local clone. It refuses a directory that isn't a
// ccsync clone, so a wrong path can't delete anything else.
func (g gitTransport) forget() error {
	if _, err := os.Stat(g.s.Dir); os.IsNotExist(err) {
		return nil
	}
	_, gitErr := os.Stat(g.s.path(".git"))
	_, markerErr := os.Stat(g.s.path(markerFile))
	_, headErr := g.git("rev-parse", "--verify", "--quiet", "HEAD")
	emptyRepo := headErr != nil // an init that never got its first push through
	if gitErr != nil || (markerErr != nil && !emptyRepo) {
		return fmt.Errorf("%s doesn't look like a ccsync store clone; not deleting it", g.s.Dir)
	}
	return os.RemoveAll(g.s.Dir)
}
