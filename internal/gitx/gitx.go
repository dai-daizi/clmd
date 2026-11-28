package gitx

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Run runs git in dir and returns trimmed stdout.
func Run(dir string, args ...string) (string, error) {
	return RunTimeout(dir, 0, args...)
}

// RunTimeout is Run with a deadline; 0 means none.
func RunTimeout(dir string, timeout time.Duration, args ...string) (string, error) {
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	// Hooks have no terminal: a credential prompt would hang until the timeout.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	// git's children (ssh) can outlive a killed git and keep the pipes open.
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("git %s: timed out after %s", args[0], timeout)
		}
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func Root(dir string) (string, error) {
	return Run(dir, "rev-parse", "--show-toplevel")
}

// ExcludeFile is info/exclude in the common git dir, which all worktrees share.
func ExcludeFile(root string) (string, error) {
	common, err := Run(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.Join(common, "info", "exclude"), nil
}

func Origin(root string) (string, error) {
	return Run(root, "remote", "get-url", "origin")
}

// Tracked returns a function reporting whether the index has rel or anything
// below it. The index includes files deleted from the worktree and files
// outside a sparse checkout.
func Tracked(root string) (func(rel string) bool, error) {
	out, err := Run(root, "ls-files", "-z")
	if err != nil {
		return nil, err
	}
	paths := map[string]bool{}
	for _, f := range strings.Split(out, "\x00") {
		for f != "" && f != "." && !paths[f] {
			paths[f] = true
			f = filepath.ToSlash(filepath.Dir(f))
		}
	}
	return func(rel string) bool { return paths[rel] }, nil
}
