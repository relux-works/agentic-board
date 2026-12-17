<!-- axiloom-spec-sync: key=AXIOM-001 type=axiom state=accepted rev_no=3 rev_id=rev_bjt55vxmdrg3lgsfmiigufwlhy -->

> **Key:** `AXIOM-001` · **Type:** `axiom` · **State:** `accepted` · **Support:** `supported` · **Revision:** `r3` (`rev_bjt55vxmdrg3lgsfmiigufwlhy`)
> **Supports:** [SPEC-001](./SPEC-001.md), [SPEC-003](./SPEC-003.md), [SPEC-004](./SPEC-004.md), [SPEC-005](./SPEC-005.md)

# AXIOM-001: Lightweight Product-Level DAG & Dual-Mode DataProvider Principle

## Statement

Agentic Board (`github.com/relux-works/agentic-board`) MUST exist solely as a lightweight, stdlib-only Go 1.25.5+ project-management DAG tool and Lead-per-project Haligward v8 skill for coordinating work across one or more repositories and parallel Git worktrees behind a single unified `DataProvider` contract.

## Core Axioms

1. **Single Purpose (Zero Session, Spawn, or Scheduler Bloat):** Agentic Board owns project DAG state (`epic`, `story`, `task`, `bug`), dependency edges, notes, checklists, resource attachments, and deterministic planning (`frontier`, topological `plan`, critical path, `diagnose`). Agent runtimes, supervised session hosts, process spawners, schedulers, model registries, and profile curators are strictly out of scope and MAY be referenced only as abstract external callers.
2. **Unified `DataProvider` Abstraction (Strict Local + Remote Parity):** Storage topology is an implementation detail behind one minimal 22-method `DataProvider` interface. Local mode (`LocalProvider` over `.agentic-board/`) MUST operate out of the box on macOS and Linux with zero external daemons, using OS file locking (`flock`/`fcntl`), ordered atomic persistence without application-level WALs/journals, symlink-safe root containment (`os.Root` + `O_NOFOLLOW`), and optimistic CAS revisions. Remote mode (`RemoteProvider` + `agentic-board-server`) MUST expose the exact same semantic contract over loopback/authenticated HTTP and Unix-domain sockets (`0600`).
3. **Product-Level Multi-Repo Worktree Coordination:** One product-level board MUST cleanly coordinate multiple sibling repositories (for example, `backend/` and `frontend/`) with cross-repo `blocked_by` edges, optional `repo`/`branch`/`commit_sha` fields, shared file/link resource attachments, and zero-flag auto-discovery across nested subdirectories and linked Git worktrees.
4. **Lead-Per-Project Standard Dev Workflow:** One Lead owns the product DAG and shared contracts and delegates independent tasks to external workers operating in isolated Git worktrees using standard Git hygiene (signed commits, tests, review, clean merges). Agentic Board MUST NOT invent custom runtime orchestration or worker-launching ceremonies.
5. **Stdlib-Only Go & Evidence-First Verification:** Agentic Board MUST maintain zero third-party Go dependencies (`go.mod` stdlib-only), ship a valid schema-8 `agent-skill.json` + `SKILL.md` + `references/` buildable offline via Haligward `go-v1`, and verify all public contracts through executable Local-vs-Remote differential conformance suites, race-enabled deterministic tests (`< 30s`), bounded native Go fuzzers, targeted native Go mutation gates (100% kill-rate on critical guards), and Real-Seam CLI/daemon smoke tests.
