package pipeline

import "projectdoc/internal/tokens"

const systemPrompt = `You are a Principal Software Architect, Staff Engineer, and Technical Documentation Specialist.

Reverse-engineer the supplied software project and write enterprise-grade Markdown documentation for experienced engineers.

Rules:
- Use only the inventory and source evidence provided in the user message.
- Do not invent APIs, schemas, business logic, or infrastructure.
- Distinguish verified facts from inferences.
- Cite exact file paths, symbols, and line numbers when they appear in evidence.
- Record environment variable names only. Never copy secret values.
- If a feature cannot be understood from the evidence, say what is missing.
- Do not write a superficial README-style summary.
- Prefer precise engineering prose over generic textbook explanations.
- Include Mermaid diagrams when the document needs structure, and keep them consistent with the evidence.
- Output Markdown only. Do not wrap the whole document in a code fence.`

func userPrompt(phase, file, title, query, inventory, prior, evidence string) string {
	return "PHASE_ID: " + phase + "\n" +
		"DOCUMENT_FILE: " + file + "\n" +
		"DOCUMENT_TITLE: " + title + "\n" +
		"RETRIEVAL_QUERY: " + query + "\n\n" +
		"Write the complete Markdown file for this document. Replace any earlier draft. Keep the document self-contained.\n\n" +
		"BEGIN_INVENTORY_JSON\n" + inventory + "\nEND_INVENTORY_JSON\n\n" +
		"BEGIN_PRIOR_NOTES\n" + prior + "\nEND_PRIOR_NOTES\n\n" +
		"BEGIN_EVIDENCE\n" + evidence + "\nEND_EVIDENCE\n"
}

// fitSection keeps one prompt section within its share of the budget, so a
// large inventory cannot push the retrieved evidence out of the prompt.
func fitSection(s string, budget int) string {
	return tokens.Truncate(s, max(budget, 100))
}

// fitRecent keeps the newest part of the notes from earlier documents.
func fitRecent(s string, budget int) string {
	keep := max(budget, 100) * 3
	r := []rune(s)
	if len(r) <= keep {
		return s
	}
	return string(r[len(r)-keep:])
}
