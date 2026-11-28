package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dai-daizi/clmd/internal/gitx"
)

var (
	ErrConflict   = errors.New("store changes conflict with the remote")
	ErrRebasing   = errors.New("a rebase is in progress in the store; finish or abort it first")
	ErrLockBusy   = errors.New("another clmd sync is running")
	conflictFlag  = "conflict"
	lastSyncState = "last-sync"
)

type Store struct {
	Dir      string
	StateDir string
}

// Lock serializes git operations on the store across processes. With wait
// false it returns ErrLockBusy instead of blocking.
func (s Store) Lock(wait bool) (unlock func(), err error) {
	if err := os.MkdirAll(s.StateDir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.StateDir, "lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLockBusy
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

func (s Store) Conflicted() bool {
	_, err := os.Stat(filepath.Join(s.StateDir, conflictFlag))
	return err == nil
}

// Options sets the network deadlines; 0 means no deadline.
type Options struct {
	Push         bool
	FetchTimeout time.Duration
	PushTimeout  time.Duration
}

// Sync commits local store changes, rebases them onto the remote and, with
// Push, pushes them. The caller holds the lock. A rebase conflict is aborted,
// leaving the local commits in place, and sets the conflict flag; a successful
// sync clears it.
func (s Store) Sync(o Options) (err error) {
	defer func() { s.record(err) }()

	if s.rebasing() {
		return ErrRebasing
	}
	if err := s.commit(); err != nil {
		return err
	}

	_, upErr := gitx.Run(s.Dir, "rev-parse", "--abbrev-ref", "@{upstream}")
	hasUpstream := upErr == nil

	if hasUpstream {
		if _, err := gitx.RunTimeout(s.Dir, o.FetchTimeout, "fetch", "--quiet"); err != nil {
			return err
		}
		// Rebase only after the fetch finished: killing git mid-rebase would
		// leave the store half-rebased.
		if _, err := gitx.Run(s.Dir, "rebase", "--quiet", "@{upstream}"); err != nil {
			gitx.Run(s.Dir, "rebase", "--abort")
			s.setConflict(true)
			return ErrConflict
		}
	}
	s.setConflict(false)

	if !o.Push || !s.hasCommits() {
		return nil
	}
	if !hasUpstream {
		_, err := gitx.RunTimeout(s.Dir, o.PushTimeout, "push", "--quiet", "-u", "origin", "HEAD")
		return err
	}
	ahead, err := gitx.Run(s.Dir, "rev-list", "--count", "@{upstream}..HEAD")
	if err != nil || ahead == "0" {
		return err
	}
	_, err = gitx.RunTimeout(s.Dir, o.PushTimeout, "push", "--quiet")
	return err
}

func (s Store) commit() error {
	if _, err := gitx.Run(s.Dir, "add", "-A"); err != nil {
		return err
	}
	if _, err := gitx.Run(s.Dir, "diff", "--cached", "--quiet"); err == nil {
		return nil
	}
	host, _ := os.Hostname()
	_, err := gitx.Run(s.Dir, "commit", "--quiet", "-m", "clmd: sync from "+host)
	return err
}

func (s Store) hasCommits() bool {
	_, err := gitx.Run(s.Dir, "rev-parse", "--verify", "--quiet", "HEAD")
	return err == nil
}

func (s Store) rebasing() bool {
	for _, d := range []string{"rebase-merge", "rebase-apply"} {
		if p, err := gitx.Run(s.Dir, "rev-parse", "--git-path", d); err == nil {
			if !filepath.IsAbs(p) {
				p = filepath.Join(s.Dir, p)
			}
			if _, err := os.Stat(p); err == nil {
				return true
			}
		}
	}
	return false
}

func (s Store) setConflict(on bool) {
	path := filepath.Join(s.StateDir, conflictFlag)
	if on {
		os.MkdirAll(s.StateDir, 0o755)
		os.WriteFile(path, nil, 0o644)
	} else {
		os.Remove(path)
	}
}

func (s Store) record(err error) {
	msg := "ok"
	if err != nil {
		msg = "error: " + err.Error()
	}
	os.MkdirAll(s.StateDir, 0o755)
	line := time.Now().Format(time.RFC3339) + " " + msg + "\n"
	os.WriteFile(filepath.Join(s.StateDir, lastSyncState), []byte(line), 0o644)
}

// LastSync is the time and outcome of the last sync attempt, or "" if none.
func (s Store) LastSync() string {
	b, err := os.ReadFile(filepath.Join(s.StateDir, lastSyncState))
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Status summarizes uncommitted changes and unpushed commits.
func (s Store) Status() string {
	var parts []string
	if out, err := gitx.Run(s.Dir, "status", "--porcelain"); err == nil && out != "" {
		parts = append(parts, fmt.Sprintf("%d uncommitted change(s)", len(strings.Split(out, "\n"))))
	}
	if ahead, err := gitx.Run(s.Dir, "rev-list", "--count", "@{upstream}..HEAD"); err == nil && ahead != "0" {
		parts = append(parts, ahead+" unpushed commit(s)")
	} else if err != nil && s.hasCommits() {
		parts = append(parts, "no upstream branch yet")
	}
	if len(parts) == 0 {
		return "clean"
	}
	return strings.Join(parts, ", ")
}
