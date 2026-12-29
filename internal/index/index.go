package index

import (
	"context"
	"math"
	"sort"
	"strings"
	"unicode"

	"projectdoc/internal/chunk"
	"projectdoc/internal/neev"
	"projectdoc/internal/tokens"
)

type Record struct {
	Chunk  chunk.Chunk
	Vector []float32
}

type Store struct {
	Records []Record
}

type Hit struct {
	Chunk chunk.Chunk
	Score float64
}

// maxBatchTokens keeps one embedding request well inside typical
// per-minute token quotas.
const maxBatchTokens = 12000

func Build(ctx context.Context, client *neev.Client, chunks []chunk.Chunk, batchSize int) (*Store, error) {
	return BuildWithProgress(ctx, client, chunks, batchSize, nil)
}

// BuildWithProgress embeds chunks in batches and reports how many are done.
func BuildWithProgress(ctx context.Context, client *neev.Client, chunks []chunk.Chunk, batchSize int, progress func(done, total int)) (*Store, error) {
	if batchSize <= 0 {
		batchSize = 16
	}
	store := &Store{}
	for i := 0; i < len(chunks); {
		var inputs []string
		used := 0
		end := i
		for end < len(chunks) && end-i < batchSize {
			text := embedText(chunks[end])
			cost := tokens.Estimate(text)
			if end > i && used+cost > maxBatchTokens {
				break
			}
			inputs = append(inputs, text)
			used += cost
			end++
		}
		vecs, err := client.Embed(ctx, inputs)
		if err != nil {
			var split *neev.NeedSplitError
			if errorsAsSplit(err, &split) && end-i > 1 {
				batchSize = (end - i) / 2
				continue
			}
			return nil, err
		}
		for j, vec := range vecs {
			store.Records = append(store.Records, Record{Chunk: chunks[i+j], Vector: vec})
		}
		i = end
		if progress != nil {
			progress(i, len(chunks))
		}
	}
	return store, nil
}

func (s *Store) Search(query string, queryVec []float32, k int) []Hit {
	if k <= 0 {
		k = 8
	}
	qTokens := tokenize(query)
	hits := make([]Hit, 0, len(s.Records))
	for _, rec := range s.Records {
		sem := cosine(queryVec, rec.Vector)
		lex := lexical(qTokens, rec.Chunk.Text+" "+rec.Chunk.Path)
		score := 0.72*sem + 0.28*lex
		hits = append(hits, Hit{Chunk: rec.Chunk, Score: score})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > k {
		hits = hits[:k]
	}
	return hits
}

func embedText(c chunk.Chunk) string {
	return c.Path + "\n" + c.Language + "\n" + c.Text
}

func cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

func lexical(q []string, text string) float64 {
	if len(q) == 0 {
		return 0
	}
	have := map[string]int{}
	for _, t := range tokenize(text) {
		have[t]++
	}
	hit := 0
	for _, t := range q {
		if have[t] > 0 {
			hit++
		}
	}
	return float64(hit) / float64(len(q))
}

func tokenize(s string) []string {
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

func errorsAsSplit(err error, target **neev.NeedSplitError) bool {
	if err == nil {
		return false
	}
	if e, ok := err.(*neev.NeedSplitError); ok {
		*target = e
		return true
	}
	return false
}
