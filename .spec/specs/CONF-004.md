<!-- axiloom-spec-sync: key=CONF-004 type=conformance state=accepted rev_no=3 rev_id=rev_hwzxqiqcfjzfe7zo5ycyuvoe6y -->

> **Key:** `CONF-004` · **Type:** `conformance` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r3` (`rev_hwzxqiqcfjzfe7zo5ycyuvoe6y`)
> **Grounded On:** [SPEC-005](./SPEC-005.md)

# CONF-004: CLI & Haligward v8 Skill Executable Conformance Suite

## 1. Governing Specification & Entrypoints

- **Governs:** `SPEC-005` (`AB-CLI-001` through `AB-CLI-011`)
- **Primary Test Paths:**
  - `tools/agentic-board/internal/cli/cli_test.go`
  - Real-Seam smoke harness against staged `agentic-board` and `agentic-board-server` arm64 binaries
  - Haligward skill validator (`haligward skill check .`)
- **Runners:**
  - `go test -race -count=1 ./internal/cli`
  - Bounded native fuzzer (`-fuzztime=15s`): `FuzzCLIParse` (`internal/cli`)
  - Native Go mutation gate: `go run ./cmd/mutgate` (100% mutant kill-rate required; `0` survivors)
  - `haligward skill check .` + brand hygiene scan (`0` legacy pre-reboot brand hits in tracked files)

## 2. Positive & Negative / Anti-Vacuity Vector Matrix

| Vector | Rules | Positive Case (Anti-Vacuity Witness) | Negative / Exact Refusal Case |
| --- | --- | --- | --- |
| `V1-Commands-Flags-Presence` | `AB-CLI-001..004` | All 25 commands/subcommands + `get`/`ls` aliases; global/env/discovery precedence (`AGENTIC_BOARD_*`); local `--project` identity match check; `--` literal separator; `status --commit --note --author` atomic bump; `update --desc= --parent=` clear; `--if-match 7` / `rev-7` / `"rev-7"` | Syntactically malformed invocations fail with exit `2` and ZERO discovery/provider calls: extra dashes `---desc`; explicit empty `--store=""`, `init --dir=""`, `init --project=""`, `claim --note=""`, `release --note=""`, `status --note=""`, `resource get -o=""`; bare `update TASK-001` (0 flags); `plan --phase 1 --critical-path`; `list --blocked --unblocked`; `--if-match '"7"'` / `bad`. Separately, a syntactically valid `--project` mismatch against a local store fails post-open / pre-mutation with exit `2` and ZERO mutations |
| `V2-Exits-Output-Files` | `AB-CLI-005..007` | Exit `0` success & help; `--json` stdout/stderr objects; `cell()` replaces `ESC`/`\n`/control chars in text mode; `export FILE` & `resource get -o FILE` atomic temp+sync+rename+dir-sync; `show` revision-consistent child rollup (propagating `List` errors); `resource get` stdout emits raw bytes even under `--json` | Exit `1` (`storage_error`, `transport_error`, `payload_too_large`, `unusable_plan`, `unhealthy_board`), exit `2` (`invalid_*`, usage), exit `3` (`unauthorized`, `forbidden`), exit `4` (`not_found`, `already_*`, `blocked`, `dependency_*`, `revision_conflict`); `import` >32 MiB -> exit `1` `payload_too_large`; unusable `plan` (retaining full phases/cycles/problems) & unhealthy `diagnose` emit report to stdout AND exact sentinel error to stderr before exit `1` |
| `V3-Skill-Branding-RealSeam` | `AB-CLI-008..011` | `haligward skill check .` (`ok:true`, `issues:[]`, `quick_validate:0`) PLUS independent manifest assertions (exact command names `agentic-board`/`agentic-board-server`, `build_roots: ["tools/agentic-board"]`, includes, `cmd/mutgate/**` exclusion, `AGENTIC_BOARD_*` env caps, stdlib-only `go.mod`); canonical `Makefile build` produces standalone arm64 binaries; Real-Seam smoke verifies localfs multi-worktree flow, HTTP auth positive, Unix socket flow, resource attach/get, plan/frontier/diagnose | Tracked path + content brand hygiene scan -> `0` legacy hits; zero third-party deps in `go.mod`; Real-Seam HTTP missing/wrong token -> exit `3` `unauthorized`; Real-Seam stale `--if-match` -> exit `4` `revision_conflict`; Real-Seam blocked claim -> exit `4` `blocked` |

## 3. Bounded Fuzz & 100%-Kill Mutation Targets

- **Fuzz Targets:** `FuzzCLIParse` (`internal/cli`) fuzzing argument slice parsing (`parse` + `--if-match` parser) for zero panics and strict dash/flag invariants.
- **Mutation Targets (`mutgate` — 100% kill-rate):**
  1. `internal/cli/flags.go`: exact `--` prefix check (killing `---flag` acceptance); `--` literal stop guard.
  2. `internal/cli/commands.go`: empty flag-presence guards (`init --dir=""`, `claim --note=""`, `release --note=""`, `plan --phase --critical-path`, bare `update` 0-flag refusal).
  3. `internal/cli/cli.go`: `--store=""` explicit-empty refusal; `--if-match` strict parser.
  4. `internal/model/errors.go`: `ExitCode` mapping across `0|1|2|3|4`.

## 4. Approximation & Boundary Ledger

- Exhaustive command/flag/error matrix runs fast in-process against a deterministic fake `DataProvider`, while real OS locks, Git worktrees, real HTTP/Unix daemons, and Haligward manifest validation are verified in the Real-Seam smoke gate on the compiled release binaries.
- Live `~/.local/bin/` cutover is out of scope for CI/PR verification and is staged cleanly as `.staged-dir167` binaries for operator/CTO promotion.
