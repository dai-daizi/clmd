package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Config is per machine and never synced: clone paths differ between devices.
type Config struct {
	Store string `json:"store"`
	// Links maps an absolute clone path to a project id set with `clmd link`.
	Links map[string]string `json:"links,omitempty"`
}

var ErrNotInitialized = errors.New("clmd is not set up on this machine, run `clmd init <store-url>`")

func Load() (Config, error) {
	var c Config
	data, err := os.ReadFile(Path())
	if errors.Is(err, fs.ErrNotExist) {
		return c, ErrNotInitialized
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, err
	}
	if c.Store == "" {
		return c, ErrNotInitialized
	}
	return c, nil
}

func (c Config) Save() error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(Path()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(Path(), append(data, '\n'), 0o644)
}

func Path() string {
	return filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "clmd", "config.json")
}

func DefaultStore() string {
	return filepath.Join(xdg("XDG_DATA_HOME", ".local/share"), "clmd", "store")
}

func StateDir() string {
	return filepath.Join(xdg("XDG_STATE_HOME", ".local/state"), "clmd")
}

func xdg(env, fallback string) string {
	if dir := os.Getenv(env); filepath.IsAbs(dir) {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback)
}
