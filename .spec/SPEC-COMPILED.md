# Agentic Board — Unified Compiled Specification

- **Project ID:** `proj_sengezwgd2gov3hi5bu5qx3d2e`
- **Board Sequence (`board_seq`):** `86`
- **Published Nodes:** `4` (`3` support edges)

## Table of Contents

- **1. Root Axioms (Foundational Invariants)**
  - [`AXIOM-001` — AXIOM-001: Lightweight Product-Level DAG & Dual-Mode DataProvider Principle](./specs/AXIOM-001.md) (`accepted`)
- **3. Normative Specifications (RFC 2119 / RFC 8174)**
  - [`SPEC-001` — SPEC-001: Agentic Board Domain & DAG Engine](./specs/SPEC-001.md) (`accepted`)
  - [`SPEC-003` — SPEC-002: DataProvider Interface & LocalFS Storage](./specs/SPEC-003.md) (`accepted`)
- **7. Executable Conformance Suites**
  - [`CONF-001` — CONF-001: Swarma Board v2 Executable Conformance Vector Suite](./specs/CONF-001.md) (`accepted`)

---

## 1. Root Axioms (Foundational Invariants)

### AXIOM-001: Lightweight Product-Level DAG & Dual-Mode DataProvider Principle

- **Key:** `AXIOM-001` · **Type:** `axiom` · **State:** `accepted` · **Support:** `supported` · **Depth:** `0` · **Revision:** `r3` (`rev_bjt55vxmdrg3lgsfmiigufwlhy`)
- **Supports:** `SPEC-001`, `SPEC-003`

# AXIOM-001: Lightweight Product-Level DAG & Dual-Mode DataProvider Principle

## Statement

Agentic Board (`github.com/relux-works/agentic-board`) MUST exist solely as a lightweight, stdlib-only Go 1.25.5+ project-management DAG tool and Lead-per-project Haligward v8 skill for coordinating work across one or more repositories and parallel Git worktrees behind a single unified `DataProvider` contract.

## Core Axioms

1. **Single Purpose (Zero Session, Spawn, or Scheduler Bloat):** Agentic Board owns project DAG state (`epic`, `story`, `task`, `bug`), dependency edges, notes, checklists, resource attachments, and deterministic planning (`frontier`, topological `plan`, critical path, `diagnose`). Agent runtimes, supervised session hosts, process spawners, schedulers, model registries, and profile curators are strictly out of scope and MAY be referenced only as abstract external callers.
2. **Unified `DataProvider` Abstraction (Strict Local + Remote Parity):** Storage topology is an implementation detail behind one minimal 22-method `DataProvider` interface. Local mode (`LocalProvider` over `.agentic-board/`) MUST operate out of the box on macOS and Linux with zero external daemons, using OS file locking (`flock`/`fcntl`), ordered atomic persistence without application-level WALs/journals, symlink-safe root containment (`os.Root` + `O_NOFOLLOW`), and optimistic CAS revisions. Remote mode (`RemoteProvider` + `agentic-board-server`) MUST expose the exact same semantic contract over loopback/authenticated HTTP and Unix-domain sockets (`0600`).
3. **Product-Level Multi-Repo Worktree Coordination:** One product-level board MUST cleanly coordinate multiple sibling repositories (for example, `backend/` and `frontend/`) with cross-repo `blocked_by` edges, optional `repo`/`branch`/`commit_sha` fields, shared file/link resource attachments, and zero-flag auto-discovery across nested subdirectories and linked Git worktrees.
4. **Lead-Per-Project Standard Dev Workflow:** One Lead owns the product DAG and shared contracts and delegates independent tasks to external workers operating in isolated Git worktrees using standard Git hygiene (signed commits, tests, review, clean merges). Agentic Board MUST NOT invent custom runtime orchestration or worker-launching ceremonies.
5. **Stdlib-Only Go & Evidence-First Verification:** Agentic Board MUST maintain zero third-party Go dependencies (`go.mod` stdlib-only), ship a valid schema-8 `agent-skill.json` + `SKILL.md` + `references/` buildable offline via Haligward `go-v1`, and verify all public contracts through executable Local-vs-Remote differential conformance suites, race-enabled deterministic tests (`< 30s`), bounded native Go fuzzers, targeted native Go mutation gates (100% kill-rate on critical guards), and Real-Seam CLI/daemon smoke tests.

