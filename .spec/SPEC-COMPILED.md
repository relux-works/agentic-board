# Agentic Board — Unified Compiled Specification

- **Board Sequence (`board_seq`):** `292`
- **Published Nodes:** `9` (`8` support edges)

## Table of Contents

- **1. Root Axioms (Foundational Invariants)**
  - [`AXIOM-001` — AXIOM-001: Lightweight Product-Level DAG & Dual-Mode DataProvider Principle](./specs/AXIOM-001.md) (`accepted`)
- **3. Normative Specifications (RFC 2119 / RFC 8174)**
  - [`SPEC-001` — SPEC-001: Agentic Board Domain & DAG Engine](./specs/SPEC-001.md) (`accepted`)
  - [`SPEC-003` — SPEC-003: DataProvider Interface & LocalFS Storage](./specs/SPEC-003.md) (`accepted`)
  - [`SPEC-004` — SPEC-004: Remote Wire Protocol & Server](./specs/SPEC-004.md) (`accepted`)
  - [`SPEC-005` — SPEC-005: CLI, Agent-Facing API & Haligward Skill Contract](./specs/SPEC-005.md) (`accepted`)
- **7. Executable Conformance Suites**
  - [`CONF-001` — CONF-001: Domain & DAG Engine Executable Conformance Suite](./specs/CONF-001.md) (`accepted`)
  - [`CONF-002` — CONF-002: DataProvider & LocalFS Storage Executable Conformance Suite](./specs/CONF-002.md) (`accepted`)
  - [`CONF-003` — CONF-003: Remote Wire Protocol & Server Executable Conformance Suite](./specs/CONF-003.md) (`accepted`)
  - [`CONF-004` — CONF-004: CLI, Agent-Facing API & Haligward Skill Executable Conformance Suite](./specs/CONF-004.md) (`accepted`)

---

## 1. Root Axioms (Foundational Invariants)

### AXIOM-001: Lightweight Product-Level DAG & Dual-Mode DataProvider Principle

- **Key:** `AXIOM-001` · **Type:** `axiom` · **State:** `accepted` · **Support:** `supported` · **Depth:** `0` · **Revision:** `r7` (`rev_524legx4zcjkq6cdktqiom52ay`)
- **Supports:** `SPEC-001`, `SPEC-003`, `SPEC-004`, `SPEC-005`

# AXIOM-001: Lightweight Product-Level DAG & Dual-Mode DataProvider Principle

## Statement

Agentic Board (`github.com/relux-works/agentic-board`) MUST exist solely as a lightweight, stdlib-first Go 1.25.5+ project-management DAG tool and Lead-per-project Haligward skill (`schema_version: 9`) for coordinating work across one or more repositories and parallel Git worktrees behind a single unified `DataProvider` contract, exposing both ergonomic subcommands and the 3-layer Agent-Facing API (`q`, `m`, `grep`, `schema()`, `guide()`).

## Core Axioms

1. **Single Purpose (Zero Session, Spawn, or Scheduler Bloat):** Agentic Board owns project DAG state (`epic`, `story`, `task`, `bug`), dependency edges, notes, checklists, resource attachments, deterministic planning (`frontier`, topological `plan`, critical path, `diagnose`), and token-efficient agent query/search/mutation access (`q`, `m`, `grep`). Agent runtimes, supervised session hosts, process spawners, schedulers, model registries, and profile curators are strictly out of scope and MAY be referenced only as abstract external callers.
2. **Unified `DataProvider` Abstraction (Strict Local + Remote Parity):** Storage topology is an implementation detail behind one minimal 22-method `DataProvider` interface. Local mode (`LocalProvider` over `.agentic-board/`) MUST operate out of the box on macOS and Linux with zero external daemons, using OS file locking (`flock`/`fcntl`), ordered atomic persistence without application-level WALs/journals, symlink-safe root containment (`os.Root` + `O_NOFOLLOW`), and optimistic CAS revisions. Remote mode (`RemoteProvider` + `agentic-board-server`) MUST expose the exact same semantic contract over loopback/authenticated HTTP and Unix-domain sockets (`0600`). The 3-layer Agent-Facing API (`q`, `m`, `grep`) MUST execute purely over `DataProvider` with identical results across local, HTTP, and Unix backends.
3. **Product-Level Multi-Repo Worktree Coordination:** One product-level board MUST cleanly coordinate multiple sibling repositories (for example, `backend/` and `frontend/`) with cross-repo `blocked_by` edges, optional `repo`/`branch`/`commit_sha` fields, shared file/link resource attachments, and zero-flag auto-discovery across nested subdirectories and linked Git worktrees.
4. **Lead-Per-Project Standard Dev Workflow:** One Lead owns the product DAG and shared contracts and delegates independent tasks to external workers operating in isolated Git worktrees using standard Git hygiene (signed commits, tests, review, clean merges). Agentic Board MUST NOT invent custom runtime orchestration or worker-launching ceremonies.
5. **Stdlib-First Go & Evidence-First Verification:** Agentic Board MUST maintain zero third-party runtime dependencies — permitting ONLY the first-party public module `github.com/relux-works/agentic-query/go` (`go/v0.1.0`, importing strictly the stdlib-only package `github.com/relux-works/agentic-query/go/agentquery`; `agentquery/cobraext` and `github.com/spf13/cobra` MUST NOT be imported) — ship a valid schema-9 `agent-skill.json` + `SKILL.md` + `references/` buildable via Haligward `go-v1`, and verify all public contracts through executable Local-vs-Remote differential conformance suites, race-enabled deterministic tests (`< 30s`), bounded native Go fuzzers, targeted native Go mutation gates (100% kill-rate on critical guards), and Real-Seam CLI/daemon smoke tests.

---

## 3. Normative Specifications (RFC 2119 / RFC 8174)

### SPEC-001: Agentic Board Domain & DAG Engine

