package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dai-daizi/clmd/internal/claude"
	"github.com/dai-daizi/clmd/internal/config"
	"github.com/dai-daizi/clmd/internal/exclude"
	"github.com/dai-daizi/clmd/internal/gitx"
	"github.com/dai-daizi/clmd/internal/link"
	"github.com/dai-daizi/clmd/internal/store"
)

func cmdInit(args []string) error {
	if len(args) > 1 {
		return errors.New("usage: clmd init [store-url]")
	}
	cfg, err := config.Load()
	if errors.Is(err, config.ErrNotInitialized) {
		cfg.Store = config.DefaultStore()
	} else if err != nil {
		return err
	}

	if _, err := os.Stat(filepath.Join(cfg.Store, ".git")); err == nil {
		fmt.Println("Using the existing store at", cfg.Store)
	} else if len(args) == 0 {
		return errors.New("usage: clmd init <store-url> (the private repo that holds your context files)")
	} else {
		if err := os.MkdirAll(filepath.Dir(cfg.Store), 0o755); err != nil {
			return err
		}
		if _, err := gitx.Run("", "clone", "--quiet", args[0], cfg.Store); err != nil {
			return err
		}
		fmt.Println("Cloned the store to", cfg.Store)
	}
	if err := cfg.Save(); err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if err := claude.Install(claude.SettingsPath(), exe, cfg.Store); err != nil {
		return err
	}
	fmt.Println("Installed the Claude Code hooks in", claude.SettingsPath())
	fmt.Println("Next: run `clmd apply ~/your/code/dir` to link existing clones, or just open Claude Code in one.")
	return nil
}

func cmdApply(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if len(args) > 1 {
		return errors.New("usage: clmd apply [dir]")
	}
	if len(args) == 0 {
		p, err := resolveProject(cfg, ".")
		if err != nil {
			return err
		}
		res, err := applyProject(cfg, p)
		if err != nil {
			return err
		}
		fmt.Printf("%s (%s)\n", p.root, p.id)
		printResult(res)
		if len(res.Managed) == 0 && len(res.Removed) == 0 {
			fmt.Println("  nothing in the store for this project; add files with `clmd adopt <path>`")
		}
		return nil
	}

	clones, err := findClones(args[0])
	if err != nil {
		return err
	}
	for _, dir := range clones {
		p, err := resolveProject(cfg, dir)
		if err != nil {
			continue
		}
		res, err := applyProject(cfg, p)
		if err != nil {
			fmt.Printf("%s (%s)\n  error: %v\n", p.root, p.id, err)
			continue
		}
		if len(res.Created)+len(res.Restored)+len(res.Removed)+len(res.Conflicts) > 0 {
			fmt.Printf("%s (%s)\n", p.root, p.id)
			printResult(res)
		}
	}
	return nil
}

// findClones returns every git working tree under dir, without descending
// into them (nested repos and submodules are not scanned).
func findClones(dir string) ([]string, error) {
	var clones []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir {
				return err
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			clones = append(clones, path)
			return filepath.SkipDir
		}
		return nil
	})
	return clones, err
}

func cmdAdopt(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: clmd adopt <path>")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	p, err := resolveProject(cfg, filepath.Dir(abs))
	if err != nil {
		return err
	}
	// git reports the root with symlinks resolved; compare like with like.
	if dir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		abs = filepath.Join(dir, filepath.Base(abs))
	}
	if !isUnder(abs, p.root) || abs == p.root {
		return fmt.Errorf("%s is not inside the repo at %s", args[0], p.root)
	}
	rel, _ := filepath.Rel(p.root, abs)
	rel = filepath.ToSlash(rel)
	if rel == ".git" || strings.HasPrefix(rel, ".git/") {
		return errors.New("refusing to adopt git's own files")
	}

	info, err := os.Lstat(abs)
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink; clmd only adopts regular files and folders", rel)
	}
	tracked, err := gitx.Tracked(p.root)
	if err != nil {
		return err
	}
	if tracked(rel) {
		return fmt.Errorf("%s is tracked by the project; clmd only manages files the project doesn't track", rel)
	}
	dest := filepath.Join(cfg.Store, filepath.FromSlash(p.id), filepath.FromSlash(rel))
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("the store already has %s/%s; remove one of the two first", p.id, rel)
	}

	if err := move(abs, dest); err != nil {
		return err
	}
	res, err := applyProject(cfg, p)
	if err != nil {
		return err
	}
	fmt.Printf("%s (%s)\n", p.root, p.id)
	printResult(res)
	return nil
}

