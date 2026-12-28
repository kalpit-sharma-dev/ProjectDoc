package clone

import "testing"

func TestParseGitHub(t *testing.T) {
	cases := []string{
		"https://github.com/octocat/Hello-World",
		"https://github.com/octocat/Hello-World.git",
		"https://www.github.com/octocat/Hello-World/",
		"github.com/octocat/Hello-World",
		"octocat/Hello-World",
	}
	for _, in := range cases {
		repo, err := ParseGitHub(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if repo.Display != "octocat/Hello-World" {
			t.Fatalf("%s: got %s", in, repo.Display)
		}
		if repo.CloneURL != "https://github.com/octocat/Hello-World.git" {
			t.Fatalf("clone url %s", repo.CloneURL)
		}
	}
}

func TestParseGitHubRejectsOtherHostsAndCredentials(t *testing.T) {
	bads := []string{
		"https://gitlab.com/octocat/Hello-World",
		"http://github.com/octocat/Hello-World",
		"https://user:pass@github.com/octocat/Hello-World",
		"https://github.com/octocat",
		"https://evil.example/octocat/Hello-World",
		"../etc/passwd",
	}
	for _, in := range bads {
		if _, err := ParseGitHub(in); err == nil {
			t.Fatalf("expected rejection for %s", in)
		}
	}
}
