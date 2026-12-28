package mockneev

import (
	"encoding/json"
	"hash/fnv"
	"io"
	"math"
	"net/http"
	"strings"
	"unicode"
)

// Handler serves OpenAI-compatible chat and embedding endpoints so the
// documentation pipeline can run without bank network access.
func Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", chat)
	mux.HandleFunc("/chat/completions", chat)
	mux.HandleFunc("/v1/embeddings", embeddings)
	mux.HandleFunc("/embeddings", embeddings)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	return mux
}

func chat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		MaxTokens int `json:"max_tokens"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	var user string
	for _, m := range req.Messages {
		if m.Role == "user" {
			user = m.Content
		}
	}
	// Simulate a strict gateway: oversized prompts return HTTP 400 so the
	// client retry path can be exercised in mock mode when configured.
	if estimate(user) > 20000 {
		writeErr(w, http.StatusBadRequest, "maximum context length exceeded: reduce the number of tokens")
		return
	}
	content := mockDoc(user)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":      "chatcmpl-mock",
		"object":  "chat.completion",
		"model":   "neev-chat-mock",
		"choices": []map[string]any{{"index": 0, "message": map[string]string{"role": "assistant", "content": content}, "finish_reason": "stop"}},
	})
}

func embeddings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	var req struct {
		Input any `json:"input"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	var texts []string
	switch v := req.Input.(type) {
	case string:
		texts = []string{v}
	case []any:
		for _, item := range v {
			s, _ := item.(string)
			texts = append(texts, s)
		}
	}
	if len(texts) == 0 {
		writeErr(w, http.StatusBadRequest, "input is required")
		return
	}
	data := make([]map[string]any, len(texts))
	for i, t := range texts {
		if len(t) > 24000 {
			writeErr(w, http.StatusBadRequest, "embedding input too long: token limit exceeded")
			return
		}
		data[i] = map[string]any{"object": "embedding", "index": i, "embedding": vectorize(t)}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data, "model": "neev-embedding-mock"})
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": msg, "type": "invalid_request_error"}})
}

func mockDoc(user string) string {
	phase := extract(user, "PHASE_ID:")
	title := extract(user, "DOCUMENT_TITLE:")
	if title == "" {
		title = "Analysis notes"
	}
	var b strings.Builder
	b.WriteString("# " + title + "\n\n")
	b.WriteString("This section was drafted by the local Neev mock from the static inventory and retrieved source excerpts. ")
	b.WriteString("Connect the bank Neev chat and embedding APIs to replace this draft with model analysis.\n\n")
	b.WriteString("## Grounding rules applied\n\n")
	b.WriteString("- Facts below are taken from the scanner inventory and retrieved files.\n")
	b.WriteString("- Behaviour that is not visible in source is marked as unverified.\n")
	b.WriteString("- Secret values are omitted; only environment variable names are listed.\n\n")
	if phase != "" {
		b.WriteString("Phase: `" + phase + "`\n\n")
	}
	if inv := section(user, "INVENTORY_JSON"); inv != "" {
		b.WriteString("## Inventory excerpt used for this phase\n\n```json\n")
		if len(inv) > 4000 {
			inv = inv[:4000] + "\n...\n"
		}
		b.WriteString(inv)
		b.WriteString("\n```\n\n")
	}
	if ev := section(user, "EVIDENCE"); ev != "" {
		b.WriteString("## Retrieved source evidence\n\n")
		if len(ev) > 6000 {
			ev = ev[:6000] + "\n\n[evidence truncated in mock draft]\n"
		}
		b.WriteString(ev)
		b.WriteString("\n")
	}
	b.WriteString("## Notes for the new developer\n\n")
	b.WriteString("Read the cited file paths in this repository and confirm runtime behaviour in a local environment. ")
	b.WriteString("Where this draft is thin, the missing detail was not present in the retrieved source.\n")
	return b.String()
}

func extract(s, key string) string {
	i := strings.Index(s, key)
	if i < 0 {
		return ""
	}
	rest := s[i+len(key):]
	rest = strings.TrimSpace(rest)
	if j := strings.IndexByte(rest, '\n'); j >= 0 {
		return strings.TrimSpace(rest[:j])
	}
	return rest
}

func section(s, name string) string {
	start := strings.Index(s, "BEGIN_"+name)
	end := strings.Index(s, "END_"+name)
	if start < 0 || end < 0 || end <= start {
		return ""
	}
	return strings.TrimSpace(s[start+len("BEGIN_"+name) : end])
}

func vectorize(text string) []float32 {
	const dim = 64
	vec := make([]float32, dim)
	for _, tok := range tokens(text) {
		h := fnv.New32a()
		_, _ = h.Write([]byte(tok))
		vec[int(h.Sum32())%dim] += 1
	}
	var norm float64
	for _, v := range vec {
		norm += float64(v) * float64(v)
	}
	if norm == 0 {
		return vec
	}
	norm = math.Sqrt(norm)
	for i := range vec {
		vec[i] = float32(float64(vec[i]) / norm)
	}
	return vec
}

func tokens(s string) []string {
	s = strings.ToLower(s)
	var out []string
	var b strings.Builder
	flush := func() {
		if b.Len() >= 2 {
			out = append(out, b.String())
		}
		b.Reset()
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return out
}

func estimate(s string) int {
	n := len([]rune(s)) / 3
	if n < 1 {
		return 1
	}
	return n
}