func move(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	err := os.Rename(src, dst)
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	// The store and the clone are on different filesystems.
	if err := copyTree(src, dst); err != nil {
		os.RemoveAll(dst)
		return err
	}
	return os.RemoveAll(src)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm())
		case info.Mode()&fs.ModeSymlink != 0:
			dest, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(dest, target)
		default:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(target, data, info.Mode().Perm())
		}
	})
}

func cmdLink(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: clmd link <id>   (e.g. github.com/you/project)\n       clmd link --unset")
	}
	unset := args[0] == "--unset"
	if !unset {
		if err := validID(args[0]); err != nil {
			return err
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	root, err := gitx.Root(".")
	if err != nil {
		return errors.New("not inside a git repository")
	}

	if unset {
		if _, ok := cfg.Links[root]; !ok {
			return errors.New("this clone has no id set with `clmd link`")
		}
		delete(cfg.Links, root)
	} else {
		if cfg.Links == nil {
			cfg.Links = map[string]string{}
		}
		cfg.Links[root] = args[0]
	}
	if err := cfg.Save(); err != nil {
		return err
	}

	p, err := resolveProject(cfg, root)
	if unset && err != nil {
		// No remote to fall back to, so the clone has no project any more.
		removed, err := removeLinks(cfg, root)
		if err != nil {
			return err
		}
		for _, rel := range removed {
			fmt.Println("  removed  ", rel)
		}
		fmt.Println("This clone has no origin remote, so it no longer has a project id.")
		return nil
	}
	if err != nil {
		return err
	}
	res, err := applyProject(cfg, p)
	if err != nil {
		return err
	}
	fmt.Printf("%s (%s)\n", p.root, p.id)
	printResult(res)
	return nil
}

func cmdUnapply(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: clmd unapply")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	root, err := gitx.Root(".")
	if err != nil {
		return errors.New("not inside a git repository")
	}
	removed, err := removeLinks(cfg, root)
	if err != nil {
		return err
	}
	for _, rel := range removed {
		fmt.Println("  removed  ", rel)
	}
	fmt.Println("While the store has files for this project, opening Claude Code here links them again.")
	return nil
}

// removeLinks removes the clone's links and its exclude block. It needs only
// the repo root, so it works when the clone has no project id.
func removeLinks(cfg config.Config, root string) ([]string, error) {
	excludeFile, err := gitx.ExcludeFile(root)
	if err != nil {
		return nil, err
	}
	managed, err := exclude.Read(excludeFile)
	if err != nil {
		return nil, err
	}
	removed, err := link.Remove(cfg.Store, root, managed)
	if err != nil {
		return removed, err
	}
	return removed, exclude.Write(excludeFile, nil)
}

func cmdStatus(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: clmd status")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st := openStore(cfg)

	if p, err := resolveProject(cfg, "."); err == nil {
		fmt.Printf("Project  %s\nId       %s\n", p.root, p.id)
		if err := projectStatus(cfg, p); err != nil {
			return err
		}
	} else if _, rootErr := gitx.Root("."); rootErr == nil {
		fmt.Println("Project  ", err)
	}

	fmt.Printf("\nStore    %s\n         %s\n", cfg.Store, st.Status())
	if last := st.LastSync(); last != "" {
		fmt.Println("Synced  ", last)
	}
	if st.Conflicted() {
		fmt.Println("\nThe store has a sync conflict and auto-sync is paused. Run `clmd sync`.")
	}
	return nil
}

func projectStatus(cfg config.Config, p project) error {
	managed, err := exclude.Read(p.exclude)
	if err != nil {
		return err
	}
	tracked, err := gitx.Tracked(p.root)
	if err != nil {
		return err
	}
	visible, err := untrackedPaths(p.root)
	if err != nil {
		return err
	}
	if len(managed) == 0 {
		fmt.Println("Links    none")
	}
	problems := 0
	for _, rel := range managed {
		state := "ok"
		dest, err := os.Readlink(filepath.Join(p.root, filepath.FromSlash(rel)))
		switch {
		case tracked(rel):
			state = "LEAK: tracked by the project"
		case visible(rel):
			state = "LEAK: shows in git status"
		case err != nil:
			state = "not a link, run `clmd apply`"
		case dest != filepath.Join(cfg.Store, filepath.FromSlash(p.id), filepath.FromSlash(rel)):
			state = "points elsewhere, run `clmd apply`"
		}
		if state != "ok" {
			problems++
		}
		fmt.Printf("  %-40s %s\n", rel, state)
	}
	unlinked, err := unlinkedStoreFiles(filepath.Join(cfg.Store, filepath.FromSlash(p.id)), managed)
	if err != nil {
		return err
	}
	for _, rel := range unlinked {
		fmt.Printf("  %-40s %s\n", rel, "not linked: the project has its own file here, or run `clmd apply`")
	}
	if problems > 0 {
		return fmt.Errorf("%d problem(s) with this project's links", problems)
	}
	return nil
}

// unlinkedStoreFiles lists files in the project's store folder that no
// managed link covers, e.g. a CLAUDE.md the team has since committed.
func unlinkedStoreFiles(projectStore string, managed []string) ([]string, error) {
	var unlinked []string
	err := filepath.WalkDir(projectStore, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && path == projectStore {
			return filepath.SkipAll
		}
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(projectStore, path)
		rel = filepath.ToSlash(rel)
		for _, m := range managed {
			if rel == m || strings.HasPrefix(rel, m+"/") {
				return nil
			}
		}
		unlinked = append(unlinked, rel)
		return nil
	})
	return unlinked, err
}

