<!-- axiloom-spec-sync: key=CONF-003 type=conformance state=accepted rev_no=1 rev_id=rev_xsjopnnsdl4spf4bsu3m63bbay -->

> **Key:** `CONF-003` · **Type:** `conformance` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r1` (`rev_xsjopnnsdl4spf4bsu3m63bbay`)
> **Grounded On:** [SPEC-004](./SPEC-004.md)

# CONF-003: Remote Wire Protocol & Server Executable Conformance Suite

## 1. Governing Specification & Entrypoints

- **Governs:** `SPEC-004` (`AB-REM-001` through `AB-REM-012`)
- **Primary Test Paths:**
  - `tools/agentic-board/internal/remote/server_test.go`
  - `tools/agentic-board/cmd/agentic-board-server/main_test.go`
  - `tools/agentic-board/internal/conformance/suite_test.go` (Local-vs-HTTP-vs-Unix differential parity suite)
- **Runners:**
  - `go test -race -count=1 ./internal/remote ./cmd/agentic-board-server ./internal/conformance`
  - Bounded native fuzzer (`-fuzztime=15s`): `FuzzIfMatchAndWirePath` (`internal/remote`)
  - Native Go mutation gate: `go run ./cmd/mutgate` (100% mutant kill-rate required; `0` survivors)

## 2. Positive & Negative / Anti-Vacuity Vector Matrix

| Vector | Rules | Positive Case (Anti-Vacuity Witness) | Negative / Exact Refusal Case |
| --- | --- | --- | --- |
| `V1-Auth-Bind-Unix` | `AB-REM-001..003` | Loopback HTTP (`127.0.0.1`, `[::1]`, `localhost`) without token; non-loopback with valid token; `GET /v1/health` & `/v1/version` (`product:"agentic-board"`) unauthenticated; valid `Bearer` succeeds; Unix socket bound `0600`, cleans stale socket, unlinks on shutdown | Non-loopback without token or with whitespace/control token -> `ErrInvalidRequest`; invalid `ListenAddr` -> `ErrInvalidRequest`; missing/wrong bearer -> HTTP `401` + `WWW-Authenticate: Bearer` + JSON `unauthorized`; wrong HTTP method -> JSON `405 invalid_request`; non-socket or live Unix socket path -> `ErrInvalidRequest` |
| `V2-Wire-CAS-Limits-Timeouts` | `AB-REM-004..006` | `ETag: "rev-N"` on all project responses (incl. `info`, `diagnose`, `export`); valid `If-Match: "rev-N"` succeeds; 16 MiB file & 24 MiB snapshot import succeed; `http.Server` timeouts (`ReadHeader`, `Read`, `Write`, `Idle`, `MaxHeaderBytes`) configured; shutdown drains active request & exits all `Serve` goroutines via `WaitGroup` | Malformed/weak/multi `If-Match` -> `400 invalid_request`; stale `If-Match` -> `412 revision_conflict`; unknown JSON field / `null` / trailing token -> `400 invalid_request`; JSON >16 MiB, file >16 MiB, import >32 MiB -> `413 payload_too_large` |
| `V3-Parity-Headers-PathHygiene` | `AB-REM-007..010` | Exact differential parity of all 22 `DataProvider` methods across `LocalProvider`, `RemoteProvider (HTTP)`, and `RemoteProvider (Unix)` (state, revisions, empty slices/maps, 0-byte file, UTF-8/space `Name`/`URI`/`Description`, error sentinels); `Info` returns `mode:"remote"` and endpoint target without leaking server disk path | Raw `..` / `.` / `//` paths return JSON `400` (zero `301` redirects); invalid `{project}` -> `400 invalid_request`; `AttachResource` with `nil` file reader or unknown kind -> `ErrInvalidResource` identically on Local/HTTP/Unix; symlinked project dir in `data-dir` refused |
| `V4-Server-CLI-Query` | `AB-REM-011..012` | `agentic-board-server` with `--data-dir` (creates `0700`), `--listen`, `--unix-socket`, `--token`, `--version`; valid `blocked`/`active`/`include_assigned` bool query params | Explicit empty `--data-dir=""`, `--listen=""`, `--unix-socket=""` caught via `FlagSet.Visit` -> exit `2`; extra positional args -> exit `2`; invalid bool query (`?blocked=bad`) -> `400 invalid_request` |

## 3. Bounded Fuzz & 100%-Kill Mutation Targets

- **Fuzz Targets:** `FuzzIfMatchAndWirePath` (`internal/remote`) fuzzing `ifMatch` header parser and pre-mux wire path sanitization.
- **Mutation Targets (`mutgate` — 100% kill-rate):**
  1. `internal/remote/server.go`: non-loopback token requirement; constant-time bearer auth check; pre-mux dot/empty segment guard; `MaxBytesReader` payload limit; `Info` target sanitization.
  2. `internal/remote/protocol.go`: strict `ifMatch` single-value `"rev-N"` check.
  3. `internal/remote/client.go`: `AttachResource` `content == nil` refusal & unknown kind `ErrInvalidResource` check.
  4. `cmd/agentic-board-server/main.go`: `FlagSet.Visit` explicit-empty flag refusal & `fs.NArg() > 0` refusal.

## 4. Approximation & Boundary Ledger

- Server timeout enforcement verifies explicit `http.Server` timeout field configuration and deterministic context-cancelled connections rather than wall-clock 30s/60s idle sleeps so the full `-race` suite stays well under 30s.
- TLS connectivity is verified via loopback `httptest.NewTLSServer`; production external TLS termination is out of scope (`SPEC-004` §1).
