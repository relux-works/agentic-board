<!-- axiloom-spec-sync: key=SPEC-001 type=spec state=accepted rev_no=4 rev_id=rev_hiz3jeb5doh5smi2k4gdq6tn7m -->

> **Key:** `SPEC-001` · **Type:** `spec` · **State:** `accepted` · **Support:** `supported` · **Revision:** `r4` (`rev_hiz3jeb5doh5smi2k4gdq6tn7m`)
> **Grounded On:** [AXIOM-001](./AXIOM-001.md)
> **Supports:** [CONF-001](./CONF-001.md)

# SPEC-001: Agentic Board Domain & DAG Engine

## 1. Abstract, Scope & Non-Goals

This specification defines the authoritative domain model, element hierarchy, closed 6-state finite state machine (FSM), DAG acyclicity invariants, atomic `Claim`/`Release` semantics, deterministic `Plan`/`Frontier`/`Diagnose` algorithms, resource validation rules, snapshot `Export`/`Import` invariants, optimistic CAS `Revision` semantics, and closed typed sentinel error contract for Agentic Board (`github.com/relux-works/agentic-board`).

**Scope:** Pure domain engine (`internal/model` and `internal/domain`) executing identically above any conforming `StorageBackend` and exposed through `DataProvider` (`SPEC-003`).

**Explicit Non-Goals (Out of Scope):**
- Filesystem storage layout, OS locking, and board discovery (`SPEC-003`).
- HTTP/Unix wire framing, server lifecycle, and bearer authentication (`SPEC-004`).
- CLI argument parsing, formatting, exit rendering, and skill packaging (`SPEC-005`).
- External agent runtimes, supervised session hosts, process spawners, schedulers, and profile curators (abstract external callers only; e.g., a session host or developer shell invokes the CLI or `DataProvider`).

## 2. Terminology & Numbered Rule Inventory

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHOULD", and "MAY" in this document are to be interpreted as described in BCP 14 (RFC 2119, RFC 8174). Every rule is tagged `decided` or `open`; implementations MUST fail closed on any `open` rule.

