package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// These tests run the built binary against throwaway "devices": each has its
// own HOME, a clone of a team project, and shares one bare repo as the store.

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "clmd-e2e-bin")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "clmd")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		panic(fmt.Sprintf("build: %v\n%s", err, out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

const projectID = "github.com/me/app"

type world struct {
	t           *testing.T
	dir         string
	storeRemote string
	appRemote   string
	team        *device
}

type device struct {
	w    *world
	home string
	app  string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, dir: t.TempDir()}
	w.storeRemote = filepath.Join(w.dir, "store.git")
	w.appRemote = filepath.Join(w.dir, "app.git")
	for _, r := range []string{w.storeRemote, w.appRemote} {
		w.run("", nil, "git", "init", "-q", "--bare", "--initial-branch=main", r)
	}
	w.team = w.device("team")
	w.team.writeFile(".claude/settings.json", "{}")
	w.team.writeFile("README.md", "hi")
	w.team.git(w.team.app, "add", "-A")
	w.team.git(w.team.app, "commit", "-qm", "init")
	w.team.git(w.team.app, "push", "-q", w.appRemote, "HEAD:main")
	return w
}

// device makes a HOME with a git identity and a clone of the team project
// whose origin looks like a real host, since local remotes have no project id.
func (w *world) device(name string) *device {
	d := &device{w: w, home: filepath.Join(w.dir, name)}
	d.app = filepath.Join(d.home, "code", "app")
	os.MkdirAll(d.home, 0o755)
	gitconfig := fmt.Sprintf("[user]\n\tname = %s\n\temail = %s@example.com\n[init]\n\tdefaultBranch = main\n", name, name)
	os.WriteFile(filepath.Join(d.home, ".gitconfig"), []byte(gitconfig), 0o644)
	d.git("", "clone", "-q", w.appRemote, d.app)
	d.git(d.app, "remote", "set-url", "origin", "git@github.com:me/app.git")
	return d
}

func (w *world) run(dir string, env []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (d *device) env() []string {
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if key == "HOME" || strings.HasPrefix(key, "XDG_") || strings.HasPrefix(key, "GIT_") || strings.HasPrefix(key, "CLAUDE") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "HOME="+d.home, "GIT_CONFIG_GLOBAL="+filepath.Join(d.home, ".gitconfig"), "GIT_CONFIG_NOSYSTEM=1")
}

func (d *device) git(dir string, args ...string) string {
	d.w.t.Helper()
	out, err := d.w.run(dir, d.env(), "git", args...)
	if err != nil {
		d.w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(out)
}

// clmd runs clmd in the device's project clone and fails the test on error.
func (d *device) clmd(args ...string) string {
	d.w.t.Helper()
	out, err := d.clmdErr(args...)
	if err != nil {
		d.w.t.Fatalf("clmd %v: %v\n%s", args, err, out)
	}
	return out
}

func (d *device) clmdErr(args ...string) (string, error) {
	return d.w.run(d.app, d.env(), bin, args...)
}

func (d *device) hook(event, source string) string {
	d.w.t.Helper()
	cmd := exec.Command(bin, "hook", event)
	cmd.Env = d.env()
	cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"cwd":%q,"source":%q}`, d.app, source))
	out, err := cmd.CombinedOutput()
	if err != nil {
		d.w.t.Fatalf("hook %s exited with %v; hooks must always exit 0\n%s", event, err, out)
	}
	return string(out)
}

func (d *device) store() string { return filepath.Join(d.home, ".local/share/clmd/store") }

func (d *device) stateFile(name string) string {
	return filepath.Join(d.home, ".local/state/clmd", name)
}

func (d *device) path(rel string) string { return filepath.Join(d.app, filepath.FromSlash(rel)) }

// writeFile writes through a link, like Claude Code's Edit tool does.
func (d *device) writeFile(rel, content string) {
	d.w.t.Helper()
	os.MkdirAll(filepath.Dir(d.path(rel)), 0o755)
	if err := os.WriteFile(d.path(rel), []byte(content), 0o644); err != nil {
		d.w.t.Fatal(err)
	}
}

func (d *device) readFile(rel string) string {
	d.w.t.Helper()
	b, err := os.ReadFile(d.path(rel))
	if err != nil {
		d.w.t.Fatal(err)
	}
	return string(b)
}

func (d *device) assertLinked(rel string) {
	d.w.t.Helper()
	dest, err := os.Readlink(d.path(rel))
	if err != nil {
		d.w.t.Fatalf("%s is not a link", rel)
	}
	if want := filepath.Join(d.store(), projectID, filepath.FromSlash(rel)); dest != want {
		d.w.t.Fatalf("%s -> %s, want %s", rel, dest, want)
	}
}

func (d *device) assertGitClean() {
	d.w.t.Helper()
	if out := d.git(d.app, "status", "--porcelain", "--untracked-files=all"); out != "" {
		d.w.t.Fatalf("project git status is not clean:\n%s", out)
	}
}

// remoteStoreFile reads a project file as last pushed to the store remote.
func (w *world) remoteStoreFile(rel string) string {
	out, err := w.run("", w.team.env(), "git", "--git-dir", w.storeRemote, "show", "main:"+projectID+"/"+rel)
	if err != nil {
		return ""
	}
	return out
}

func (w *world) waitForRemote(rel, want string) {
	w.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if w.remoteStoreFile(rel) == want {
			return
		}
	}
	w.t.Fatalf("store remote never got %s = %q (has %q)", rel, want, w.remoteStoreFile(rel))
}

// Lines far enough apart that git merges edits to both without a conflict.
const doc = "# app\ncodeword: ALPHA\n\na\nb\nc\nd\n\nlast: one\n"

// twoDevices sets up A with CLAUDE.md and an agent adopted and pushed, and B
// initialized and linked by its first session.
func twoDevices(t *testing.T) (w *world, a, b *device) {
	t.Helper()
	w = newWorld(t)
	a = w.device("A")
	a.clmd("init", w.storeRemote)
	a.writeFile("CLAUDE.md", doc)
	a.writeFile(".claude/agents/rev.md", "reviewer")
	a.clmd("adopt", "CLAUDE.md")
	a.clmd("adopt", ".claude/agents")
	a.clmd("sync")

	b = w.device("B")
	b.clmd("init", w.storeRemote)
	b.hook("session-start", "startup")
	return w, a, b
}

func TestAdoptAndSecondDevice(t *testing.T) {
	w := newWorld(t)
	a := w.device("A")
	a.clmd("init", w.storeRemote)
	a.writeFile("CLAUDE.md", doc)
	a.writeFile(".claude/agents/rev.md", "reviewer")
	a.clmd("adopt", "CLAUDE.md")
	a.clmd("adopt", ".claude/agents")

	a.assertLinked("CLAUDE.md")
	a.assertLinked(".claude/agents")
	a.assertGitClean()
	if got := a.readFile(".claude/settings.json"); got != "{}" {
		t.Errorf("project's tracked settings.json changed: %q", got)
	}
	a.clmd("status")
	a.clmd("sync")
	if w.remoteStoreFile("CLAUDE.md") != doc {
		t.Fatal("CLAUDE.md was not pushed to the store")
	}

	b := w.device("B")
	b.clmd("init", w.storeRemote)
	out := b.hook("session-start", "startup")
	if !strings.Contains(out, "codeword: ALPHA") {
		t.Errorf("first session should print the freshly linked CLAUDE.md, got:\n%s", out)
	}
	b.assertLinked("CLAUDE.md")
	b.assertLinked(".claude/agents")
	b.assertGitClean()

	if out := b.hook("session-start", "startup"); out != "" {
		t.Errorf("second session should print nothing, got:\n%s", out)
	}
}

func TestEditSyncsBetweenDevices(t *testing.T) {
	w, a, b := twoDevices(t)

	edited := strings.Replace(doc, "ALPHA", "BRAVO", 1)
	b.writeFile("CLAUDE.md", edited)
	b.hook("session-end", "")
	w.waitForRemote("CLAUDE.md", edited)

	if out := a.hook("session-start", "startup"); out != "" {
		t.Errorf("A's session start printed:\n%s", out)
	}
	if got := a.readFile("CLAUDE.md"); got != edited {
		t.Errorf("A has %q, want B's edit", got)
	}
}

func TestReplacedLinkMergesWithRemoteChange(t *testing.T) {
	_, a, b := twoDevices(t)

	// An editor that saves by replacing the file turns B's link into a regular file.
	os.Remove(b.path("CLAUDE.md"))
	b.writeFile("CLAUDE.md", strings.Replace(doc, "last: one", "last: B", 1))

	a.writeFile("CLAUDE.md", strings.Replace(doc, "ALPHA", "A", 1))
	a.clmd("sync")

	if out := b.hook("session-start", "startup"); out != "" {
		t.Errorf("a restored file was loaded already and must not be printed, got:\n%s", out)
	}
	b.assertLinked("CLAUDE.md")
	want := strings.NewReplacer("ALPHA", "A", "last: one", "last: B").Replace(doc)
	if got := b.readFile("CLAUDE.md"); got != want {
		t.Errorf("B has:\n%s\nwant both edits:\n%s", got, want)
	}
}

func TestConflictPausesAutoSync(t *testing.T) {
	w, a, b := twoDevices(t)

	fromB := strings.Replace(doc, "ALPHA", "FROM-B", 1)
	b.writeFile("CLAUDE.md", fromB)
	b.clmd("sync")
	fromA := strings.Replace(doc, "ALPHA", "FROM-A", 1)
	a.writeFile("CLAUDE.md", fromA)

	if out := a.hook("session-start", "startup"); !strings.Contains(out, "clmd sync") {
		t.Errorf("conflict not reported to Claude, got:\n%s", out)
	}
	if got := a.readFile("CLAUDE.md"); got != fromA {
		t.Errorf("A's own edit was lost: %q", got)
	}
	if out := a.clmd("status"); !strings.Contains(out, "sync conflict") {
		t.Errorf("status does not mention the conflict:\n%s", out)
	}

	a.hook("session-end", "")
	time.Sleep(time.Second)
	if got := w.remoteStoreFile("CLAUDE.md"); got != fromB {
		t.Errorf("background sync changed the remote while conflicted: %q", got)
	}

	out, err := a.clmdErr("sync")
	if err == nil || !strings.Contains(out, "conflict") {
		t.Fatalf("manual sync should fail and explain the conflict, got %v:\n%s", err, out)
	}

	// Resolve the way the error message says to.
	merged := strings.Replace(doc, "ALPHA", "MERGED", 1)
	a.w.run(a.store(), a.env(), "git", "pull", "-q", "--rebase")
	os.WriteFile(filepath.Join(a.store(), projectID, "CLAUDE.md"), []byte(merged), 0o644)
	a.git(a.store(), "add", "-A")
	a.w.run(a.store(), append(a.env(), "GIT_EDITOR=true"), "git", "rebase", "--continue")
	a.clmd("sync")

	if _, err := os.Stat(a.stateFile("conflict")); err == nil {
		t.Error("conflict flag still set after a successful sync")
	}
	if got := w.remoteStoreFile("CLAUDE.md"); got != merged {
		t.Errorf("remote has %q after resolving", got)
	}
	if out := a.hook("session-start", "startup"); out != "" {
		t.Errorf("session start still reports something:\n%s", out)
	}
}

func TestTeamCommitsTheirOwnFile(t *testing.T) {
	w, a, _ := twoDevices(t)

	w.team.git(w.team.app, "pull", "-q", w.appRemote, "main")
	w.team.writeFile("CLAUDE.md", "team rules")
	w.team.git(w.team.app, "add", "CLAUDE.md")
	w.team.git(w.team.app, "commit", "-qm", "team CLAUDE.md")
	w.team.git(w.team.app, "push", "-q", w.appRemote, "HEAD:main")

	a.git(a.app, "pull", "-q", w.appRemote, "main")
	a.hook("session-start", "startup")

	if got := a.readFile("CLAUDE.md"); got != "team rules" {
		t.Errorf("project CLAUDE.md = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(a.store(), projectID, "CLAUDE.md")); string(got) != doc {
		t.Errorf("store copy changed to %q", got)
	}
	a.assertLinked(".claude/agents")
	a.assertGitClean()
	if out := a.clmd("status"); !strings.Contains(out, "CLAUDE.md") || !strings.Contains(out, "not linked") {
		t.Errorf("status should list the shadowed CLAUDE.md:\n%s", out)
	}
}

func TestLinkAndUnset(t *testing.T) {
	w := newWorld(t)
	a := w.device("A")
	a.clmd("init", w.storeRemote)
	for id, content := range map[string]string{projectID: "from origin", "custom/proj": "from custom"} {
		path := filepath.Join(a.store(), filepath.FromSlash(id), "CLAUDE.md")
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(content), 0o644)
	}

	a.clmd("link", "custom/proj")
	if got := a.readFile("CLAUDE.md"); got != "from custom" {
		t.Errorf("after link: %q", got)
	}
	a.clmd("link", "--unset")
	a.assertLinked("CLAUDE.md")
	if got := a.readFile("CLAUDE.md"); got != "from origin" {
		t.Errorf("after unset: %q", got)
	}
	if _, err := a.clmdErr("link", "--unset"); err == nil {
		t.Error("unset without a manual id should fail")
	}

	// Without an origin, unset leaves the clone with no project at all.
	a.git(a.app, "remote", "remove", "origin")
	a.clmd("link", "custom/proj")
	a.clmd("link", "--unset")
	if _, err := os.Lstat(a.path("CLAUDE.md")); err == nil {
		t.Error("CLAUDE.md still linked after unset in a repo without origin")
	}
	a.assertGitClean()
	if b, _ := os.ReadFile(filepath.Join(a.home, ".config/clmd/config.json")); strings.Contains(string(b), "custom/proj") {
		t.Errorf("mapping still in config:\n%s", b)
	}
}

func TestMigrateCommittedFile(t *testing.T) {
	w := newWorld(t)
	w.team.writeFile("CLAUDE.md", doc)
	w.team.git(w.team.app, "add", "CLAUDE.md")
	w.team.git(w.team.app, "commit", "-qm", "add CLAUDE.md")
	w.team.git(w.team.app, "push", "-q", w.appRemote, "HEAD:main")

	a := w.device("A")
	a.clmd("init", w.storeRemote)
	a.git(a.app, "rm", "-q", "--cached", "CLAUDE.md")
	a.clmd("adopt", "CLAUDE.md")
	a.assertLinked("CLAUDE.md")
	if out, err := a.clmdErr("status"); err != nil {
		t.Fatalf("a staged deletion is not a leak, got %v:\n%s", err, out)
	}

	a.git(a.app, "commit", "-qm", "stop tracking CLAUDE.md")
	a.assertGitClean()
	a.clmd("status")
	if got := a.readFile("CLAUDE.md"); got != doc {
		t.Errorf("content through the link = %q", got)
	}
}

func TestStatusFailsOnLeak(t *testing.T) {
	_, a, _ := twoDevices(t)
	a.git(a.app, "add", "-f", "CLAUDE.md")

	out, err := a.clmdErr("status")
	if err == nil || !strings.Contains(out, "LEAK") {
		t.Errorf("status should fail with a leak, got %v:\n%s", err, out)
	}
}

func TestUnapplyAndUninstall(t *testing.T) {
	_, a, _ := twoDevices(t)
	settings := filepath.Join(a.home, ".claude", "settings.json")
	if b, _ := os.ReadFile(settings); !strings.Contains(string(b), "hook session-start") {
		t.Fatalf("init did not install hooks:\n%s", b)
	}

	a.clmd("unapply")
	for _, rel := range []string{"CLAUDE.md", ".claude/agents"} {
		if _, err := os.Lstat(a.path(rel)); err == nil {
			t.Errorf("%s still exists after unapply", rel)
		}
	}
	a.assertGitClean()
	if b, _ := os.ReadFile(filepath.Join(a.store(), projectID, "CLAUDE.md")); string(b) != doc {
		t.Error("unapply touched the store")
	}

	a.clmd("uninstall")
	if b, _ := os.ReadFile(settings); strings.TrimSpace(string(b)) != "{}" {
		t.Errorf("settings after uninstall:\n%s", b)
	}
}
