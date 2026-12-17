<!-- axiloom-spec-sync: key=SPEC-005 type=spec state=accepted rev_no=3 rev_id=rev_wt4dgeskpddixxdbm5745yoas4 -->

> **Key:** `SPEC-005` · **Type:** `spec` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r3` (`rev_wt4dgeskpddixxdbm5745yoas4`)
> **Grounded On:** [AXIOM-001](./AXIOM-001.md)
> **Supports:** [CONF-004](./CONF-004.md)

# SPEC-005: CLI & Haligward v8 Skill Contract

## 1. Abstract, Scope & Non-Goals

This specification defines the `agentic-board` CLI command surface, configuration precedence, strict flag parsing and flag-presence rules, exit-code contract, JSON and terminal-safe text formatting, atomic CLI file I/O, Haligward schema-8 skill manifest (`agent-skill.json`), root `SKILL.md` + `references/` documentation, canonical `Makefile` entrypoints, and complete brand/packaging hygiene.

**Scope:** `cmd/agentic-board`, `internal/cli`, `agent-skill.json`, `SKILL.md`, `README.md`, `references/cli.md`, `references/workflow.md`, and `Makefile`.

**Explicit Non-Goals (Out of Scope):**
- Hosting agent sessions, spawning worker processes, storing model policies, or scheduling tasks (external agent runtimes and supervised session hosts are strictly out of scope and referenced only as external callers).
- Legacy pre-reboot binary names, legacy environment variables, legacy config/store paths, or compatibility symlinks (zero legacy tails permitted).
- Domain engine internals (`SPEC-001`), localfs storage internals (`SPEC-003`), and HTTP/Unix wire internals (`SPEC-004`).

## 2. Terminology & Numbered Rule Inventory

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHOULD", and "MAY" in this document are to be interpreted as described in BCP 14 (RFC 2119, RFC 8174). Every rule is tagged `decided` or `open`; implementations MUST fail closed on any `open` rule.

- **`AB-CLI-001` [decided] — Complete Command Surface:** `agentic-board` MUST implement exactly the following commands (aliases in parentheses): `init`, `info`, `add`, `show` (`get`), `list` (`ls`), `update`, `status`, `claim`, `release`, `link`, `unlink`, `note`, `check`, `rm`, `resource add`, `resource link`, `resource list`, `resource get`, `resource rm`, `frontier`, `plan`, `diagnose`, `export`, `import`, `version`. Global flags (`--store`, `--project`, `--token`, `--if-match`, `--json`, `-h`/`--help`) MAY appear before or after the command.
- **`AB-CLI-002` [decided] — Configuration Precedence & Local Project Identity Verification:**
  - Store: `--store` flag > `AGENTIC_BOARD_STORE` env > `localfs.Discover(cwd)` (searching `.agentic-board.json`, `.agentic-board/`, and linked Git worktree common repo).
  - Project: `--project` flag > `AGENTIC_BOARD_PROJECT` env > discovered `Project` (or `projectFromDir(cwd)` on `init` when omitted). When an explicit project is selected (via `--project`, `AGENTIC_BOARD_PROJECT`, or `.agentic-board.json`) against a local store, the CLI MUST verify `info.Project == selectedProject` before executing mutations and fail closed with exit `2` (`invalid_request`) on mismatch.
  - Token: `--token` flag > `AGENTIC_BOARD_TOKEN` env.
  - Note author (for `note` and `status --note`): `--author` flag > `AGENTIC_BOARD_AUTHOR` env > `USER` env.
- **`AB-CLI-003` [decided] — Pre-Open Flag Parsing & Presence Semantics:**
  - All command-specific flag presence, choice, and mutual-exclusivity checks MUST execute BEFORE board discovery or opening any provider so malformed invocations ALWAYS exit `2` with zero provider calls.
  - Long flags MUST start with exact `"--"` (never `"---"` or more dashes); short flags are strictly `-h` and `-o`. `--` terminates flag parsing so subsequent tokens are literal positional arguments. Unknown flags or missing flag values MUST fail with exit `2`.
  - The parser MUST distinguish omitted vs explicitly provided empty values (`valuePtr(name) != nil`):
    - Explicit empty `--store=""`, `init --dir=""`, `init --project=""`, `claim --note=""`, `release --note=""`, `status --note=""`, `resource get -o=""`, `add --priority=""`, `list --type=""`, `list --status=""`, `frontier --type=""` MUST fail with exit `2` (`invalid_request`).
    - Explicit `--token=""` overrides `AGENTIC_BOARD_TOKEN` to empty (allowing unauthenticated local/Unix override).
    - `update` MUST accept explicit `--field=` to clear optional text fields (`desc`, `ac`, `parent`, `repo`, `assignee`, `branch`, `commit`), reject `--title=`, `--status=`, `--priority=` with exit `2`, and reject bare `update <ID>` with zero update flags with exit `2`.
    - `status` MUST accept `--commit`, `--note`, and `--author`, applying status + optional commit + optional note atomically in one `Update` call.
    - Mutually exclusive flags MUST fail with exit `2`: `list --blocked --unblocked`, `plan --phase N --critical-path`, and `resource add` specifying more than one source among `<file-path>`, `--content`, `--stdin`.
- **`AB-CLI-004` [decided] — Strict `--if-match` Grammar:** `--if-match` MUST accept only `<uint64>`, `rev-<uint64>`, or `"rev-<uint64>"`. Quoted bare integers (`"7"`), negative numbers, non-digits, empty string, or uint64 overflow MUST fail with exit `2` (`invalid_request`).
- **`AB-CLI-005` [decided] — Deterministic Exit Codes:**
  - `0`: command succeeded (`--help` and no-args help also exit `0`).
  - `1`: `storage_error`, `transport_error`, `unavailable`, `payload_too_large`, `unusable_plan`, `unhealthy_board`, or untyped internal error.
  - `2`: usage error, bad config, `invalid_request`, `invalid_parent`, `invalid_resource`.
  - `3`: `unauthorized`, `forbidden`.
  - `4`: `not_found`, `already_exists`, `already_claimed`, `blocked`, `dependency_cycle`, `dependency_conflict`, `revision_conflict`.
- **`AB-CLI-006` [decided] — Structured `--json` & Sanitized Text Output:**
  - With `--json`, stdout receives a single JSON object (HTML escaping disabled) and errors write a single `model.Error` JSON object to stderr.
  - In text mode, every rendered table/field value MUST neutralize all Unicode control characters (including `ESC` `\x1b`, CR, LF, NUL, and C1 control codes `U+0080..U+009F`) via `cell()` so untrusted element titles/notes cannot inject terminal escape sequences or break columns.
  - `export -` ALWAYS emits raw snapshot JSON to stdout; `resource get <ID> <name>` to stdout (or `-o -`) ALWAYS emits raw payload bytes (even when `--json` is passed).
  - Unusable `plan` and unhealthy `diagnose` MUST write the full structured/text report (without discarding phase/problem/cycle details on unusable plans) to stdout BEFORE writing the exact `unusable_plan` / `unhealthy_board` error to stderr and exiting `1`.
  - `show` on an `epic` or `story` MUST include child elements rollup (`children` in JSON, `CHILDREN X/Y done` table in text) when children exist, propagating `List` errors (never silently swallowing them) and re-reading once if `Get` and `List` observe different revisions so rollups remain revision-consistent.
- **`AB-CLI-007` [decided] — Safe Atomic File Output & Bounded Import:**
  - `export <FILE>` and `resource get <ID> <name> -o <FILE>` MUST write atomically via same-directory temp file `.agentic-board-*` (mode `0600`) -> `f.Sync()` -> `f.Close()` -> `os.Rename` -> parent dir `Sync()` so partial files never appear on failure.
  - `import <FILE|->` MUST cap JSON input at `MaxSnapshotBytes` (`32 MiB`) via `io.LimitReader`, rejecting oversized inputs with `payload_too_large` (exit `1`), and reject `null`, non-object, or trailing tokens with `invalid_request` (exit `2`).
- **`AB-CLI-008` [decided] — Zero Legacy Branding & Public Hygiene:**
  - Module path MUST be `github.com/relux-works/agentic-board` under `tools/agentic-board/` with ZERO third-party Go dependencies (`go.mod` contains only `module` and `go 1.25.5`).
  - Binaries MUST be `agentic-board` and `agentic-board-server`; store `.agentic-board/`; config `.agentic-board.json`; env vars `AGENTIC_BOARD_{STORE,PROJECT,TOKEN,AUTHOR,DATA_DIR,LISTEN,UNIX_SOCKET}`.
  - Tracked repository files MUST contain zero legacy pre-reboot brand references, zero personal handles, zero local hostnames, and zero local home paths.
- **`AB-CLI-009` [decided] — Haligward v8 Skill Manifest (`agent-skill.json`):**
  - `schema_version`: `8`, `runtime_roots`: `[]`, `build_roots`: `["tools/agentic-board"]`.
  - `files.include`: `["SKILL.md", "agent-skill.json", "references/**", "tools/agentic-board/**"]`.
  - `files.exclude`: `["**/*_test.go", "tools/agentic-board/cmd/mutgate/**"]`.
  - `capabilities`: `network: ["127.0.0.1", "localhost"]`, `filesystem: "repo"`, `exec: ["git"]`, `env_read`: `["AGENTIC_BOARD_STORE", "AGENTIC_BOARD_PROJECT", "AGENTIC_BOARD_TOKEN", "AGENTIC_BOARD_AUTHOR", "AGENTIC_BOARD_DATA_DIR", "AGENTIC_BOARD_LISTEN", "AGENTIC_BOARD_UNIX_SOCKET", "USER"]`.
  - `commands`: `agentic-board` (`build`, `go-v1`, `tools/agentic-board/cmd/agentic-board`) and `agentic-board-server` (`build`, `go-v1`, `tools/agentic-board/cmd/agentic-board-server`). `dependencies`: `{}`.
  - MUST pass `haligward skill check .` with `ok: true`, `issues: []`, `quick_validate: 0`.
- **`AB-CLI-010` [decided] — Skill Docs & Lead-Per-Project Worktree Contract:** Root `SKILL.md` (`name: agentic-board`), `references/cli.md`, `references/workflow.md`, and `README.md` MUST document Lead-per-project DAG ownership, single-repo & multi-repo product roots, isolated Git worktrees, atomic `claim`/`release`/`status --note`, signed commits, and explicit non-ownership of external agent runtimes/session hosts.
- **`AB-CLI-011` [decided] — Canonical `Makefile` Entrypoints:** `Makefile` MUST expose `build` (compiles `bin/agentic-board` and `bin/agentic-board-server` with `-mod=readonly`), `vet`, `test`, `fuzz`, `mutate`, `skill-check`, and `spec-sync`.

## 3. CLI Command Lifecycle & Output Contract

```text
os.Args[1:]
  -> parse(): single-pass flag/positional split honoring `--` & exact `--`/`-o`/`-h`
  -> help short-circuit (exit 0) | --if-match validation (exit 2) | arity & command flag presence/choice/exclusivity validation (exit 2, ZERO discovery/provider calls)
  -> local-only short-circuits: `version` (without --remote), `init`
  -> target(): --store > AGENTIC_BOARD_STORE > Discover(cwd); --project > AGENTIC_BOARD_PROJECT > discovered
  -> open(): LocalProvider (localfs.Open) or RemoteProvider (remote.NewClient); for local store with explicit project selection, verify info.Project == project BEFORE executing any mutation (exit 2 on mismatch)
  -> execute(): invoke DataProvider -> format JSON or sanitized text
  -> closeProvider(): propagate Close error if command succeeded -> map to ExitCode (0|1|2|3|4)
