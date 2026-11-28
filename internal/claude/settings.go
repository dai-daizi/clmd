package claude

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/pretty"
	"github.com/tidwall/sjson"
)

var hookCommands = map[string]string{
	"SessionStart": "hook session-start",
	"SessionEnd":   "hook session-end",
}

const dirsKey = "permissions.additionalDirectories"

// SettingsPath honors CLAUDE_CONFIG_DIR, which Claude Code uses in place of ~/.claude.
func SettingsPath() string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".claude")
	}
	return filepath.Join(dir, "settings.json")
}

// Install adds clmd's hooks and the store as an additional directory, replacing
// earlier clmd entries so a moved binary or store is picked up. Other settings
// keep their order and values.
func Install(settingsPath, exe, store string) error {
	return edit(settingsPath, func(js string) (string, error) {
		js, err := removeOurs(js, store)
		if err != nil {
			return "", err
		}
		for _, event := range []string{"SessionStart", "SessionEnd"} {
			group := map[string]any{"hooks": []map[string]string{{
				"type":    "command",
				"command": shellQuote(exe) + " " + hookCommands[event],
			}}}
			if js, err = sjson.Set(js, "hooks."+event+".-1", group); err != nil {
				return "", err
			}
		}
		return sjson.Set(js, dirsKey+".-1", store)
	})
}

// Uninstall removes what Install added.
func Uninstall(settingsPath, store string) error {
	return edit(settingsPath, func(js string) (string, error) { return removeOurs(js, store) })
}

func removeOurs(js, store string) (string, error) {
	var err error
	for event, suffix := range hookCommands {
		groups := gjson.Get(js, "hooks."+event).Array()
		// Delete from the end so earlier indexes stay valid.
		for i := len(groups) - 1; i >= 0; i-- {
			if isOurs(groups[i], suffix) {
				if js, err = sjson.Delete(js, fmt.Sprintf("hooks.%s.%d", event, i)); err != nil {
					return "", err
				}
			}
		}
		if len(gjson.Get(js, "hooks."+event).Array()) == 0 {
			js, _ = sjson.Delete(js, "hooks."+event)
		}
	}
	if hooks := gjson.Get(js, "hooks"); hooks.Exists() && len(hooks.Map()) == 0 {
		js, _ = sjson.Delete(js, "hooks")
	}

	dirs := gjson.Get(js, dirsKey).Array()
	for i := len(dirs) - 1; i >= 0; i-- {
		if dirs[i].String() == store {
			if js, err = sjson.Delete(js, fmt.Sprintf("%s.%d", dirsKey, i)); err != nil {
				return "", err
			}
		}
	}
	if d := gjson.Get(js, dirsKey); d.Exists() && len(d.Array()) == 0 {
		js, _ = sjson.Delete(js, dirsKey)
	}
	if p := gjson.Get(js, "permissions"); p.Exists() && len(p.Map()) == 0 {
		js, _ = sjson.Delete(js, "permissions")
	}
	return js, nil
}

func isOurs(group gjson.Result, suffix string) bool {
	for _, h := range group.Get("hooks").Array() {
		cmd := h.Get("command").String()
		if strings.HasSuffix(cmd, " "+suffix) && strings.Contains(cmd, "clmd") {
			return true
		}
	}
	return false
}

func edit(path string, change func(string) (string, error)) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		data = []byte("{}")
	} else if err != nil {
		return err
	}
	if !gjson.ValidBytes(data) {
		return fmt.Errorf("%s is not valid JSON; fix it and run again", path)
	}
	out, err := change(string(data))
	if err != nil {
		return err
	}
	// Claude Code writes this file with 2-space indentation; keep key order.
	formatted := pretty.PrettyOptions([]byte(out), &pretty.Options{Indent: "  ", Width: 80})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, formatted, 0o644)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
