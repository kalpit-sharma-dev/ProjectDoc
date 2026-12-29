package neev

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"projectdoc/internal/config"
)

func TestEndpointsUseConfiguredPath(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.RequestURI())
		w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}],"data":[{"index":0,"embedding":[1]}]}`))
	}))
	defer srv.Close()
	t.Setenv("NEEV_CHAT_BASE_URL", srv.URL+"/gateway/")
	t.Setenv("NEEV_EMBEDDING_BASE_URL", srv.URL+"/DEV/litellm/v1")
	t.Setenv("NEEV_CHAT_URL", "")
	t.Setenv("NEEV_EMBEDDING_URL", "")
	run := func() {
		c := New(config.Load())
		if _, err := c.Chat(context.Background(), "s", "u"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Embed(context.Background(), []string{"x"}); err != nil {
			t.Fatal(err)
		}
	}
	run()
	t.Setenv("NEEV_CHAT_BASE_URL", srv.URL+"/gateway/chat/completions")
	t.Setenv("NEEV_EMBEDDING_BASE_URL", "")
	run()
	t.Setenv("NEEV_CHAT_URL", srv.URL+"/custom/generate?x=1")
	t.Setenv("NEEV_EMBEDDING_URL", srv.URL+"/custom/embed")
	run()
	want := []string{"/gateway/chat/completions", "/DEV/litellm/v1/embeddings", "/gateway/chat/completions", "/gateway/embeddings", "/custom/generate?x=1", "/custom/embed"}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
