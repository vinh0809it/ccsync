package session

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMoveToTrash(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "-home-alice-web")
	file := filepath.Join(proj, "abc.jsonl")
	dir := filepath.Join(proj, "abc")
	os.MkdirAll(filepath.Join(dir, "subagents"), 0o700)
	os.WriteFile(file, []byte("{}\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "subagents", "a.jsonl"), []byte("x"), 0o600)

	trash := filepath.Join(t.TempDir(), "trash")
	moved, err := MoveToTrash(Session{ID: "abc", File: file, Dir: dir}, trash)
	if err != nil || moved != filepath.Join(trash, "-home-alice-web", "abc.jsonl") {
		t.Fatalf("moved to %s: %v", moved, err)
	}
	if _, err := os.Stat(filepath.Join(trash, "-home-alice-web", "abc", "subagents", "a.jsonl")); err != nil {
		t.Fatalf("companion directory: %v", err)
	}
	for _, p := range []string{file, dir} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s left behind", p)
		}
	}
	// Never over an earlier one.
	os.WriteFile(file, []byte("{}\n"), 0o600)
	if _, err := MoveToTrash(Session{ID: "abc", File: file}, trash); err == nil {
		t.Fatal("moved over a session already in the trash")
	}
}
