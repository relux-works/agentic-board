---
name: agentic-board
description: Maintain a project task DAG, coordinate dependency-aware Git worktree development, and track reviewed changes across one or more repositories.
---

# Agentic Board

Use `agentic-board` to track work, dependencies, ownership, and delivery. One Lead
owns the DAG for each project. Put the local `.agentic-board/` at the repository
root for a single repo or at the product root above sibling repositories such
as `backend/` and `frontend/`. Use `--repo` to identify the repository each
element belongs to and `--blocked-by` to express dependencies across repos.
For a shared server project, use the same project ID and remote store across
all worktrees.

## Agent-Facing API (`q`, `m`, `grep`)

Agents can also operate token-efficiently over the same unified `DataProvider`
using three self-describing commands backed by `agentquery`:

- `agentic-board q 'schema()'` — discover operations, fields, presets, mutations, and guide topics
- `agentic-board q 'guide(topic="worktree-workflow")'` — progressive operating playbooks
- `agentic-board q 'summary(); frontier(take=10)'` — semicolon-batched structured reads with field projection
- `agentic-board m 'claim(TASK-001, by="w1"); note(TASK-001, text="Started")'` — fail-stop batched writes honoring `--if-match`, `--dry-run`, and `--confirm`
- `agentic-board grep 'pattern' --file '*.md' -i -C 1` — scoped full-text search across elements, notes, and text resources (local & remote parity)

## Lead

1. Use `agentic-board info` to confirm the target. Add tasks with acceptance
   criteria and link each dependent to its prerequisite with
   `agentic-board link <ID> --blocked-by <BLOCKER_ID>`.
2. Attach shared specs, fixtures, and contracts with `resource add` for exact
   file content or `resource link` for a URI or repo-relative path.
3. Check `agentic-board frontier` for work ready to claim and
   `agentic-board plan --active` for phases and the critical path. Run
   `agentic-board diagnose` when the plan reports a problem.
4. Delegate independent work through an external agent runtime or session host
   when needed. Never spawn workers through `agentic-board`.

## Workers and delivery

1. Use one isolated Git worktree and branch per feature or task. Create it with
   `git worktree add -b <branch> <path>` in the task's repository.
2. From that worktree, use the provider's atomic operation
   `agentic-board claim <ID> --by <worker> --branch <branch>`. Proceed after the
   claim succeeds. Re-read the board after a conflict.
3. Implement the task, run its tests, and update progress as needed with
   `agentic-board check <ID> done <N>` and
   `agentic-board note <ID> "<text>" --author <worker>`. Create a signed commit
   with `git commit -S`, then mark
   `agentic-board status <ID> review --commit <sha> --note "<summary>" --author <worker>`.
4. Review and merge cleanly using the repository's normal Git workflow. Record
   the landed commit with `agentic-board status <ID> done --commit <sha>`.
   If handing back unfinished work, use `release` and leave a note as needed.

See the [CLI reference](references/cli.md) and the
[multi-repo walkthrough](references/workflow.md).
