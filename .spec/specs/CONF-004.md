<!-- axiloom-spec-sync: key=CONF-004 type=conformance state=accepted rev_no=6 rev_id=rev_u3cd5kscxv5iqre77panqpenhq -->

> **Key:** `CONF-004` · **Type:** `conformance` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r6` (`rev_u3cd5kscxv5iqre77panqpenhq`)
> **Grounded On:** [SPEC-005](./SPEC-005.md)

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
| `V1-Commands-Flags-Presence` | `AB-CLI-001..004` | All 28 commands/subcommands + `get`/`ls` aliases; global/env/discovery precedence (`AGENTIC_BOARD_*`); local `--project` identity match check; `--` literal separator; `status --commit --note --author` atomic bump; `update --desc= --parent=` clear; `--if-match 7` / `rev-7` / `"rev-7"` | Syntactically malformed invocations fail with exit `2` and ZERO discovery/provider calls: extra dashes `---desc`; explicit empty `--store=""`, `init --dir=""`, `init --project=""`, `claim --note=""`, `release --note=""`, `status --note=""`, `resource get -o=""`, `q --format=""`, `m --format=""`, `grep --format=""`, `grep --file=""`; bare `update TASK-001` (0 flags); `plan --phase 1 --critical-path`; `list --blocked --unblocked`; `--json` + `--format compact`; `--if-match '"7"'` / `bad`. Separately, a syntactically valid `--project` mismatch against a local store fails post-open / pre-mutation with exit `2` and ZERO mutations |
| `V2-Exits-Output-Files` | `AB-CLI-005..007` | Exit `0` success & help; HTML-unescaped JSON (`<`, `>`, `&` unescaped) for ergonomic objects, single/batched `q`/`m`, and `grep` arrays; `cell()` and compact text sanitizer neutralize raw `ESC` (`\x1b[31m`) and C1 (`\u0085`) seeded in notes, descriptions, and text resources across standard text AND `q`/`m`/`grep` compact stdout/stderr while preserving `\n`/`\t`; `resource get` stdout emits exact raw bytes (including raw `ESC`) even under `--json`; atomic `export FILE` & `resource get -o FILE`; `show` revision-consistent child rollup | Exit `1` (`storage_error`, `transport_error`, `payload_too_large`, `unusable_plan`, `unhealthy_board`), exit `2` (`invalid_*`, usage), exit `3` (`unauthorized`, `forbidden`), exit `4` (`not_found`, `already_*`, `blocked`, `dependency_*`, `revision_conflict`); mixed-error batch precedence `1 > 3 > 4 > 2`; `import` >32 MiB -> exit `1` `payload_too_large`; unusable `plan` & unhealthy `diagnose` emit full report to stdout AND exact sentinel error to stderr before exit `1` |
| `V3-Skill-Branding-RealSeam` | `AB-CLI-008..011` | `haligward skill check .` (`ok:true`, `issues:[]`, `quick_validate:0`, `"skill":"agentic-board"`) PLUS independent manifest assertions (`schema_version: 9`, `"name": "agentic-board"`, exact command names `agentic-board`/`agentic-board-server`, `build_roots: ["tools/agentic-board"]`, includes, `cmd/mutgate/**` exclusion, `AGENTIC_BOARD_*` env caps, `go.mod` permitting ONLY first-party `agentquery v1.8.0` with zero third-party runtime imports); canonical `Makefile build` produces standalone arm64 binaries; Real-Seam smoke verifies localfs multi-worktree flow, HTTP auth positive, Unix socket flow, `q`/`m`/`grep`/`schema()`/`guide()`, resource attach/get, plan/frontier/diagnose | Tracked path + content brand hygiene scan -> `0` legacy hits; zero third-party runtime imports (`cobraext` forbidden); Real-Seam HTTP missing/wrong token -> exit `3` `unauthorized`; Real-Seam stale `--if-match` -> exit `4` `revision_conflict`; Real-Seam blocked claim -> exit `4` `blocked` |
| `V4-AgentFacingAPI-Parity` | `AB-CLI-012..014` | Identically seeded snapshots (via `Import` with fixed deterministic timestamps) verified against BOTH explicit expected values AND byte-identical peer equivalence across `LocalProvider`, `RemoteProvider (HTTP)`, and `RemoteProvider (Unix)` for: `q 'schema()'`, `q 'guide()'`, `q 'guide(topic="worktree-workflow")'`, `q 'list(repo=backend, status=open, sort_priority=asc, skip=0, take=5) { overview }'` (exact-case `repo`/`assignee`, case-insensitive `parent_id`), `q 'distinct(status); count(type=task); summary(); frontier(); plan(); diagnose(); resources(TASK-001)'`, `m 'create(type=task, title="A;B"); create(type=task, title="C")' --if-match N` (chained CAS `N -> N+1 -> N+2`), `m 'delete(TASK-001)' --dry-run` (0 mutations, CAS checked), `m 'delete(TASK-001)' --confirm` & `m 'remove_resource(TASK-001, name="notes.txt")' --confirm`, `grep 'pattern' --file '*.md' -i -C 1` (compact & JSON, exact `256 KiB` file resource matched, nonmatching `--file` issues 0 `ReadResource` calls) | Whole-batch read/write isolation across all 3 backends: `q 'list(); create(type=task, title="A")'`, `m 'create(type=task, title="A"); list()'`, and late unknown op/field refused pre-execution with exit `2` and 0 mutations; `q 'list(repo=Backend)'` returns empty on `repo="backend"` (exact match); `q 'list(bogus=1)'` -> `VALIDATION_ERROR` exit `2`; `q 'guide(topic="missing")'` -> typed `NOT_FOUND` + `available_topics` exit `4`; `m 'create(type=bogus, title="x")'` -> `INVALID_VALUE` + `allowed_values` + `hint` exit `2`; inline `m 'delete(TASK-001, dry_run=false)' --dry-run` & duplicate keys `m 'create(type=task, type=bug, title="x")'` refused pre-execution exit `2` with 0 mutations; destructive AST anti-vacuity: `m 'create(type=task, title="A;B"); delete(TASK-001)'` AND `m 'create(type=task, title="A;B"); remove_resource(TASK-001, name="notes.txt")'` without `--confirm` fail with confirmation-specific refusal, exit `2`, and unchanged revision/state; fail-stop CAS: `m 'update(TASK-999, title="X"); create(type=task, title="B")' --if-match N` fails stmt 1 (`not_found`), marks stmt 2 `SKIPPED`, leaves rev `N` unchanged, exits `4`; mid-batch concurrent bump fails stmt 2 with `revision_conflict` (`expected`/`actual` preserved); `grep`: invalid regex `[`, invalid glob `[`, empty pattern, pattern >1024 B, negative `-C -1` fail pre-open exit `2` with 0 provider calls; `256 KiB + 1` file skipped, `4 MiB` aggregate hard cap verified via instrumented reader asserting cumulative bytes consumed `<= 4 MiB` (charging inspected binary bytes and refusing >remaining before reading), invalid UTF-8 (`\xff\xfe`) without NUL and NUL-containing binary skipped, concurrent oversized replacement AND same-size revision-mismatch (`N -> N+1`) replacement skipped deterministically |

## 3. Bounded Fuzz & 100%-Kill Mutation Targets

- **Fuzz Targets:**
  - `FuzzCLIParse` (`internal/cli`): fuzzes argument slice parsing (`parse` + `--if-match` parser) for zero panics and strict dash/flag invariants.
  - `FuzzAgentQueryDSL` (`internal/agentapi`): fuzzes `q` query parsing/validation, `m` mutation parsing/validation + destructive/duplicate-key/inline-`dry_run` AST inspection, and `grep` pattern/glob validation for zero panics, zero accidental mutation execution through `q`, and deterministic refusal codes.
- **Mutation Targets (`mutgate` — 100% kill-rate):**
  1. `internal/cli/flags.go`: exact `--` prefix check (killing `---flag` acceptance); `--` literal stop guard.
  2. `internal/cli/commands.go`: empty flag-presence guards (`init --dir=""`, `claim --note=""`, `release --note=""`, `plan --phase --critical-path`, bare `update` 0-flag refusal).
  3. `internal/cli/cli.go`: `--store=""` explicit-empty refusal; `--if-match` strict parser.
  4. `internal/model/errors.go`: `ExitCode` mapping across `0|1|2|3|4`.
  5. `internal/agentapi/engine.go`: whole-batch `q` read-only guard; whole-batch `m` write-only guard; destructive `--confirm` AST guard; inline `dry_run` / duplicate-key refusal guard; fail-stop batched CAS `--if-match` advancement guard.
  6. `internal/agentapi/grep.go`: per-file `256 KiB` size cap guard; aggregate `4 MiB` total scan cap guard; binary NUL / invalid UTF-8 skip guard.

## 4. Approximation & Boundary Ledger

- Exhaustive CLI flag/error matrices run fast in-process against deterministic fixtures, while full 22-method + `q`/`m`/`grep`/`schema()`/`guide()` differential parity across real `localfs`, loopback HTTP, and Unix-domain sockets runs in `internal/conformance`, and real OS locks, Git worktrees, and Haligward schema-9 manifest validation are verified in the Real-Seam smoke gate on the compiled arm64 release binaries.
- Live `~/.local/bin/` cutover is out of scope for CI/PR verification and is staged cleanly as `.staged-dir167` binaries for operator/CTO promotion.
