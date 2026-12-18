// Package claudehooks adds ccsync's hooks to Claude Code's user settings
// ($CLAUDE_CONFIG_DIR/settings.json or ~/.claude/settings.json) and takes
// them out again, leaving everything else in the file as it was.
package claudehooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vinh0809it/ccsync/internal/session"
)

// Events are the hook events ccsync uses, each run as `<ccsync> hook <arg>`.
var Events = []struct{ Name, Arg string }{
	{"SessionEnd", "session-end"},
	{"SessionStart", "session-start"},
}

// SettingsPath is Claude Code's user settings file.
func SettingsPath() (string, error) {
	dir, err := session.ClaudeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

// Command is the hook command running bin with `hook arg`.
func Command(bin, arg string) string {
	// Forward slashes work for Windows paths too, in cmd and in bash.
	return `"` + filepath.ToSlash(bin) + `" hook ` + arg
}

// isOurs tells ccsync's hook commands, from any install path, apart.
func isOurs(command, arg string) bool {
	return strings.Contains(strings.ToLower(command), "ccsync") && strings.HasSuffix(strings.TrimSpace(command), " hook "+arg)
}

// Installed reports whether every ccsync hook is in the settings, run by
// bin.
func Installed(bin string) (bool, error) {
	_, settings, err := load()
	if err != nil {
		return false, err
	}
	hooks, err := hooksOf(settings)
	if err != nil {
		return false, err
	}
	for _, ev := range Events {
		event, arg := ev.Name, ev.Arg
		groups, err := groupsOf(hooks, event)
		if err != nil {
			return false, err
		}
		found := false
		for _, g := range groups {
			for _, h := range g.hooks() {
				if h.Command == Command(bin, arg) {
					found = true
				}
			}
		}
		if !found {
			return false, nil
		}
	}
	return true, nil
}

// Install adds ccsync's hooks, run by bin, replacing any ccsync hooks
// already there (say from another install path).
func Install(bin string) error { return update(bin) }

// Uninstall takes ccsync's hooks out.
func Uninstall() error { return update("") }

func update(bin string) error {
	path, settings, err := load()
	if err != nil {
		return err
	}
	hooks, err := hooksOf(settings)
	if err != nil {
		return err
	}
	changed := false
	for _, ev := range Events {
		event, arg := ev.Name, ev.Arg
		groups, err := groupsOf(hooks, event)
		if err != nil {
			return err
		}
		var kept []group
		for _, g := range groups {
			hs := g.hooks()
			n := len(hs)
			hs = deleteFunc(hs, func(h hook) bool { return isOurs(h.Command, arg) })
			if len(hs) == n {
				kept = append(kept, g)
				continue
			}
			changed = true
			if len(hs) > 0 { // another tool's hooks shared the group
				if err := g.set("hooks", hs); err != nil {
					return err
				}
				kept = append(kept, g)
			}
		}
		if bin != "" {
			var g group
			if err := g.set("hooks", []hook{{Type: "command", Command: Command(bin, arg), Timeout: 10}}); err != nil {
				return err
			}
			kept = append(kept, g)
			changed = true
		}
		if len(kept) == 0 {
			hooks.del(event)
		} else if err := hooks.set(event, kept); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	if len(hooks) == 0 {
		settings.del("hooks")
	} else if err := settings.set("hooks", hooks); err != nil {
		return err
	}
	return save(path, settings)
}

type hook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

// group is one matcher group of an event: {"matcher": ..., "hooks": [...]}.
type group = object

func (g group) hooks() []hook {
	var hs []hook
	if raw, ok := g.get("hooks"); ok {
		_ = json.Unmarshal(raw, &hs) // not ccsync's format: none of ours
	}
	return hs
}

func hooksOf(settings object) (object, error) {
	var hooks object
	if raw, ok := settings.get("hooks"); ok && !isNull(raw) {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			return nil, fmt.Errorf("Claude Code's settings: hooks: %w", err)
		}
	}
	return hooks, nil
}

func groupsOf(hooks object, event string) ([]group, error) {
	var groups []group
	if raw, ok := hooks.get(event); ok && !isNull(raw) {
		if err := json.Unmarshal(raw, &groups); err != nil {
			return nil, fmt.Errorf("Claude Code's settings: hooks.%s: %w", event, err)
		}
	}
	return groups, nil
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

func load() (string, object, error) {
	path, err := SettingsPath()
	if err != nil {
		return "", nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return path, object{}, nil
	}
	if err != nil {
		return "", nil, err
	}
	var settings object
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &settings); err != nil {
			return "", nil, fmt.Errorf("%s isn't valid JSON — fix it, then try again: %w", path, err)
		}
	}
	return path, settings, nil
}

func save(path string, settings object) error {
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, data, "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func deleteFunc[T any](s []T, del func(T) bool) []T {
	out := s[:0]
	for _, v := range s {
		if !del(v) {
			out = append(out, v)
		}
	}
	return out
}
