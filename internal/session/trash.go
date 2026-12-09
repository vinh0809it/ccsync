package session

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// MoveToTrash moves a session — its transcript and companion directory —
// out of Claude Code's reach into trash, under its project folder's name,
// so it can be put back by moving it again. It returns the transcript's
// new path.
func MoveToTrash(s Session, trash string) (string, error) {
	dest := filepath.Join(trash, filepath.Base(filepath.Dir(s.File)))
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return "", err
	}
	moved := filepath.Join(dest, filepath.Base(s.File))
	// The companion directory first: a transcript left behind is still a
	// whole session, a companion directory alone is not.
	if s.Dir != "" {
		if _, err := os.Lstat(s.Dir); err == nil {
			if err := move(s.Dir, filepath.Join(dest, filepath.Base(s.Dir))); err != nil {
				return "", err
			}
		}
	}
	return moved, move(s.File, moved)
}

// move renames src to dst, copying when they are on different file
// systems.
func move(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return &fs.PathError{Op: "move", Path: dst, Err: fs.ErrExist}
	}
	err := os.Rename(src, dst)
	var linkErr *os.LinkError
	if err == nil || !errors.As(err, &linkErr) {
		return err
	}
	if err := copyTree(src, dst); err != nil {
		os.RemoveAll(dst)
		return err
	}
	return os.RemoveAll(src)
}

// copyTree copies regular files and directories (a session holds nothing
// else; anything else is skipped), keeping modification times.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o700)
		case !info.Mode().IsRegular():
			return nil
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		return os.Chtimes(target, info.ModTime(), info.ModTime())
	})
}
