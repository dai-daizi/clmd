package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dai-daizi/clmd/internal/config"
	"github.com/dai-daizi/clmd/internal/exclude"
	"github.com/dai-daizi/clmd/internal/gitx"
	"github.com/dai-daizi/clmd/internal/link"
	"github.com/dai-daizi/clmd/internal/remote"
	"github.com/dai-daizi/clmd/internal/store"
)

type project struct {
	root    string
	id      string
	exclude string
}

func resolveProject(cfg config.Config, dir string) (project, error) {
	root, err := gitx.Root(dir)
	if err != nil {
		return project{}, fmt.Errorf("%s is not inside a git repository", dir)
	}
	p := project{root: root, id: cfg.Links[root]}
	if p.id == "" {
		url, err := gitx.Origin(root)
		if err != nil {
			return p, errors.New("this repo has no origin remote; give it an id with `clmd link <id>`")
		}
		if p.id, err = remote.ProjectID(url); err != nil {
			return p, err
		}
	}
	p.exclude, err = gitx.ExcludeFile(root)
	return p, err
}

func applyProject(cfg config.Config, p project) (link.Result, error) {
	previous, err := exclude.Read(p.exclude)
	if err != nil {
		return link.Result{}, err
	}
	tracked, err := gitx.Tracked(p.root)
	if err != nil {
		return link.Result{}, err
	}
	res, err := link.Apply(cfg.Store, p.id, p.root, previous, tracked)
	if err != nil {
		return res, err
	}
	return res, exclude.Write(p.exclude, res.Managed)
}

func printResult(res link.Result) {
	for _, rel := range res.Created {
		fmt.Println("  linked   ", rel)
	}
	for _, rel := range res.Restored {
		fmt.Println("  restored ", rel, "(it had been replaced by a regular file; that copy is now in the store)")
	}
	for _, rel := range res.Removed {
		fmt.Println("  removed  ", rel, "(no longer in the store)")
	}
	for _, rel := range res.Conflicts {
		fmt.Println("  skipped  ", rel, "(the project has its own file here)")
	}
}

// syncWithProject syncs the store, applying the project at dir (if any) before
// and after. Before: a linked file an editor replaced gets copied back into
// the store and committed, rather than overwriting what the pull brings in.
// After: files the pull added get linked. The caller holds the store lock.
func syncWithProject(cfg config.Config, st store.Store, dir string, o store.Options) (fresh []string, err error) {
	p, perr := resolveProject(cfg, dir)
	var restored []string
	apply := func() {
		if perr != nil {
			return
		}
		if res, err := applyProject(cfg, p); err == nil {
			fresh = append(fresh, res.Created...)
			restored = append(restored, res.Restored...)
		}
	}
	apply()
	err = st.Sync(o)
	apply()
	// A restored file was a regular file until now, so it was loaded already.
	fresh = slices.DeleteFunc(fresh, func(rel string) bool { return slices.Contains(restored, rel) })
	return fresh, err
}

func openStore(cfg config.Config) store.Store {
	return store.Store{Dir: cfg.Store, StateDir: config.StateDir()}
}

// validID applies the same rules as ids derived from remotes: the id is a
// path inside the store and must stay inside it.
func validID(id string) error {
	if id == "" || strings.HasPrefix(id, "/") || strings.Contains(id, `\`) {
		return fmt.Errorf("invalid project id %q", id)
	}
	for _, seg := range strings.Split(id, "/") {
		if seg == "" || seg == "." || seg == ".." || seg == ".git" {
			return fmt.Errorf("invalid project id %q", id)
		}
	}
	return nil
}

func isUnder(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}