// untrackedPaths reports whether git status shows rel or anything below it
// as content git would pick up. Deletions don't count: right after
// `git rm --cached` on a now-linked file, the staged deletion is expected.
func untrackedPaths(root string) (func(rel string) bool, error) {
	out, err := gitx.Run(root, "status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	var paths []string
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) <= 3 {
			continue
		}
		x, y := entry[0], entry[1]
		// With -z, a rename or copy is followed by its source path as a bare entry.
		if x == 'R' || x == 'C' {
			i++
		}
		if x == 'D' || y == 'D' {
			continue
		}
		paths = append(paths, entry[3:])
	}
	return func(rel string) bool {
		for _, p := range paths {
			if p == rel || strings.HasPrefix(p, rel+"/") {
				return true
			}
		}
		return false
	}, nil
}

func cmdSync(args []string) error {
	background := len(args) == 1 && args[0] == "--background"
	if len(args) > 0 && !background {
		return errors.New("usage: clmd sync")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st := openStore(cfg)
	// Unattended syncs leave a conflict for the user to resolve with `clmd sync`.
	if background && st.Conflicted() {
		return nil
	}
	unlock, err := st.Lock(true)
	if err != nil {
		return err
	}
	defer unlock()

	_, err = syncWithProject(cfg, st, ".", store.Options{Push: true, FetchTimeout: 30 * time.Second, PushTimeout: 60 * time.Second})
	if background {
		return err
	}
	if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrRebasing) {
		return fmt.Errorf(`%w.
Resolve it with git in the store, then run clmd sync again:
  cd %s
  git pull --rebase      # fix the conflicting files
  git rebase --continue`, err, cfg.Store)
	}
	if err != nil {
		return err
	}
	fmt.Println("Store synced:", st.Status())
	return nil
}

func cmdUninstall(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: clmd uninstall")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := claude.Uninstall(claude.SettingsPath(), cfg.Store); err != nil {
		return err
	}
	fmt.Println("Removed the Claude Code hooks from", claude.SettingsPath())
	fmt.Println("Links in your clones stay until you run `clmd unapply` in each. The store at", cfg.Store, "is kept.")
	return nil
}
