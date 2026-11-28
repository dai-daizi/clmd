package link

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const id = "github.com/me/app"

func setup(t *testing.T, storeFiles, cloneFiles []string) (root, clone string) {
	t.Helper()
	root, clone = t.TempDir(), t.TempDir()
	for _, f := range storeFiles {
		write(t, filepath.Join(root, id, f), "store:"+f)
	}
	for _, f := range cloneFiles {
		write(t, filepath.Join(clone, f), "clone:"+f)
	}
	return root, clone
}

func untracked(string) bool { return false }

func trackedSet(paths ...string) Tracked {
	return func(rel string) bool { return slices.Contains(paths, rel) }
}

func TestFoldsWhereCloneLacksTheFolder(t *testing.T) {
	root, clone := setup(t,
		[]string{"CLAUDE.md", "backend/CLAUDE.md", ".claude/agents/a.md", ".claude/skills/s/SKILL.md"},
		[]string{"backend/main.go", ".claude/settings.json"},
	)
	res, err := Apply(root, id, clone, nil, untracked)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".claude/agents", ".claude/skills", "CLAUDE.md", "backend/CLAUDE.md"}
	eq(t, "Managed", res.Managed, want)
	eq(t, "Conflicts", res.Conflicts, nil)
	for _, rel := range want {
		assertLink(t, clone, root, rel)
	}
	if got := read(t, filepath.Join(clone, ".claude/settings.json")); got != "clone:.claude/settings.json" {
		t.Errorf("project's settings.json changed: %q", got)
	}

	again, err := Apply(root, id, clone, res.Managed, untracked)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Managed on rerun", again.Managed, want)
	eq(t, "Created on rerun", again.Created, nil)
}

func TestLinksWholeFolderWhenMissing(t *testing.T) {
	root, clone := setup(t, []string{".claude/agents/a.md"}, nil)
	res, err := Apply(root, id, clone, nil, untracked)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Managed", res.Managed, []string{".claude"})
	assertLink(t, clone, root, ".claude")
}

func TestNeverReplacesProjectFiles(t *testing.T) {
	root, clone := setup(t, []string{"CLAUDE.md", "docs/x.md", "gone.md"}, []string{"CLAUDE.md", "docs"})
	os.Symlink("/somewhere/else", filepath.Join(clone, "AGENTS.md"))
	write(t, filepath.Join(root, id, "AGENTS.md"), "store")

	res, err := Apply(root, id, clone, nil, trackedSet("gone.md"))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Conflicts", res.Conflicts, []string{"AGENTS.md", "CLAUDE.md", "docs", "gone.md"})
	eq(t, "Managed", res.Managed, nil)
	if got := read(t, filepath.Join(clone, "CLAUDE.md")); got != "clone:CLAUDE.md" {
		t.Errorf("project CLAUDE.md changed: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(clone, "gone.md")); !os.IsNotExist(err) {
		t.Errorf("linked over a tracked path that was missing locally")
	}
}

func TestRestoresLinkReplacedByEditor(t *testing.T) {
	root, clone := setup(t, []string{"CLAUDE.md"}, nil)
	if _, err := Apply(root, id, clone, nil, untracked); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(clone, "CLAUDE.md"))
	write(t, filepath.Join(clone, "CLAUDE.md"), "edited locally")

	res, err := Apply(root, id, clone, []string{"CLAUDE.md"}, untracked)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Restored", res.Restored, []string{"CLAUDE.md"})
	assertLink(t, clone, root, "CLAUDE.md")
	if got := read(t, filepath.Join(root, id, "CLAUDE.md")); got != "edited locally" {
		t.Errorf("store content = %q", got)
	}
}

func TestDoesNotAdoptFileTheProjectNowTracks(t *testing.T) {
	root, clone := setup(t, []string{"CLAUDE.md"}, []string{"CLAUDE.md"})

	res, err := Apply(root, id, clone, []string{"CLAUDE.md"}, trackedSet("CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Restored", res.Restored, nil)
	eq(t, "Conflicts", res.Conflicts, []string{"CLAUDE.md"})
	if got := read(t, filepath.Join(root, id, "CLAUDE.md")); got != "store:CLAUDE.md" {
		t.Errorf("store overwritten with project file: %q", got)
	}
}

func TestRemovesLinksToDeletedStoreFiles(t *testing.T) {
	root, clone := setup(t, []string{"CLAUDE.md", "old.md"}, nil)
	first, err := Apply(root, id, clone, nil, untracked)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(root, id, "old.md"))
	os.Symlink("/not/ours", filepath.Join(clone, "foreign.md"))

	res, err := Apply(root, id, clone, append(first.Managed, "foreign.md"), untracked)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Removed", res.Removed, []string{"old.md"})
	eq(t, "Managed", res.Managed, []string{"CLAUDE.md"})
	if _, err := os.Lstat(filepath.Join(clone, "old.md")); !os.IsNotExist(err) {
		t.Errorf("dangling link still there")
	}
	if _, err := os.Lstat(filepath.Join(clone, "foreign.md")); err != nil {
		t.Errorf("removed a link clmd doesn't own")
	}
}

func TestProjectFolderDeletedFromStore(t *testing.T) {
	root, clone := setup(t, []string{"CLAUDE.md"}, nil)
	first, err := Apply(root, id, clone, nil, untracked)
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(root, id))

	res, err := Apply(root, id, clone, first.Managed, untracked)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Removed", res.Removed, []string{"CLAUDE.md"})
	eq(t, "Managed", res.Managed, nil)
}

func TestRemove(t *testing.T) {
	root, clone := setup(t, []string{"CLAUDE.md", ".claude/agents/a.md"}, []string{"mine.md"})
	first, err := Apply(root, id, clone, nil, untracked)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := Remove(root, clone, append(first.Managed, "mine.md"))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "removed", removed, []string{".claude", "CLAUDE.md"})
	if read(t, filepath.Join(clone, "mine.md")) != "clone:mine.md" {
		t.Error("removed a regular file")
	}
	if read(t, filepath.Join(root, id, "CLAUDE.md")) != "store:CLAUDE.md" {
		t.Error("store content touched")
	}
}

func TestRelinksAfterProjectIDChange(t *testing.T) {
	root, clone := setup(t, []string{"CLAUDE.md"}, nil)
	write(t, filepath.Join(root, "old/id/CLAUDE.md"), "old")
	os.Symlink(filepath.Join(root, "old/id/CLAUDE.md"), filepath.Join(clone, "CLAUDE.md"))

	res, err := Apply(root, id, clone, []string{"CLAUDE.md"}, untracked)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Created", res.Created, []string{"CLAUDE.md"})
	assertLink(t, clone, root, "CLAUDE.md")
}

func assertLink(t *testing.T, clone, root, rel string) {
	t.Helper()
	dest, err := os.Readlink(filepath.Join(clone, rel))
	if err != nil {
		t.Errorf("%s is not a link: %v", rel, err)
		return
	}
	if want := filepath.Join(root, id, rel); dest != want {
		t.Errorf("%s -> %s, want %s", rel, dest, want)
	}
}

func eq(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
