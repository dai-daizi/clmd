package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/dai-daizi/clmd/internal/config"
	"github.com/dai-daizi/clmd/internal/gitx"
	"github.com/dai-daizi/clmd/internal/store"
)

type hookInput struct {
	Cwd    string `json:"cwd"`
	Source string `json:"source"`
}

// Files Claude Code loads at session start. Others (subfolder CLAUDE.md) load
// later, when Claude works in that folder, so a fresh link is picked up anyway.
var startupMemoryFiles = []string{"CLAUDE.md", ".claude/CLAUDE.md"}

// runHook never fails: a broken clmd must not break Claude Code. Problems the
// user should act on go into the session context instead.
func runHook(args []string) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintln(os.Stderr, "clmd hook:", r)
		}
		os.Exit(0)
	}()
	var in hookInput
	data, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	json.Unmarshal(data, &in)

	cfg, err := config.Load()
	if err != nil {
		return
	}
	switch strings.Join(args, " ") {
	case "session-start":
		sessionStart(cfg, in)
	case "session-end":
		sessionEnd(in)
	}
}

func sessionStart(cfg config.Config, in hookInput) {
	if in.Cwd == "" {
		return
	}
	st := openStore(cfg)
	synced := false
	if in.Source == "startup" && !st.Conflicted() {
		// Another session holding the lock is syncing already; don't wait for it.
		if unlock, err := st.Lock(false); err == nil {
			// The 2s budget keeps a slow or offline network from delaying startup.
			fresh, _ := syncWithProject(cfg, st, in.Cwd, store.Options{FetchTimeout: 2 * time.Second})
			unlock()
			printFreshMemory(in.Cwd, fresh)
			synced = true
		}
	}
	if !synced {
		if p, err := resolveProject(cfg, in.Cwd); err == nil {
			if res, err := applyProject(cfg, p); err == nil {
				fresh := slices.DeleteFunc(res.Created, func(rel string) bool { return slices.Contains(res.Restored, rel) })
				printFreshMemory(in.Cwd, fresh)
			}
		}
	}

	if st.Conflicted() {
		fmt.Println("clmd: the user's private context store has a git sync conflict, so CLAUDE.md and other context files are not syncing between their devices. Tell the user to run `clmd sync` to resolve it.")
	}
}

// printFreshMemory prints memory files whose link was created just now:
// Claude Code read memory files before this hook ran, so it missed them.
func printFreshMemory(dir string, created []string) {
	if len(created) == 0 {
		return
	}
	root, err := gitx.Root(dir)
	if err != nil {
		return
	}
	for _, f := range startupMemoryFiles {
		fresh := false
		for _, c := range created {
			if f == c || strings.HasPrefix(f, c+"/") {
				fresh = true
			}
		}
		if !fresh {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(f))
		content, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		fmt.Printf("Contents of %s (project instructions; clmd linked this file after the session had already loaded memory files):\n\n%s\n\n", path, content)
	}
}

// sessionEnd starts the push in its own session and returns at once: Claude
// Code cancels SessionEnd hooks after a second or two, and a process in the
// hook's session would be killed with it.
func sessionEnd(in hookInput) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if err := os.MkdirAll(config.StateDir(), 0o755); err != nil {
		return
	}
	logFile, err := os.OpenFile(filepath.Join(config.StateDir(), "sync.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return
	}
	defer logFile.Close()
	cmd := exec.Command(exe, "sync", "--background")
	cmd.Dir = in.Cwd
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Start()
}
