package link

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Result lists repo-relative paths, slash-separated.
type Result struct {
	Managed   []string // every path that is now a clmd link; becomes the exclude block
	Created   []string
	Restored  []string // had been replaced by a regular file, which was copied back into the store
	Removed   []string // links whose store entry no longer exists
	Conflicts []string // the project owns this path, so it was left alone
}

// Tracked reports whether the project tracks rel or anything below it.
type Tracked func(rel string) bool

// Apply links the files under storeRoot/id into cloneDir. previous is the
// Managed list from the last run.
//
// A whole folder is linked when the clone doesn't have it, otherwise Apply goes
// down a level (GNU Stow's "tree folding"), so project files such as
// .claude/settings.json are never replaced.
func Apply(storeRoot, id, cloneDir string, previous []string, tracked Tracked) (Result, error) {
	a := applier{tracked: tracked}
	var err error
	if a.root, err = filepath.Abs(storeRoot); err != nil {
		return Result{}, err
	}
	a.store = filepath.Join(a.root, filepath.FromSlash(id))
	if a.clone, err = filepath.Abs(cloneDir); err != nil {
		return Result{}, err
	}

	for _, rel := range previous {
		if err := a.restore(rel); err != nil {
			return Result{}, err
		}
	}
	if err := a.walk(""); err != nil {
		return Result{}, err
	}
	for _, rel := range previous {
		if slices.Contains(a.res.Managed, rel) {
			continue
		}
		if err := a.removeIfOurs(rel); err != nil {
			return Result{}, err
		}
	}
	slices.Sort(a.res.Managed)
	return a.res, nil
}

type applier struct {
	root, store, clone string
	tracked            Tracked
	res                Result
}

// restore handles an editor that saved a linked file by replacing the link
// with a regular file: the local copy is the newer one, so it goes back into
// the store and walk relinks it.
func (a *applier) restore(rel string) error {
	clonePath := filepath.Join(a.clone, filepath.FromSlash(rel))
	info, err := os.Lstat(clonePath)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	// A tracked file here means the project now ships its own copy (e.g. a pull
	// replaced our ignored link). It is the project's file, not ours to adopt.
	if a.tracked(rel) {
		return nil
	}
	storePath := filepath.Join(a.store, filepath.FromSlash(rel))
	if si, err := os.Lstat(storePath); err == nil && !si.Mode().IsRegular() {
		return nil
	}
	if err := copyFile(clonePath, storePath, info.Mode().Perm()); err != nil {
		return fmt.Errorf("restore %s: %w", rel, err)
	}
	if err := os.Remove(clonePath); err != nil {
		return err
	}
	a.res.Restored = append(a.res.Restored, rel)
	return nil
}

func (a *applier) walk(dir string) error {
	entries, err := os.ReadDir(filepath.Join(a.store, filepath.FromSlash(dir)))
	// No folder for this project in the store: nothing to link, but stale
	// links from an earlier run still get removed.
	if dir == "" && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		rel := e.Name()
		if dir != "" {
			rel = dir + "/" + e.Name()
		}
		if err := a.place(rel, e.IsDir()); err != nil {
			return err
		}
	}
	return nil
}

func (a *applier) place(rel string, isDir bool) error {
	target := filepath.Join(a.store, filepath.FromSlash(rel))
	clonePath := filepath.Join(a.clone, filepath.FromSlash(rel))

	info, err := os.Lstat(clonePath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Missing but tracked: deleted locally or outside a sparse checkout.
		// Linking here would show up as a change to a tracked file.
		if a.tracked(rel) {
			a.res.Conflicts = append(a.res.Conflicts, rel)
			return nil
		}
		return a.link(rel, target, clonePath)
	case err != nil:
		return err
	case info.Mode()&fs.ModeSymlink != 0:
		dest, err := os.Readlink(clonePath)
		if err != nil {
			return err
		}
		if dest == target {
			a.res.Managed = append(a.res.Managed, rel)
			return nil
		}
		// A link elsewhere into the store is ours from an earlier layout or
		// project id; anything else belongs to someone else.
		if !a.inStore(dest) {
			a.res.Conflicts = append(a.res.Conflicts, rel)
			return nil
		}
		if err := os.Remove(clonePath); err != nil {
			return err
		}
		return a.link(rel, target, clonePath)
	case info.IsDir() && isDir:
		return a.walk(rel)
	default:
		a.res.Conflicts = append(a.res.Conflicts, rel)
		return nil
	}
}

func (a *applier) link(rel, target, clonePath string) error {
	if err := os.Symlink(target, clonePath); err != nil {
		return err
	}
	a.res.Managed = append(a.res.Managed, rel)
	a.res.Created = append(a.res.Created, rel)
	return nil
}

// Remove deletes the links among paths that point into storeRoot and returns
// the ones it removed. Anything else at those paths is left alone.
func Remove(storeRoot, cloneDir string, paths []string) ([]string, error) {
	a := applier{}
	var err error
	if a.root, err = filepath.Abs(storeRoot); err != nil {
		return nil, err
	}
	if a.clone, err = filepath.Abs(cloneDir); err != nil {
		return nil, err
	}
	for _, rel := range paths {
		if err := a.removeIfOurs(rel); err != nil {
			return a.res.Removed, err
		}
	}
	return a.res.Removed, nil
}

func (a *applier) removeIfOurs(rel string) error {
	clonePath := filepath.Join(a.clone, filepath.FromSlash(rel))
	info, err := os.Lstat(clonePath)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		return nil
	}
	dest, err := os.Readlink(clonePath)
	if err != nil || !a.inStore(dest) {
		return err
	}
	if err := os.Remove(clonePath); err != nil {
		return err
	}
	a.res.Removed = append(a.res.Removed, rel)
	return nil
}

func (a *applier) inStore(path string) bool {
	return strings.HasPrefix(path, a.root+string(filepath.Separator))
}

func copyFile(src, dst string, perm fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
