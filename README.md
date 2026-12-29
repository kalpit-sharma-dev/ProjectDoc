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

Each generated file keeps the verified inventory facts and then adds a model analysis section grounded in retrieved source excerpts. `ANALYSIS_STATUS.md` records whether the package completed.

## How analysis runs

1. **Discovery.** Walk the tree, detect languages, manifests, entry points, routes, environment variable names, tests, and deployment files. Skip dependency and VCS directories. Never copy secret values.
2. **Index.** Split source into chunks and embed them with the Neev embedding API.
3. **Baseline.** Write a documentation package from the inventory so every required file exists before the model pass.
4. **Phased drafting.** Retrieve relevant chunks and ask the Neev chat API to write one document at a time: overview, HLD, LLD, execution flow, data flow, APIs, security, tests, and the rest of the package.
5. **Retry until complete.** If a call fails because of a token or 400 limit, shrink the prompt and resend. If a document is still missing, retry it on the next round.

## Requirements

- Go 1.22 or later
- Git, when cloning a GitHub repository
- Network access to the Neev chat and embedding endpoints when not using the mock
- Network access to github.com when cloning a repository

## Configure Neev

Copy `.env.example` to `.env` and fill it in, or export the variables in your shell. ProjectDoc reads `.env` when started from this folder, and variables set in the shell take precedence.

| Variable | Purpose |
| --- | --- |
| `NEEV_CHAT_BASE_URL` | Chat API base, for example `https://neev.example/api` |
| `NEEV_CHAT_URL` | Optional full chat endpoint URL, used exactly as written |
| `NEEV_CHAT_API_KEY` | Chat API credential |
| `NEEV_CHAT_MODEL` | Chat model id |
| `NEEV_EMBEDDING_BASE_URL` | Embedding API base |
| `NEEV_EMBEDDING_URL` | Optional full embedding endpoint URL, used exactly as written |
| `NEEV_EMBEDDING_API_KEY` | Embedding API credential |
| `NEEV_EMBEDDING_MODEL` | Embedding model id |
| `NEEV_ORG_ID` / `NEEV_PROJECT_ID` | Optional gateway headers |
| `NEEV_TLS_FINGERPRINT` | Optional fingerprint of a trusted internal or self-signed certificate |
| `NEEV_TLS_CA_FILE` | Optional path to a PEM file with the internal CA or server certificate |
| `NEEV_REQUESTS_PER_MINUTE` | Optional cap on Neev requests per minute for each API key |
| `PROJECTDOC_JOB_TIMEOUT_MINUTES` | Web job deadline (default 180 with live Neev, 45 with the mock) |
| `NEEV_MAX_PROMPT_TOKENS` | Starting prompt budget before any shrink |
| `NEEV_MAX_COMPLETION_TOKENS` | Starting completion budget |
| `NEEV_MIN_PROMPT_TOKENS` | Smallest prompt budget allowed during retries |
| `GITHUB_TOKEN` | Optional token used only by the command-line analyser for a private GitHub repository |

The client sends OpenAI-compatible requests to `<base URL>/chat/completions` and `<base URL>/embeddings`. ProjectDoc uses the base URL as written and never inserts `/v1`, so include `/v1` only when your API needs it. A base URL that already ends in `/chat/completions` or `/embeddings` is used unchanged.

If an endpoint has a different path, put its full address in `NEEV_CHAT_URL` or `NEEV_EMBEDDING_URL`. These override the base URLs. The startup log shows the exact URLs in use.

When neither `NEEV_CHAT_BASE_URL` nor `NEEV_CHAT_URL` is set, ProjectDoc starts an in-process mock of both APIs so you can still generate a documentation package from the static inventory. Mock drafts are labelled in the generated files. Connect the bank APIs to replace those drafts with live model analysis.

### Internal or self-signed certificates

ProjectDoc verifies TLS certificates normally by default. If an internal gateway fails with `x509: certificate is not standards compliant` or `certificate signed by unknown authority`, you can approve that one certificate.

Compare its SHA-1 fingerprint with the one your gateway team or Postman console reports. Then either click **Trust certificate and retry** in the web app, which is offered only when ProjectDoc listens on `127.0.0.1` or `localhost`, or run:

```bash
go run ./cmd/projectdoc trust-cert
```

