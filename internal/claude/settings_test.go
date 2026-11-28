package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

const existing = `{
  "model": "opus",
  "hooks": {
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "echo hi"}]}
    ],
    "Stop": [
      {"hooks": [{"type": "command", "command": "notify"}]}
    ]
  },
  "permissions": {"allow": ["Bash(ls)"], "additionalDirectories": ["/data"]},
  "env": {"A": "1"}
}`

func TestInstallUninstall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(path, []byte(existing), 0o644)

	for range 2 {
		if err := Install(path, "/opt/my bin/clmd", "/home/u/.local/share/clmd/store"); err != nil {
			t.Fatal(err)
		}
	}
	js := readJSON(t, path)

	start := gjson.Get(js, "hooks.SessionStart.#.hooks.0.command").Array()
	if len(start) != 2 || start[0].String() != "echo hi" || start[1].String() != "'/opt/my bin/clmd' hook session-start" {
		t.Errorf("SessionStart = %v", start)
	}
	if got := gjson.Get(js, "hooks.SessionEnd.#").Int(); got != 1 {
		t.Errorf("SessionEnd has %d groups after installing twice", got)
	}
	dirs := gjson.Get(js, "permissions.additionalDirectories").Array()
	if len(dirs) != 2 || dirs[1].String() != "/home/u/.local/share/clmd/store" {
		t.Errorf("additionalDirectories = %v", dirs)
	}
	if !strings.HasPrefix(js, "{\n  \"model\"") {
		t.Errorf("key order changed:\n%s", js)
	}

	if err := Uninstall(path, "/home/u/.local/share/clmd/store"); err != nil {
		t.Fatal(err)
	}
	js = readJSON(t, path)
	for key, want := range map[string]string{
		"hooks.SessionStart.#":              "1",
		"hooks.SessionEnd":                  "",
		"hooks.Stop.#":                      "1",
		"permissions.additionalDirectories": `["/data"]`,
		"permissions.allow.0":               `"Bash(ls)"`,
		"env.A":                             `"1"`,
	} {
		if got := gjson.Get(js, key).Raw; strings.ReplaceAll(got, " ", "") != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
}

func TestInstallIntoMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "settings.json")
	if err := Install(path, "/bin/clmd", "/store"); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(path, "/store"); err != nil {
		t.Fatal(err)
	}
	if js := strings.TrimSpace(readJSON(t, path)); js != "{}" {
		t.Errorf("after uninstall: %s", js)
	}
}

func TestRefusesInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(path, []byte(`{"model": `), 0o644)
	if err := Install(path, "/bin/clmd", "/store"); err == nil {
		t.Fatal("expected an error")
	}
	if b, _ := os.ReadFile(path); string(b) != `{"model": ` {
		t.Error("file was changed")
	}
}

func readJSON(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !gjson.ValidBytes(b) {
		t.Fatalf("invalid JSON:\n%s", b)
	}
	return string(b)
}
