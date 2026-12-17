<!-- axiloom-spec-sync: key=CONF-004 type=conformance state=accepted rev_no=4 rev_id=rev_njnbvbmlvm5kifhg4myx6pw35u -->

> **Key:** `CONF-004` · **Type:** `conformance` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r4` (`rev_njnbvbmlvm5kifhg4myx6pw35u`)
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
| `V2-Exits-Output-Files` | `AB-CLI-005..007` | Exit `0` success & help; `--json` stdout/stderr objects; `cell()` and compact text sanitizer replace `ESC`/control chars; `export FILE` & `resource get -o FILE` atomic temp+sync+rename+dir-sync; `show` revision-consistent child rollup (propagating `List` errors); `resource get` stdout emits raw bytes even under `--json` | Exit `1` (`storage_error`, `transport_error`, `payload_too_large`, `unusable_plan`, `unhealthy_board`), exit `2` (`invalid_*`, usage), exit `3` (`unauthorized`, `forbidden`), exit `4` (`not_found`, `already_*`, `blocked`, `dependency_*`, `revision_conflict`); `import` >32 MiB -> exit `1` `payload_too_large`; unusable `plan` (retaining full phases/cycles/problems) & unhealthy `diagnose` emit report to stdout AND exact sentinel error to stderr before exit `1` |
| `V3-Skill-Branding-RealSeam` | `AB-CLI-008..011` | `haligward skill check .` (`ok:true`, `issues:[]`, `quick_validate:0`, `"skill":"agentic-board"`) PLUS independent manifest assertions (`schema_version: 9`, `"name": "agentic-board"`, exact command names `agentic-board`/`agentic-board-server`, `build_roots: ["tools/agentic-board"]`, includes, `cmd/mutgate/**` exclusion, `AGENTIC_BOARD_*` env caps, `go.mod` permitting ONLY first-party `agentquery v1.8.0` with zero third-party runtime imports); canonical `Makefile build` produces standalone arm64 binaries; Real-Seam smoke verifies localfs multi-worktree flow, HTTP auth positive, Unix socket flow, `q`/`m`/`grep`/`schema()`/`guide()`, resource attach/get, plan/frontier/diagnose | Tracked path + content brand hygiene scan -> `0` legacy hits; zero third-party runtime imports (`cobraext` forbidden); Real-Seam HTTP missing/wrong token -> exit `3` `unauthorized`; Real-Seam stale `--if-match` -> exit `4` `revision_conflict`; Real-Seam blocked claim -> exit `4` `blocked` |
| `V4-AgentFacingAPI-Parity` | `AB-CLI-012..014` | Identical outputs across `LocalProvider`, `RemoteProvider (HTTP)`, and `RemoteProvider (Unix)` for: `q 'schema()'`, `q 'guide()'`, `q 'guide(topic="worktree-workflow")'`, `q 'list(status=open, sort_priority=asc, skip=0, take=5) { overview }'`, `q 'distinct(status); count(type=task); summary(); frontier(); plan(); diagnose(); resources(TASK-001)'`, `m 'create(type=task, title="A"); create(type=task, title="B")' --if-match N` (chained CAS advancing `N -> N+1 -> N+2`), `m 'delete(TASK-001)' --dry-run`, `m 'delete(TASK-001)' --confirm`, `grep 'pattern' --file '*.md' -i -C 1` (compact & JSON, including text file resources and ESC neutralization) | `q 'delete(TASK-001)'` refused pre-execution (exit `2`, zero mutations); `m 'list()'` refused pre-execution (exit `2`); `q 'list(bogus=1)'` refused (`VALIDATION_ERROR`, exit `2`); `q 'guide(topic="missing")'` refused (`NOT_FOUND`, exit `4`); `m 'create(type=bogus, title="x")'` returns `MutationResult{ok:false}` with `code:"INVALID_VALUE"`, `allowed_values`, `hint` and exit `2`; `m 'create(...); delete(TASK-001)'` without `--confirm` fails BEFORE statement 1 with exit `2` and ZERO mutations; `m` with stale `--if-match` returns `revision_conflict` and exit `4` (and mid-batch concurrent bump fails statement 2 with `revision_conflict`); `grep '[invalid'` / negative `-C -1` / pattern >1024 B fails pre-open exit `2` with zero provider calls; binary file resource containing NUL bytes is skipped cleanly |

## 3. Bounded Fuzz & 100%-Kill Mutation Targets

- **Fuzz Targets:**
  - `FuzzCLIParse` (`internal/cli`): fuzzes argument slice parsing (`parse` + `--if-match` parser) for zero panics and strict dash/flag invariants.
  - `FuzzAgentQueryDSL` (`internal/agentapi`): fuzzes `q` query parsing/validation, `m` mutation parsing/validation + destructive AST inspection, and `grep` pattern/glob validation for zero panics, zero accidental mutation execution through `q`, and deterministic refusal codes.
- **Mutation Targets (`mutgate` — 100% kill-rate):**
  1. `internal/cli/flags.go`: exact `--` prefix check (killing `---flag` acceptance); `--` literal stop guard.
  2. `internal/cli/commands.go`: empty flag-presence guards (`init --dir=""`, `claim --note=""`, `release --note=""`, `plan --phase --critical-path`, bare `update` 0-flag refusal).
  3. `internal/cli/cli.go`: `--store=""` explicit-empty refusal; `--if-match` strict parser.
  4. `internal/model/errors.go`: `ExitCode` mapping across `0|1|2|3|4`.
  5. `internal/agentapi/engine.go`: `q` read-only guard (refusing mutation statements); `m` write-only guard; destructive `--confirm` pre-execution AST guard; batched CAS `--if-match` advancement guard.
  6. `internal/agentapi/grep.go`: invalid regex / pattern-length / binary-NUL skip guard.

## 4. Approximation & Boundary Ledger

- Exhaustive command/flag/error matrices run fast in-process against deterministic fixtures, while full 22-method + `q`/`m`/`grep`/`schema()`/`guide()` differential parity across real `localfs`, loopback HTTP, and Unix-domain sockets runs in `internal/conformance`, and real OS locks, Git worktrees, and Haligward schema-9 manifest validation are verified in the Real-Seam smoke gate on the compiled release binaries.
- Live `~/.local/bin/` cutover is out of scope for CI/PR verification and is staged cleanly as `.staged-dir167` binaries for operator/CTO promotion.
