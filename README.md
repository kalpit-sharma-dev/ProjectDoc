# ProjectDoc

ProjectDoc reverse-engineers a software repository in any common language — Java, Python, Go, JavaScript, React, and mixed UI stacks — and writes an enterprise documentation package that a new engineer can use to understand the system.

Analysis uses two bank-owned Neev model APIs:

- the **chat** model, which drafts each documentation phase
- the **embedding** model, which indexes source chunks for retrieval

If Neev returns HTTP 400 or a token/limit error, ProjectDoc reduces the prompt and completion token budget and resends the request. The process keeps running until every required Markdown file and Mermaid diagram is present.

## What it produces

After a successful run the output directory contains:

- `README.md`, `PROJECT_OVERVIEW.md`, `PROJECT_INVENTORY.md`
- `FUNCTIONAL_SPECIFICATIONS.md`, `NON_FUNCTIONAL_REQUIREMENTS.md`
- `HLD.md`, `LLD.md`, `CODE_EXECUTION_FLOW.md`, `DATA_FLOW.md`
- `DATABASE_DESIGN.md`, `API_DOCUMENTATION.md`, `INTEGRATION_DOCUMENTATION.md`
- `INFRASTRUCTURE_AND_DEPLOYMENT.md`, `ERROR_HANDLING_AND_RESILIENCE.md`
- `SECURITY_ANALYSIS.md`, `TESTING_DOCUMENTATION.md`, `PERFORMANCE_AND_SCALABILITY.md`
- `DESIGN_DECISIONS.md`, `TECHNICAL_DEBT_AND_RECOMMENDATIONS.md`, `GLOSSARY.md`
- `TRACEABILITY.md`, `ANALYSIS_STATUS.md`
- `diagrams/*.mmd` Mermaid sources

The pipeline starts with a full static inventory, then writes one document at a time. It does not ask the model to invent all twenty files in a single response.

## Requirements

- Go 1.22 or later
- Network access to the Neev chat and embedding endpoints when not using the mock

## Configure Neev

Copy `.env.example` and export the variables in your shell. Names only are listed here.

| Variable | Purpose |
| --- | --- |
| `NEEV_CHAT_BASE_URL` | Chat API base, for example `https://neev.example/v1` |
| `NEEV_CHAT_API_KEY` | Chat API credential |
| `NEEV_CHAT_MODEL` | Chat model id |
| `NEEV_EMBEDDING_BASE_URL` | Embedding API base |
| `NEEV_EMBEDDING_API_KEY` | Embedding API credential |
| `NEEV_EMBEDDING_MODEL` | Embedding model id |
| `NEEV_ORG_ID` / `NEEV_PROJECT_ID` | Optional gateway headers |

The client speaks the OpenAI-compatible shapes `POST /v1/chat/completions` and `POST /v1/embeddings`. If the bank gateway uses a different path prefix, set the base URL to the prefix that already includes `/v1`, or to the host root and ProjectDoc will append `/v1`.

When `NEEV_CHAT_BASE_URL` is unset, ProjectDoc starts an in-process mock of both APIs so you can still generate a documentation package from the static inventory.

## Run the web app

```bash
go run ./cmd/projectdoc serve --addr 127.0.0.1:43147
```

Open `http://127.0.0.1:43147`. You can analyse the bundled sample or upload a project zip. Use the command-line analyser for a local directory.

## Run from the command line

```bash
go run ./cmd/projectdoc analyze --path ./examples/polyglot-ledger --out ./out/sample-docs
```

The command returns only after the documentation package is complete.

## Token-limit handling

1. Estimate prompt tokens conservatively.
2. Send the chat or embedding request.
3. On HTTP 400, 413, or a body that mentions a token or context limit, shrink the prompt budget and `max_tokens`.
4. Truncate retrieved evidence to the new budget and resend.
5. Repeat until the call succeeds or the minimum budget is reached.
6. If a document still fails, retry it on the next round. Baseline files from static discovery remain on disk so the package can still be completed.

Authentication failures are not retried by shrinking.

## Tests

```bash
go test ./...
```

## Sample project

`examples/polyglot-ledger` is a small Go API, Python reconciler, Java limit check, and JavaScript UI used to exercise polyglot discovery.
