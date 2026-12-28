package scan

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWalkSkipsSymbolicLinks(t *testing.T) {
	root := t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("outside-secret-value"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	got, err := Walk(root, Options{MaxFiles: 20, MaxFileBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range got.Files {
		if f.RelPath == "leak.txt" {
			if !f.Skipped || f.Content != "" {
				t.Fatalf("symlink was read: %+v", f)
			}
			return
		}
		if f.Content == "outside-secret-value" {
			t.Fatal("scanner followed a symbolic link outside the project")
		}
	}
	t.Fatal("expected skipped symlink entry")
}
