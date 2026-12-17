# Agentic Board — Unified Compiled Specification

- **Project ID:** `proj_sengezwgd2gov3hi5bu5qx3d2e`
- **Board Sequence (`board_seq`):** `80`
- **Published Nodes:** `3` (`2` support edges)

## Table of Contents

- **1. Root Axioms (Foundational Invariants)**
  - [`AXIOM-001` — AXIOM-001: Lightweight Product-Level DAG & Dual-Mode DataProvider Principle](./specs/AXIOM-001.md) (`accepted`)
- **3. Normative Specifications (RFC 2119 / RFC 8174)**
  - [`SPEC-001` — SPEC-001: Swarma Board Core Engine, Unified DataProvider, CLI & Haligward Skill Contract (v2)](./specs/SPEC-001.md) (`accepted`)
- **7. Executable Conformance Suites**
  - [`CONF-001` — CONF-001: Swarma Board v2 Executable Conformance Vector Suite](./specs/CONF-001.md) (`accepted`)

---

## 1. Root Axioms (Foundational Invariants)

### AXIOM-001: Lightweight Product-Level DAG & Dual-Mode DataProvider Principle

- **Key:** `AXIOM-001` · **Type:** `axiom` · **State:** `accepted` · **Support:** `supported` · **Depth:** `0` · **Revision:** `r3` (`rev_bjt55vxmdrg3lgsfmiigufwlhy`)
- **Supports:** `SPEC-001`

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

### SPEC-001: Swarma Board Core Engine, Unified DataProvider, CLI & Haligward Skill Contract (v2)

- **Key:** `SPEC-001` · **Type:** `spec` · **State:** `accepted` · **Support:** `unsupported` · **Depth:** `1` · **Revision:** `r1` (`rev_rboiebvdrdz345wtyiwmmzfqfq`)
- **Grounded On:** `AXIOM-001`
- **Supports:** `CONF-001`

# SPEC-001: Swarma Board Core Engine, Unified DataProvider, CLI & Haligward Skill Contract (v2)

## 1. Scope & Non-Goals

This specification defines the v2 data model, DAG planning engine, resource attachment contract, unified `DataProvider` interface (Local and Remote implementations), CLI, remote HTTP/Unix-socket server, and Haligward skill packaging for `swarma-board`.

**Explicit Non-Goals (Permanently Removed):**
- Agent session hosting (`tb-session`), spawn configs, model registries, and board-driven agent launching.
- Single-trust-unit static OS policy files, policy-drift latches, Linux-only platform refusals, and `audit-export-dir` / `sshsig` maintenance subsystems.
- Legacy PAX archive reverse-mapping importers, nested `modules/dataprovider` harnesses, and multi-minute fault-evidence test suites.

## 2. Terminology & Rules

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHOULD", and "MAY" in this document are to be interpreted as described in BCP 14 (RFC 2119, RFC 8174).

- **Element Types:** `epic`, `story`, `task`, `bug`.
- **Hierarchy:** `epic` MUST NOT have a parent; `story` MAY have an `epic` parent; `task` and `bug` MAY have a `story` or `epic` parent (or be standalone).
- **Element IDs:** Monotonic per-type sequential IDs (`EPIC-001`, `STORY-001`, `TASK-001`, `BUG-001`), zero-padded to at least 3 digits; lookups MUST be case-insensitive.
- **Statuses (Closed 6-State Set):** `open`, `in_progress`, `review`, `blocked`, `done`, `cancelled`. Terminal states are `done` and `cancelled`.
- **Priority (Closed 4-State Set):** `low`, `medium` (default), `high`, `critical`.
- **Multi-Repo Product Scope:** Each element MAY carry an optional `repo` string (e.g., `backend`, `frontend`) plus `branch` and `commit_sha` fields to support one product-level board across multiple repositories and parallel Git worktrees.
- **Board Auto-Discovery:** When `--store` and `SWARMA_BOARD_STORE` are unset, the CLI MUST search upward from `cwd` for `.swarma-board.json` or `.swarma-board/`. If not found and `cwd` is inside a linked Git worktree, the CLI MUST resolve the Git common directory's repository root and search upward from there.

## 3. State Machine & Data Model