```

## 4. Closed CLI, Config, Manifest & Exit-Code Contract

| Command | Positional Args | Command Flags |
| --- | --- | --- |
| `init` | *(0)* | `--dir PATH` (local only) |
| `info`, `diagnose` | *(0)* | *(none)* |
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
| `version` | *(0)* | `--remote` |

## 5. Honest Threat Model & Security Invariants

- **Terminal Injection Defense:** Text rendering passes all user-supplied strings through `cell()` to neutralize ANSI `ESC` and control sequences before writing to stdout/stderr.
- **Secret Hygiene:** `--token` / `AGENTIC_BOARD_TOKEN` values MUST NEVER be echoed to stdout, stderr, `info`, or `board.json`.
- **Offline Supply-Chain Integrity:** Haligward `go-v1` builds strictly offline with zero third-party Go modules and `-mod=readonly`, excluding test and mutation harness files from packaged skill archives.

## 6. Conformance Matrix & Verification Gates

| Vector ID | Governing Rules | Positive & Negative Verification | Execution Target |
| --- | --- | --- | --- |
| `CONF-004-V1` | `AB-CLI-001..004` | Every command & alias, global/env/discovery precedence, `---flag` refusal, explicit empty flag-presence refusals (`--store=""`, `--dir=""`, `--project=""`, `--note=""`, `-o=""`), `status --author`, `update` bare refusal & `--field=` clear, `--phase`+`--critical-path` refusal, `--if-match` grammar | `internal/cli` |
| `CONF-004-V2` | `AB-CLI-005..007` | Exit codes `0\|1\|2\|3\|4`, JSON stdout/stderr schemas, `ESC`/control-char neutralization in text mode, atomic `export`/`resource get -o`, bounded `import` >32 MiB refusal, `plan` unusable & `diagnose` unhealthy stdout+stderr+exit 1 | `internal/cli` |
| `CONF-004-V3` | `AB-CLI-008..011` | `haligward skill check .` (`0` issues), zero legacy pre-reboot brand references in tracked files, canonical `Makefile` build + Real-Seam smoke on arm64 binaries (`localfs` multi-worktree, HTTP auth positive/401, Unix socket, CAS exit 4) | Real-Seam Smoke + Haligward |

**Verification Gates (`CONF-004`):** `go vet ./...`, `go test -race -count=1 ./internal/cli`, bounded native fuzzer `FuzzCLIParse`, targeted native Go mutation gate (`mutgate`, 100% kill-rate on flag-dash parsing, empty-flag presence guards, `--if-match` parser, and exit-code mapping), `haligward skill check .`, and Real-Seam staged-binary smoke.

**Approximation Ledger:** CLI unit tests run against an in-memory `DataProvider` fixture for exhaustive flag/error matrix coverage, while real-binary E2E behavior over real OS locks, HTTP, Unix sockets, Git worktrees, and Haligward manifest validation is verified by the Real-Seam smoke gate.
