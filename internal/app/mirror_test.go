package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/vinh0809it/ccsync/internal/session"
	"github.com/vinh0809it/ccsync/internal/testutil"
)

const (
	mSynced = "4d000000-aaaa-bbbb-cccc-000000000001" // same on both sides
	mBehind = "4d000000-aaaa-bbbb-cccc-000000000002" // the store copy has more
	mAhead  = "4d000000-aaaa-bbbb-cccc-000000000003" // the local copy has more
	mLocal  = "4d000000-aaaa-bbbb-cccc-000000000004" // only here
	mStore  = "4d000000-aaaa-bbbb-cccc-000000000005" // only in the store
	mLive   = "4d000000-aaaa-bbbb-cccc-000000000006" // only here, open in Claude Code
)

// mirrorFixture builds a machine and store holding one session in each
// state above.
func mirrorFixture(t *testing.T) (testutil.Machine, *Client) {
	t.Helper()
	m, c := machine(t, testutil.Remote(t))
	u := func(id string) string { return `{"type":"user","uuid":"` + id + `"}` }
	synced := localSession(t, m, mSynced, u("s1"))
	behind := localSession(t, m, mBehind, u("b1"), u("b2"))
	ahead := localSession(t, m, mAhead, u("a1"))
	gone := localSession(t, m, mStore, u("x1"))
	if _, err := c.Push([]session.Session{synced, behind, ahead, gone}, "", PushOptions{}); err != nil {
		t.Fatal(err)
	}
	testutil.WriteFile(t, behind.File, testutil.CwdLine(project)+"\n"+u("b1")+"\n")
	appendLine(t, ahead.File, u("a2"))
	old := time.Now().Add(-time.Hour)
	os.Chtimes(ahead.File, old, old)
	os.Remove(gone.File)
	localSession(t, m, mLocal, u("l1"))
	live := localSession(t, m, mLive, u("v1"))
	now := time.Now()
	os.Chtimes(live.File, now, now)
	return m, c
}

func ids(items []MirrorItem) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.ID)
	}
	slices.Sort(out)
	return out
}

func allLocal(t *testing.T) []session.Session {
	t.Helper()
	locals, err := session.ListAll()
	if err != nil {
		t.Fatal(err)
	}
	return locals
}

func pick(locals []session.Session, want ...string) (out []session.Session) {
	for _, s := range locals {
		if slices.Contains(want, s.ID) {
			out = append(out, s)
		}
	}
	return out
}

func TestMirrorToStore(t *testing.T) {
	_, c := mirrorFixture(t)
	plan, err := c.PlanMirror(context.Background(), allLocal(t), true)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Same != 1 || !slices.Equal(ids(plan.Update), []string{mBehind, mAhead}) ||
		!slices.Equal(ids(plan.New), []string{mLocal}) || !slices.Equal(ids(plan.Extra), []string{mStore}) ||
		!slices.Equal(ids(plan.Active), []string{mLive}) {
		t.Fatalf("plan: %+v", plan)
	}

	push := pick(allLocal(t), mBehind, mAhead, mLocal)
	res, err := c.MirrorToStore(push, []string{mStore})
	if err != nil || len(res.Pushed) != 3 || len(res.Removed) != 1 {
		t.Fatalf("mirror: %+v %v", res, err)
	}

	// The store now matches this machine, the open session apart.
	plan, err = c.PlanMirror(context.Background(), allLocal(t), true)
	if err != nil || plan.Same != 4 || len(plan.Update)+len(plan.New)+len(plan.Extra) != 0 {
		t.Fatalf("plan after mirroring: %+v %v", plan, err)
	}
}