- **Element Record:** `id`, `type`, `title`, `description`, `acceptance_criteria`, `status`, `priority`, `parent_id`, `repo`, `assignee`, `branch`, `commit_sha`, `labels[]`, `blocked_by[]`, `checklist[{text,done}]`, `notes[{id,author,text,created_at}]`, `resources[{name,kind,uri,sha256,size,description,created_at}]`, `created_at`, `updated_at` (all timestamps UTC RFC3339).
- **DAG Invariants:** Self-edges, duplicate edges, ancestor/descendant edges, and dependency cycles MUST be rejected atomically (`dependency_cycle` / `dependency_conflict`). Transitioning a node to `in_progress`, `review`, or `done` while any `blocked_by` target is not `done` MUST be rejected (`blocked`). Deleting an element with children or incoming `blocked_by` references MUST be rejected (`dependency_conflict`).
- **Concurrent Claim Semantics:** `Claim(id, assignee, branch, note, expectedRev)` MUST atomically verify the element is not terminal, not blocked, and either unassigned or already assigned to `assignee`; otherwise it MUST refuse with `already_claimed` / `blocked` / `revision_conflict` (CLI exit 4).
- **Planning & Diagnostics:**
  - `Frontier`: all non-terminal, unblocked actionable elements (tasks, bugs, or childless stories), sorted by priority (`critical` > `high` > `medium` > `low`), critical-path membership, then ID.
  - `Plan`: deterministic topological phases (Kahn's algorithm), longest critical path, and full-graph diagnostics (Tarjan SCC cycles, dangling edges, cancelled blockers, done-with-active-blocker). Unusable plans MUST report `usable: false` and CLI exit 1.
- **Resource Attachments:** `kind="file"` stores immutable content-hashed bytes inside the `DataProvider` (max 16 MiB); `kind="link"` stores an external URL or repo-relative path. Resource names MUST be clean POSIX relative paths (no `..`, leading `/`, `\`, NUL, or control chars).

## 4. Closed Wire, CLI, Config & Packaging Contract

- **Unified `DataProvider` Interface:** `Info`, `List`, `Get`, `Create`, `Update`, `Delete`, `Link`, `Unlink`, `Claim`, `Release`, `AddNote`, `ChecklistOp`, `AttachResource`, `ListResources`, `ReadResource`, `RemoveResource`, `Plan`, `Frontier`, `Diagnose`, `Export`, `Import`, `Close`.
- **Local `DataProvider`:** Directory `.swarma-board/` containing `board.json`, `board.lock` (OS `flock` shared/exclusive locking with bounded wait), and `resources/<ELEMENT-ID>/<safe-rel-path>`. All `board.json` writes MUST use temp-file + `fsync` + atomic `os.Rename` and monotonically increment `revision` (uint64) with optional CAS `If-Match`.
- **Remote `DataProvider` & `swarma-board-server`:** Serves `/v1/health`, `/v1/version`, `/v1/projects`, and `/v1/projects/{project}/{info,elements,elements/{id},elements/{id}/claim,elements/{id}/release,elements/{id}/links,elements/{id}/notes,elements/{id}/checklist,elements/{id}/resources,elements/{id}/resources/{name...},plan,frontier,diagnose,export,import}` over loopback HTTP (`--listen`) and/or Unix socket (`--unix-socket`, mode `0600`), using `ETag: "rev-N"` / `If-Match: "rev-N"`.
- **Closed Error Codes & CLI Exit Codes:**
  - `0`: success
  - `1`: internal/transport error, unusable plan, or failed diagnose
  - `2`: invalid CLI usage, bad config, validation/query error (`invalid_request`, `invalid_parent`, `invalid_resource`)
  - `3`: authentication/authorization refusal (`unauthorized`, `forbidden`)
  - `4`: conflict / precondition failure (`not_found`, `already_exists`, `already_claimed`, `blocked`, `dependency_cycle`, `dependency_conflict`, `revision_conflict`)
- **CLI Commands:** `init`, `info`, `add`, `show`/`get`, `list`/`ls`, `update`, `status`, `claim`, `release`, `link`, `unlink`, `note`, `check`, `rm`, `resource` (`add|link|list|get|rm`), `frontier`, `plan`, `diagnose`, `export`, `import`, `version`. Global flags: `--store`, `--project`, `--token`, `--if-match`, `--json`.
- **Haligward Skill Manifest (`agent-skill.json`):** Schema version 8, `build_roots: ["tools/swarma-board"]`, `commands` exporting `swarma-board` and `swarma-board-server` via `go-v1` (zero external dependencies), `files.include` + `files.exclude: ["**/*_test.go"]`, root `SKILL.md` + `references/`.

## 5. Honest Threat Model

- Local mode assumes processes able to write `.swarma-board/` belong to the same trusted local developer/agent workspace; `flock` + atomic rename + CAS protect against concurrent corruption and double-claiming, not hostile same-UID adversaries.
- Remote server MUST refuse non-loopback TCP binds unless `--token` / `SWARMA_BOARD_TOKEN` is explicitly set (fail-closed) and MUST compare bearer tokens in constant time (`crypto/subtle.ConstantTimeCompare`).
- All project IDs (`^[a-z0-9][a-z0-9_-]{0,63}$`) and resource paths MUST be validated against traversal and symlinks before any filesystem access. Request JSON and resource payloads are strictly bounded (16 MiB).

## 6. Conformance Matrix

| ID | Verification Area | Target |
| --- | --- | --- |
| C1 | CRUD, hierarchy, 6-state lifecycle, labels, repo/branch/commit fields | Local + Remote HTTP + Remote Unix |
| C2 | DAG edges, cycle rejection (Tarjan SCC), blocked guards, delete protection | Local + Remote HTTP + Remote Unix |
| C3 | Frontier ordering, topological phases, critical path, diagnose problems | Local + Remote HTTP + Remote Unix |
| C4 | Atomic `claim`/`release` + CAS `--if-match` under concurrent goroutines & processes | Local + Remote HTTP + Remote Unix |
| C5 | Managed file blobs (SHA-256 round-trip, traversal refusal) + link attachments | Local + Remote HTTP + Remote Unix |
| C6 | Board auto-discovery across nested sub-repos & linked Git worktrees | Local CLI |
| C7 | Non-loopback token enforcement, bearer auth, export/import round-trip | Remote Server + CLI |
| C8 | `haligward skill check .` + isolated `haligward` profile install & execution | Haligward Packaging |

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