- **`AB-DOM-001` [decided] — Element Types & Hierarchy:** Element `type` MUST belong to the closed set `{epic, story, task, bug}`. Parent hierarchy MUST obey: `epic` MUST NOT have a `parent_id`; `story` MAY have an `epic` parent; `task` and `bug` MAY have a `story` or `epic` parent (or be standalone). Invalid parent type or missing parent MUST fail with `invalid_parent`.
- **`AB-DOM-002` [decided] — Monotonic Element IDs & Board Capacity:** Generated IDs MUST follow `fmt.Sprintf("%s-%03d", strings.ToUpper(type), n)` with per-type monotonic counter `1 <= n <= 99999999`. Valid IDs MUST match `^(EPIC|STORY|TASK|BUG)-[0-9]{1,8}$` with parsed numeric suffix `>= 1` and canonical formatting matching `fmt.Sprintf("%s-%03d", prefix, n)` on persisted/imported records. Lookups MUST be ASCII case-insensitive (`strings.EqualFold`) and persisted IDs MUST be canonical uppercase. A board MUST hold at most `MaxElements = 10000` elements; exceeding this cap MUST fail with `payload_too_large`; exhausting counter `99999999` MUST fail with `invalid_request`.
- **`AB-DOM-003` [decided] — Project ID Grammar:** Project identifiers MUST match `^[a-z0-9][a-z0-9_-]{0,63}$`. Any non-matching project ID MUST fail with `invalid_request`.
- **`AB-DOM-004` [decided] — Closed Status & Priority Sets:** Element `status` MUST belong to `{open, in_progress, review, blocked, done, cancelled}` where `{done, cancelled}` are terminal. Element `priority` MUST belong to `{low, medium, high, critical}` with default `medium` on `Create` when omitted (`""`). Priority ranking for ordering MUST be `critical (0) < high (1) < medium (2) < low (3)`.
- **`AB-DOM-005` [decided] — Field Normalization & Hygiene:** `title`, checklist item `text`, and note `text` MUST be non-empty after `strings.TrimSpace`; empty/whitespace values MUST fail with `invalid_request`. Single-line metadata fields (`title`, `repo`, `assignee`, `branch`, `commit_sha`, `labels`, `note.author`) MUST NOT contain NUL (`\x00`) or raw `ESC` (`\x1b`); violations MUST fail with `invalid_request`. Labels MUST be trimmed, lowercased, deduplicated, and lexicographically sorted (`NormalizeLabels`). `blocked_by` MUST be canonical uppercase, deduplicated, and sorted (`UniqueSorted`). All timestamps MUST be UTC with monotonic clock stripped (`time.UTC().Round(0)`).
- **`AB-DOM-006` [decided] — DAG Acyclicity, Hierarchy Disjointness & Ordered Link Guards:** On `Create`, `Update` (when `parent_id` changes), `Link`, and `Import`, dependency additions MUST be validated in strict order: (1) empty blocker ID -> `invalid_request`; (2) missing blocker target -> `not_found`; (3) self-edge -> `dependency_cycle`; (4) edge between an element and its ancestor or descendant in the `parent_id` tree -> `dependency_conflict`; (5) `blocker.Status == cancelled` (on `Create`/`Link`/`Import`) -> `dependency_conflict`; (6) `blocked.Status == done && blocker.Status != done` -> `blocked`; (7) any Tarjan SCC of size `> 1` or self-loop -> `dependency_cycle` with `details.cycles`.
- **`AB-DOM-007` [decided] — Blocked Transition Guard:** An element is **blocked** iff any ID in its `blocked_by` list is missing or has `status != done`. Transitioning an element's status to `in_progress`, `review`, or `done` while blocked MUST fail with `blocked`.
- **`AB-DOM-008` [decided] — Delete Protection & Blob Cleanup:** `Delete(id)` MUST refuse with `dependency_conflict` and `details.blocking_ids` (sorted unique list) if any element has `parent_id == id` or lists `id` in `blocked_by`. When permitted, `Delete` removes the element; any blobs no longer referenced by any remaining element are retired strictly post-commit by the storage layer (`SPEC-003`).
- **`AB-DOM-009` [decided] — Unlink Semantics & Graph Repair:** `Unlink(id, blockerID)` MUST reject empty `blockerID` with `invalid_request`. Repair validation is separate from addition validation: if `blockerID` (case-insensitive) is present in `el.BlockedBy`, `Unlink` MUST remove it even when the target is dangling, a self-edge, an ancestor/descendant, or another unrelated cycle exists (enabling recovery of damaged boards). If `blockerID` is NOT present in `el.BlockedBy`, `Unlink` MUST fail with `not_found` without advancing the revision.
- **`AB-DOM-010` [decided] — Atomic `Claim` Semantics (Ordered Guards):** `Claim(id, in, expected)` MUST evaluate guards in exact order: (1) `strings.TrimSpace(in.Assignee) == ""` or invalid control chars in `Assignee`/`Branch` or (`in.Note != "" && strings.TrimSpace(in.Note) == ""`) -> `invalid_request`; (2) target element missing -> `not_found`; (3) `IsTerminal(el.Status)` -> `dependency_conflict`; (4) blocked -> `blocked`; (5) `el.Assignee != "" && el.Assignee != in.Assignee` -> `already_claimed` with `details.current_assignee`; (6) commit: set `el.Assignee = in.Assignee`, set `el.Branch = in.Branch` when non-empty, transition `open`/`blocked` -> `in_progress` (preserving `in_progress`/`review` on same-owner reclaim), append note (author = `in.Assignee`) when `in.Note != ""`.
- **`AB-DOM-011` [decided] — Atomic `Release` Semantics (Ordered Guards):** `Release(id, in, expected)` MUST evaluate guards in exact order: (1) invalid `in.Status` (anything other than `""`, `open`, `blocked`) or invalid control chars in `Assignee` or (`in.Note != "" && strings.TrimSpace(in.Note) == ""`) -> `invalid_request`; (2) target element missing -> `not_found`; (3) `IsTerminal(el.Status)` -> `dependency_conflict`; (4) `in.Assignee != "" && el.Assignee != in.Assignee` (covers both assigned-to-other AND unassigned when a specific owner is named) -> `already_claimed` with `details.current_assignee`; (5) commit: clear `el.Assignee = ""`, set `el.Status` (`open` if `in.Status == ""`, else `in.Status`), append note (author = `in.Assignee`) when `in.Note != ""`.
- **`AB-DOM-012` [decided] — Optimistic CAS `Revision` & Error Return Parity:** `BoardState.Revision` is a `uint64` starting at `0` on a newly initialized board and incremented by exactly `1` on every committed mutating operation. When `expected != nil && *expected != current`, the backend MUST refuse atomically with `revision_conflict` and `details: {"expected": uint64, "actual": uint64}` with zero state or blob mutations. Pre-commit failures MUST NOT advance `Revision`. On ANY error return from a `DataProvider` method returning `(..., Revision, error)`, the returned `Revision` MUST be `0` across all providers (authoritative actual revision on CAS failure lives in `Details["actual"]` as `uint64`). Revision `math.MaxUint64` overflow MUST fail with `storage_error`. Post-publication durability uncertainty and post-durability cleanup outcomes are governed by `SPEC-003` (`AB-STO-003`).
- **`AB-DOM-013` [decided] — Deterministic `Plan` Computation:**
  - **Scope resolution:** `ScopeID == ""` selects all elements; missing `ScopeID` fails with `not_found`; `epic`/`story` selects the node and all descendants via `parent_id`; `task`/`bug` selects its connected component across undirected `blocked_by`/`dependents` edges.
  - **Health & Problems (DAG-only scope):** `Plan` evaluates dependency graph health exclusively (blob integrity is evaluated exclusively by `Diagnose`, `AB-DOM-016`). `Cycles` reports all Tarjan SCC cycles in the board sorted by smallest member ID (with sorted `Members`, canonical `Edges`, and deterministic `Chain`). `Problems` checks every in-scope element's `blocked_by` targets for `dangling`, `out_of_scope`, `cancelled_blocker`, and `done_with_active_blocker` (element `done` with non-terminal blocker). `Usable` is `len(Cycles) == 0 && len(Problems) == 0`.
  - **Phase scheduling (Kahn's algorithm):** Exclude elements outside scope; when `Active == true`, exclude terminal elements (`done` and `cancelled`) and filter satisfied `done` blockers out of each returned element's `BlockedBy` copy. Exclude pure container nodes (`epic`/`story` with `>= 1` child AND zero `blockers` AND zero `dependents`); retain containers that participate in explicit dependency edges so constraints are never silently dropped. Nodes participating in or transitively blocked by a cycle are unschedulable and omitted from `Phases` and `CriticalPath` (leaving `len(order) < TotalElements` while `Cycles` reports the exact SCCs and `Usable == false`). Each phase sorts its elements by ID ascending.
  - **Critical path:** Longest directed dependency chain within the scheduled topological `order`, breaking ties deterministically by lexicographically smallest element ID sequence from start to end.
- **`AB-DOM-014` [decided] — Deterministic `Frontier` Computation:** Non-empty `opts.Type` MUST be validated (`invalid_request`). Selects all elements where `!IsTerminal(status)`, `!blocked(el)`, `(opts.IncludeAssigned || el.Assignee == "")`, matching `opts.Type` and `opts.Repo`, and actionable (`task`, `bug`, or childless `story`). `OnCriticalPath` is computed against `Plan{Active: true}`. `BlocksCount` counts direct non-terminal dependents. Sorted by `PriorityRank` asc, then `OnCriticalPath` (`true` before `false`), then `ID` asc. MUST return non-nil empty slice `[]FrontierItem{}` when zero items match.
- **`AB-DOM-015` [decided] — `List` Validation & Filtering:** Non-empty `filter.Type` and `filter.Status` MUST be validated (`invalid_request`). Filters match `Type`, `Status`, case-insensitive `ParentID`, exact `Repo`, exact `Assignee`, normalized lowercase `Label`, case-insensitive substring `Search` across `ID`, `Title`, `Description`, `AcceptanceCriteria`, and `Blocked *bool`. Results MUST be sorted by canonical `ID` asc and return non-nil empty slice `[]Element{}` when empty.
- **`AB-DOM-016` [decided] — Full-Graph `Diagnose`:** Inspects the entire board under a consistent snapshot: reports `Cycles` (Tarjan SCC), `Problems` (`dangling`, `cancelled_blocker`, `done_with_active_blocker`, `invalid_parent`, `missing_blob`, `corrupt_blob` when blob SHA-256 differs from `resource.sha256`), and `Warnings` (`in_progress_without_assignee`). `Healthy` is `len(Cycles) == 0 && len(Problems) == 0`.
- **`AB-DOM-017` [decided] — Resource Name, Description & Link URI Validation:**
  - `ValidateResourceName(name)`: MUST be `1..255` valid UTF-8 bytes; MUST NOT have leading/trailing whitespace (`strings.TrimSpace(name) != name`), leading/trailing `/`, `\`, NUL, or any Unicode control character; no path segment may be `""`, `"."`, or `".."`; MUST equal `path.Clean(name)`. Failure returns `invalid_resource`.
  - `ValidateResourceDescription(desc)`: MUST be `<= MaxResourceDescriptionBytes` (`4096` UTF-8 bytes) and MUST NOT contain NUL or raw `ESC` (`\x1b`); failure returns `invalid_resource`.
  - `ValidateLinkURI(raw)`: MUST be `1..2048` valid UTF-8 bytes; MUST NOT have leading/trailing whitespace, NUL, or any Unicode control character. If containing `"://"`, scheme MUST be `http`, `https`, or `file`; `http`/`https` MUST have non-empty `Host`; `file` MUST have non-empty `Path`. Otherwise, it is a repo-relative POSIX path: MUST NOT start with `/`, contain `\`, contain `:` in its first path segment (rejecting `javascript:`, `data:`, drive-letter smuggling), or contain `""`, `"."`, or `".."` segments. Failure returns `invalid_resource`.
- **`AB-DOM-018` [decided] — Resource Operations & Limits:** `AttachResource` validates name, description (`<= 4096 B`), and kind (`file` or `link`, else `invalid_resource`). For `file`, `content` MUST be non-nil (`invalid_resource`) and `<= MaxResourceBytes` (`16 MiB`, else `payload_too_large`); computes lowercase hex SHA-256 and exact byte `size`. Replacing an existing resource of the same name replaces metadata; superseded unreferenced blobs are retired post-commit by the storage layer. `ListResources` MUST return non-nil empty slice `[]Resource{}` when empty. `ReadResource` returns `(Resource, io.ReadCloser, Revision, error)` from a single consistent snapshot yielding exact bytes (for `file`) or exact `URI` string (for `link`). `RemoveResource` removes metadata (missing resource -> `not_found`).
- **`AB-DOM-019` [decided] — Snapshot `Export` & `Import` (Bounded Round-Trip & Non-Regressing Counters):**
  - **Shared Aggregate Budget:** Total logical decoded blob bytes across all `kind == "file"` entries in a snapshot (counting each logical `<UPPER_ID>/<name>` entry, including shared digests) MUST NOT exceed `MaxSnapshotBlobsBytes = 20 << 20` (`20 MiB`). Because base64 encoding expands `20 MiB` to `<= 27,962,028` bytes (`~26.67 MiB`), every valid snapshot fits comfortably inside `MaxSnapshotBytes = 32 << 20` (`32 MiB`) wire/CLI JSON envelopes with >`5 MiB` metadata headroom, guaranteeing exact Local/HTTP/Unix/CLI round-trip parity.
  - **`Export`:** Under a single snapshot view, enforces `totalLogicalBlobBytes <= MaxSnapshotBlobsBytes` BEFORE accumulating payloads (else `payload_too_large`), verifies each blob's exact `size` and SHA-256 digest (`storage_error` on mismatch), and emits non-nil `Counters`, non-nil `Elements`, and non-nil `Blobs` map keyed `<UPPER_ID>/<name>`.
  - **`Import`:** MUST validate required non-nil collections (`snap.Counters != nil`, `snap.Elements != nil`, `snap.Blobs != nil` — rejecting omitted/null collections with `invalid_request` so partial JSON objects can never wipe a board), `ValidProjectID(snap.Project)` AND `snap.Project == current.Project` (`invalid_request`), `snap.SchemaVersion == 2` (`invalid_request`), `len(Elements) <= MaxElements` (`payload_too_large`), valid counters `<= 99999999`, unique canonical IDs matching element type prefix, valid statuses/priorities/titles/labels/checklists/notes/resources/descriptions, exact SHA-256 and `size` for every file blob, each blob `<= MaxResourceBytes` (`16 MiB`), total decoded blob bytes `<= MaxSnapshotBlobsBytes` (`20 MiB`, else `payload_too_large`), zero extraneous blobs (`invalid_resource`), and full DAG validity (`AB-DOM-006`). On commit, `Import` preserves `CreatedAt`, retains monotonic high-water counters `max(existing.Counters[t], snap.Counters[t], maxObservedOrdinal[t])` so IDs never regress across imports, replaces elements/blobs atomically, and increments `Revision` by `1`.
- **`AB-DOM-020` [decided] — Closed Typed Sentinel Errors:** Every domain/storage/wire/CLI error MUST wrap or be `*model.Error` carrying a closed `Code`, human-readable `Message`, optional `Details map[string]any`, and optional `Cause error` (`Unwrap() error`). `*model.Error` MUST implement `Is(target error) bool` matching on `Code` against exported closed sentinel variables (`ErrInvalidRequest`, `ErrNotFound`, ..., `ErrUnhealthyBoard`) so callers always classify errors via `errors.Is` and `errors.As` (never string matching). Direct caller context cancellation/deadline expiration returns `context.Canceled` / `context.DeadlineExceeded` untouched (never remapped into `storage_error`).

## 3. State Machine, Verdict Semantics & Data Model

### Status Transition Matrix

| Operation | From Status | Guard | Next Status | Error on Failure |
| --- | --- | --- | --- | --- |
| `Create` | *(new)* | Valid type/title/priority/parent/DAG | `open` | `invalid_request` / `invalid_parent` / `not_found` / `dependency_cycle` / `dependency_conflict` / `payload_too_large` |
| `Update` (status) | any | `target in {in_progress,review,done}` -> `!blocked` | `target` | `invalid_request` / `blocked` |
| `Claim` | `open`, `blocked` | `!blocked`, assignee empty or equal | `in_progress` | `invalid_request` / `blocked` / `already_claimed` |
| `Claim` | `in_progress`, `review` | `!blocked`, assignee empty or equal | *(unchanged)* | `invalid_request` / `blocked` / `already_claimed` |
| `Claim` | `done`, `cancelled` | *(forbidden)* | *(unchanged)* | `dependency_conflict` |
| `Release` | `open`, `in_progress`, `review`, `blocked` | `in.Assignee == ""` OR `in.Assignee == el.Assignee`; target `""`/`open`/`blocked` | `open` (default) or `blocked` | `invalid_request` / `already_claimed` |
| `Release` | `done`, `cancelled` | *(forbidden)* | *(unchanged)* | `dependency_conflict` |

### Core Data Model

- `BoardState`: `{project, schema_version(2), revision(uint64), counters(map[type]uint64), elements([]Element), created_at, updated_at}`.
- `Element`: `{id, type, title, description, acceptance_criteria, status, priority, parent_id, repo, assignee, branch, commit_sha, labels[], blocked_by[], checklist[{text,done}], notes[{id,author,text,created_at}], resources[{name,kind,uri,sha256,size,description,created_at}], created_at, updated_at}`.
- `Plan`: `{scope_id, active, usable, total_elements, total_phases, phases[{phase, elements}], critical_path[], cycles[], problems[]}`.
- `FrontierItem`: `{element, on_critical_path, blocks_count}`.
- `DiagnoseReport`: `{healthy, revision, cycles[], problems[], warnings[]}`.
- `Snapshot`: `{project, schema_version(2), revision, counters, elements[], blobs(map[string][]byte)}`.

## 4. Closed Contract & Deterministic Refusal Codes

| Code Constant | String Code | Sentinel Var | HTTP Status | CLI Exit | Typical Cause |
| --- | --- | --- | --- | --- | --- |
| `CodeInvalidRequest` | `invalid_request` | `ErrInvalidRequest` | `400` | `2` | Bad args, syntax, filter, empty field, project mismatch |
| `CodeInvalidParent` | `invalid_parent` | `ErrInvalidParent` | `400` | `2` | Hierarchy violation or missing parent |
| `CodeInvalidResource` | `invalid_resource` | `ErrInvalidResource` | `400` | `2` | Unsafe resource name/URI, nil file content, symlink, blob mismatch |
| `CodeUnauthorized` | `unauthorized` | `ErrUnauthorized` | `401` | `3` | Missing/invalid bearer token |
| `CodeForbidden` | `forbidden` | `ErrForbidden` | `403` | `3` | Forbidden action |
| `CodeNotFound` | `not_found` | `ErrNotFound` | `404` | `4` | Missing project, element, resource, or link |
| `CodeAlreadyExists` | `already_exists` | `ErrAlreadyExists` | `409` | `4` | Duplicate board/project/ID |
| `CodeAlreadyClaimed` | `already_claimed` | `ErrAlreadyClaimed` | `409` | `4` | Claim/release by non-owner (`details.current_assignee`) |
| `CodeBlocked` | `blocked` | `ErrBlocked` | `409` | `4` | Active unfinished blockers prevent transition/claim/link |
| `CodeDependencyCycle` | `dependency_cycle` | `ErrDependencyCycle` | `409` | `4` | Self-edge or Tarjan SCC cycle (`details.cycles`) |
| `CodeDependencyConflict` | `dependency_conflict` | `ErrDependencyConflict` | `409` | `4` | Delete with refs, hierarchy edge, terminal claim/release, cancelled blocker |
| `CodeRevisionConflict` | `revision_conflict` | `ErrRevisionConflict` | `412` | `4` | CAS `expected != actual` (`details.expected`, `details.actual`) |
| `CodePayloadTooLarge` | `payload_too_large` | `ErrPayloadTooLarge` | `413` | `1` | Resource >16 MiB, snapshot blobs >24 MiB, body >cap, >10000 elements |
| `CodeStorageError` | `storage_error` | `ErrStorageError` | `500` | `1` | Corrupt manifest, I/O error, revision overflow |
| `CodeTransportError` | `transport_error` | `ErrTransportError` | `500` | `1` | Network/socket/decode transport failure |
| `CodeUnavailable` | `unavailable` | `ErrUnavailable` | `503` | `1` | Lock wait timeout or unavailable backend |
| `CodeUnusablePlan` | `unusable_plan` | `ErrUnusablePlan` | `500` | `1` | `Plan.Usable == false` (CLI exit after printing report) |
| `CodeUnhealthyBoard` | `unhealthy_board` | `ErrUnhealthyBoard` | `500` | `1` | `DiagnoseReport.Healthy == false` (CLI exit after printing report) |

## 5. Honest Threat Model & Security Invariants

- **Bounded Memory & CPU:** Element counts (`10000`), single resource sizes (`16 MiB`), snapshot total blob bytes (`24 MiB`), name lengths (`255 B`), and link URIs (`2048 B`) are capped prior to costly allocation or graph validation.
- **Scheme & Path Smuggling Refusal:** Rejecting relative URIs with `:` in the first segment blocks `javascript:`, `data:`, and Windows drive-path smuggling; strict POSIX canonical path validation blocks `..`, `.`, `\`, leading/trailing whitespace, NUL, and control characters before storage access.
- **No Silent Repair:** `Import`, `List`, `Frontier`, `Claim`, `Release`, and `Link` fail closed on invalid enum values, cross-project snapshots, and mismatched SHA-256 digests instead of silently dropping or coercing data.
- **Out of Scope:** The domain engine trusts the `StorageBackend` to enforce mutual exclusion and crash-safe persistence (`SPEC-003`) and the transport server to authenticate callers (`SPEC-004`).

## 6. Conformance Matrix & Verification Gates

| Vector ID | Governing Rules | Positive & Negative Verification | Execution Target |
| --- | --- | --- | --- |
| `CONF-001-V1` | `AB-DOM-001..005` | Hierarchy, IDs, case-insensitivity, capacity, control-char/empty rejections | `internal/domain`, `internal/conformance` (Local + HTTP + Unix) |
| `CONF-001-V2` | `AB-DOM-006..009` | Tarjan cycles, self-edges, ancestry edges, blocked transitions, delete conflict, `Unlink` repair & missing-edge `not_found` | `internal/domain`, `internal/conformance` |
| `CONF-001-V3` | `AB-DOM-010..012` | `Claim`/`Release` FSM (incl. terminal refusal), concurrent claim race, CAS `revision_conflict` | `internal/domain`, `internal/conformance` |
| `CONF-001-V4` | `AB-DOM-013..016` | `Plan` (scope, active hides cancelled, container edges, critical path tie-break), `Frontier`, `List` invalid-filter refusal, `Diagnose` (`corrupt_blob`/`missing_blob`) | `internal/domain`, `internal/conformance` |
| `CONF-001-V5` | `AB-DOM-017..020` | Resource name/URI fuzzing & smuggling refusal, `Export`/`Import` project-mismatch & total-blob cap, `errors.Is`/`errors.As` sentinels | `internal/domain`, `internal/model`, `internal/conformance` |

**Verification Gates (`CONF-001`):** `go vet ./...`, `go test -race -count=1 ./...`, bounded native fuzzers (`FuzzValidateElementID`, `FuzzValidateResourceName`, `FuzzValidateLinkURI`, `FuzzValidateSnapshot`), and targeted native Go mutation gate (`mutgate`, 100% kill-rate on DAG cycle, hierarchy, blocked guard, terminal claim/release, CAS, and validation guards).

**Approximation Ledger:** Pure Go unit/differential/fuzz/mutation verification covers finite randomized inputs and targeted guard mutations rather than unbounded formal theorem proving; deterministic Tarjan/Kahn/critical-path tie-breaking is verified against exact fixtures and differential backends.
