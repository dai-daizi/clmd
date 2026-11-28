package remote

import "testing"

func TestProjectID(t *testing.T) {
	want := "github.com/MyOrg/App"
	same := []string{
		"git@github.com:MyOrg/App.git",
		"git@github.com:MyOrg/App",
		"github.com:MyOrg/App.git",
		"https://github.com/MyOrg/App",
		"https://github.com/MyOrg/App.git",
		"https://github.com/MyOrg/App/",
		"https://user:token@GitHub.com/MyOrg/App.git",
		"ssh://git@github.com/MyOrg/App.git",
		"ssh://git@github.com:22/MyOrg/App.git",
		"git://github.com/MyOrg/App.git",
		"  https://github.com/MyOrg/App.git\n",
	}
	for _, in := range same {
		got, err := ProjectID(in)
		if err != nil || got != want {
			t.Errorf("ProjectID(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	nested, err := ProjectID("https://gitlab.com/group/sub/repo.git")
	if err != nil || nested != "gitlab.com/group/sub/repo" {
		t.Errorf("nested group: got %q, %v", nested, err)
	}
}

func TestProjectIDRejects(t *testing.T) {
	bad := []string{
		"",
		"/srv/git/repo.git",
		"./repo",
		"file:///srv/git/repo.git",
		"https://github.com/",
		"https://github.com/a/../b",
		"git@github.com:a//b",
	}
	for _, in := range bad {
		if got, err := ProjectID(in); err == nil {
			t.Errorf("ProjectID(%q) = %q; want error", in, got)
		}
	}
}
