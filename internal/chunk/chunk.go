package chunk

import (
	"fmt"
	"strings"

	"projectdoc/internal/scan"
	"projectdoc/internal/tokens"
)

type Chunk struct {
	ID       string
	Path     string
	Language string
	Start    int
	End      int
	Text     string
	Tokens   int
}

func Split(files []scan.File, maxTokens, overlapTokens int) []Chunk {
	if maxTokens <= 0 {
		maxTokens = 700
	}
	if overlapTokens < 0 {
		overlapTokens = 0
	}
	var out []Chunk
	for _, f := range files {
		if f.Skipped || f.Content == "" {
			continue
		}
		if !indexable(f) {
			continue
		}
		out = append(out, splitFile(f, maxTokens, overlapTokens)...)
	}
	return out
}

func indexable(f scan.File) bool {
	switch f.Language {
	case "Markdown", "JSON", "Text":
		// Keep configs, manifests and short docs; skip huge generated JSON.
		return f.Bytes < 80*1024
	}
	return true
}

func splitFile(f scan.File, maxTokens, overlapTokens int) []Chunk {
	lines := strings.Split(f.Content, "\n")
	var chunks []Chunk
	start := 0
	for start < len(lines) {
		end := start
		var b strings.Builder
		for end < len(lines) {
			next := lines[end]
			candidate := b.String()
			if candidate != "" {
				candidate += "\n"
			}
			candidate += next
			if tokens.Estimate(candidate) > maxTokens && end > start {
				break
			}
			b.Reset()
			b.WriteString(candidate)
			end++
			if tokens.Estimate(candidate) > maxTokens {
				break
			}
		}
		text := b.String()
		if strings.TrimSpace(text) != "" {
			id := fmt.Sprintf("%s:%d-%d", f.RelPath, start+1, end)
			chunks = append(chunks, Chunk{
				ID:       id,
				Path:     f.RelPath,
				Language: f.Language,
				Start:    start + 1,
				End:      end,
				Text:     text,
				Tokens:   tokens.Estimate(text),
			})
		}
		if end >= len(lines) {
			break
		}
		back := overlapLines(lines, start, end, overlapTokens)
		nextStart := end - back
		if nextStart <= start {
			nextStart = start + 1
		}
		start = nextStart
	}
	return chunks
}

func overlapLines(lines []string, start, end, overlapTokens int) int {
	if overlapTokens == 0 {
		return 0
	}
	tok := 0
	n := 0
	for i := end - 1; i >= start; i-- {
		tok += tokens.Estimate(lines[i])
		n++
		if tok >= overlapTokens {
			break
		}
	}
	return n
}