func TestMirrorFromStore(t *testing.T) {
	m, c := mirrorFixture(t)
	plan, err := c.PlanMirror(context.Background(), allLocal(t), false)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Same != 1 || !slices.Equal(ids(plan.Update), []string{mBehind, mAhead}) ||
		!slices.Equal(ids(plan.New), []string{mStore}) || !slices.Equal(ids(plan.Extra), []string{mLocal}) ||
		!slices.Equal(ids(plan.Active), []string{mLive}) {
		t.Fatalf("plan: %+v", plan)
	}

	// A mapping moves sessions new here, never ones replaced in place.
	moved, _ := session.ResolveProject(filepath.Join(t.TempDir(), "moved"))
	res, err := c.MirrorFromStore([]string{mBehind, mAhead, mStore}, PathMap{{From: project, To: moved}},
		allLocal(t), pick(allLocal(t), mLocal, mLive))
	if err != nil || len(res.Pulled) != 3 || len(res.Failed) != 0 {
		t.Fatalf("mirror: %+v %v", res, err)
	}
	// The local-only session is in the trash, the open one left in place.
	if !slices.Equal(res.Trashed, []string{mLocal}) || len(res.TrashFailed) != 1 || res.TrashFailed[0].ID != mLive {
		t.Fatalf("trash: %+v", res)
	}
	slug := session.SlugForPath(project)
	if _, err := os.Stat(filepath.Join(res.Trash, slug, mLocal+".jsonl")); err != nil {
		t.Fatalf("not in the trash: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.Claude, "projects", slug, mLocal+".jsonl")); !os.IsNotExist(err) {
		t.Fatalf("still in Claude Code's folder: %v", err)
	}
	// The newer local copy was replaced, and kept as a backup.
	if backups, _ := filepath.Glob(filepath.Join(m.Claude, "projects", slug, mAhead+".jsonl.bak-*")); len(backups) != 1 {
		t.Fatalf("backups of the replaced copy: %v", backups)
	}

	movedSlug := filepath.Join(m.Claude, "projects", session.SlugForPath(moved))
	if _, err := os.Stat(filepath.Join(movedSlug, mStore+".jsonl")); err != nil {
		t.Fatalf("the new session wasn't mapped: %v", err)
	}
	if _, err := os.Stat(filepath.Join(movedSlug, mAhead+".jsonl")); !os.IsNotExist(err) {
		t.Fatal("a replaced session was copied to the mapped folder instead of in place")
	}

	plan, err = c.PlanMirror(context.Background(), allLocal(t), false)
	if err != nil || plan.Same != 4 || len(plan.Update)+len(plan.New)+len(plan.Extra) != 0 {
		t.Fatalf("plan after mirroring: %+v %v", plan, err)
	}
}

// TestMirrorFromStoreKeepsLiveCopies: a session open in Claude Code is
// never replaced, even by a mirror.
func TestMirrorFromStoreKeepsLiveCopies(t *testing.T) {
	m, c := mirrorFixture(t)
	file := filepath.Join(m.Claude, "projects", session.SlugForPath(project), mAhead+".jsonl")
	now := time.Now()
	os.Chtimes(file, now, now)
	res, err := c.MirrorFromStore([]string{mAhead}, nil, allLocal(t), nil)
	if err != nil || len(res.Failed) != 1 || len(res.Pulled) != 0 {
		t.Fatalf("mirror over a live copy: %+v %v", res, err)
	}
}

// TestMirrorReplacesWhereTheCopyIs: a local copy whose folder isn't the
// one its recorded project maps to (a symlinked or drive-letter path, as
// on macOS and Windows) is replaced in its own folder, never duplicated.
func TestMirrorReplacesWhereTheCopyIs(t *testing.T) {
	m, c := mirrorFixture(t)
	want := filepath.Join(m.Claude, "projects", "-elsewhere", mAhead+".jsonl")
	os.MkdirAll(filepath.Dir(want), 0o700)
	if err := os.Rename(filepath.Join(m.Claude, "projects", session.SlugForPath(project), mAhead+".jsonl"), want); err != nil {
		t.Fatal(err)
	}
	res, err := c.MirrorFromStore([]string{mAhead}, nil, allLocal(t), nil)
	if err != nil || len(res.Pulled) != 1 || res.Pulled[0].Target != want {
		t.Fatalf("mirror: %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(m.Claude, "projects", session.SlugForPath(project), mAhead+".jsonl")); !os.IsNotExist(err) {
		t.Fatal("duplicated into the project's own folder")
	}
}
