# CLI reference

Global flags may appear before or after the command. Use `--` before positional
text that begins with a dash. Quote multiword titles, notes, and descriptions.

## Select a board

| Setting | Resolution |
| --- | --- |
| Store | `--store`, then `AGENTIC_BOARD_STORE`, then auto-discovery |
| Project | `--project`, then `AGENTIC_BOARD_PROJECT`, then the discovered project |
| Token | `--token`, then `AGENTIC_BOARD_TOKEN` |
| Note author | `--author`, then `AGENTIC_BOARD_AUTHOR`, then `USER` |

A directory store uses local files (`.agentic-board/`). An `http://`, `https://`,
or `unix://` store connects to `agentic-board-server`. For auto-discovery, the
CLI checks parent directories for `.agentic-board.json` or an initialized
`.agentic-board/`. In a linked Git worktree it also searches upward from the
common repository root. A config can specify
`{"store":"unix:///tmp/board.sock","project":"product"}`. Relative store paths
in a config are relative to that config's directory. Confirm the resolved target
with `info`.

`init` uses the selected store or creates `.agentic-board/` in the current
directory. Use `--dir` to choose a local destination. For a remote store it
creates a project on the selected server. The default project ID is derived
from the current directory name.

## Commands

| Command | Common options |
| --- | --- |
| `init`, `info` | `init --project ID --dir PATH`, `info --json`, `info --revision` (bare integer revision for `--if-match $(agentic-board info --revision)`; mutually exclusive with `--json`) |
| `add TYPE "Title"` | `--parent ID --desc TEXT --ac TEXT --priority high --repo NAME --label A,B --blocked-by ID1,ID2 --check TEXT`; repeat `--check` |
| `show ID` or `get ID` | Notes, checklist, child rollup (for epic/story), resources, revision |
| `list` or `ls` | `--type TYPE --status STATUS --parent ID --repo NAME --assignee WORKER --label LABEL --blocked --search TEXT`; `--unblocked` for the opposite filter |
| `update ID` | `--title TEXT --desc TEXT --ac TEXT --status STATUS --priority PRIORITY --parent ID --repo NAME --assignee WORKER --branch BRANCH --commit SHA --add-label A,B --rm-label C`; use `--field=` to clear optional text fields |
| `status ID STATUS` | `--commit SHA --note TEXT --author WORKER` |
| `claim ID --by WORKER` | `--branch BRANCH --note TEXT` |
| `release ID` | `--by WORKER --status open\|blocked --note TEXT`; defaults to `open` |
| `link ID --blocked-by BLOCKER` | Add a dependency from `ID` to its prerequisite |
| `unlink ID --blocked-by BLOCKER` | Remove that dependency |
| `note ID "Text"` | `--author WORKER` |
| `check ID add "Text"` | `check ID done\|undo\|rm INDEX`; indices start at 1 |
| `rm ID` | Delete an element |
| `resource add ID FILE` | Basename becomes the resource name; override with `--name NAME`. Use `--name NAME --content TEXT` or `--name NAME --stdin` for other inputs. |
| `resource link ID URI_OR_PATH` | `--name NAME --desc TEXT`; otherwise derives a name from the target |
| `resource list ID` | List attachment metadata |
| `resource get ID NAME` | Write the provider's payload (file bytes or link URI) to stdout or `-o FILE` |
| `resource rm ID NAME` | Remove an attachment |
| `frontier` | `--all` includes assigned work; narrow with `--type TYPE --repo NAME` |
| `plan [SCOPE_ID]` | `--active`, `--phase N` (1-based), or `--critical-path` (mutually exclusive with `--phase`) |
| `diagnose` | Print cycles, problems, and warnings |
| `export FILE_OR_DASH`, `import FILE_OR_DASH` | Transfer a JSON snapshot with attachment bytes; `-` means stdout or stdin |
| `q '<query>'` | Layer-1 Query DSL (`schema()`, `guide()`, `get`, `list`, `count`, `distinct`, `summary`, `frontier`, `plan`, `diagnose`, `resources`); `;` batching; `--format compact\|llm\|json` (default `compact`, or `json` with `--json`) |
| `m '<mutation>'` | Layer-3 Mutation DSL (`create` with optional `checks=[...]`, `update`, `status`, `claim`, `release`, `link`, `unlink`, `note`, `check`, `delete`, `remove_resource`); fail-stop `;` batching with chained `--if-match` CAS; crisp compact receipts in `compact`/`llm` mode (full element receipts under `--json` / `--format json`); optional `author="..."` on `note`/`status`/`claim`/`release`; `--dry-run`, `--confirm` (required for `delete`/`remove_resource`), `--author NAME`, `--format compact\|llm\|json` |
| `grep '<pattern>'` | Layer-2 scoped full-text RE2 regex search across elements, notes, and UTF-8 resources over `DataProvider` (local & remote parity); `--file GLOB`, `-i`/`--ignore-case`, `-C`/`--context N`, `--format compact\|llm\|json` |
| `version [--remote]` | Read client build info or the selected server's version (`--version` / `-version` is a top-level client alias supporting `--json`; cannot be combined with a subcommand or positional args) |

Types are `epic`, `story`, `task`, and `bug`. Statuses are `open`,
`in_progress`, `review`, `blocked`, `done`, and `cancelled`. Priorities are
`low`, `medium`, `high`, and `critical`.

`--json` writes structured command results to stdout and an error object with
`code`, `message`, and optional `details` to stderr. Snapshot exports to stdout
are always JSON. Resource downloads to stdout emit the raw payload.

## Server flags (`agentic-board-server`)

| Flag | Environment | Meaning |
| --- | --- | --- |
| `--data-dir PATH` | `AGENTIC_BOARD_DATA_DIR` | Directory holding per-project stores (`0700`, required) |
| `--listen ADDR` | `AGENTIC_BOARD_LISTEN` | TCP listen address (defaults to `127.0.0.1:8080` if neither listen nor unix socket is set) |
| `--unix-socket PATH` | `AGENTIC_BOARD_UNIX_SOCKET` | Unix domain socket path (mode `0600`) |
| `--token SECRET` | `AGENTIC_BOARD_TOKEN` | Bearer token (required for non-loopback `--listen`) |
| `--version` | *(none)* | Print server version and exit |

## Exit codes and recovery

| Exit | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Storage or transport failure, payload limit exceeded, unusable plan, or unhealthy diagnosis |
| 2 | Invalid arguments, configuration, or input |
| 3 | Unauthorized or forbidden |
| 4 | Missing element/project or a state conflict |

- `revision_conflict` — Refresh the affected facts and revision with `show` or
  `info`. Re-evaluate the write and use `--if-match REV` if it still applies.
- `already_claimed` — Check the assignee with `show`. Coordinate a handoff or
  choose other work from `frontier`.
- `blocked` — Inspect `blocked_by` with `show` and use `plan --active` to
  see prerequisites. Resolve them before claiming or advancing the dependent.
- An unusable plan (`unusable_plan`) and an unhealthy diagnosis
  (`unhealthy_board`) print their full findings before exiting 1. Read stdout
  for the cycles or problems.
- `status --note` applies the status, optional commit SHA, and note atomically
  in one revision bump (and honors `--if-match REV` and `--author`).