- **Key:** `SPEC-001` · **Type:** `spec` · **State:** `accepted` · **Support:** `supported` · **Depth:** `1` · **Revision:** `r9` (`rev_uhwaplnpklac3v7eq73rl6dldu`)
- **Grounded On:** `AXIOM-001`
- **Supports:** `CONF-001`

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
- **`AB-DOM-007` [decided] — Blocked Transition, Blocker-Cancel & Done-Blocker-Reopen Guards:** An element is **blocked** iff any ID in its `blocked_by` list is missing or has `status != done`. Transitioning an element's status to `in_progress`, `review`, or `done` while blocked MUST fail with `blocked`. Transitioning an element's status to `cancelled` while any other element references it in `blocked_by` MUST fail with `dependency_conflict`. Transitioning a `done` element to any non-`done` status while any `done` element references it in `blocked_by` MUST fail with `dependency_conflict`. Together these guards ensure valid API mutations never introduce `cancelled_blocker` or `done_with_active_blocker` states, keeping every validly constructed board 100% re-importable.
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
- **`AB-DOM-019` [decided] — Snapshot `Export` & `Import` (Exact Serialized Cap, Non-Null Structural Validation & Non-Regressing Counters):**
  - **Common Admissibility Budget:** Total logical decoded blob bytes across all `kind == "file"` entries in a snapshot MUST NOT exceed `MaxSnapshotBlobsBytes = 20 << 20` (`20 MiB`), AND the exact canonical serialized JSON representation of the entire `Snapshot` (including metadata and independent per-entry base64 padding) MUST NOT exceed `MaxSnapshotBytes = 32 << 20` (`32 MiB`) across `LocalProvider`, `RemoteProvider (HTTP/Unix)`, and CLI. Any snapshot exceeding either cap fails closed with `payload_too_large` on both `Export` and `Import`, guaranteeing that every successfully exported snapshot is re-importable over every provider and transport.
  - **`Export`:** Under a single snapshot view, enforces `totalLogicalBlobBytes <= MaxSnapshotBlobsBytes` BEFORE accumulating payloads, verifies each blob's exact `size` and SHA-256 digest (`storage_error` on mismatch), validates serialized snapshot JSON `<= MaxSnapshotBytes` (`payload_too_large`), and emits non-nil `Counters`, non-nil `Elements`, and non-nil `Blobs` map keyed `<UPPER_ID>/<name>`.
  - **`Import`:** MUST reject duplicate JSON object keys (including case-insensitive/case-folded aliases such as `"elements"` + `"Elements"` that Go's struct decoder could bind to the same field, enforcing exact canonical lowercase field names at every nesting level) on wire/CLI decode (`invalid_request`), validate required non-nil collections (`snap.Counters != nil`, `snap.Elements != nil`, `snap.Blobs != nil` -> else `invalid_request`), `ValidProjectID(snap.Project)` AND `snap.Project == current.Project` (`invalid_request`), `snap.SchemaVersion == 2` (`invalid_request`), `len(Elements) <= MaxElements` (`payload_too_large`), valid counters `<= 99999999`, unique canonical IDs matching element type prefix, valid statuses/priorities/titles/labels/checklists/notes, structurally complete resources (`kind` MUST be `"file"` or `"link"`, valid name/description/URI, exact SHA-256 and `size` for every file blob), each blob `<= MaxResourceBytes` (`16 MiB`), total decoded blob bytes `<= MaxSnapshotBlobsBytes` (`20 MiB`), exact serialized snapshot `<= MaxSnapshotBytes` (`32 MiB`), zero extraneous blobs (`invalid_resource`), and full DAG validity (`AB-DOM-006`). On commit, `Import` preserves `CreatedAt`, retains monotonic high-water counters `max(existing.Counters[t], snap.Counters[t], maxObservedOrdinal[t])` so IDs never regress across imports, replaces elements/blobs atomically, and increments `Revision` by `1`.
- **`AB-DOM-020` [decided] — Closed Typed Sentinel Errors:** Every domain/storage/wire/CLI error MUST wrap or be `*model.Error` carrying a closed `Code`, human-readable `Message`, optional `Details map[string]any`, and optional `Cause error` (`Unwrap() error`). `*model.Error` MUST implement `Is(target error) bool` matching on `Code` against exported closed sentinel variables (`ErrInvalidRequest`, `ErrNotFound`, ..., `ErrUnhealthyBoard`) so callers always classify errors via `errors.Is` and `errors.As` (never string matching). Direct caller context cancellation/deadline expiration returns `context.Canceled` / `context.DeadlineExceeded` untouched (never remapped into `storage_error`).

## 3. State Machine, Verdict Semantics & Data Model

### Status Transition Matrix

| Operation | From Status | Guard | Next Status | Error on Failure |
| --- | --- | --- | --- | --- |
| `Create` | *(new)* | Valid type/title/priority/parent/DAG | `open` | `invalid_request` / `invalid_parent` / `not_found` / `dependency_cycle` / `dependency_conflict` / `payload_too_large` |
| `Update` (status) | any | `target in {in_progress,review,done}` -> `!blocked`; `target == cancelled` -> zero incoming `blocked_by` dependents; `from == done && target != done` -> zero `done` incoming `blocked_by` dependents | `target` | `invalid_request` / `blocked` / `dependency_conflict` |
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
| `CodePayloadTooLarge` | `payload_too_large` | `ErrPayloadTooLarge` | `413` | `1` | Resource >16 MiB, snapshot blobs >20 MiB, serialized snapshot >32 MiB, body >cap, >10000 elements |
| `CodeStorageError` | `storage_error` | `ErrStorageError` | `500` | `1` | Corrupt manifest, I/O error, revision overflow |
| `CodeTransportError` | `transport_error` | `ErrTransportError` | `500` | `1` | Network/socket/decode transport failure |
| `CodeUnavailable` | `unavailable` | `ErrUnavailable` | `503` | `1` | Lock wait timeout or unavailable backend |
| `CodeUnusablePlan` | `unusable_plan` | `ErrUnusablePlan` | `500` | `1` | `Plan.Usable == false` (CLI exit after printing report) |
| `CodeUnhealthyBoard` | `unhealthy_board` | `ErrUnhealthyBoard` | `500` | `1` | `DiagnoseReport.Healthy == false` (CLI exit after printing report) |

## 5. Honest Threat Model & Security Invariants

- **Bounded Memory & CPU:** Element counts (`10000`), single resource sizes (`16 MiB`), snapshot total decoded blob bytes (`20 MiB`), serialized snapshot size (`32 MiB`), name lengths (`255 B`), description lengths (`4096 B`), and link URIs (`2048 B`) are capped prior to costly allocation or graph validation.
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

---

### SPEC-003: DataProvider Interface & LocalFS Storage

- **Key:** `SPEC-003` · **Type:** `spec` · **State:** `accepted` · **Support:** `supported` · **Depth:** `1` · **Revision:** `r7` (`rev_3bfyiavc2haw6bhsg7vko7ppaa`)
- **Grounded On:** `AXIOM-001`
- **Supports:** `CONF-002`

# SPEC-003: DataProvider Interface & LocalFS Storage

## 1. Abstract, Scope & Non-Goals

This specification defines the single unified 22-method `DataProvider` interface, the zero-daemon `localfs` storage implementation (`.agentic-board/`), ordered atomic persistence **without application-level WALs or undo journals**, cross-process/cross-worktree OS locking (`flock`/`fcntl`), symlink-safe content-addressed blob containment (`os.Root` + `O_NOFOLLOW`), crash recovery, and multi-repo / linked Git worktree board auto-discovery.

**Scope:** `internal/model/provider.go` and `internal/localfs`.

**Explicit Non-Goals (Out of Scope):**
- Application-level write-ahead logs (WALs) or `.blob-transaction` undo journals (explicitly replaced by immutable content-addressed blobs + ordered atomic manifest commit).
- Network transport, HTTP/Unix serving, and bearer authentication (`SPEC-004`).
- Defending against a hostile adversary running under the same OS UID with write access to the local filesystem (trusted local developer/workspace boundary).
- External agent runtimes or session hosts (abstract external callers only).

## 2. Terminology & Numbered Rule Inventory

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHOULD", and "MAY" in this document are to be interpreted as described in BCP 14 (RFC 2119, RFC 8174). Every rule is tagged `decided` or `open`; implementations MUST fail closed on any `open` rule.

- **`AB-STO-001` [decided] — Unified `DataProvider` & Mandatory Transactional `StorageBackend`:** Every storage and transport backend (`localfs.Store`, `remote.Client`) MUST implement the exact 22-method `model.DataProvider` interface (`Info`, `List`, `Get`, `Create`, `Update`, `Delete`, `Link`, `Unlink`, `Claim`, `Release`, `AddNote`, `ChecklistOp`, `AttachResource`, `ListResources`, `ReadResource(ctx, id, name) (Resource, io.ReadCloser, Revision, error)`, `RemoveResource`, `Plan`, `Frontier`, `Diagnose`, `Export`, `Import`, `Close`). Internally, `domain.StorageBackend` MUST natively expose `View(ctx, fn)` and `UpdateWithBlobs(ctx, expected, fn)` where mutations stage immutable content-addressed blobs (`StageBlob(sha256, data)`) and NEVER eagerly delete blobs inside callbacks; all blob retirement is derived strictly post-commit from the committed `BoardState` digest set (zero undo journals, zero before-image rollback layers).
- **`AB-STO-002` [decided] — On-Disk Directory Layout & Permissions:** A local store directory (default `.agentic-board/`) MUST be created with mode `0700` and contain:
  - `board.json` (mode `0600`): canonical JSON `BoardState`.
  - `board.lock` (mode `0600`): advisory OS lock file.
  - `blobs/` (mode `0700`): flat content-addressed immutable blob directory storing `<sha256>` files (mode `0600`) where `<sha256>` matches `^[0-9a-f]{64}$`.
  - Legacy pre-reboot store directories or `.blob-transaction/` undo-journal directories MUST NOT be created or read.
- **`AB-STO-003` [decided] — Ordered Atomic Persistence, Durability Barriers & Post-Publication Outcomes (Zero App-WAL):** Every mutating write under exclusive lock MUST execute in strict phase order:
  1. **Serialize & bound manifest BEFORE publication:** Serialize next `BoardState` (`Revision = base + 1`) and verify `len(data) <= MaxJSONBytes` (`16 MiB`). If exceeded, refuse immediately with `payload_too_large` leaving previous revision and live blobs untouched.
  2. **Publish & dir-sync sibling blobs strictly before manifest rename:** For every staged blob `<sha256>` referenced by the next `BoardState`:
     - If `blobs/<sha256>` already exists, verify via safe no-symlink open (`AB-STO-007`) that it is a regular file matching exact size and full SHA-256 `<sha256>` (refuse corrupt/non-regular path with `storage_error`/`invalid_resource`).
     - Otherwise, write payload to a same-directory unique temp file `blobs/.tmp-<rand>` (`O_CREATE|O_EXCL|O_WRONLY`, mode `0600`), call `f.Sync()`, `f.Close()`, and atomically `Rename` to `blobs/<sha256>`.
     - **Mandatory durability barrier (including reused blobs):** Whenever the commit references ANY newly published OR reused blob (which could have been left unsynced by an interrupted earlier writer), call `Sync()` on the `blobs/` directory FD strictly BEFORE Step 3. During `Init`, sync `blobs/`, the store root directory FD, AND the store root's parent directory FD after creating the store root, `blobs/`, and initial `board.json`.
  3. **Commit manifest atomically:** Write serialized `BoardState` to a same-directory unique temp file `.board-<rand>` (`O_CREATE|O_EXCL|O_WRONLY`, mode `0600`), call `f.Sync()`, `f.Close()`, atomically `Rename` to `board.json`, and `Sync()` the store root directory FD.
     - **Pre-rename failure:** Rev `N` remains intact; return error with `Revision == 0` (safe to retry).
     - **Renamed-but-unsynced failure (`root.Sync()` fails after `Rename("board.json")`):** Rev `N+1` is already observable and MUST NOT be rolled back; skip GC (preserving BOTH blob generations) and return `storage_error` with `details: {"commit_uncertain": true, "revision": N+1}` (`uint64`). Callers MUST re-read `Info`/`Get` before retrying.
  4. **Fail-closed full-digest & structural completeness gate before ANY retirement:** ONLY AFTER `Rename("board.json")` AND root dir `Sync()` both succeed, validate that every element and every resource record in the committed `BoardState` is structurally complete (`kind` MUST be `"file"` or `"link"` — never empty/unknown; valid resource name; `file` MUST have valid canonical 64-hex `sha256` and `size >= 0`; `link` MUST have valid URI) AND for EVERY `kind == "file"` resource, verify `blobs/<sha256>` passes existing-file no-symlink verification (`AB-STO-007`), exact `size == resource.Size`, AND full recomputed SHA-256 equals `resource.SHA256`. Also verify `blobs/` directory enumeration succeeds cleanly. If ANY check fails, fail closed: skip ALL retirement, preserve every candidate blob on disk, and return `storage_error` with `details: {"committed": true, "revision": N+1, "incomplete_siblings": true}` (`uint64`).
  5. **Post-durability GC / retirement:** Remove any regular file in `blobs/` whose name is not in the committed `BoardState` digest set (including `.tmp-*` orphans) and any stray `.board-*` temp files in the store root, then `Sync()` `blobs/` and root directories. If non-critical post-durability unlink/sync fails after Step 4 passed, the commit at `N+1` IS durably committed and succeeds (orphans remain harmless for the next sweep).
- **`AB-STO-004` [decided] — Crash Recovery, Pre-GC Durability Barrier & Readable Degraded State:**
  - On `Open` (and on every committed write), recovery inspects ALL candidate orphans in `blobs/` (both `.tmp-*` AND unreferenced final-name `<sha256>` files) and stray `.board-*` files under exclusive lock — independently of whether any `.tmp-*` file exists.
  - **Mandatory pre-retirement durability barrier on `Open`:** Because a previous writer may have exited in `renamed-but-unsynced` (after `Rename("board.json")` for Rev `N+1` but before `root.Sync()`), `Open` recovery MUST FIRST execute `blobs/` dir `Sync()` AND store root dir `Sync()` under exclusive lock BEFORE retiring ANY unreferenced blob! If either directory sync fails, `Open` recovery MUST preserve both generations (skip all GC) and return `storage_error`.
  - Orphan retirement runs ONLY after that durability barrier succeeds AND `board.json` passes full structural validation (`AB-STO-009`, zero duplicate JSON keys, every element/resource structurally complete) AND the full-digest completeness gate (`AB-STO-003` Step 4) passes.
  - **Readable degraded state:** If `board.json` passes structural validation (`AB-STO-009`) but a referenced blob is missing or corrupted externally, `Open` MUST still succeed (skipping GC cleanly!) so operators can run `Diagnose`, `Get`, `AttachResource` (to restore a blob), or `RemoveResource`, while prohibiting destructive GC until completeness is restored.
- **`AB-STO-005` [decided] — Cross-Worktree Locking & Single Lock Order:** Every store operation MUST acquire locks in one strict total order (zero AB-BA possible): (1) brief `registry.Mutex` to retain canonical-path `pathLock`, (2) per-canonical-path `pathLock` (`RLock` for read, `Lock` for write; promoted to `Lock` on process-scoped `fcntl` platforms), (3) OS advisory lock on `board.lock` (`LOCK_SH`/`F_RDLCK` for reads, `LOCK_EX`/`F_WRLCK` for writes, `LockFileEx` on Windows). Never acquire two stores' locks simultaneously. Unlock OS lock strictly before closing `board.lock` FD.
- **`AB-STO-006` [decided] — Single End-to-End Lock Wait Budget & Context Cancellation:** All lifecycle (`InitWithContext`, `OpenWithContext`, `OpenOrCreateWithContext`) and `DataProvider` operations MUST propagate `context.Context` and apply ONE shared deadline across `pathLock` and OS lock acquisition. When the caller's context cancels or expires, return `ctx.Err()` promptly. When the caller passes a context without a deadline, enforce `DefaultLockTimeout = 10s` (leaving 20s headroom beneath HTTP 30s timeouts, `SPEC-004`) and fail closed with `unavailable` on expiration.
- **`AB-STO-007` [decided] — Defense-in-Depth Symlink-Safe Containment (`os.Root` + Existing-File vs Exclusive-Create Discipline):** Because Go 1.25 `os.Root.OpenFile` resolves in-root symlinks unless created exclusively, every file and directory access inside `.agentic-board/` MUST execute through an `os.Root` anchored at the canonical store directory using separate rules for existing paths vs new exclusive creations:
  - **Existing files (`board.json`, existing `board.lock`, `blobs/<sha256>`, `.agentic-board.json`):** (1) pre-open `Lstat(name)` rejecting any symlink or non-regular file; (2) `OpenFile(name, flags|O_NOFOLLOW|O_NONBLOCK, 0)` on Unix (preventing FIFO open hangs); (3) post-open `f.Stat()` verifying `Mode().IsRegular()` AND `os.SameFile(lstatInfo, fstatInfo)`.
  - **New exclusive files (`.tmp-*`, `.board-*`, initial `board.lock`):** MUST create unconditionally via `O_CREATE|O_EXCL|O_WRONLY` (or `O_CREATE|O_EXCL|O_RDWR` for initial `board.lock` when `Lstat` reports `ErrNotExist`, retrying existing-file open on `ErrExist`; mode `0600`) and verify post-open `f.Stat().Mode().IsRegular()` (never falling back to non-exclusive `O_CREATE`).
  - **Directories (`blobs`):** verify non-symlink `IsDir()` via `Lstat` + `OpenRoot` + `os.SameFile`.
  - Any symlink, FIFO, device node, identity mismatch, or invalid blob key (`!^[0-9a-f]{64}$`) MUST be refused with `invalid_resource` (blob ops) or `storage_error` (`board.json`/`board.lock`).
- **`AB-STO-008` [decided] — Cross-Platform Case-Sensitivity Parity:** Because file blobs are stored under lowercase hex `blobs/<sha256>` and logical resource names exist exclusively in `board.json`, distinct-case logical names (e.g., `docs/file` and `docs/FILE`) MUST succeed without aliasing on BOTH case-insensitive filesystems (macOS APFS) and case-sensitive filesystems (Linux ext4), matching `RemoteProvider` identically.
- **`AB-STO-009` [decided] — Bounded Manifest Load, Canonical Duplicate-Field Rejection & Structural Completeness:** Reading `board.json` MUST enforce a hard cap of `MaxJSONBytes` (`16 MiB`, read `MaxJSONBytes+1`) prior to decoding, reject duplicate JSON object keys including case-folded aliases (e.g. `"elements"` + `"Elements"`) and reject any non-canonical field casing (requiring exact canonical JSON field names at every nesting level via strict pre-decode validation + `DisallowUnknownFields`), reject invalid JSON, unsupported `SchemaVersion != 2`, invalid `Project` ID, omitted/null required collections (`Counters == nil` or `Elements == nil`), OR structurally invalid element/resource records (e.g. missing/unknown element `type`, missing/unknown resource `kind`, invalid resource `name`, invalid `file` `sha256`/`size < 0`) with `storage_error`. An incomplete or structurally invalid manifest MUST NEVER be served or authorize GC.
- **`AB-STO-010` [decided] — Blob Read Integrity & Concurrent Reader Isolation:** `ReadBlob(ctx, sha256)` opens `blobs/<sha256>` through `AB-STO-007` under shared lock and returns the opened file handle alongside the exact locked `Revision`; because blobs are immutable and unlinked only after a superseding `board.json` durable commit, an open reader FD continues reading original bytes cleanly across concurrent updates. `Diagnose` MUST verify presence, regularity, size, and full SHA-256 digest match of every `kind == "file"` resource, reporting `missing_blob` or `corrupt_blob`.
- **`AB-STO-011` [decided] — Store Lifecycle & Project Identity Check:** `InitWithContext(ctx, dir, project)` MUST validate `project` (`invalid_request`), refuse if `board.json` exists (`already_exists`), create `0700` dir + `blobs/` + initial `board.json` (`Revision: 0`, `Counters: {}`, `Elements: []`), and dir-sync `blobs/`, store root, and store root's parent directory. `OpenWithContext(ctx, dir)` refuses missing dir/manifest (`not_found`), runs safe post-crash orphan sweep (enforcing pre-GC `blobs/` + root dir `Sync()` barrier and full-digest completeness gate, tolerating readable degraded state), and validates manifest. `OpenOrCreateWithContext(ctx, dir, project)` and project-bound opens (such as remote server project stores) MUST verify `existing.Project == expectedProject` when `expectedProject != ""` (`invalid_request` / `storage_error` on mismatch before serving or mutating). `Close()` MUST close `os.Root` without leaking FDs.
- **`AB-STO-012` [decided] — `.agentic-board.json` & Local Store Auto-Discovery:** `Discover(cwd)` MUST walk upward from `filepath.Abs(cwd)` to filesystem root checking at each directory: (1) non-symlink regular file `.agentic-board.json` (verified via `Lstat` + `O_NOFOLLOW`/`O_NONBLOCK` + `SameFile`, capped at `64 KiB`; parses `{"store":"...","project":"..."}` with `DisallowUnknownFields` and single JSON object check; requires non-empty `store`; validates non-empty `project` via `ValidProjectID`; resolves relative filesystem `store` paths relative to config directory while preserving `http://`, `https://`, `unix://` verbatim as `Kind="remote"`; malformed/symlinked config fails with `invalid_request`), then (2) non-symlink `.agentic-board/board.json` (`Kind="store"`, capped at `MaxJSONBytes`).
- **`AB-STO-013` [decided] — Linked Git Worktree Discovery:** If the upward walk from `cwd` finds neither `.agentic-board.json` nor `.agentic-board/board.json`, `Discover` MUST walk upward for a non-symlink regular file `.git` containing `gitdir: <path>`, resolve `commondir` (falling back to parent of `worktrees/<name>` when `commondir` is absent), and run the exact upward board search starting from the parent directory of the Git common directory (`filepath.Dir(common)`), recording `WorktreeRoot`. This covers both single-repo worktrees and product-root boards above sibling repositories (`backend/`, `frontend/`).
- **`AB-STO-014` [decided] — Zero FD / Temp Leak Invariant:** All opened `os.Root`, `*os.File`, and temp files MUST be closed/removed on every error path.

## 3. State Machine, Commit Protocol & On-Disk Layout

### Crash & Recovery Transition Table

| State / Crash Point | `board.json` Visibility & Durability | `blobs/` State | Next `Open` / Read / Write Outcome |
| --- | --- | --- | --- |
| `pre-rename` (before blob `Rename` or after blob `Rename` / `blobs` dir `Sync`, before `board.json` `Rename`) | Rev `N` visible & durable | `.tmp-*` or newly published unreferenced blobs + ALL Rev `N` blobs intact | Readers see Rev `N` cleanly; next `Open`/write verifies Rev `N` full-digest completeness and sweeps orphan `.tmp-*` and unreferenced blobs (if a subsequent writer reuses an orphan blob, it MUST re-verify digest and `Sync` `blobs/` before manifest rename) |
| `renamed-but-unsynced` (after `board.json` `Rename`, before root dir `Sync` confirms) | Rev `N+1` visible; durability unconfirmed (power loss may revert to Rev `N` or keep Rev `N+1`) | BOTH Rev `N` AND Rev `N+1` blobs MUST remain intact (NO retirement permitted before root dir `Sync` succeeds!) | On `root.Sync()` error: return `storage_error` (`commit_uncertain: true`, `revision: N+1`), skip GC. On fresh `Open`: MUST execute `blobs/` + root dir `Sync()` durability barrier FIRST (preserving both generations if sync fails), then verify full-digest completeness before sweeping the unreferenced generation |
| `durably-committed` (after `board.json` `Rename` AND root dir `Sync`) | Rev `N+1` visible & durable | All Rev `N+1` blobs already dir-synced; older unreferenced blobs still present | Full-digest completeness gate validates every Rev `N+1` blob (key, no-symlink regular, size, SHA-256) before transitioning to `cleanup` |
| `cleanup` (during/after unreferenced blob unlink & dir `Sync`) | Rev `N+1` visible & durable | Unreferenced older blobs & stray temps being retired | Readers see Rev `N+1` cleanly; any remaining orphans swept on next `Open`/write |
| External deletion or byte corruption of referenced blob | Rev `N` references missing/corrupt `sha256` | Missing or altered file | `Open` enters readable degraded state (skipping GC); `Diagnose` reports `missing_blob` / `corrupt_blob` (`Healthy: false`); completeness gate fails closed and preserves all candidate blobs |
| Symlink/FIFO dropped at `board.json`, `board.lock`, `blobs/`, or `blobs/<sha256>` | Unsafe path present | Unsafe path present | `Lstat` + `O_NOFOLLOW|O_NONBLOCK` + `f.Stat` + `os.SameFile` refuses immediately (`storage_error` / `invalid_resource`); outside target untouched |

### On-Disk Layout

```text
.agentic-board/           (0700)
  board.json              (0600, atomic rename + root dir sync)
  board.lock              (0600, advisory flock/fcntl)
  blobs/                  (0700)
    <64-hex-sha256>       (0600, immutable, atomic rename + blobs dir sync)
```

## 4. Closed Contract & Deterministic Refusal Codes

- `Init` existing board -> `already_exists` (`409` / exit `4`); invalid project -> `invalid_request` (`400` / exit `2`).
- `Open` missing dir or `board.json` -> `not_found` (`404` / exit `4`).
- Corrupt/oversized/wrong-schema `board.json` or symlinked `board.json`/`board.lock` -> `storage_error` (`500` / exit `1`).
- Invalid blob key, symlinked `blobs/` or `blobs/<sha256>`, or non-regular blob file -> `invalid_resource` (`400` / exit `2`).
- Missing referenced blob on `ReadResource` -> `not_found` (`404` / exit `4`); corrupt digest on `ReadResource` / reuse -> `storage_error` (`500` / exit `1`).
- CAS mismatch -> `revision_conflict` (`412` / exit `4`) with `details: {"expected": uint64, "actual": uint64}`.
- Lock wait timeout (no caller deadline) -> `unavailable` (`503` / exit `1`); caller deadline/cancel -> `ctx.Err()`.
- Malformed `.agentic-board.json` or invalid config `project`/`store` -> `invalid_request` (`400` / exit `2`).

## 5. Honest Threat Model & Security Invariants

- **Trusted Local UID Boundary:** Local mode protects against concurrent multi-worktree race corruption, crash tearing, double-claiming, accidental symlink traversal, and malformed configs; it does NOT defend against a malicious same-UID process intentionally modifying `board.json` directly.
- **Symlink & Traversal Containment:** `os.Root` + `O_NOFOLLOW` + `f.Stat().Mode().IsRegular()` + `^[0-9a-f]{64}$` blob naming eliminate path-traversal and TOCTOU symlink redirection outside `.agentic-board/`.
- **Least-Privilege Local Permissions:** Store root (`0700`), `blobs/` (`0700`), `board.json` (`0600`), `board.lock` (`0600`), and blob files (`0600`) prevent local other-user read/write exposure.

## 6. Conformance Matrix & Verification Gates

| Vector ID | Governing Rules | Positive & Negative Verification | Execution Target |
| --- | --- | --- | --- |
| `CONF-002-V1` | `AB-STO-001..004` | Init/Open/OpenOrCreate, `0700`/`0600` perms, ordered atomic commit, crash-before-rename & crash-after-rename recovery, fail-closed completeness gate | `internal/localfs` |
| `CONF-002-V2` | `AB-STO-005..006` | Multi-goroutine & subprocess OS `flock` contention, CAS races, `ctx` cancel/deadline & bounded timeout | `internal/localfs`, `internal/conformance` |
| `CONF-002-V3` | `AB-STO-007..010` | Symlink attacks on `board.json`, `board.lock`, `blobs/`, `blobs/<sha256>`; case-distinct names (`docs/file` vs `docs/FILE`); corrupt manifest & corrupt blob detection; concurrent open reader isolation | `internal/localfs` |
| `CONF-002-V4` | `AB-STO-012..014` | `.agentic-board.json` (local relative + `http`/`https`/`unix`), `.agentic-board/`, linked Git worktrees across multi-repo workspaces, malformed config -> `invalid_request` | `internal/localfs` |

**Verification Gates (`CONF-002`):** `go vet ./...`, `go test -race -count=1 ./internal/localfs ./internal/conformance`, bounded native fuzzer `FuzzDiscoverConfig`, and targeted native Go mutation gate (`mutgate`, 100% kill-rate on CAS check, completeness gate, `O_NOFOLLOW`/regular-file check, manifest schema check, and config validation guards).

**Approximation Ledger:** Crash-point tests simulate process termination deterministically at filesystem boundaries (orphan `.tmp-*`, pre-rename unreferenced blobs, post-rename un-GC'd blobs, missing/corrupt blobs) rather than hardware power-cut kernel emulation; directory `fsync` is invoked unconditionally on supported POSIX filesystems and treated as best-effort only where the OS returns `EINVAL` on non-syncable pseudo-filesystems.

---

### SPEC-004: Remote Wire Protocol & Server

- **Key:** `SPEC-004` · **Type:** `spec` · **State:** `accepted` · **Support:** `supported` · **Depth:** `1` · **Revision:** `r6` (`rev_da73gfwmrhenejmakwnkcnn2fu`)
- **Grounded On:** `AXIOM-001`
- **Supports:** `CONF-003`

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

---

### SPEC-005: CLI, Agent-Facing API & Haligward Skill Contract

- **Key:** `SPEC-005` · **Type:** `spec` · **State:** `accepted` · **Support:** `supported` · **Depth:** `1` · **Revision:** `r10` (`rev_tm752kd2utxluw2r33shixowaa`)
- **Grounded On:** `AXIOM-001`
- **Supports:** `CONF-004`

# SPEC-005: CLI, Agent-Facing API & Haligward Skill Contract

## 1. Abstract, Scope & Non-Goals

This specification defines the `agentic-board` CLI command surface, the 3-layer Agent-Facing API (`q`, `m`, `grep`, `schema()`, `guide()` backed by `github.com/relux-works/agentic-query/go/agentquery` (`go/v0.1.0`) over `DataProvider`), configuration precedence, strict flag parsing and flag-presence rules, exit-code contract, JSON and terminal-safe text formatting, atomic CLI file I/O, Haligward schema-9 skill manifest (`agent-skill.json`), root `SKILL.md` + `references/` documentation, canonical `Makefile` entrypoints, and complete brand/packaging hygiene.

**Scope:** `cmd/agentic-board`, `internal/cli`, `internal/agentapi`, `agent-skill.json`, `SKILL.md`, `README.md`, `references/cli.md`, `references/workflow.md`, and `Makefile`.

**Explicit Non-Goals (Out of Scope):**
- Hosting agent sessions, spawning worker processes, storing model policies, or scheduling tasks (external agent runtimes and supervised session hosts are strictly out of scope and referenced only as external callers).
- Legacy pre-reboot binary names, legacy environment variables, legacy config/store paths, or compatibility symlinks (zero legacy tails permitted).
- Importing `agentquery/cobraext` or any third-party CLI framework (CLI parsing remains pure Go stdlib).
- Domain engine internals (`SPEC-001`), localfs storage internals (`SPEC-003`), and HTTP/Unix wire internals (`SPEC-004`).

## 2. Terminology & Numbered Rule Inventory

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHOULD", and "MAY" in this document are to be interpreted as described in BCP 14 (RFC 2119, RFC 8174). Every rule is tagged `decided` or `open`; implementations MUST fail closed on any `open` rule.

- **`AB-CLI-001` [decided] — Complete Command Surface:** `agentic-board` MUST implement exactly the following commands (aliases in parentheses): `init`, `info`, `add`, `show` (`get`), `list` (`ls`), `update`, `status`, `claim`, `release`, `link`, `unlink`, `note`, `check`, `rm`, `resource add`, `resource link`, `resource list`, `resource get`, `resource rm`, `frontier`, `plan`, `diagnose`, `export`, `import`, `q`, `m`, `grep`, `version`. Global flags (`--store`, `--project`, `--token`, `--if-match`, `--json`, `-h`/`--help`, `--version`/`-version`) MAY appear before or after the command; `--version` (and `-version`) is a top-level client alias for `version` (supporting `--json` and rejecting any combined subcommand or positional arguments pre-open with exit `2`).
- **`AB-CLI-002` [decided] — Configuration Precedence & Local Project Identity Verification:**
  - Store: `--store` flag > `AGENTIC_BOARD_STORE` env > `localfs.Discover(cwd)` (searching `.agentic-board.json`, `.agentic-board/`, and linked Git worktree common repo).
  - Project: `--project` flag > `AGENTIC_BOARD_PROJECT` env > discovered `Project` (or `projectFromDir(cwd)` on `init` when omitted). When an explicit project is selected (via `--project`, `AGENTIC_BOARD_PROJECT`, or `.agentic-board.json`) against a local store, the CLI MUST verify `info.Project == selectedProject` before executing mutations and fail closed with exit `2` (`invalid_request`) on mismatch.
  - Token: `--token` flag > `AGENTIC_BOARD_TOKEN` env.
  - Note author (for `note`, `status --note`, and `m` `note`/`status`/`claim`/`release`): explicit inline `author="..."` > `--author` flag > `AGENTIC_BOARD_AUTHOR` env > `by` (on `claim`/`release`) > `USER` env (preventing OS `$USER` leaks across batches).
- **`AB-CLI-003` [decided] — Pre-Open Flag Parsing & Presence Semantics:**
  - All command-specific flag presence, choice, and mutual-exclusivity checks MUST execute BEFORE board discovery or opening any provider so malformed invocations ALWAYS exit `2` with zero provider calls.
  - Long flags MUST start with exact `"--"` (never `"---"` or more dashes); single-dash flags are strictly `-h` (global help), `-version` (client version alias for `--version`), `-o` (`resource get`), `-i` (`grep --ignore-case`), and `-C` (`grep --context`). `--` terminates flag parsing so subsequent tokens are literal positional arguments. Unknown flags or missing flag values MUST fail with exit `2`.
  - The parser MUST distinguish omitted vs explicitly provided empty values (`valuePtr(name) != nil`):
    - Explicit empty `--store=""`, `init --dir=""`, `init --project=""`, `claim --note=""`, `release --note=""`, `status --note=""`, `resource get -o=""`, `add --priority=""`, `list --type=""`, `list --status=""`, `frontier --type=""`, `q --format=""`, `m --format=""`, `grep --format=""`, `grep --file=""`, `m --author=""` MUST fail with exit `2` (`invalid_request`).
    - Explicit `--token=""` overrides `AGENTIC_BOARD_TOKEN` to empty (allowing unauthenticated local/Unix override).
    - `update` MUST accept explicit `--field=` to clear optional text fields (`desc`, `ac`, `parent`, `repo`, `assignee`, `branch`, `commit`), reject `--title=`, `--status=`, `--priority=` with exit `2`, and reject bare `update <ID>` with zero update flags with exit `2`.
    - `status` MUST accept `--commit`, `--note`, and `--author`, applying status + optional commit + optional note atomically in one `Update` call.
    - Mutually exclusive flags MUST fail with exit `2` pre-open: `list --blocked --unblocked`, `plan --phase N --critical-path`, `info --revision --json`, `--version`/`-version` combined with any subcommand or positional argument, `resource add` specifying more than one source among `<file-path>`, `--content`, `--stdin`, and `q`/`m`/`grep` combining `--json` with `--format compact` or `--format llm`.
- **`AB-CLI-004` [decided] — Strict `--if-match` Grammar:** `--if-match` MUST accept only `<uint64>`, `rev-<uint64>`, or `"rev-<uint64>"`. Quoted bare integers (`"7"`), negative numbers, non-digits, empty string, or uint64 overflow MUST fail with exit `2` (`invalid_request`).
- **`AB-CLI-005` [decided] — Deterministic Exit Codes & Batch Precedence:**
  - `0`: command succeeded (`--help` and no-args help also exit `0`).
  - `1`: `storage_error`, `transport_error`, `unavailable`, `payload_too_large`, `unusable_plan`, `unhealthy_board`, or untyped internal error.
  - `2`: usage error, bad config, `invalid_request`, `invalid_parent`, `invalid_resource`, DSL parse/validation error, read/write boundary misuse, or unconfirmed destructive mutation.
  - `3`: `unauthorized`, `forbidden`.
  - `4`: `not_found`, `already_exists`, `already_claimed`, `blocked`, `dependency_cycle`, `dependency_conflict`, `revision_conflict`.
  - When a batched `q` or `m` command observes multiple distinct statement errors, the process exit code MUST follow the deterministic precedence `1 > 3 > 4 > 2`.
- **`AB-CLI-006` [decided] — Structured JSON & Sanitized Text/Compact Output:**
  - All CLI JSON output (stdout and stderr) MUST be encoded with HTML escaping disabled (`json.Encoder.SetEscapeHTML(false)`).
  - For standard ergonomic subcommands with `--json`, stdout receives a single JSON object and errors write a single `model.Error` JSON object to stderr.
  - For `q`, `m`, and `grep` in `json` mode (`--format json` or global `--json`), stdout receives a single valid JSON value: a single JSON object or array for a single-statement `q` (e.g. object for `get`/`summary`/`schema`/`guide`/`plan`/`diagnose`/`count`/`resources`; array for `list`/`frontier`/`distinct`), a full `MutationResult` object for a single-statement `m`, a 1:1 source-ordered JSON array for multi-statement `;` batches in `q` or `m` (including per-statement error/skipped elements), and a JSON array `[]SearchResult` for `grep`. In `compact`/`llm` mode (default for `m`), `m` MUST emit crisp minimal per-step receipts (`ok`, `op`, `id`, `status`, `revision`, plus `title` on `create`, `assignee` on `claim`, `name` on `remove_resource`, or typed `errors`/`details` on failure/skip) without echoing full element descriptions, checklists, resources, or accumulated notes. Pre-execution CLI errors (parse/flag/boundary/confirmation refusals) emit a `model.Error` JSON object on stderr when JSON output is active (`--json` or `--format json`) or a sanitized text error line on stderr otherwise.
  - In text and `compact`/`llm` modes, every rendered stdout and stderr string MUST neutralize raw terminal control characters (`\x00-\x08`, `\x0b-\x1f` including ANSI `ESC` `\x1b`, `\x7f`, and C1 `U+0080..U+009F`; standard table `cell()` also neutralizes `\r`/`\n`/`\t`, while compact multi-line output preserves `\n` and `\t`) so untrusted element titles, descriptions, notes, or resource content cannot inject terminal escape sequences.
  - `info --revision` emits only the bare decimal board revision followed by a single newline (`"<uint64>\n"`) to stdout for `--if-match $(agentic-board info --revision)` CAS scripting (and MUST reject `--revision --json` pre-open with exit `2`).
  - `export -` ALWAYS emits raw snapshot JSON to stdout; `resource get <ID> <name>` to stdout (or `-o -`) ALWAYS emits exact unmodified raw payload bytes (even when `--json` is passed).
  - Unusable `plan` and unhealthy `diagnose` MUST write the full structured/text report (without discarding phase/problem/cycle details on unusable plans) to stdout BEFORE writing the exact `unusable_plan` / `unhealthy_board` error to stderr and exiting `1`.
  - `show` on an `epic` or `story` MUST include child elements rollup (`children` in JSON, `CHILDREN X/Y done` table in text) when children exist, propagating `List` errors (never silently swallowing them) and re-reading once if `Get` and `List` observe different revisions so rollups remain revision-consistent.
- **`AB-CLI-007` [decided] — Safe Atomic File Output & Bounded Import:**
  - `export <FILE>` and `resource get <ID> <name> -o <FILE>` MUST write atomically via same-directory temp file `.agentic-board-*` (mode `0600`) -> `f.Sync()` -> `f.Close()` -> `os.Rename` -> parent dir `Sync()` so partial files never appear on failure.
  - `import <FILE|->` MUST cap JSON input at `MaxSnapshotBytes` (`32 MiB`) via `io.LimitReader`, rejecting oversized inputs with `payload_too_large` (exit `1`), and reject `null`, non-object, duplicate keys, or trailing tokens with `invalid_request` (exit `2`).
- **`AB-CLI-008` [decided] — Zero Legacy Branding & Dependency Discipline:**
  - Module path MUST be `github.com/relux-works/agentic-board` under `tools/agentic-board/` (`go 1.25.5`).
  - The ONLY permitted external module dependency in `tools/agentic-board/go.mod` is the first-party public module `github.com/relux-works/agentic-query/go v0.1.0` (`go/v0.1.0`), importing strictly the pure-stdlib package `github.com/relux-works/agentic-query/go/agentquery` (MUST NOT import `agentquery/cobraext`, `github.com/spf13/cobra`, or any third-party runtime package; `go list -deps ./cmd/agentic-board ./cmd/agentic-board-server` MUST contain zero third-party runtime packages).
  - Binaries MUST be `agentic-board` and `agentic-board-server`; store `.agentic-board/`; config `.agentic-board.json`; env vars `AGENTIC_BOARD_{STORE,PROJECT,TOKEN,AUTHOR,DATA_DIR,LISTEN,UNIX_SOCKET}`.
  - Tracked repository files MUST contain zero legacy pre-reboot brand references, zero personal handles, zero local hostnames, and zero local home paths.
- **`AB-CLI-009` [decided] — Haligward Schema-9 Skill Manifest (`agent-skill.json`):**
  - Haligward `haligward-wire` supports `schema_version` `1..=9`, where `9` is the latest schema band (preserving 100% of v8 `build_roots`/`go-v1`/file/capability semantics and adding optional `dependencies.skills.*.directory`).
  - `agent-skill.json` MUST declare `schema_version: 9`, `name: "agentic-board"`, `version: "0.2.0"`, `runtime_roots: []`, `build_roots: ["tools/agentic-board"]`.
  - `files.include`: `["SKILL.md", "agent-skill.json", "references/**", "tools/agentic-board/**"]`.
  - `files.exclude`: `["**/*_test.go", "tools/agentic-board/cmd/mutgate/**"]`.
  - `capabilities`: `network: ["127.0.0.1", "localhost"]`, `filesystem: "repo"`, `exec: ["git"]`, `env_read`: `["AGENTIC_BOARD_STORE", "AGENTIC_BOARD_PROJECT", "AGENTIC_BOARD_TOKEN", "AGENTIC_BOARD_AUTHOR", "AGENTIC_BOARD_DATA_DIR", "AGENTIC_BOARD_LISTEN", "AGENTIC_BOARD_UNIX_SOCKET", "USER"]`.
  - `commands`: `agentic-board` (`build`, `go-v1`, `tools/agentic-board/cmd/agentic-board`) and `agentic-board-server` (`build`, `go-v1`, `tools/agentic-board/cmd/agentic-board-server`). `dependencies`: `{}`.
  - MUST pass `haligward skill check .` with `ok: true`, `issues: []`, `quick_validate: 0`, and declared `"skill": "agentic-board"`.
- **`AB-CLI-010` [decided] — Skill Docs & Lead-Per-Project Worktree Contract:** Root `SKILL.md` (`name: agentic-board`), `references/cli.md`, `references/workflow.md`, and `README.md` MUST document the 3-layer Agent-Facing API (`q`, `m`, `grep`, `schema()`, `guide()`), Lead-per-project DAG ownership, single-repo & multi-repo product roots, isolated Git worktrees, atomic `claim`/`release`/`status --note`, recommending `git commit -S` when signing is configured (else clean `git commit`), adding `.agentic-board/` to `.gitignore`/`.git/info/exclude`, exporting `AGENTIC_BOARD_AUTHOR`, worker `review --commit <sha>` vs solo Lead `done --commit <sha>`, and explicit non-ownership of external agent runtimes/session hosts.
- **`AB-CLI-011` [decided] — Canonical `Makefile` Entrypoints:** `Makefile` MUST expose `build` (compiles `bin/agentic-board` and `bin/agentic-board-server` with `-mod=readonly` and `-ldflags "-X main.commit=$(VERSION)"` stamping real release/commit version), `vet`, `test`, `fuzz`, `mutate`, `skill-check`, and `spec-sync`.
- **`AB-CLI-012` [decided] — Layer-1 Query DSL (`q '<query>'`, `schema()`, `guide()`):**
  - `agentic-board q '<query>' [--format compact|llm|json]` MUST execute strictly over `model.DataProvider` (zero direct filesystem access), producing byte-identical results across `LocalProvider`, `RemoteProvider (HTTP)`, and `RemoteProvider (Unix)` for equivalent board state.
  - Default format is `compact` (`agentquery.LLMReadable`), or `json` (`agentquery.HumanReadable`) when global `--json` is set.
  - Strict whole-batch read-only boundary: MUST parse the entire AST via `schema.Parse` and inspect EVERY statement BEFORE executing statement 1; if ANY statement targets a registered mutation, contains duplicate named argument keys, or fails AST/field validation, refuse pre-execution with exit `2` (`invalid_request`) and zero provider calls.
  - MUST register all 19 element fields (`id`, `type`, `title`, `status`, `priority`, `parent_id`, `repo`, `assignee`, `branch`, `commit_sha`, `labels`, `blocked_by`, `description`, `acceptance_criteria`, `checklist`, `notes`, `resources`, `created_at`, `updated_at`), 4 field presets (`minimal`, `default`, `overview`, `full` with default `default`), 6 `FilterableField`s (`type`, `status`, `priority`, `parent_id`, `repo`, `assignee`, auto-enabling `distinct(<field>)`), 10 `SortableField`s (`id`, `type`, `title`, `status`, `priority` ranked `critical < high < medium < low`, `parent_id`, `repo`, `assignee`, `created_at`, `updated_at`), and read operations with full `OperationWithMetadata`: `get`, `list`, `count`, `distinct`, `summary`, `frontier`, `plan`, `diagnose`, `resources`, built-in `schema()`, and progressive `guide([topic=NAME])` registered via `agentquery.GuideTopic`/`GuideWorkflow` (`orientation`, `worktree-workflow`, `mutations-and-cas`, `search-and-resources`).
  - Domain-equivalent filtering in `list` and `count`: MUST reject unknown named args with `VALIDATION_ERROR`, validate enum filters (`type`, `status`, `priority`), apply exact case-sensitive matching for `repo` and `assignee` (matching `SPEC-001` `AB-DOM-015`), case-insensitive canonical matching for `parent_id`, plus `label`, `blocked=true|false`, `search`, `sort_<field>=asc|desc`, `skip`, `take`.
  - Typed error preservation: per-statement execution MUST capture the typed `*model.Error` or `*agentquery.Error` before framework stringification, emitting `{"error": {"code": ..., "message": ..., "details": ...}}` (never message-substring guessing) and mapping the command exit code deterministically (`1 > 3 > 4 > 2`; e.g. `guide(topic="missing")` -> `NOT_FOUND` -> exit `4`).
  - Pure metadata queries consisting exclusively of `schema` and/or `guide` statements MAY execute without an initialized board when `--store` is omitted and MUST produce identical output when attached to any `DataProvider`.
- **`AB-CLI-013` [decided] — Layer-3 Mutation DSL (`m '<mutation>'`, `;` Batching & CAS):**
  - `agentic-board m '<mutation>' [--format compact|llm|json] [--dry-run] [--confirm] [--author NAME]` MUST execute strictly over `model.DataProvider`, producing identical outcomes across `LocalProvider`, `RemoteProvider (HTTP)`, and `RemoteProvider (Unix)`.
  - Strict whole-batch write-only & pre-execution validation boundary: MUST parse the full AST via `schema.Parse` and inspect EVERY statement BEFORE executing statement 1:
    - If ANY statement targets a read-only operation, refuse pre-execution with exit `2` (`invalid_request`) and zero mutations.
    - Reject duplicate named keys within any statement pre-execution with exit `2` (`invalid_request`).
    - Reserve `dry_run` exclusively for the CLI `--dry-run` flag: if ANY statement contains an inline `dry_run=...` argument in the DSL string, refuse pre-execution with exit `2` (`invalid_request`) and zero mutations.
    - Destructive safety: inspect ALL parsed AST statements (never raw `;` splitting); if ANY statement targets a destructive mutation (`delete`, `remove_resource`) and neither `--confirm` nor `--dry-run` is set, refuse pre-execution with exit `2` (`invalid_request`, confirmation-specific message) and zero mutations.
  - MUST register 11 mutations with `MutationWithMetadata` (`Required`, `Enum`, `Destructive`, `Idempotent`, `Examples`): `create` (0 positional args, accepting optional `checks=[...]` JSON string array matching `add --check`), and 10 ID-scoped mutations taking positional `id` only (`update`, `status`, `claim`, `release`, `link`, `unlink`, `note`, `check`, `delete` [`Destructive: true`], `remove_resource` [`Destructive: true`]; `note`, `status`, `claim`, and `release` accept optional `author="..."` and honor `--author` / `AGENTIC_BOARD_AUTHOR` consistently across batches). Enum parameters (`type`, `status`, `priority`, `op`) MUST be validated before handler execution (including if supplied positionally) and populate `code: "INVALID_VALUE"`, `allowed_values`, and `hint`; unknown named args (`UNKNOWN_ARGUMENT`), unexpected positional args (`UNEXPECTED_ARGUMENT`), and missing required args (`REQUIRED`) fail with exit `2`.
  - Dry-run: when `--dry-run` is set, inject exactly one authoritative `dry_run=true` per parsed AST statement (preserving quoted `;` literals); handlers validate inputs/targets and verify `--if-match` against current `Info().Revision` without invoking any mutating `DataProvider` method.
  - Fail-stop batched execution & CAS chaining: execute statements sequentially and STOP immediately after the first failed statement:
    - When `--if-match N` is supplied, statement 1 passes `expected = N`; after each non-dry-run succeeding mutation yielding revision `R'`, advance `expected = R'` for the next statement so an uncontended batch succeeds monotonically while any concurrent external write interleaving between statements fails closed with `revision_conflict`.
    - On the first failed statement, do NOT retry, do NOT advance `expected`, retain the already-committed prefix results, and emit each unexecuted suffix statement as `{"ok": false, "errors": [{"code": "SKIPPED", "message": "skipped after earlier failure"}]}` so output remains 1:1 index-aligned with input statements.
    - Typed domain error preservation: capture the exact `*model.Error` (code, message, details including `expected`/`actual`, `committed`, `commit_uncertain`, `current_assignee`, `cycles`) before `agentquery` stringification, populate `MutationError` (`code`, `message`, `field`, `allowed_values`, `hint`) plus error `details` on the statement result, and exit with the exact mapped code (`1 > 3 > 4 > 2`).
- **`AB-CLI-014` [decided] — Layer-2 Scoped Full-Text Search (`grep '<pattern>'`):**
  - `agentic-board grep '<pattern>' [--file GLOB] [-i|--ignore-case] [-C|--context N] [--format compact|llm|json]` MUST implement `agentquery.SearchProvider` strictly over `model.DataProvider` (zero direct filesystem reads) for identical results across `LocalProvider`, `RemoteProvider (HTTP)`, and `RemoteProvider (Unix)`.
  - Pre-open validation MUST reject empty pattern, pattern > `1024` bytes, invalid RE2 regex, invalid `--file` glob, negative `-C`/`--context`, explicit empty `--file=""` / `--format=""`, or `--json` combined with `--format compact|llm` with exit `2` and zero provider calls.
  - Searches a deterministic virtual document set ordered by element ID then resource name: `elements/<ID>.md` (element metadata + description + acceptance criteria + checklist), `elements/<ID>/notes.md` (notes, when present), `elements/<ID>/resources.md` (resource metadata, when present), and `elements/<ID>/resources/<name>` for eligible `file` resources.
  - Resource read bounds & concurrent-replacement safety:
    - MUST NOT call `ReadResource` when `--file` glob excludes both the virtual path `elements/<ID>/resources/<name>` and its basename.
    - Enforce `MaxGrepFileBytes = 256 KiB` per file resource and `MaxGrepTotalBlobBytes = 4 MiB` aggregate read bytes per `grep` invocation.
    - Before calling `ReadResource`, skip metadata entries with `Kind != file`, `Size < 0`, `Size > MaxGrepFileBytes`, or `Size > remaining` (and stop fetching further file blobs once `remaining <= 0`).
    - On `ReadResource`: ALWAYS close any returned `io.ReadCloser`; if `ErrNotFound` is returned due to concurrent deletion, skip cleanly; verify `readRev == listRev` (snapshot consistency against the `List` revision), `res.Kind == file`, `res.SHA256 == listed.SHA256`, `res.Size >= 0`, `res.Size <= MaxGrepFileBytes`, and `res.Size <= remaining` (deterministically skipping any mismatch or over-budget file BEFORE reading); cap actual stream consumption strictly to `io.LimitReader(rc, min(MaxGrepFileBytes, remaining))` so cumulative bytes read across all readers NEVER exceed `4 MiB`; charge all actually read bytes (including skipped binary/non-UTF-8 payloads) against `remaining` (stopping further blob fetches once `remaining <= 0`); discard and skip if `int64(len(data)) != res.Size`, if payload contains NUL (`0x00`), or if `!utf8.Valid(data)`.

## 3. CLI Command Lifecycle & Output Contract

```text
os.Args[1:]
  -> parse(): single-pass flag/positional split honoring `--` & exact `--`/`-h`/`-o`/`-i`/`-C`
  -> help short-circuit (exit 0) | --if-match validation (exit 2) | arity & command flag/DSL/regex/glob pre-open validation (exit 2, ZERO discovery/provider calls)
  -> local/metadata short-circuits: `version` (without --remote), `init`, pure offline `q 'schema()/guide()'` (when --store omitted)
  -> target(): --store > AGENTIC_BOARD_STORE > Discover(cwd); --project > AGENTIC_BOARD_PROJECT > discovered
  -> open(): LocalProvider (localfs.Open) or RemoteProvider (remote.NewClient); for local store with explicit project selection, verify info.Project == project BEFORE executing any mutation (exit 2 on mismatch)
  -> execute(): invoke DataProvider (direct subcommand or internal/agentapi over DataProvider) -> format HTML-unescaped JSON or sanitized text/compact
  -> closeProvider(): propagate Close error if command succeeded -> map to ExitCode (0|1|2|3|4)
```

## 4. Closed CLI, Config, Manifest & Exit-Code Contract

| Command | Positional Args | Command Flags |
| --- | --- | --- |
| `init` | *(0)* | `--dir PATH` (local only) |
| `info` | *(0)* | `--revision` (bare decimal revision + newline; mutually exclusive with `--json`) |
| `diagnose` | *(0)* | *(none)* |
| `add` | `<type> <title>` | `--parent`, `--desc`, `--ac`, `--priority`, `--repo`, `--label`, `--blocked-by`, `--check` (repeatable) |
| `show` (`get`), `rm` | `<ID>` | *(none)* |
| `list` (`ls`) | *(0)* | `--type`, `--status`, `--parent`, `--repo`, `--assignee`, `--label`, `--blocked`, `--unblocked`, `--search` |
| `update` | `<ID>` | `--title`, `--desc`, `--ac`, `--status`, `--priority`, `--parent`, `--repo`, `--assignee`, `--branch`, `--commit`, `--add-label`, `--rm-label` |
| `status` | `<ID> <status>` | `--commit`, `--note`, `--author` |
| `claim` | `<ID>` | `--by` (required), `--branch`, `--note` |
| `release` | `<ID>` | `--by`, `--status open\|blocked`, `--note` |
| `link`, `unlink` | `<ID>` | `--blocked-by` (required) |
| `note` | `<ID> <text>` | `--author` |
| `check` | `<ID> <add\|done\|undo\|rm> <val>` | *(none)* |
| `resource add` | `<ID> [file]` | `--name`, `--content`, `--stdin`, `--desc` |
| `resource link` | `<ID> <uri-or-path>` | `--name`, `--desc` |
| `resource list` | `<ID>` | *(none)* |
| `resource get` | `<ID> <name>` | `-o OUT_FILE` |
| `resource rm` | `<ID> <name>` | *(none)* |
| `frontier` | *(0)* | `--all`, `--type`, `--repo` |
| `plan` | `[SCOPE_ID]` | `--active`, `--phase N`, `--critical-path` |
| `export`, `import` | `<file\|->` | *(none)* |
| `q` | `<query>` | `--format compact\|llm\|json` |
| `m` | `<mutation>` | `--format compact\|llm\|json`, `--dry-run`, `--confirm`, `--author` |
| `grep` | `<pattern>` | `--file GLOB`, `-i`/`--ignore-case`, `-C`/`--context N`, `--format compact\|llm\|json` |
| `version` | *(0)* | `--remote` (top-level `--version` / `-version` aliases local client `version` and supports `--json`) |

## 5. Honest Threat Model & Security Invariants

- **Terminal Injection Defense:** Text rendering (`cell()`) and compact `q`/`m`/`grep` stdout/stderr neutralize raw ANSI `ESC` and C0/C1 control sequences before writing to stdout/stderr while keeping raw `resource get` stdout untouched.
- **No Shell Eval, Strict Read/Write & Dry-Run Isolation:** `q` and `m` parse DSL strings purely in-process via `agentquery`'s recursive-descent parser (never shell eval); `q` refuses mutations anywhere in a batch before execution; `m` refuses read operations, inline `dry_run`, duplicate named keys, and unconfirmed destructive mutations anywhere in a batch before execution.
- **Resource Exhaustion Bounds:** `grep` caps pattern length (`1024` bytes), per-file blob size (`256 KiB`), and aggregate blob read bytes (`4 MiB`) via bounded `io.LimitReader` rechecked against actual returned payloads (charging skipped binary bytes too), closing every reader cleanly. `import` caps input at `32 MiB`.
- **Secret Hygiene:** `--token` / `AGENTIC_BOARD_TOKEN` values MUST NEVER be echoed to stdout, stderr, `info`, `q`/`m`/`grep` output, or `board.json`.
- **Supply-Chain Discipline:** Only the first-party `github.com/relux-works/agentic-query/go/agentquery` package (module `github.com/relux-works/agentic-query/go v0.1.0`, pure Go stdlib imports) is permitted in `go.mod` with pinned `go.sum` and `-mod=readonly` builds; zero third-party runtime packages (`cobra` etc.) are imported or compiled into shipped binaries, and test/mutation harnesses are excluded from packaged skill archives.

## 6. Conformance Matrix & Verification Gates

| Vector ID | Governing Rules | Positive & Negative Verification | Execution Target |
| --- | --- | --- | --- |
| `CONF-004-V1` | `AB-CLI-001..004` | Every command & alias, global/env/discovery precedence, `---flag` refusal, explicit empty flag-presence refusals, `status --author`, `update` bare refusal & `--field=` clear, `--phase`+`--critical-path` refusal, `--if-match` grammar | `internal/cli` |
| `CONF-004-V2` | `AB-CLI-005..007` | Exit codes `0\|1\|2\|3\|4` + batch precedence `1>3>4>2`, HTML-unescaped JSON shapes, `ESC`/C1 neutralization across text & compact `q`/`m`/`grep` stdout/stderr while raw `resource get` stays untouched, atomic `export`/`resource get -o`, bounded `import` >32 MiB refusal, `plan` unusable & `diagnose` unhealthy stdout+stderr+exit 1 | `internal/cli`, `internal/agentapi` |
| `CONF-004-V3` | `AB-CLI-008..011` | `haligward skill check .` (`0` issues, `schema_version: 9`, `"skill":"agentic-board"`), zero legacy pre-reboot brand references in tracked files, `go.mod` stdlib+`agentic-query/go v0.1.0`-only (0 third-party runtime imports in `go list -deps`), canonical `Makefile` build + Real-Seam smoke on arm64 binaries | `internal/conformance` + Real-Seam Smoke + Haligward |
| `CONF-004-V4` | `AB-CLI-012..014` | Identically seeded snapshots (deterministic timestamps) verified against expected values AND peer equivalence across `LocalProvider`, `RemoteProvider (HTTP)`, and `RemoteProvider (Unix)` for `q`, `m` (fail-stop + CAS chaining + dry-run + confirm), `grep` (exact/over-cap 256 KiB & 4 MiB, UTF-8/NUL, concurrent replacement), `schema()`, `guide()` | `internal/agentapi` + `internal/cli` + `internal/conformance` |

**Verification Gates (`CONF-004`):** `go vet ./...`, `go test -race -count=1 ./internal/agentapi ./internal/cli ./internal/conformance`, bounded native fuzzers `FuzzCLIParse` (`internal/cli`) and `FuzzAgentQueryDSL` (`internal/agentapi`), targeted native Go mutation gate (`mutgate`, 100% kill-rate), `haligward skill check .`, and Real-Seam staged-binary smoke.

**Approximation Ledger:** Exhaustive CLI flag/error matrices run fast in-process against deterministic fixtures, while full `DataProvider` differential parity (`q`/`m`/`grep`/`schema()`/`guide()` across localfs, loopback HTTP, and Unix socket), real OS locks, Git worktrees, and Haligward schema-9 validation are verified in `internal/conformance` and the Real-Seam smoke gate on the compiled arm64 release binaries.

---

## 7. Executable Conformance Suites

### CONF-001: Domain & DAG Engine Executable Conformance Suite

- **Key:** `CONF-001` · **Type:** `conformance` · **State:** `accepted` · **Support:** `supported` · **Depth:** `2` · **Revision:** `r7` (`rev_x4r25zrj46fsabvno4ujmg75rq`)
- **Grounded On:** `SPEC-001`

# CONF-001: Domain & DAG Engine Executable Conformance Suite

## 1. Governing Specification & Entrypoints

- **Governs:** `SPEC-001` (`AB-DOM-001` through `AB-DOM-020`)
- **Primary Test Paths:**
  - `tools/agentic-board/internal/domain/engine_test.go`
  - `tools/agentic-board/internal/model/validate_test.go`
  - `tools/agentic-board/internal/conformance/suite_test.go` (differential execution across `localfs`, `remote-http`, and `remote-unix`)
- **Runners:**
  - `go test -race -count=1 ./internal/model ./internal/domain ./internal/conformance`
  - Bounded native fuzzers (`-fuzztime=15s`): `FuzzValidateElementID`, `FuzzValidateResourceName`, `FuzzValidateLinkURI`, `FuzzValidateSnapshot`
  - Native Go mutation gate: `go run ./cmd/mutgate` (100% mutant kill-rate required; `0` survivors)

## 2. Positive & Negative / Anti-Vacuity Vector Matrix

| Vector | Rules | Positive Case (Anti-Vacuity Witness) | Negative / Exact Refusal Case |
| --- | --- | --- | --- |
| `V1-Hierarchy-IDs` | `AB-DOM-001..005` | Create `epic -> story -> task/bug`, case-insensitive `Get("task-001")`, normalized sorted labels, UTC timestamps | `epic` with parent -> `ErrInvalidParent`; `story` under `task` -> `ErrInvalidParent`; `TASK-000` -> `ErrInvalidRequest`; control char `ESC`/NUL in title -> `ErrInvalidRequest`; >10000 elements -> `ErrPayloadTooLarge` |
| `V2-DAG-Guards` | `AB-DOM-006..009` | Valid DAG `Link`, complete blocker -> dependent unblocks & transitions `in_progress`/`review`/`done`, `Unlink` removes edge (incl. repairing injected dangling/self edge) | Self-edge / 2-node / 3-node cycle -> `ErrDependencyCycle`; ancestor/descendant edge -> `ErrDependencyConflict`; blocked `Update`/`Claim` -> `ErrBlocked`; `Link` onto `done` element or `cancelled` blocker -> `ErrBlocked`/`ErrDependencyConflict`; `Delete` referenced node -> `ErrDependencyConflict` + `blocking_ids`; `Unlink` missing edge -> `ErrNotFound` |
| `V3-Claim-CAS` | `AB-DOM-010..012` | Unblocked `Claim` transitions `open`/`blocked` -> `in_progress`, idempotent same-owner re-claim, `Release` clears assignee to `open`/`blocked`, matching `expected` rev advances `+1` | Empty assignee -> `ErrInvalidRequest`; `Claim` or `Release` on `done`/`cancelled` -> `ErrDependencyConflict`; second worker claim/release -> `ErrAlreadyClaimed` + `current_assignee`; stale `expected` rev -> `ErrRevisionConflict` + `expected`/`actual` details with 0 mutations |
| `V4-Plan-Frontier-Diagnose` | `AB-DOM-013..016` | Deterministic Kahn phases, `Active: true` omits `done` AND `cancelled` and strips satisfied blockers, container with dep edges preserved, critical-path lexicographic tie-break, `Frontier` priority/critical/ID sort, `List` valid filters | Invalid `ListFilter.Type`/`Status` or `FrontierOptions.Type` -> `ErrInvalidRequest`; missing `ScopeID` -> `ErrNotFound`; injected cycle/dangling/cancelled -> `Plan.Usable=false` (unschedulable cycle nodes omitted from phases); injected missing/corrupt blob -> `Diagnose.Healthy=false` with exact `missing_blob`/`corrupt_blob` reasons |
| `V5-Resources-Snapshots-Sentinels` | `AB-DOM-017..020` | File attach (SHA-256 + exact size), description <=4096 B, link attach (`https://`, `file:///abs`, clean relative), `Export`/`Import` round-trip (retaining monotonic high-water counters), `errors.Is` + `errors.As` across all 18 closed sentinel codes | `../escape`, `" foo "`, `a//b`, `javascript:alert(1)`, `file://`, desc >4096 B -> `ErrInvalidResource`; nil file reader -> `ErrInvalidResource`; >16 MiB file -> `ErrPayloadTooLarge`; cross-project or omitted-collection snapshot (`counters`/`elements`/`blobs` nil) -> `ErrInvalidRequest`; total snapshot blobs >20 MiB on `Export` or `Import` -> `ErrPayloadTooLarge`; mismatched SHA-256 or extra blob -> `ErrInvalidResource` |

## 3. Bounded Fuzz & 100%-Kill Mutation Targets

- **Fuzz Targets:** `FuzzValidateElementID`, `FuzzValidateResourceName`, `FuzzValidateLinkURI` (`internal/model`), `FuzzValidateSnapshot` (`internal/domain`).
- **Mutation Gate Execution Contract (`mutgate` — Non-Vacuous 100% Kill-Rate):** Fixed nonempty registry (`>= 20` uniquely named mutants spanning `SPEC-001`, `SPEC-003`, `SPEC-004`, `SPEC-005`), each paired with an exact package, an exact single-purpose test function (`TestName`), AND a unique killing-assertion marker (`MUTATION_KILL:<mutant-id>` emitted ONLY by the specific guard assertion on failure, never by fixture setup). Runner MUST: (1) verify clean baseline passes `go test -count=1 ./...` AND verify each mutant's named `TestName` passes (`--- PASS: <TestName>`) in an equivalent unmutated isolated workspace, (2) verify every mutant's source anchor matches exact count `== 1`, (3) copy module into an isolated `0700` temp workspace per mutant and verify mutant compiles cleanly (`go test -c` — compilation error is a gate FAILURE, never a kill), (4) run `-run ^<TestName>$` with `-v` and require BOTH `--- FAIL: <TestName>` AND the exact unique marker `MUTATION_KILL:<mutant-id>` within bounded timeout (rejecting unrelated fixture failures or missing assertion markers), (5) fail the gate if ANY mutant is skipped, unmatched, uncompilable, timed out, fails without its unique marker, or survives (`killed == total && total >= 20`).
- **Mutation Targets (`CONF-001` subset):**
  1. `internal/model/validate.go`: `AllowedParent` epic/story/task guards; `ValidateResourceName` traversal/whitespace checks; `ValidateLinkURI` scheme-smuggling (`:` in first segment) & `..` checks; `ValidElementID` zero-ordinal check.
  2. `internal/domain/graph.go`: Tarjan SCC self-edge & multi-node cycle check; `blocked()` non-done guard; `checkAncestry()` ancestor/descendant guard; `Plan` `Active` terminal (`done`/`cancelled`) filter.
  3. `internal/domain/engine.go`: `Claim` terminal/blocked/owner guards; `Release` terminal/owner/status guards; `Delete` dependent/child reference guard; `List` invalid type/status guard.
  4. `internal/domain/resources.go`: `validateSnapshot` project-match check, required-collection non-nil check, SHA-256 mismatch check, total blob bytes (`20 MiB`) cap check.

## 4. Approximation & Boundary Ledger

- Domain verification proves invariants via deterministic unit suites, three-backend differential suites, 15s bounded Go fuzzing per target, and targeted guard mutation testing (not unbounded machine-checked theorem proofs).
- `MaxElements` (`10000`), `MaxSnapshotBlobsBytes` (`20 MiB`), and `MaxSnapshotBytes` (`32 MiB`) boundary tests exercise exact limit and limit+1 inputs (including multi-blob base64 padding + large metadata combinations) on synthetic fixtures.

---

### CONF-002: DataProvider & LocalFS Storage Executable Conformance Suite

- **Key:** `CONF-002` · **Type:** `conformance` · **State:** `accepted` · **Support:** `supported` · **Depth:** `2` · **Revision:** `r6` (`rev_ad5aehmjxdgu45dzuc4xpbtfpy`)
- **Grounded On:** `SPEC-003`

# CONF-002: DataProvider & LocalFS Storage Executable Conformance Suite

## 1. Governing Specification & Entrypoints

- **Governs:** `SPEC-003` (`AB-STO-001` through `AB-STO-014`)
- **Primary Test Paths:**
  - `tools/agentic-board/internal/localfs/store_test.go`
  - `tools/agentic-board/internal/conformance/suite_test.go`
- **Runners:**
  - `go test -race -count=1 ./internal/localfs ./internal/conformance`
  - Bounded native fuzzer (`-fuzztime=15s`): `FuzzDiscoverConfig` (`internal/localfs`)
  - Native Go mutation gate: `go run ./cmd/mutgate` (100% mutant kill-rate required; `0` survivors)

## 2. Positive & Negative / Anti-Vacuity Vector Matrix

| Vector | Rules | Positive Case (Anti-Vacuity Witness) | Negative / Exact Refusal Case |
| --- | --- | --- | --- |
| `V1-Layout-Atomic-Commit` | `AB-STO-001..004` | `Init`/`Open`/`OpenOrCreate` create `0700` store & `blobs/`, `0600` `board.json`/`board.lock`/blobs; zero `.blob-transaction` or legacy pre-reboot store dirs; injectable FS event hooks prove exact ordering (`manifest bound check <= 16 MiB -> blob write -> blob sync -> blob close -> blob rename -> blobs dir sync [incl. reused blobs] -> manifest write -> manifest sync -> manifest close -> manifest rename -> root dir sync -> full-digest & structural completeness verify -> GC unlink -> post-GC dir sync`, plus parent dir sync on `Init`) | Exact boundary-by-boundary failure matrix asserting returned revision, error code/details, retained generations, and repeated recovery idempotence: (a) manifest >16 MiB -> `ErrPayloadTooLarge`, `rev=0`, 0 blob events, Rev `N` intact; (b) blob write/sync/close/rename or `blobs/` dir sync or manifest write/sync/close/rename failure -> `ErrStorageError`, `rev=0`, Rev `N` + old blobs intact; (c) `root.Sync()` failure after manifest rename -> `ErrStorageError` (`commit_uncertain:true`, `revision:N+1`), `rev=0`, BOTH blob generations retained; (d) fresh `Open` recovery `blobs/`/`root.Sync()` barrier failure -> `ErrStorageError`, 0 unlinks, BOTH generations retained; (e) dir enumeration or completeness gate failure -> `ErrStorageError` (`committed:true, revision:N+1, incomplete_siblings:true`), `rev=0`, 0 unlinks; (f) post-durability GC unlink/sync failure -> **commit SUCCEEDS returning `rev=N+1`**, orphans swept cleanly on repeated recovery; (g) orphan final-name blob swept even with 0 `.tmp-*` files; (h) missing/corrupt referenced blob enters readable degraded state on `Open` skipping GC |
| `V2-Locking-CAS-Context` | `AB-STO-005..006` | 24 concurrent goroutines across 2 `Store` handles + deterministic channel barrier achieve exact 1 `Claim` winner & 23 `ErrAlreadyClaimed`, and exact 1 CAS winner & 23 `ErrRevisionConflict`; subprocess holding `board.lock` releases and waiter proceeds; shared digest across 2 logical resources survives removing 1 resource | Subprocess holding `board.lock` causes caller with short deadline (`OpenWithContext` / `Info` / `Create`) to fail with `context.DeadlineExceeded`; bounded default lock timeout (`DefaultLockTimeout = 10s`, overridden short in test) returns `ErrUnavailable` |
| `V3-Symlink-Case-Integrity` | `AB-STO-007..010` | `docs/file` and `docs/FILE` with distinct payloads coexist and round-trip losslessly on BOTH macOS APFS and Linux ext4; concurrent open reader on old blob completes intact after overwrite & GC; `ReadResource` returns exact locked `Revision`; `Diagnose` passes when blobs match SHA-256 | In-root AND out-of-root symlinks (plus FIFO test where supported) dropped at `board.json`, `board.lock`, `blobs/`, or `blobs/<sha256>` refused via `Lstat`+`O_NOFOLLOW|O_NONBLOCK`+`f.Stat`+`SameFile` (`ErrStorageError`/`ErrInvalidResource`) leaving target untouched; incomplete/corrupt `board.json` (omitted `counters`/`elements` or wrong `schema_version`) -> `ErrStorageError`; altered blob bytes -> `Diagnose` reports `corrupt_blob` & completeness gate fails closed |
| `V4-Discovery-Worktrees` | `AB-STO-012..014` | Auto-discovery from product root, nested `backend/pkg`, `.agentic-board.json` (local relative + `http://`/`https://`/`unix://`), linked Git worktrees (with and without `commondir`) | Malformed `.agentic-board.json`, unknown config field, empty `store`, or invalid `project` -> `ErrInvalidRequest`; symlinked `.git` file ignored safely; legacy pre-reboot store/config files ignored |

## 3. Bounded Fuzz & 100%-Kill Mutation Targets

- **Fuzz Targets:** `FuzzDiscoverConfig` (`internal/localfs`) fuzzing `.agentic-board.json` JSON parsing and store/project validation.
- **Mutation Targets (`mutgate` — non-vacuous 100% kill-rate per `CONF-001` contract):**
  1. `internal/localfs/store.go`: CAS `expected != nil && *expected != rev` guard; commit-time `MaxJSONBytes` guard; `load()` schema version, project ID, and non-nil `Counters`/`Elements` fail-closed guards; `open()` `already_exists` / `not_found` guards.
  2. `internal/localfs/blobs.go`: blob SHA-256 regex/length check; `Lstat` + `O_NOFOLLOW` + `SameFile` check; mandatory `blobs/` dir `Sync()` barrier (including reused blobs); full-digest completeness gate before GC (skipping GC when a referenced blob is missing or corrupted).
  3. `internal/localfs/discover.go`: remote URL preservation check; malformed/symlinked config -> `ErrInvalidRequest` check; invalid config project check.

## 4. Approximation & Boundary Ledger

- Process crash & ordering boundaries are verified deterministically via injectable filesystem hooks covering every write, sync, close, rename, dir-sync, recovery-sync, enumeration, completeness, and retirement step under real `os.Root` + `flock`, rather than kernel power-fail virtualization.
- Windows `LockFileEx` and non-Unix fallback paths compile under build tags but live race execution targets macOS/Linux (`darwin/arm64` build host).

---

### CONF-003: Remote Wire Protocol & Server Executable Conformance Suite

- **Key:** `CONF-003` · **Type:** `conformance` · **State:** `accepted` · **Support:** `supported` · **Depth:** `2` · **Revision:** `r6` (`rev_v5s7tjkjwa74624qyi3e5rn5sy`)
- **Grounded On:** `SPEC-004`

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
| `V1-Auth-Bind-Unix` | `AB-REM-001..003` | Loopback HTTP (`127.0.0.1`, `[::1]`, `localhost`) without token; non-loopback with valid token; exact `GET /v1/health` & `GET /v1/version` (`product:"agentic-board"`) unauthenticated; valid `Bearer` succeeds (fixed SHA-256 digest `ConstantTimeCompare`); Unix socket bound `0600`, cleans stale socket, unlinks on shutdown | Non-loopback without token or with whitespace/control token -> `ErrInvalidRequest`; invalid `ListenAddr` (even with token) -> `ErrInvalidRequest`; `POST /v1/health` or missing/wrong bearer -> HTTP `401` + `WWW-Authenticate: Bearer` + JSON `unauthorized`; wrong HTTP method (incl. `PUT .../resources`) -> JSON `405 invalid_request` + `Allow` (bodyless `405` + `Allow` on `HEAD` over real HTTP & Unix transports; zero `301` redirects); non-socket or live Unix socket path -> `ErrInvalidRequest` |
| `V2-Wire-CAS-Limits-Timeouts` | `AB-REM-004..006` | `ETag: "rev-N"` on all `2xx` project responses (incl. `info`, `diagnose`, `export`, and `GET .../resources/{name...}` from atomic `ReadResource` rev); valid `If-Match: "rev-N"` succeeds; 16 MiB file & exact multi-blob snapshot round-trip within 20 MiB blobs / 32 MiB serialized JSON cap; shared `20s` per-request budget beneath `30s` `WriteTimeout` guarantees `503` response headroom even under delayed decode + lock contention; shutdown drains active request & joins all `Serve` goroutines via `WaitGroup` | Malformed/weak/multi `If-Match` -> `400 invalid_request` (validated before opening project); stale `If-Match` -> `412 revision_conflict` and post-publication `commit_uncertain`/`committed` errors with `uint64` normalized `expected`/`actual`/`revision` details (incl. `> 2^53`) and returned `Revision == 0`; duplicate JSON key / unknown field / `null` / trailing token -> `400 invalid_request`; JSON >16 MiB, file >16 MiB, import >32 MiB (incl. 20 MiB blobs + large metadata >32 MiB) -> `413 payload_too_large`; raw internal storage error sanitized; route vs manifest project mismatch refused (`storage_error`) |
| `V3-Parity-Headers-PathHygiene` | `AB-REM-007..010` | Deterministic full 22-method trace (`Info`, `List`, `Get`, `Create`, `Update`, `Delete`, `Link`, `Unlink`, `Claim`, `Release`, `AddNote`, `ChecklistOp`, `AttachResource`, `ListResources`, `ReadResource`, `RemoveResource`, `Plan`, `Frontier`, `Diagnose`, `Export`, `Import`, `Close`) executed identically across `LocalProvider`, `RemoteProvider (HTTP)`, and `RemoteProvider (Unix)` asserting exact state, revisions (`0` on errors), `Details`, empty shapes, UTC timestamps, 0-byte file `Content-Length: 0`, UTF-8/`%`/`+`/space `Name`/`URI`/`Description`, and error sentinels; `Info` returns `mode:"remote"` and endpoint target without leaking server disk path | Raw `..` / `.` / `//` / trailing-slash paths return JSON `400` (zero `301` redirects); invalid `{project}` -> `400 invalid_request`; malformed `%` escape in `X-Resource-Description` -> `400 invalid_resource`; `AttachResource` with `nil` file reader or unknown kind -> `ErrInvalidResource` identically on Local/HTTP/Unix; symlinked project dir in `data-dir` refused |
| `V4-Server-CLI-Query` | `AB-REM-011..012` | `agentic-board-server` with `--data-dir` (creates `0700`), `--listen`, `--unix-socket`, `--token`, `--version`; `-h` usage output NEVER leaks `AGENTIC_BOARD_TOKEN`; valid `blocked`/`active`/`include_assigned` bool query params | Explicit empty `--data-dir=""`, `--listen=""`, `--unix-socket=""` caught via `FlagSet.Visit` -> exit `2`; extra positional args -> exit `2`; invalid bool query (`?blocked=bad`) -> `400 invalid_request` |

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

---

### CONF-004: CLI, Agent-Facing API & Haligward Skill Executable Conformance Suite

- **Key:** `CONF-004` · **Type:** `conformance` · **State:** `accepted` · **Support:** `supported` · **Depth:** `2` · **Revision:** `r9` (`rev_xs454vzygimla23foqopdm5puq`)
- **Grounded On:** `SPEC-005`

# CONF-004: CLI, Agent-Facing API & Haligward Skill Executable Conformance Suite

## 1. Governing Specification & Entrypoints

- **Governs:** `SPEC-005` (`AB-CLI-001` through `AB-CLI-014`)
- **Primary Test Paths:**
  - `tools/agentic-board/internal/agentapi/agentapi_test.go`
  - `tools/agentic-board/internal/cli/cli_test.go`
  - `tools/agentic-board/internal/conformance/suite_test.go` (Local-vs-HTTP-vs-Unix differential parity including `q`/`m`/`grep`/`schema()`/`guide()`, plus manifest & `go.mod` assertions)
  - Real-Seam smoke harness against staged `agentic-board` and `agentic-board-server` arm64 binaries
  - Haligward skill validator (`haligward skill check .`)
- **Runners:**
  - `go test -race -count=1 ./internal/agentapi ./internal/cli ./internal/conformance`
  - Bounded native fuzzers (`-fuzztime=15s` each): `FuzzCLIParse` (`internal/cli`), `FuzzAgentQueryDSL` (`internal/agentapi`)
  - Native Go mutation gate: `go run ./cmd/mutgate` (100% mutant kill-rate required; `0` survivors)
  - `haligward skill check .` + brand hygiene scan (`0` legacy pre-reboot brand hits in tracked files)

## 2. Positive & Negative / Anti-Vacuity Vector Matrix

| Vector | Rules | Positive Case (Anti-Vacuity Witness) | Negative / Exact Refusal Case |
| --- | --- | --- | --- |
| `V1-Commands-Flags-Presence` | `AB-CLI-001..004` | All 28 commands/subcommands + `get`/`ls` aliases + `--version`/`-version` client alias (text & `--json`, 0 provider calls) + `info --revision` bare decimal output for `--if-match $(agentic-board info --revision)` CAS scripting; global/env/discovery precedence (`AGENTIC_BOARD_*`); local `--project` identity match check; `--` literal separator; `status --commit --note --author` atomic bump; `update --desc= --parent=` clear; `--if-match 7` / `rev-7` / `"rev-7"` | Syntactically malformed invocations fail with exit `2` and ZERO discovery/provider calls: extra dashes `---desc`; explicit empty `--store=""`, `init --dir=""`, `init --project=""`, `claim --note=""`, `release --note=""`, `status --note=""`, `resource get -o=""`, `q --format=""`, `m --format=""`, `grep --format=""`, `grep --file=""`; bare `update TASK-001` (0 flags); `plan --phase 1 --critical-path`; `list --blocked --unblocked`; `info --revision --json` / `--json info --revision` / `info --revision extra`; `--version info` / `info --version` / `version --version` / `--version ""` / `--version --remote` / `---version`; `--json` + `--format compact`; `--if-match '"7"'` / `bad`. Separately, a syntactically valid `--project` mismatch against a local store fails post-open / pre-mutation with exit `2` and ZERO mutations |
| `V2-Exits-Output-Files` | `AB-CLI-005..007` | Exit `0` success & help; HTML-unescaped JSON (`<`, `>`, `&` unescaped) for ergonomic objects, single/batched `q`/`m`, and `grep` arrays; `cell()` and compact text sanitizer neutralize raw `ESC` (`\x1b[31m`) and C1 (`\u0085`) seeded in notes, descriptions, and text resources across standard text AND `q`/`m`/`grep` compact stdout/stderr while preserving `\n`/`\t`; `resource get` stdout emits exact raw bytes (including raw `ESC`) even under `--json`; atomic `export FILE` & `resource get -o FILE`; `show` revision-consistent child rollup | Exit `1` (`storage_error`, `transport_error`, `payload_too_large`, `unusable_plan`, `unhealthy_board`), exit `2` (`invalid_*`, usage), exit `3` (`unauthorized`, `forbidden`), exit `4` (`not_found`, `already_*`, `blocked`, `dependency_*`, `revision_conflict`); mixed-error batch precedence `1 > 3 > 4 > 2`; `import` >32 MiB -> exit `1` `payload_too_large`; unusable `plan` & unhealthy `diagnose` emit full report to stdout AND exact sentinel error to stderr before exit `1` |
| `V3-Skill-Branding-RealSeam` | `AB-CLI-008..011` | `haligward skill check .` (`ok:true`, `issues:[]`, `quick_validate:0`, `"skill":"agentic-board"`) PLUS independent manifest assertions (`schema_version: 9`, `"name": "agentic-board"`, exact command names `agentic-board`/`agentic-board-server`, `build_roots: ["tools/agentic-board"]`, includes, `cmd/mutgate/**` exclusion, `AGENTIC_BOARD_*` env caps, `go.mod` permitting ONLY first-party `github.com/relux-works/agentic-query/go v0.1.0` (`go/agentquery` package only, zero third-party runtime packages or `cobra` in `go list -deps ./cmd/agentic-board ./cmd/agentic-board-server`)); canonical `Makefile build` produces standalone arm64 binaries; Real-Seam smoke verifies localfs multi-worktree flow, HTTP auth positive, Unix socket flow, `q`/`m`/`grep`/`schema()`/`guide()`, resource attach/get, plan/frontier/diagnose | Tracked path + content brand hygiene scan -> `0` legacy hits; zero third-party runtime imports (`cobraext` forbidden); Real-Seam HTTP missing/wrong token -> exit `3` `unauthorized`; Real-Seam stale `--if-match` -> exit `4` `revision_conflict`; Real-Seam blocked claim -> exit `4` `blocked` |
| `V4-AgentFacingAPI-Parity` | `AB-CLI-012..014` | Identically seeded snapshots (via `Import` with fixed deterministic timestamps) verified against BOTH explicit expected values AND byte-identical peer equivalence across `LocalProvider`, `RemoteProvider (HTTP)`, and `RemoteProvider (Unix)` for: `q 'schema()'`, `q 'guide()'`, `q 'guide(topic="worktree-workflow")'`, `q 'list(repo=backend, status=open, sort_priority=asc, skip=0, take=5) { overview }'` (exact-case `repo`/`assignee`, case-insensitive `parent_id`), `q 'distinct(status); count(type=task); summary(); frontier(); plan(); diagnose(); resources(TASK-001)'`, `m 'create(type=task, title="A;B"); create(type=task, title="C")' --if-match N` (chained CAS `N -> N+1 -> N+2`), compact `m` receipts (`--format compact`/`llm` emitting minimal `ok`/`op`/`id`/`status`/`revision` without element body or note history, full payload under `--json`), `m 'create(..., checks=["step 1", "step 2"])'` checklist parity (plus empty/malformed/non-string checks refusals), consistent batch authorship (`claim`/`note`/`status`/`release` honoring inline `author` > `--author` > `AGENTIC_BOARD_AUTHOR` > `by` > `$USER` with zero `$USER` leak), `m 'delete(TASK-001)' --dry-run` (0 mutations, CAS checked), `m 'delete(TASK-001)' --confirm` & `m 'remove_resource(TASK-001, name="notes.txt")' --confirm`, `grep 'pattern' --file '*.md' -i -C 1` (compact & JSON, exact `256 KiB` file resource matched, nonmatching `--file` issues 0 `ReadResource` calls) | Whole-batch read/write isolation across all 3 backends: `q 'list(); create(type=task, title="A")'`, `m 'create(type=task, title="A"); list()'`, and late unknown op/field refused pre-execution with exit `2` and 0 mutations; `q 'list(repo=Backend)'` returns empty on `repo="backend"` (exact match); `q 'list(bogus=1)'` -> `VALIDATION_ERROR` exit `2`; `q 'guide(topic="missing")'` -> typed `NOT_FOUND` + `available_topics` exit `4`; `m 'create(type=bogus, title="x")'` -> `INVALID_VALUE` + `allowed_values` + `hint` exit `2`; inline `m 'delete(TASK-001, dry_run=false)' --dry-run` & duplicate keys `m 'create(type=task, type=bug, title="x")'` refused pre-execution exit `2` with 0 mutations; destructive AST anti-vacuity: `m 'create(type=task, title="A;B"); delete(TASK-001)'` AND `m 'create(type=task, title="A;B"); remove_resource(TASK-001, name="notes.txt")'` without `--confirm` fail with confirmation-specific refusal, exit `2`, and unchanged revision/state; fail-stop CAS: `m 'update(TASK-999, title="X"); create(type=task, title="B")' --if-match N` fails stmt 1 (`not_found`), marks stmt 2 `SKIPPED`, leaves rev `N` unchanged, exits `4`; mid-batch concurrent bump fails stmt 2 with `revision_conflict` (`expected`/`actual` preserved); `grep`: invalid regex `[`, invalid glob `[`, empty pattern, pattern >1024 B, negative `-C -1` fail pre-open exit `2` with 0 provider calls; `256 KiB + 1` file skipped, `4 MiB` aggregate hard cap verified via instrumented reader asserting cumulative bytes consumed `<= 4 MiB` (charging inspected binary bytes and refusing >remaining before reading), invalid UTF-8 (`\xff\xfe`) without NUL and NUL-containing binary skipped, concurrent oversized replacement AND same-size revision-mismatch (`N -> N+1`) replacement skipped deterministically |

## 3. Bounded Fuzz & 100%-Kill Mutation Targets

- **Fuzz Targets:**
  - `FuzzCLIParse` (`internal/cli`): fuzzes argument slice parsing (`parse` + `--if-match` parser) for zero panics and strict dash/flag invariants.
  - `FuzzAgentQueryDSL` (`internal/agentapi`): fuzzes `q` query parsing/validation, `m` mutation parsing/validation + destructive/duplicate-key/inline-`dry_run` AST inspection, and `grep` pattern/glob validation for zero panics, zero accidental mutation execution through `q`, and deterministic refusal codes.
- **Mutation Targets (`mutgate` — 100% kill-rate):**
  1. `internal/cli/flags.go`: exact `--` prefix check (killing `---flag` acceptance); `--` literal stop guard.
  2. `internal/cli/commands.go`: empty flag-presence guards (`init --dir=""`, `claim --note=""`, `release --note=""`, `plan --phase --critical-path`, `info --revision --json` exclusivity, bare `update` 0-flag refusal).
  3. `internal/cli/cli.go`: `--store=""` explicit-empty refusal; `--version` subcommand/positional conflict guard; `--if-match` strict parser.
  4. `internal/model/errors.go`: `ExitCode` mapping across `0|1|2|3|4`.
  5. `internal/agentapi/engine.go`: whole-batch `q` read-only guard; whole-batch `m` write-only guard; destructive `--confirm` AST guard; inline `dry_run` / duplicate-key refusal guard; fail-stop batched CAS `--if-match` advancement guard; compact `m` receipt guard; `checks=[...]` bracket list normalizer guard.
  6. `internal/agentapi/grep.go`: per-file `256 KiB` size cap guard; aggregate `4 MiB` total scan cap guard; binary NUL / invalid UTF-8 skip guard.

## 4. Approximation & Boundary Ledger

- Exhaustive CLI flag/error matrices run fast in-process against deterministic fixtures, while full 22-method + `q`/`m`/`grep`/`schema()`/`guide()` differential parity across real `localfs`, loopback HTTP, and Unix-domain sockets runs in `internal/conformance`, and real OS locks, Git worktrees, and Haligward schema-9 manifest validation are verified in the Real-Seam smoke gate on the compiled arm64 release binaries.
- Live `~/.local/bin/` cutover is out of scope for CI/PR verification and is staged cleanly as release candidate binaries for operator promotion.

---

