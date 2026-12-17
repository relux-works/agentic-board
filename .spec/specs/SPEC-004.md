<!-- axiloom-spec-sync: key=SPEC-004 type=spec state=accepted rev_no=4 rev_id=rev_r4ordolnmzggeglr6npx333guu -->

> **Key:** `SPEC-004` · **Type:** `spec` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r4` (`rev_r4ordolnmzggeglr6npx333guu`)
> **Grounded On:** [AXIOM-001](./AXIOM-001.md)
> **Supports:** [CONF-003](./CONF-003.md)

# SPEC-004: Remote Wire Protocol & Server

## 1. Abstract, Scope & Non-Goals

This specification defines the HTTP/1.1 v1 wire protocol, `agentic-board-server` daemon (serving loopback/authenticated TCP HTTP and `0600` Unix-domain sockets), `remote.Client` implementing the unified `DataProvider` interface (`SPEC-003`), authentication boundary, payload and timeout bounds, `data-dir` containment, and strict semantic parity with `LocalProvider`.

**Scope:** `internal/remote` and `cmd/agentic-board-server`.

**Explicit Non-Goals (Out of Scope):**
- Multi-tenant RBAC, OAuth/SSO, TLS termination (operators needing internet-exposed TLS front `agentic-board-server` with a reverse proxy or loopback/Unix tunnel), or horizontal server clustering.
- Domain DAG evaluation (`SPEC-001`) and local filesystem store internals (`SPEC-003`).
- External agent runtimes, session hosts, or schedulers (abstract external callers only).

## 2. Terminology & Numbered Rule Inventory

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHOULD", and "MAY" in this document are to be interpreted as described in BCP 14 (RFC 2119, RFC 8174). Every rule is tagged `decided` or `open`; implementations MUST fail closed on any `open` rule.

- **`AB-REM-001` [decided] — Closed v1 Route Surface:** `agentic-board-server` MUST expose the exact v1 endpoints:
  - Server-level: `GET /v1/health`, `GET /v1/version`, `GET /v1/projects`, `POST /v1/projects`.
  - Project-level (`/v1/projects/{project}/...`): `GET /info`, `GET /elements`, `POST /elements`, `GET /elements/{id}`, `PATCH /elements/{id}`, `DELETE /elements/{id}`, `POST /elements/{id}/links`, `DELETE /elements/{id}/links/{blocker}`, `POST /elements/{id}/claim`, `POST /elements/{id}/release`, `POST /elements/{id}/notes`, `POST /elements/{id}/checklist`, `GET /elements/{id}/resources`, `PUT /elements/{id}/resources/{name...}`, `GET /elements/{id}/resources/{name...}`, `DELETE /elements/{id}/resources/{name...}`, `GET /plan`, `GET /frontier`, `GET /diagnose`, `GET /export`, `POST /import`.
  - Unmatched routes MUST return JSON `404 not_found`; wrong HTTP methods on matched routes (including `HEAD` or collection roots such as `PUT .../resources`) MUST return `405` with an `Allow` header and `Content-Type: application/json` (carrying the JSON `invalid_request` body for non-`HEAD` requests and an empty body for `HEAD` per RFC 9110 §9.3.2). Routing MUST use an explicit redirect-free path/method dispatcher (NEVER delegating to `http.ServeMux` subtree redirects or plain-text `405` defaults).
- **`AB-REM-002` [decided] — Endpoint Validation & Unix Socket Lifecycle:** `remote.Client` MUST accept only `http://`, `https://`, and `unix:///abs/path` endpoints with zero userinfo, query, or fragment (`http`/`https` require non-empty host; `unix` requires empty host and absolute path; invalid endpoints fail with `invalid_request`). `agentic-board-server` binding `--unix-socket` MUST check `os.Lstat`: refuse non-socket paths (including symlinks/regular files) with `invalid_request`, refuse live sockets (`DialTimeout` succeeds) with `invalid_request`, remove stale `ECONNREFUSED` sockets only, bind, `os.Chmod(path, 0600)`, and unlink on clean shutdown.
- **`AB-REM-003` [decided] — Fail-Closed Listen & Fixed-Digest Constant-Time Auth Boundary:**
  - Whenever `ListenAddr` is non-empty, `NewServer` MUST parse `net.SplitHostPort(ListenAddr)` (`invalid_request` on failure) regardless of whether `Token` is set.
  - If `Token` is non-empty, `Token` MUST contain no leading/trailing whitespace, NUL, or control characters (`invalid_request` otherwise).
  - If `ListenAddr` host is NOT loopback (`ip.IsLoopback()` for `127.0.0.0/8` / `::1`, or case-insensitive `localhost`), a non-empty valid `Token` is REQUIRED; otherwise `NewServer` MUST fail closed with `invalid_request`.
  - When `Token` is configured, every route EXCEPT exact `r.Method == http.MethodGet && (r.URL.Path == "/v1/health" || r.URL.Path == "/v1/version")` MUST require `Authorization: Bearer <token>` verified by comparing fixed 32-byte SHA-256 digests (`sha256.Sum256`) using `crypto/subtle.ConstantTimeCompare` (eliminating token-length timing leakage). Missing/wrong scheme or mismatched token MUST fail closed with HTTP `401`, header `WWW-Authenticate: Bearer`, and JSON `{"error":{"code":"unauthorized",...}}`.
