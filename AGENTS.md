# AGENTS.md

Guidance for coding agents working on numbers.

## Project Overview

Tiny HTTP service written in Go (`go.icco.me/numbers`) that returns one character of `book.txt`, chosen by the current position within the UTC week.

## Commands

```sh
go test ./...    # Run tests
go vet ./...     # Vet code
go run .         # Run server locally (port 8080 by default)
go build .       # Build binary
```

## Architecture & Conventions

- `main.go`: entrypoint, telemetry setup, and server lifecycle.
- `station.go`: HTTP routing, handlers, and the character lookup. `book.txt` is embedded in the binary.
- Follow icco Go conventions (`go.icco.me/gutil` for logging and JSON rendering).
- PR titles and commits must follow Conventional Commits with lowercase subjects.
- Ensure all tests pass before submitting PRs.