The approval is saved in your user config folder (`~/Library/Application Support/projectdoc/trusted-certs.json` on macOS) and applies to later runs. Delete that file to revoke it, or set `NEEV_TLS_TRUST_FILE` to keep it elsewhere.

You can also set the fingerprint yourself and restart ProjectDoc:

```bash
export NEEV_TLS_FINGERPRINT='AB:CD:...'
```

SHA-256 and SHA-1 fingerprints are both accepted. Separate several fingerprints with commas if the chat and embedding hosts use different certificates. Update the value when the certificate is renewed.

To trust an internal CA instead, set `NEEV_TLS_CA_FILE=/path/to/ca.pem`. Certificates issued by that CA must name the host used in the base URL.

These settings apply only to the configured Neev hosts. Expired certificates and any certificate you did not configure are still rejected.

## Run the web app

```bash
go run ./cmd/projectdoc serve --addr 127.0.0.1:43147
```

Open `http://127.0.0.1:43147`.

1. Choose one source:
   - **Analyse the bundled polyglot ledger sample**
   - **Upload a project zip** and pick an archive of the repository
   - **Clone a GitHub repository and analyse it**, then enter a URL such as `https://github.com/owner/repository` or `owner/repository`
2. Click **Generate documentation**.
3. Watch the run log until the status is completed. A GitHub job first clones the default branch, then starts discovery.
4. Open each Markdown file and Mermaid diagram in the document pane, or click **Download Markdown package**.

The web app accepts the sample project, a zip upload, or a public `github.com` repository. To document a private repository, upload a zip or use the command-line analyser with `GITHUB_TOKEN`. To document a directory that already exists on the machine, use the command-line analyser below.

Web jobs run one at a time. After a job finishes, wait a few seconds before starting the next one. The server also caps how many analyses can start in an hour, how large an upload can be, and how far a zip may expand.

## Run from the command line

```bash
go run ./cmd/projectdoc analyze --path ./examples/polyglot-ledger --out ./out/sample-docs
```

`--path` is a local repository to reverse-engineer. To clone from GitHub first:

```bash
go run ./cmd/projectdoc analyze --github https://github.com/owner/repository --out ./out/github-docs
```

`--out` is the directory that receives the Markdown package. The command returns only after the documentation package is complete.

You can also start the mock Neev gateway on its own:

```bash
go run ./cmd/projectdoc mock-neev --addr 127.0.0.1:43148
```

## Token-limit handling

1. Estimate prompt tokens conservatively.
2. Send the chat or embedding request.
3. On HTTP 400, 413, or a body that mentions a token or context limit, shrink the prompt budget and `max_tokens`.
4. Truncate retrieved evidence to the new budget and resend.
5. Repeat until the call succeeds or the minimum budget is reached.
6. If a document still fails, retry it on the next round. Baseline files from static discovery remain on disk so the package can still be completed.

Authentication and certificate failures are not retried.

## Rate-limit handling

Whenever a Neev rate limit is hit, ProjectDoc waits at least one full minute. On HTTP 429 it waits longer if `Retry-After` asks for it, up to two minutes, and then resends the same request. The wait appears in the run log. The token budget is reduced only if a token-quota 429 persists after several waits.

When the gateway reports remaining requests or tokens in `x-ratelimit-*` headers, ProjectDoc pauses before exceeding them. Embeddings are sent in batches, and all retrieval queries share one request.

## Logging

ProjectDoc writes structured logs to the terminal and appends them to `logs/projectdoc.log`.

| Variable | Purpose |
| --- | --- |
| `PROJECTDOC_LOG_LEVEL` | `debug`, `info` (default), `warn` or `error` |
| `PROJECTDOC_LOG_FILE` | Log file path, or `off` to log to the terminal only |

The logs cover startup settings, each job and document, and every Neev request with its status, duration, model, token usage and remaining quota. Retries, token reductions and rate-limit waits are logged as warnings and also appear in the web run log. Use `PROJECTDOC_LOG_LEVEL=debug` to include skipped files, retrieved chunks and routine HTTP polling.

API keys, prompts and generated content are not logged. Error responses from Neev are logged with credentials masked. A log file larger than 20 MB is moved to `projectdoc.log.1` at the next start.

## Tests

```bash
go test ./...
```

## Sample project

`examples/polyglot-ledger` is a small Go API, Python reconciler, Java limit check, and JavaScript UI used to exercise polyglot discovery.