- **`AB-REM-004` [decided] — Strict CAS `ETag` & `If-Match` Wire Framing:**
  - Every `2xx` project response (including `info`, `diagnose`, `export`, and `GET .../resources/{name...}` backed by `ReadResource`'s atomic locked `Revision`) MUST set `ETag: "rev-<N>"`. Non-2xx responses where no project snapshot was read MUST omit `ETag`.
  - Mutating requests (`POST`, `PATCH`, `PUT`, `DELETE`) MAY include a single `If-Match` header matching exact grammar `"rev-<uint64>"`. Missing header means unconditional write (`expected == nil`). Multiple `If-Match` headers, weak tags (`W/"rev-1"`), wildcard (`*`), unquoted tags, leading zeros (`"rev-01"`), or overflow MUST fail with HTTP `400 invalid_request`.
  - A CAS revision mismatch MUST return HTTP `412` with JSON `{"error":{"code":"revision_conflict","details":{"expected":<N>,"actual":<M>}}}`.
- **`AB-REM-005` [decided] — Bounded Request Bodies, Timeout Headroom & Clean Shutdown:**
  - `agentic-board-server` MUST wrap every request body with `http.MaxBytesReader` BEFORE decoding or opening storage: `MaxJSONBytes` (`16 MiB`) for standard JSON endpoints, `MaxResourceBytes` (`16 MiB`) for `PUT .../resources/{name...}` (`X-Resource-Kind: file`), and `MaxSnapshotBytes` (`32 MiB`, accommodating `MaxSnapshotBlobsBytes = 20 MiB` base64-encoded plus >`5 MiB` metadata headroom) for `POST .../import`. Exceeding the cap (`cap+1` detection) MUST return HTTP `413 payload_too_large`.
  - `http.Server` MUST enforce explicit timeouts and header caps (defaults: `ReadHeaderTimeout: 10s`, `ReadTimeout: 30s`, `WriteTimeout: 30s`, `IdleTimeout: 60s`, `MaxHeaderBytes: 64 KiB`). In addition, `Server.ServeHTTP` MUST derive ONE shared per-request deadline (`DefaultRequestBudget = 20s`, clamped to any shorter caller context) covering body preparation, project opening, and provider lock acquisition together — guaranteeing at least `10s` reserved response headroom to transmit `503 unavailable` before `WriteTimeout` expires.
  - Default `remote.Client` transport MUST enforce bounded dial and response-header timeouts (`DialTimeout: 10s`, `ResponseHeaderTimeout: 30s`, `IdleConnTimeout: 60s`) and bound non-streaming response JSON reads (`MaxSnapshotBytes` for export, `MaxJSONBytes` for all other JSON envelopes).
  - `ListenAndServe` MUST support graceful `Shutdown` on `ctx.Done()`, drain active requests within a bounded deadline (`10s`), and wait (`sync.WaitGroup`) for all listener `Serve` goroutines to exit before returning (zero goroutine leaks).
- **`AB-REM-006` [decided] — Pre-Storage Validation, Strict JSON Decoding & Uniform Error Envelope:**
  - Route parameters, `If-Match`, query params, body caps, and strict JSON decoding MUST execute BEFORE calling `OpenProject` (so malformed requests never touch disk or open stores).
  - All JSON request bodies (including `PUT .../resources/{name...}` link payloads and `POST .../import`) MUST pass through one centralized strict decoder: reject duplicate object keys including case-folded aliases (e.g. `"elements"` + `"Elements"`) and enforce exact canonical field names at every nesting level (for map fields such as `blobs`, reject duplicate exact keys; for struct fields, require exact canonical lowercase names so two JSON keys can never bind to the same struct destination), reject unknown fields (`DisallowUnknownFields`), reject `null`/non-object/empty/trailing tokens -> else HTTP `400 invalid_request`.
  - Every non-2xx response MUST set `Content-Type: application/json` and serialize `{"error":{"code":...,"message":...,"details":...}}` (omitting the body on `HEAD` requests while keeping status and headers). Untyped internal storage/OS errors MUST be sanitized so server host filesystem paths are NEVER echoed in wire error messages.
  - `remote.Client` MUST decode error envelopes with `UseNumber()`, normalize ALL revision `Details` fields (`expected`, `actual`, and `revision`) to `uint64` (preserving revisions `> 2^53`), return `Revision == 0` on every error (including post-publication `commit_uncertain`/`committed` errors), and return `ctx.Err()` untouched when caller context cancels/expires.
- **`AB-REM-007` [decided] — Redirect-Free Path Hygiene, Project Identity & `data-dir` Containment:**
  - The custom router MUST inspect raw `r.URL.EscapedPath()` before any path cleaning: reject raw dot segments (`.` / `..`), empty segments (`//`), trailing slashes on non-root routes, and invalid `{project}` IDs with JSON `400 invalid_request` (or `invalid_resource` under `/resources/`), emitting ZERO `301`/`307` redirects.
  - Project path segments MUST be validated with `ValidProjectID` before storage access (`400 invalid_request`).
  - `agentic-board-server` MUST create `--data-dir` with mode `0700`, anchor project directory inspection to a verified `os.Root` (`Lstat` rejecting symlinked project directories), verify manifest `board.Project == routeProject` on every open (refusing mismatches with `storage_error` before serving or mutating), and MUST NOT hold a global store-map mutex across `localfs.OpenWithContext` / `InitWithContext` disk lock waits.
- **`AB-REM-008` [decided] — Lossless Resource Transfer, Metadata Budget & Client Guard Parity:**
  - Resource metadata fits within a guaranteed wire header budget (`Name <= 255 B`, `URI <= 2048 B`, `Description <= 4096 B` per `SPEC-001` `AB-DOM-017`, keeping total percent-encoded headers well under `MaxHeaderBytes = 64 KiB`).
  - File upload (`PUT .../resources/{name...}` with `X-Resource-Kind: file`) sends `Content-Type: application/octet-stream` and `url.PathEscape`-encoded `X-Resource-Description`; link upload (`PUT` JSON) sends `model.ResourceInput`. Unknown resource kind MUST fail with `400 invalid_resource` on both client and server. Malformed percent-encoding in `X-Resource-Description` MUST fail with `400 invalid_resource` (never silently passed through).
  - `remote.Client.AttachResource` for `kind == "file"` MUST preflight `content == nil` locally (`invalid_resource`) and reject streams exceeding `MaxResourceBytes` (`16 MiB`) with `payload_too_large` (matching `LocalProvider` deterministically without `EPIPE` transport races).
  - `GET .../resources/{name...}` MUST set `ETag: "rev-<N>"` (from `ReadResource`'s atomic locked revision) plus headers `X-Resource-Kind`, `X-Resource-Name` (`url.PathEscape`), `X-Resource-SHA256`, `X-Resource-URI` (`url.PathEscape`), `X-Resource-Description` (`url.PathEscape`), and `X-Resource-Created-At` (RFC3339Nano), plus `Content-Length` on every `file` response (including `0`-byte files). `remote.Client.ReadResource` MUST percent-decode `X-Resource-Name`, `X-Resource-URI`, and `X-Resource-Description` losslessly (preserving literal `%` and `+`).
- **`AB-REM-009` [decided] — `Info` & Error Sanitization (Zero Path Leakage):** Server `GET .../info` MUST overwrite `Mode = "remote"` and `Target = ""` before serializing, and server error responses MUST NOT leak host filesystem paths. `remote.Client.Info` MUST populate `Mode = "remote"` and `Target = <normalized endpoint>`.
- **`AB-REM-010` [decided] — Strict Local-vs-Remote Semantic Parity:** Every one of the 22 `DataProvider` methods executed against `RemoteProvider (HTTP)` and `RemoteProvider (Unix)` MUST yield identical domain state, revision numbers (including `0` on errors), empty-slice/map shapes (`[]` not `nil` for `List`, `ListResources`, `Frontier`, `Export.Elements`; non-nil `Blobs` & `Counters` maps for `Export`), UTC timestamps (monotonic clock stripped), typed `Details`, and closed sentinel error codes (`errors.Is`) as `LocalProvider`.
- **`AB-REM-011` [decided] — `agentic-board-server` CLI, Secret-Safe Usage & Flag-Presence Hygiene:**
  - Flags: `--data-dir` (`AGENTIC_BOARD_DATA_DIR`, required), `--listen` (`AGENTIC_BOARD_LISTEN`), `--unix-socket` (`AGENTIC_BOARD_UNIX_SOCKET`), `--token` (`AGENTIC_BOARD_TOKEN`), `--version`.
  - MUST NOT pass environment secrets as Go `flag.String` default values (so `-h`/`--help` usage output NEVER displays `AGENTIC_BOARD_TOKEN`). Resolve env fallbacks via `flag.FlagSet.Visit` + `os.LookupEnv` after `fs.Parse`.
  - Explicitly setting `--data-dir=""`, `--listen=""`, or `--unix-socket=""` MUST fail with exit `2`. Defaulting `--listen` to `127.0.0.1:8080` applies ONLY when neither `--listen` nor `--unix-socket` was explicitly set via flag or environment. Any extra positional arguments (`fs.NArg() > 0`) MUST fail with exit `2`.
  - `GET /v1/version` MUST report `{"product":"agentic-board","commit":"<commit>","api_version":"v1"}`.
- **`AB-REM-012` [decided] — Query Parameter Strictness:** Boolean query parameters (`blocked`, `active`, `include_assigned`) when present MUST parse via `strconv.ParseBool`; empty or invalid values MUST return `400 invalid_request`.

## 3. Wire Protocol State & Request Pipeline

```text
Incoming HTTP Request
  -> [1] Auth check (skip only GET /v1/health & GET /v1/version; ConstantTimeCompare -> 401 + WWW-Authenticate)
  -> [2] Pre-mux path hygiene (reject raw ".", "..", "//" -> 400 JSON; validate {project} -> 400 JSON)
  -> [3] Method & Route dispatch (unknown route -> 404 JSON; wrong method -> 405 JSON)
  -> [4] prepare(): parse If-Match on mutating methods (-> 400); cap body via MaxBytesReader (16/32 MiB -> 413)
  -> [5] Decode strict JSON (DisallowUnknownFields, single object -> 400) or raw resource stream
  -> [6] Open/create project store inside 0700 data-dir (non-symlink check) -> delegate to DataProvider
  -> [7] Serialize response + ETag: "rev-N" (or map model.Error via HTTPStatus -> JSON error envelope)
```

## 4. Closed Wire Contract, Status & Error Code Matrix

| HTTP Status | Condition / Mapped Error Codes |
| --- | --- |
| `200 OK` | Reads, updates, links, unlinks, claims, releases, notes, checklist ops, resource put/get/delete, deletes, imports |
| `201 Created` | `POST /v1/projects`, `POST /v1/projects/{project}/elements` |
| `400 Bad Request` | `invalid_request`, `invalid_parent`, `invalid_resource` (bad JSON, unknown field, bad `If-Match`, dot/empty path, invalid project/filter) |
| `401 Unauthorized` | `unauthorized` (includes `WWW-Authenticate: Bearer`) |
| `403 Forbidden` | `forbidden` |
| `404 Not Found` | `not_found` (missing route, project, element, resource, link) |
| `405 Method Not Allowed` | `invalid_request` (JSON error envelope with `Allow` header) |
| `409 Conflict` | `already_exists`, `already_claimed`, `blocked`, `dependency_cycle`, `dependency_conflict` |
| `412 Precondition Failed` | `revision_conflict` |
| `413 Payload Too Large` | `payload_too_large` (>16 MiB JSON/file or >32 MiB import snapshot) |
| `500 Internal Server Error` | `storage_error`, `transport_error`, `unusable_plan`, `unhealthy_board` |
| `503 Service Unavailable` | `unavailable` |

## 5. Honest Threat Model & Security Invariants

- **Fail-Closed Exposure Guard:** Refusing non-loopback binds without a valid bearer token prevents accidental unauthenticated LAN/internet exposure; `ConstantTimeCompare` prevents timing side-channels on bearer token verification.
- **Resource Exhaustion Defense:** `MaxBytesReader`, `MaxHeaderBytes`, and explicit `ReadHeaderTimeout`/`ReadTimeout`/`WriteTimeout`/`IdleTimeout` defend against slowloris and unbounded memory bombs.
- **Filesystem Isolation:** `ValidProjectID` + pre-mux dot-segment rejection + `os.Root`/non-symlink checks inside `0700` `data-dir` + sanitized `Info.Target` prevent directory traversal and host-path disclosure.
- **Unix Socket Custody:** `0600` socket permissions restrict local IPC to the owning UID; non-socket and active-socket checks prevent clobbering arbitrary files or live listeners.
- **Out of Scope:** Plain HTTP over non-loopback interfaces does not encrypt traffic in transit; operators MUST terminate TLS externally or restrict to loopback/Unix sockets.

## 6. Conformance Matrix & Verification Gates

| Vector ID | Governing Rules | Positive & Negative Verification | Execution Target |
| --- | --- | --- | --- |
| `CONF-003-V1` | `AB-REM-001..003` | All 22 methods over HTTP & Unix; non-loopback token refusal (incl. whitespace token); constant-time `401` + `WWW-Authenticate`; `404`/`405` JSON envelopes; Unix `0600` & stale/active/non-socket guards | `internal/remote`, `internal/conformance` |
| `CONF-003-V2` | `AB-REM-004..006` | `ETag`/`If-Match` valid & malformed (`400`) & stale (`412`); unknown JSON fields (`400`); `16 MiB`/`32 MiB` caps (`413`); server timeouts configured; clean shutdown drains requests with zero goroutine leaks | `internal/remote` |
| `CONF-003-V3` | `AB-REM-007..010` | Pre-mux `..`/`//` JSON `400` (zero `301` redirects); `Info.Target` sanitization; `nil` file reader / unknown kind / 0-byte file / UTF-8 & space header round-trips; full Local-vs-HTTP-vs-Unix differential parity | `internal/remote`, `internal/conformance` |
| `CONF-003-V4` | `AB-REM-011..012` | `agentic-board-server` `FlagSet.Visit` empty-flag refusals, extra positional arg exit `2`, `data-dir` `0700` & symlink refusal, invalid boolean query params `400` | `cmd/agentic-board-server`, `internal/remote` |

**Verification Gates (`CONF-003`):** `go vet ./...`, `go test -race -count=1 ./internal/remote ./cmd/agentic-board-server ./internal/conformance`, bounded native fuzzer `FuzzIfMatchAndWirePath`, and targeted native Go mutation gate (`mutgate`, 100% kill-rate on non-loopback bind guard, bearer auth compare, `If-Match` parser, `MaxBytesReader` limit, and server flag-presence guards).

**Approximation Ledger:** Transport timeout tests assert configured `http.Server` timeout fields and deterministic context cancellation rather than multi-minute wall-clock sleeps; TLS transport is verified via loopback `httptest.NewTLSServer` rather than external CA infrastructure.
