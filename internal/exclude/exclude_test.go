package exclude

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWriteKeepsOtherLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "info", "exclude")
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("# git's default comment\n*.log\n"), 0o644)

	if err := Write(path, []string{"CLAUDE.md", ".claude/agents"}); err != nil {
		t.Fatal(err)
	}
	want := "# git's default comment\n*.log\n" + beginMarker + "\n/CLAUDE.md\n/.claude/agents\n" + endMarker + "\n"
	if got := readFile(t, path); got != want {
		t.Fatalf("after first write:\n%s\nwant:\n%s", got, want)
	}

	// The user adds a line after our block; rewriting must keep it in place.
	os.WriteFile(path, []byte(want+"mine.txt\n"), 0o644)
	if err := Write(path, []string{"CLAUDE.md"}); err != nil {
		t.Fatal(err)
	}
	want = "# git's default comment\n*.log\n" + beginMarker + "\n/CLAUDE.md\n" + endMarker + "\nmine.txt\n"
	if got := readFile(t, path); got != want {
		t.Fatalf("after rewrite:\n%s\nwant:\n%s", got, want)
	}

	if err := Write(path, nil); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "# git's default comment\n*.log\nmine.txt\n" {
		t.Fatalf("after clearing: %q", got)
	}
}

func TestWriteCreatesMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "info", "exclude")
	if err := Write(path, []string{"CLAUDE.md"}); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil || !slices.Equal(got, []string{"CLAUDE.md"}) {
		t.Fatalf("Read = %v, %v", got, err)
	}
}

func TestReadMissing(t *testing.T) {
	got, err := Read(filepath.Join(t.TempDir(), "nope"))
	if err != nil || got != nil {
		t.Fatalf("Read = %v, %v", got, err)
	}
}

func TestSpecialCharactersRoundTripAndMatch(t *testing.T) {
	paths := []string{"notes [draft].md", "a*b?.md", `back\slash.md`, "trailing  ", "CLAUDE.md"}

	repo := t.TempDir()
	git(t, repo, "init", "-q")
	for _, p := range append(paths, "a-b-.md", "notes d.md") {
		os.WriteFile(filepath.Join(repo, p), []byte("x"), 0o644)
	}
	path := filepath.Join(repo, ".git", "info", "exclude")
	if err := Write(path, paths); err != nil {
		t.Fatal(err)
	}

	got, err := Read(path)
	if err != nil || !slices.Equal(got, paths) {
		t.Fatalf("Read = %q, %v; want %q", got, err, paths)
	}

	// Git itself must hide exactly the listed paths and nothing else.
	out := git(t, repo, "status", "--porcelain", "-z", "--untracked-files=all")
	var untracked []string
	for _, entry := range strings.Split(strings.TrimSuffix(out, "\x00"), "\x00") {
		untracked = append(untracked, strings.TrimPrefix(entry, "?? "))
	}
	if !slices.Equal(untracked, []string{"a-b-.md", "notes d.md"}) {
		t.Fatalf("git status shows %q", out)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}
