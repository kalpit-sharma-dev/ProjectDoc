package server

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestUnzipRejectsSlip(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "bad.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../escape.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("nope"))
	_ = zw.Close()
	_ = f.Close()
	if err := unzip(zipPath, filepath.Join(dir, "out"), 10, 1<<20); err == nil {
		t.Fatal("expected zip slip rejection")
	}
}

func TestUnzipRejectsOversizedExpansion(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "big.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("blob.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(stringsRepeat("a", 2048)))
	_ = zw.Close()
	_ = f.Close()
	if err := unzip(zipPath, filepath.Join(dir, "out"), 10, 1024); err == nil {
		t.Fatal("expected expansion limit rejection")
	}
}

func stringsRepeat(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for i := 0; i < n; i++ {
		out = append(out, s...)
	}
	return string(out)
}
