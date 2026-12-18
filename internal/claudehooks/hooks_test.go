package claudehooks

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInstallKeepsTheRest(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	path := filepath.Join(dir, "settings.json")
	orig := `{
  "theme": "dark",
  "hooks": {
    "PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "rtk hook claude"}]}],
    "SessionEnd": [{"hooks": [{"type": "command", "command": "notify-send bye"}, {"type": "command", "command": "\"/old/ccsync\" hook session-end"}]}]
  },
  "statusLine": {"type": "command", "command": "x"}
}
`
	if err := os.WriteFile(path, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := "/home/a/.local/bin/ccsync"
	if ok, _ := Installed(bin); ok {
		t.Fatal("installed before Install")
	}
	if err := Install(bin); err != nil {
		t.Fatal(err)
	}
	if ok, err := Installed(bin); !ok || err != nil {
		t.Fatalf("Installed after Install: %v %v", ok, err)
	}
	data, _ := os.ReadFile(path)
	s := string(data)
	for _, want := range []string{`"rtk hook claude"`, `"notify-send bye"`, `"\"/home/a/.local/bin/ccsync\" hook session-end"`,
		`"\"/home/a/.local/bin/ccsync\" hook session-start"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "/old/ccsync") {
		t.Fatalf("the old ccsync hook stayed:\n%s", s)
	}
	if !(strings.Index(s, `"theme"`) < strings.Index(s, `"hooks"`) && strings.Index(s, `"hooks"`) < strings.Index(s, `"statusLine"`)) {
		t.Fatalf("keys reordered:\n%s", s)
	}
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o644 { // no Unix modes there
		t.Fatalf("mode changed: %v", fi.Mode())
	}
	// Installing again changes nothing.
	if err := Install(bin); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(path); string(again) != s {
		t.Fatalf("second install changed the file:\n%s", again)
	}

	if err := Uninstall(); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	s = string(data)
	if strings.Contains(s, "ccsync") || strings.Contains(s, "SessionStart") {
		t.Fatalf("left after Uninstall:\n%s", s)
	}
	if !strings.Contains(s, `"notify-send bye"`) || !strings.Contains(s, `"rtk hook claude"`) {
		t.Fatalf("Uninstall took other hooks:\n%s", s)
	}
}

func TestInstallWithoutSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if err := Install("/bin/ccsync"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := Installed("/bin/ccsync"); !ok {
		t.Fatal("not installed")
	}
	if err := Uninstall(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	if strings.TrimSpace(string(data)) != "{}" {
		t.Fatalf("after uninstall: %s", data)
	}
}

func TestBrokenSettingsAreLeftAlone(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	path := filepath.Join(dir, "settings.json")
	os.WriteFile(path, []byte(`{"theme": `), 0o600)
	if err := Install("/bin/ccsync"); err == nil {
		t.Fatal("installed into a broken file")
	}
	if data, _ := os.ReadFile(path); string(data) != `{"theme": ` {
		t.Fatalf("broken file changed: %s", data)
	}
}
