package clone

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGitHubCloneHelloWorld(t *testing.T) {
	if os.Getenv("PROJECTDOC_SKIP_NETWORK") == "1" {
		t.Skip("network clone disabled")
	}
	dest := filepath.Join(t.TempDir(), "repo")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	repo, err := GitHub(ctx, "https://github.com/octocat/Hello-World", dest, Options{Timeout: 40 * time.Second, MaxFiles: 200, MaxBytes: 5 << 20})
	if err != nil {
		t.Skipf("github clone unavailable: %v", err)
	}
	if repo.Display != "octocat/Hello-World" {
		t.Fatalf("unexpected repo %s", repo.Display)
	}
	if _, err := os.Stat(filepath.Join(dest, "README")); err != nil {
		// Hello-World historically used README with no extension.
		entries, readErr := os.ReadDir(dest)
		if readErr != nil || len(entries) == 0 {
			t.Fatalf("clone produced no files: %v", err)
		}
	}
}
