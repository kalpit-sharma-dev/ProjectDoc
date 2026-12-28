# Polyglot ledger sample

A small mixed-language ledger used to demonstrate ProjectDoc. It is not a production banking system.

- `backend` is a Go HTTP API that records transfers in memory.
- `worker` is a Python reconciler that reads the same transfer file.
- `web` is a static JavaScript UI.
- `risk` is a Java limit check used by operators.
