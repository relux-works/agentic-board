<!-- axiloom-spec-sync: key=SPEC-001 type=spec state=accepted rev_no=1 rev_id=rev_rboiebvdrdz345wtyiwmmzfqfq -->

> **Key:** `SPEC-001` · **Type:** `spec` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r1` (`rev_rboiebvdrdz345wtyiwmmzfqfq`)
> **Grounded On:** [AXIOM-001](./AXIOM-001.md)
> **Supports:** [CONF-001](./CONF-001.md)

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
