package pipeline

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"projectdoc/internal/config"
	"projectdoc/internal/docs"
	"projectdoc/internal/mockneev"
	"projectdoc/internal/neev"
	"projectdoc/internal/tokens"
)

func TestPipelineCompletesSampleDocs(t *testing.T) {
	srv := httptest.NewServer(mockneev.Handler())
	defer srv.Close()
	cfg := config.Config{
		ChatBaseURL:       srv.URL + "/v1",
		EmbeddingBaseURL:  srv.URL + "/v1",
		ChatModel:         "mock",
		EmbeddingModel:    "mock",
		MaxPromptTokens:   8000,
		MaxCompletionToks: 1200,
		MinPromptTokens:   600,
		HTTPTimeout:       30e9,
	}
	client := neev.New(cfg)
	clientHTTPTimeout(client)

	_, file, _, _ := runtime.Caller(0)
	project := filepath.Join(filepath.Dir(file), "..", "..", "examples", "polyglot-ledger")
	out := t.TempDir()
	res, err := Run(context.Background(), client, Options{
		ProjectPath:  project,
		OutputDir:    out,
		MaxFiles:     200,
		MaxFileBytes: 200000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Rounds < 1 {
		t.Fatal("expected at least one round")
	}
	for _, art := range docs.Package() {
		st, err := os.Stat(filepath.Join(out, art.File))
		if err != nil || st.Size() < 40 {
			t.Fatalf("missing %s: %v", art.File, err)
		}
	}
	for _, d := range docs.Diagrams() {
		if _, err := os.Stat(filepath.Join(out, d)); err != nil {
			t.Fatalf("missing diagram %s", d)
		}
	}
}

func clientHTTPTimeout(c *neev.Client) {
	_ = c
}

func TestFitSectionsLeaveRoomForEvidence(t *testing.T) {
	big := strings.Repeat("inventory entry\n", 5000)
	if n := tokens.Estimate(fitSection(big, 3600)); n > 3700 {
		t.Fatalf("inventory section too large: %d", n)
	}
	if got := fitRecent(big+"newest", 1200); !strings.HasSuffix(got, "newest") || tokens.Estimate(got) > 1200 {
		t.Fatal("prior notes should keep the newest text within budget")
	}
}
