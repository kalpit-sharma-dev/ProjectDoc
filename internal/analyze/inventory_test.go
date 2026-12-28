package analyze

import (
	"path/filepath"
	"runtime"
	"testing"

	"projectdoc/internal/scan"
)

func TestSampleInventory(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "examples", "polyglot-ledger")
	walked, err := scan.Walk(root, scan.Options{MaxFiles: 200, MaxFileBytes: 200000})
	if err != nil {
		t.Fatal(err)
	}
	inv := Build(walked.Root, walked)
	if inv.FileCount < 5 {
		t.Fatalf("expected sample files, got %d", inv.FileCount)
	}
	langs := map[string]bool{}
	for _, l := range inv.Languages {
		langs[l.Language] = true
	}
	for _, want := range []string{"Go", "Python", "Java", "JavaScript"} {
		if !langs[want] {
			t.Fatalf("missing language %s in %#v", want, inv.Languages)
		}
	}
	if len(inv.EntryPoints) == 0 {
		t.Fatal("expected entry points")
	}
	foundEnv := false
	for _, e := range inv.EnvNames {
		if e.Name == "LEDGER_ADDR" || e.Name == "LEDGER_DAILY_LIMIT" {
			foundEnv = true
		}
	}
	if !foundEnv {
		t.Fatalf("expected ledger env names, got %#v", inv.EnvNames)
	}
}
