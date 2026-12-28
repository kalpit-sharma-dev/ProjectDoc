package neev

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"projectdoc/internal/config"
)

func TestChatShrinksOnLimitAndRetries(t *testing.T) {
	var sizes []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		user := req.Messages[1].Content
		sizes = append(sizes, len(user))
		if len(user) > 800 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"maximum context length exceeded: token limit"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": "# Done\n\nshort enough"}}},
		})
	}))
	defer srv.Close()

	cfg := config.Config{
		ChatBaseURL:       srv.URL + "/v1",
		ChatModel:         "test",
		MaxPromptTokens:   4000,
		MaxCompletionToks: 500,
		MinPromptTokens:   200,
		HTTPTimeout:       srv.Client().Timeout,
	}
	if cfg.HTTPTimeout == 0 {
		cfg.HTTPTimeout = 5e9
	}
	client := New(cfg)
	client.http = srv.Client()

	long := strings.Repeat("evidence line about ledger transfers\n", 400)
	res, err := client.Chat(context.Background(), "system rules", long)
	if err != nil {
		t.Fatalf("chat failed: %v", err)
	}
	if res.Reductions < 1 {
		t.Fatalf("expected token reductions, got %d", res.Reductions)
	}
	if len(sizes) < 2 {
		t.Fatalf("expected retries, calls=%d", len(sizes))
	}
	if sizes[len(sizes)-1] >= sizes[0] {
		t.Fatalf("expected later prompt to be smaller: %v", sizes)
	}
	if !strings.Contains(res.Content, "Done") {
		t.Fatalf("unexpected content %q", res.Content)
	}
}

func TestChatDoesNotShrinkAuthErrors(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()
	cfg := config.Config{ChatBaseURL: srv.URL + "/v1", ChatModel: "test", MaxPromptTokens: 1000, MaxCompletionToks: 200, MinPromptTokens: 100, HTTPTimeout: 5e9}
	client := New(cfg)
	client.http = srv.Client()
	_, err := client.Chat(context.Background(), "sys", "user")
	if err == nil {
		t.Fatal("expected auth error")
	}
	if calls != 1 {
		t.Fatalf("auth failures should not retry by shrinking, calls=%d", calls)
	}
}
