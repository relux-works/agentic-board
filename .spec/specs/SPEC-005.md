<!-- spec-sync: key=SPEC-005 type=spec state=accepted rev_no=10 rev_id=rev_tm752kd2utxluw2r33shixowaa -->

> **Key:** `SPEC-005` · **Type:** `spec` · **State:** `accepted` · **Support:** `supported` · **Revision:** `r10` (`rev_tm752kd2utxluw2r33shixowaa`)
> **Grounded On:** [AXIOM-001](./AXIOM-001.md)
> **Supports:** [CONF-004](./CONF-004.md)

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