---

## 3. Normative Specifications (RFC 2119 / RFC 8174)

### SPEC-001: Agentic Board Domain & DAG Engine

- **Key:** `SPEC-001` · **Type:** `spec` · **State:** `accepted` · **Support:** `supported` · **Depth:** `1` · **Revision:** `r3` (`rev_pobjwixve72fv4avl6van76r3e`)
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
- **`AB-DOM-002` [decided] — Monotonic Element IDs & Board Capacity:** Generated IDs MUST follow `fmt.Sprintf("%s-%03d", strings.ToUpper(type), n)` with per-type monotonic counter `1 <= n <= 99999999`. Valid IDs MUST match `^(EPIC|STORY|TASK|BUG)-[0-9]{1,8}$` with parsed numeric suffix `>= 1`. Lookups MUST be ASCII case-insensitive (`strings.EqualFold`) and persisted IDs MUST be canonical uppercase. A board MUST hold at most `MaxElements = 10000` elements; exceeding this cap MUST fail with `payload_too_large`; exhausting counter `99999999` MUST fail with `invalid_request`.
- **`AB-DOM-003` [decided] — Project ID Grammar:** Project identifiers MUST match `^[a-z0-9][a-z0-9_-]{0,63}$`. Any non-matching project ID MUST fail with `invalid_request`.
- **`AB-DOM-004` [decided] — Closed Status & Priority Sets:** Element `status` MUST belong to `{open, in_progress, review, blocked, done, cancelled}` where `{done, cancelled}` are terminal. Element `priority` MUST belong to `{low, medium, high, critical}` with default `medium` on `Create` when omitted (`""`). Priority ranking for ordering MUST be `critical (0) < high (1) < medium (2) < low (3)`.
- **`AB-DOM-005` [decided] — Field Normalization & Hygiene:** `title`, checklist item `text`, and note `text` MUST be non-empty after `strings.TrimSpace`; empty/whitespace values MUST fail with `invalid_request`. Single-line metadata fields (`title`, `repo`, `assignee`, `branch`, `commit_sha`, `labels`, `note.author`) MUST NOT contain NUL (`\x00`) or raw `ESC` (`\x1b`); violations MUST fail with `invalid_request`. Labels MUST be trimmed, lowercased, deduplicated, and lexicographically sorted (`NormalizeLabels`). `blocked_by` MUST be canonical uppercase, deduplicated, and sorted (`UniqueSorted`). All timestamps MUST be UTC with monotonic clock stripped (`time.UTC().Round(0)`).
- **`AB-DOM-006` [decided] — DAG Acyclicity & Hierarchy Disjointness:** On `Create`, `Update` (when `parent_id` changes), `Link`, and `Import`, the dependency graph MUST satisfy: (a) no empty blocker ID (`invalid_request`), (b) every `blocked_by` target exists (`not_found`), (c) no self-edge (`dependency_cycle`), (d) no edge between an element and its ancestor or descendant in the `parent_id` tree (`dependency_conflict`), and (e) zero strongly connected components of size `> 1` or self-loop via Tarjan's SCC algorithm (`dependency_cycle` with `details.cycles`).
- **`AB-DOM-007` [decided] — Blocked Transition & Link Guards:** An element is **blocked** iff any ID in its `blocked_by` list is missing or has `status != done`. Transitioning an element's status to `in_progress`, `review`, or `done` while blocked MUST fail with `blocked`. Calling `Link(blockedID, blockerID)` when `blockedID` is already `done` and `blockerID` is not `done` MUST fail with `blocked`; calling `Link` when `blockerID` is `cancelled` MUST fail with `dependency_conflict`.
- **`AB-DOM-008` [decided] — Delete Protection & Blob Cleanup:** `Delete(id)` MUST refuse with `dependency_conflict` and `details.blocking_ids` (sorted unique list) if any element has `parent_id == id` or lists `id` in `blocked_by`. When permitted, `Delete` removes the element and retires its file blobs strictly through the storage commit boundary.
- **`AB-DOM-009` [decided] — Unlink Semantics & Graph Repair:** `Unlink(id, blockerID)` MUST reject empty `blockerID` with `invalid_request`. If `blockerID` (case-insensitive) is present in `el.BlockedBy`, `Unlink` MUST remove it even when the target is dangling, a self-edge, an ancestor/descendant, or another unrelated cycle exists (enabling recovery of damaged boards). If `blockerID` is NOT present in `el.BlockedBy`, `Unlink` MUST fail with `not_found` without advancing the revision.
- **`AB-DOM-010` [decided] — Atomic `Claim` Semantics:** `Claim(id, in, expected)` MUST check in order: (1) `strings.TrimSpace(in.Assignee) == ""` or invalid control chars -> `invalid_request`; (2) `IsTerminal(el.Status)` -> `dependency_conflict`; (3) blocked -> `blocked`; (4) `el.Assignee != "" && el.Assignee != in.Assignee` -> `already_claimed` with `details.current_assignee`; (5) set `el.Assignee = in.Assignee`, set `el.Branch = in.Branch` when non-empty, transition `open`/`blocked` -> `in_progress` (preserving `in_progress`/`review`), append note (author = `in.Assignee`) when `in.Note != ""` (rejecting whitespace-only non-empty note with `invalid_request`).
- **`AB-DOM-011` [decided] — Atomic `Release` Semantics:** `Release(id, in, expected)` MUST check in order: (1) `IsTerminal(el.Status)` -> `dependency_conflict`; (2) `in.Assignee != "" && el.Assignee != "" && el.Assignee != in.Assignee` -> `already_claimed` with `details.current_assignee`; (3) `in.Status` MUST be `""` (defaults to `open`), `open`, or `blocked`, else `invalid_request`; (4) clear `el.Assignee = ""`, set `el.Status = targetStatus`, append note when `in.Note != ""` (rejecting whitespace-only non-empty note with `invalid_request`).
- **`AB-DOM-012` [decided] — Optimistic CAS `Revision`:** `BoardState.Revision` is a `uint64` starting at `0` on an empty newly initialized board and incremented by exactly `1` on every committed mutating operation. When `expected != nil && *expected != current`, the backend MUST refuse atomically with `revision_conflict` and `details: {"expected": uint64, "actual": uint64}` with zero state or blob mutations. A failed validation or mutation MUST NOT advance `Revision`. Revision `math.MaxUint64` overflow MUST fail with `storage_error`.
- **`AB-DOM-013` [decided] — Deterministic `Plan` Computation:**
  - **Scope resolution:** `ScopeID == ""` selects all elements; missing `ScopeID` fails with `not_found`; `epic`/`story` selects the node and all descendants via `parent_id`; `task`/`bug` selects its connected component across undirected `blocked_by`/`dependents` edges.
  - **Health & Problems:** `Cycles` reports all Tarjan SCC cycles in the board sorted by smallest member ID (with sorted `Members`, canonical `Edges`, and deterministic `Chain`). `Problems` checks every in-scope element's `blocked_by` targets for `dangling`, `out_of_scope`, `cancelled_blocker`, and `done_with_active_blocker` (element `done` with non-terminal blocker). `Usable` is `len(Cycles) == 0 && len(Problems) == 0`.
  - **Phase scheduling (Kahn's algorithm):** Exclude elements outside scope; when `Active == true`, exclude terminal elements (`done` and `cancelled`) and filter satisfied `done` blockers out of each returned element's `BlockedBy` copy. Exclude pure container nodes (`epic`/`story` with `>= 1` child AND zero `blockers` AND zero `dependents`); retain containers that participate in explicit dependency edges so constraints are never silently dropped. Each phase sorts its elements by ID ascending.
  - **Critical path:** Longest directed dependency chain within the scheduled phase order, breaking ties deterministically by lexicographically smallest element ID sequence from start to end.
- **`AB-DOM-014` [decided] — Deterministic `Frontier` Computation:** Non-empty `opts.Type` MUST be validated (`invalid_request`). Selects all elements where `!IsTerminal(status)`, `!blocked(el)`, `(opts.IncludeAssigned || el.Assignee == "")`, matching `opts.Type` and `opts.Repo`, and actionable (`task`, `bug`, or childless `story`). `OnCriticalPath` is computed against `Plan{Active: true}`. `BlocksCount` counts direct non-terminal dependents. Sorted by `PriorityRank` asc, then `OnCriticalPath` (`true` before `false`), then `ID` asc. MUST return non-nil empty slice `[]FrontierItem{}` when zero items match.
- **`AB-DOM-015` [decided] — `List` Validation & Filtering:** Non-empty `filter.Type` and `filter.Status` MUST be validated (`invalid_request`). Filters match `Type`, `Status`, case-insensitive `ParentID`, exact `Repo`, exact `Assignee`, normalized lowercase `Label`, case-insensitive substring `Search` across `ID`, `Title`, `Description`, `AcceptanceCriteria`, and `Blocked *bool`. Results MUST be sorted by canonical `ID` asc and return non-nil empty slice `[]Element{}` when empty.
- **`AB-DOM-016` [decided] — Full-Graph `Diagnose`:** Inspects the entire board under a consistent snapshot: reports `Cycles` (Tarjan SCC), `Problems` (`dangling`, `cancelled_blocker`, `done_with_active_blocker`, `invalid_parent`, `missing_blob`, `corrupt_blob` when blob SHA-256 differs from `resource.sha256`), and `Warnings` (`in_progress_without_assignee`). `Healthy` is `len(Cycles) == 0 && len(Problems) == 0`.
- **`AB-DOM-017` [decided] — Resource Name & Link URI Validation:**
  - `ValidateResourceName(name)`: MUST be `1..255` valid UTF-8 bytes; MUST NOT have leading/trailing whitespace (`strings.TrimSpace(name) != name`), leading/trailing `/`, `\`, NUL, or any Unicode control character; no path segment may be `""`, `"."`, or `".."`; MUST equal `path.Clean(name)`. Failure returns `invalid_resource`.
  - `ValidateLinkURI(raw)`: MUST be `1..2048` valid UTF-8 bytes; MUST NOT have leading/trailing whitespace, NUL, or any Unicode control character. If containing `"://"`, scheme MUST be `http`, `https`, or `file`; `http`/`https` MUST have non-empty `Host`; `file` MUST have non-empty `Path`. Otherwise, it is a repo-relative POSIX path: MUST NOT start with `/`, contain `\`, contain `:` in its first path segment (rejecting `javascript:`, `data:`, drive-letter smuggling), or contain `""`, `"."`, or `".."` segments. Failure returns `invalid_resource`.
- **`AB-DOM-018` [decided] — Resource Operations & Limits:** `AttachResource` validates name and kind (`file` or `link`, else `invalid_resource`). For `file`, `content` MUST be non-nil (`invalid_resource`) and `<= MaxResourceBytes` (`16 MiB`, else `payload_too_large`); computes lowercase hex SHA-256 and exact byte `size`. Replacing an existing resource of the same name replaces metadata and retires superseded blob on commit. `ListResources` MUST return non-nil empty slice `[]Resource{}` when empty. `ReadResource` returns metadata and an `io.ReadCloser` yielding exact bytes (for `file`) or exact `URI` string (for `link`). `RemoveResource` removes metadata and retires file blob (missing resource -> `not_found`).
- **`AB-DOM-019` [decided] — Snapshot `Export` & `Import`:** `Export` captures `Project`, `SchemaVersion` (`2`), `Revision`, `Counters`, `Elements`, and non-nil `Blobs` map keyed `<UPPER_ID>/<name>` (verifying blob readability under snapshot lock). `Import` validates: `ValidProjectID(snap.Project)` AND `snap.Project == current.Project` (`invalid_request`), `snap.SchemaVersion == 2` (`invalid_request`), `len(Elements) <= MaxElements` (`payload_too_large`), valid counters `<= 99999999`, unique valid canonical IDs matching element type prefix, valid statuses/priorities/titles/labels/checklists/notes/resources, exact SHA-256 and `size` for every file blob, each blob `<= MaxResourceBytes` (`16 MiB`), total decoded snapshot blob bytes `<= MaxSnapshotBlobsBytes` (`24 MiB`, else `payload_too_large`), zero extraneous blobs (`invalid_resource`), and full DAG validity. On commit, `Import` preserves `CreatedAt`, replaces elements/counters/blobs atomically, and increments `Revision` by `1`.
- **`AB-DOM-020` [decided] — Closed Typed Sentinel Errors:** Every domain/storage/wire/CLI error MUST wrap or be `*model.Error` carrying a closed `Code`, human-readable `Message`, and optional `Details map[string]any`. `*model.Error` MUST implement `Is(target error) bool` matching on `Code` against exported closed sentinel variables (`ErrInvalidRequest`, `ErrNotFound`, ..., `ErrUnhealthyBoard`) so callers always classify errors via `errors.Is` and `errors.As` (never string matching).

## 3. State Machine, Verdict Semantics & Data Model

### Status Transition Matrix

| Operation | From Status | Guard | Next Status | Error on Failure |
| --- | --- | --- | --- | --- |
| `Create` | *(new)* | Valid type/title/priority/parent/DAG | `open` | `invalid_request` / `invalid_parent` / `not_found` / `dependency_cycle` / `dependency_conflict` / `payload_too_large` |
| `Update` (status) | any | `target in {in_progress,review,done}` -> `!blocked` | `target` | `invalid_request` / `blocked` |
| `Claim` | `open`, `blocked` | `!blocked`, assignee empty or equal | `in_progress` | `invalid_request` / `blocked` / `already_claimed` |
| `Claim` | `in_progress`, `review` | `!blocked`, assignee empty or equal | *(unchanged)* | `invalid_request` / `blocked` / `already_claimed` |
| `Claim` | `done`, `cancelled` | *(forbidden)* | *(unchanged)* | `dependency_conflict` |
| `Release` | `open`, `in_progress`, `review`, `blocked` | `in.Assignee == ""` or matches current; target `""`/`open`/`blocked` | `open` (default) or `blocked` | `invalid_request` / `already_claimed` |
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

---

### SPEC-002: DataProvider Interface & LocalFS Storage

- **Key:** `SPEC-003` · **Type:** `spec` · **State:** `accepted` · **Support:** `supported` · **Depth:** `1` · **Revision:** `r1` (`rev_kqf67uqv43zp5krisxkcb343pi`)
- **Grounded On:** `AXIOM-001`

# SPEC-002: DataProvider Interface & LocalFS Storage

## 1. Abstract, Scope & Non-Goals

This specification defines the single unified 22-method `DataProvider` interface, the zero-daemon `localfs` storage implementation (`.agentic-board/`), ordered atomic persistence **without application-level WALs or undo journals**, cross-process/cross-worktree OS locking (`flock`/`fcntl`), symlink-safe content-addressed blob containment (`os.Root` + `O_NOFOLLOW`), crash recovery, and multi-repo / linked Git worktree board auto-discovery.

**Scope:** `internal/model/provider.go` and `internal/localfs`.

**Explicit Non-Goals (Out of Scope):**
- Application-level write-ahead logs (WALs) or `.blob-transaction` undo journals (explicitly replaced by immutable content-addressed blobs + ordered atomic manifest commit).
- Network transport, HTTP/Unix serving, and bearer authentication (`SPEC-003`).
- Defending against a hostile adversary running under the same OS UID with write access to the local filesystem (trusted local developer/workspace boundary).
- External agent runtimes or session hosts (abstract external callers only).

## 2. Terminology & Numbered Rule Inventory

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHOULD", and "MAY" in this document are to be interpreted as described in BCP 14 (RFC 2119, RFC 8174). Every rule is tagged `decided` or `open`; implementations MUST fail closed on any `open` rule.

- **`AB-STO-001` [decided] — Unified `DataProvider` Interface:** Every storage and transport backend (`localfs.Store`, `remote.Client`) MUST implement the exact 22-method `model.DataProvider` interface: `Info`, `List`, `Get`, `Create`, `Update`, `Delete`, `Link`, `Unlink`, `Claim`, `Release`, `AddNote`, `ChecklistOp`, `AttachResource`, `ListResources`, `ReadResource`, `RemoveResource`, `Plan`, `Frontier`, `Diagnose`, `Export`, `Import`, `Close`. All backends MUST observe identical state transitions, revision increments, and closed sentinel error codes (`SPEC-001`).
- **`AB-STO-002` [decided] — On-Disk Directory Layout & Permissions:** A local store directory (default `.agentic-board/`) MUST be created with mode `0700` and contain:
  - `board.json` (mode `0600`): canonical JSON `BoardState`.
  - `board.lock` (mode `0600`): advisory OS lock file.
  - `blobs/` (mode `0700`): flat content-addressed immutable blob directory storing `<sha256>` files (mode `0600`) where `<sha256>` matches `^[0-9a-f]{64}$`.
  - Legacy pre-reboot store directories or `.blob-transaction/` undo-journal directories MUST NOT be created or read.
- **`AB-STO-003` [decided] — Ordered Atomic Persistence (Zero App-WAL):** Every mutating write under exclusive lock MUST execute in strict phase order:
  1. **Publish sibling blobs first:** For each file blob referenced by the next `BoardState` that is not already verified on disk at `blobs/<sha256>`, write payload to a same-directory unique temp file `blobs/.tmp-<rand>` (`O_CREATE|O_EXCL|O_WRONLY|O_NOFOLLOW`, mode `0600`), call `f.Sync()`, `f.Close()`, atomically `Rename` to `blobs/<sha256>`, and `Sync()` the `blobs/` directory FD. Existing blobs at `blobs/<sha256>` MUST be verified as regular non-symlink files whose SHA-256 matches `<sha256>` before reuse (fail closed on corrupt/non-regular existing path).
  2. **Commit manifest atomically:** Serialize next `BoardState` (with `Revision = base + 1`) to a same-directory unique temp file `.board-<rand>` (`O_CREATE|O_EXCL|O_WRONLY|O_NOFOLLOW`, mode `0600`), call `f.Sync()`, `f.Close()`, atomically `Rename` to `board.json`, and `Sync()` the store root directory FD. This `Rename` + root dir `Sync` is the single atomic commit point.
  3. **Fail-closed completeness gate before cleanup:** ONLY AFTER `board.json` rename and root dir `Sync` succeed, verify that every `kind == "file"` resource in the committed `BoardState` has its regular blob file present in `blobs/<sha256>`. If any referenced blob is missing or non-regular, MUST fail closed (skip cleanup and return `storage_error`).
  4. **Post-commit GC / retirement:** Remove any regular file in `blobs/` not referenced by the committed `BoardState` (including `.tmp-*` orphans) and any stray `.board-*` temp files in the store root, then `Sync()` affected directories.
- **`AB-STO-004` [decided] — Crash Recovery Invariants:**
  - Crash during Step 1 (before `board.json` rename): `board.json` still references the previous revision and all previous blobs remain untouched on disk; newly staged blobs and `.tmp-*` files are harmless orphans swept on the next `Open` or committed write.
  - Crash during Step 2 before `Rename("board.json")`: previous revision remains intact; `.board-*` temp file is swept on next `Open` or write.
  - Crash after `Rename("board.json")` and before Step 4 GC: committed `board.json` and every referenced blob are already durably on disk; unreferenced older blobs are swept on next `Open` or write only after the Step 3 completeness gate passes.
- **`AB-STO-005` [decided] — Cross-Worktree Locking & Single Lock Order:** Every store operation MUST acquire locks in one strict total order (zero AB-BA possible): (1) brief `registry.Mutex` to retain canonical-path `pathLock`, (2) per-canonical-path `pathLock` (`RLock` for read, `Lock` for write; promoted to `Lock` on process-scoped `fcntl` platforms), (3) OS advisory lock on `board.lock` (`LOCK_SH`/`F_RDLCK` for reads, `LOCK_EX`/`F_WRLCK` for writes, `LockFileEx` on Windows). Never acquire two stores' locks simultaneously. Unlock OS lock strictly before closing `board.lock` FD.
- **`AB-STO-006` [decided] — Bounded Lock Wait & Context Cancellation:** Lock acquisition MUST honor `ctx.Done()` and return `ctx.Err()` promptly when the caller's context cancels or expires. When the caller passes a context without a deadline, `localfs` MUST enforce a bounded default lock wait (`DefaultLockTimeout = 30s`) and fail closed with `unavailable` on expiration.
- **`AB-STO-007` [decided] — Symlink-Safe Root Containment (`os.Root` + `O_NOFOLLOW`):** Every open, stat, write, rename, and unlink inside `.agentic-board/` MUST execute through an `os.Root` handle anchored at the canonical store directory. All file opens (`board.json`, `board.lock`, `blobs/<sha256>`, and temp files) MUST pass `O_NOFOLLOW` on Unix and verify `info.Mode().IsRegular()` on the opened FD (`f.Stat()`). All directory opens (`blobs`) MUST verify non-symlink `IsDir()` via `Lstat` + `OpenRoot` + `os.SameFile`. Any symlink, FIFO, device node, or invalid blob key (`!^[0-9a-f]{64}$`) MUST be refused with `invalid_resource` (for blob operations) or `storage_error` (for `board.json`/`board.lock`).
- **`AB-STO-008` [decided] — Cross-Platform Case-Sensitivity Parity:** Because file blobs are stored under lowercase hex `blobs/<sha256>` and logical resource names exist exclusively in `board.json`, distinct-case logical names (e.g., `docs/file` and `docs/FILE`) MUST succeed without aliasing on BOTH case-insensitive filesystems (macOS APFS) and case-sensitive filesystems (Linux ext4), matching `RemoteProvider` identically.
- **`AB-STO-009` [decided] — Bounded Manifest Load & Fail-Closed Parsing:** Reading `board.json` MUST enforce a hard cap of `MaxJSONBytes` (`16 MiB`) prior to JSON unmarshaling. Any oversized file, invalid JSON, unsupported `SchemaVersion != 2`, or invalid `Project` ID MUST fail closed with `storage_error`.
- **`AB-STO-010` [decided] — Blob Read Integrity & Concurrent Reader Isolation:** `ReadBlob(ctx, sha256)` opens `blobs/<sha256>` through `os.Root` + `O_NOFOLLOW` under shared lock and returns the opened file handle; because blobs are immutable and unlinked only after a superseding `board.json` commit, an open reader FD continues reading original bytes cleanly across concurrent updates. `Diagnose` MUST verify both presence and full SHA-256 digest match of every `kind == "file"` resource, reporting `missing_blob` or `corrupt_blob`.
- **`AB-STO-011` [decided] — Store Lifecycle (`Init`, `Open`, `OpenOrCreate`, `Close`):** `Init(dir, project)` MUST validate `project` (`invalid_request`), refuse if `board.json` already exists (`already_exists`), create `0700` dir + `blobs/` + initial `board.json` (`Revision: 0`). `Open(dir)` MUST refuse if directory or `board.json` is missing (`not_found`), run safe post-crash orphan cleanup under exclusive lock if stray temp files exist (gated by completeness check), and validate manifest readability. `Close()` MUST close the underlying `os.Root` without leaking FDs.
- **`AB-STO-012` [decided] — `.agentic-board.json` & Local Store Auto-Discovery:** `Discover(cwd)` MUST walk upward from `filepath.Abs(cwd)` to filesystem root checking at each directory: (1) `.agentic-board.json` (capped at `64 KiB`, non-symlink regular file; parses `{"store":"...","project":"..."}` disallowing unknown fields; requires non-empty `store`; validates non-empty `project` via `ValidProjectID`; resolves relative filesystem `store` paths relative to config directory while preserving `http://`, `https://`, `unix://` verbatim as `Kind="remote"`; malformed config fails with `invalid_request`), then (2) `.agentic-board/board.json` (`Kind="store"`, capped at `MaxJSONBytes`).
- **`AB-STO-013` [decided] — Linked Git Worktree Discovery:** If the upward walk from `cwd` finds neither `.agentic-board.json` nor `.agentic-board/board.json`, `Discover` MUST walk upward for a non-symlink regular file `.git` containing `gitdir: <path>`, resolve `commondir` (falling back to parent of `worktrees/<name>` when `commondir` is absent), and run the exact upward board search starting from the parent directory of the Git common directory (`filepath.Dir(common)`), recording `WorktreeRoot`. This covers both single-repo worktrees and product-root boards above sibling repositories (`backend/`, `frontend/`).
- **`AB-STO-014` [decided] — Zero FD / Temp Leak Invariant:** All opened `os.Root`, `*os.File`, and temp files MUST be closed/removed on every error path.

## 3. State Machine, Commit Protocol & On-Disk Layout

### Crash & Recovery Transition Table

| Crash Point | `board.json` State | `blobs/` State | Next `Open` / Read / Write Outcome |
| --- | --- | --- | --- |
| Before blob `Rename` | Rev `N` (intact) | `.tmp-*` orphan; all Rev `N` blobs intact | Readers see Rev `N` cleanly; next write/open sweeps `.tmp-*` |
| After blob `Rename`, before `board.json` `Rename` | Rev `N` (intact) | New blob + all Rev `N` blobs intact | Readers see Rev `N` cleanly; next write/open sweeps unreferenced new blob after verifying Rev `N` completeness |
| After `board.json` `Rename`, before root dir `Sync` / GC | Rev `N+1` (intact) | All Rev `N+1` blobs already synced + old blobs intact | Readers see Rev `N+1` cleanly; next write/open sweeps unreferenced old blobs after verifying Rev `N+1` completeness |
| External deletion / corruption of referenced blob | Rev `N` references missing/corrupt `sha256` | Missing or altered file | `Diagnose` reports `missing_blob` / `corrupt_blob` (`Healthy: false`); completeness gate fails closed and skips GC |
| Symlink dropped at `board.json`, `board.lock`, or `blobs/<sha256>` | Symlink present | Symlink present | `O_NOFOLLOW` / `Lstat` refuses immediately (`storage_error` / `invalid_resource`); outside target untouched |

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

## 7. Executable Conformance Suites

### CONF-001: Swarma Board v2 Executable Conformance Vector Suite

- **Key:** `CONF-001` · **Type:** `conformance` · **State:** `accepted` · **Support:** `unsupported` · **Depth:** `2` · **Revision:** `r1` (`rev_s2ykrtwrleas3a5zv3246e4i34`)
- **Grounded On:** `SPEC-001`

# CONF-001: Swarma Board v2 Executable Conformance Vector Suite

## Scope

Executable conformance suite verifying `SPEC-001` invariants identically across all three `DataProvider` transports (`LocalProvider`, `RemoteProvider` over loopback HTTP, and `RemoteProvider` over Unix-domain socket), plus CLI worktree discovery, server security boundaries, and Haligward skill packaging.

## Test Entrypoints & Acceptance Gates

1. **Unified Provider Conformance (`C1`–`C5`):**
   - Path: `tools/swarma-board/internal/conformance/suite_test.go`
   - Runs every CRUD, DAG cycle, blocked-guard, frontier, topological plan, critical-path, diagnose, resource blob/link round-trip, path-traversal refusal, export/import, CAS revision-conflict, and concurrent claim race vector against `localfs.Store`, `remote.Client` (HTTP), and `remote.Client` (Unix socket).
2. **CLI & Multi-Repo Worktree Discovery (`C6`):**
   - Path: `tools/swarma-board/internal/cli/cli_test.go`
   - Verifies zero-flag auto-discovery from product root, nested `backend/`/`frontend/` sub-repos, and linked Git worktrees pointing back to a sub-repo inside a product workspace, plus exit codes `0|1|2|3|4` and `--json` output stability.
3. **Remote Server Auth & Limits (`C7`):**
   - Path: `tools/swarma-board/internal/remote/server_test.go`
   - Verifies fail-closed non-loopback `--token` requirement, constant-time bearer auth (`401`), project ID traversal refusal, and payload size bounds (`413`).
4. **Haligward Native Packaging & Seating (`C8`):**
   - Command: `haligward skill check .` (0 errors, 0 warnings) + isolated `haligward` profile install under `/tmp/swarma-board-rsi/hw-home` invoking the installed `swarma-board` and `swarma-board-server` shims directly.
5. **Performance Budget:**
   - Full `go test -race -count=1 ./...` offloaded to secondary build host MUST pass in under 30 seconds.

---

