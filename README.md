# agentic-board

Agentic Board tracks a project's work, dependencies, and delivery across Git
worktrees. One board can cover a single repository or a product workspace with
several repositories. The CLI exposes both ergonomic subcommands and a 3-layer
Agent-Facing API (`q`, `m`, `grep`, `schema()`, `guide()`) behind one unified
`DataProvider` contract against either a local zero-daemon directory
(`.agentic-board/`) or `agentic-board-server` reached over HTTP or a Unix socket.

## Quick start

Create a local board from the project root.

```sh
agentic-board init --project product
agentic-board add task 'Implement the API' --repo backend
agentic-board frontier
agentic-board plan --active
```

To share a remote board, start a server on a loopback address and create a
project through the CLI.

```sh
agentic-board-server --data-dir ./boards --listen 127.0.0.1:8642
```

In another terminal, run the same board commands against the remote target.

```sh
export AGENTIC_BOARD_STORE=http://127.0.0.1:8642
export AGENTIC_BOARD_PROJECT=product
agentic-board init
agentic-board info
```

Set `AGENTIC_BOARD_TOKEN` in the client environment if the server requires a
token. See [the CLI reference](references/cli.md) for flags and recovery and
[the workflow](references/workflow.md) for a multi-repo example.

## Haligward installation

Install the signed skill revision from this Git repository with Haligward.
From the checkout root, run the following after selecting the desired commit.

```sh
haligward skill check .
haligward profile install "$PWD" --as agentic-board --revision "$(git rev-parse HEAD)" --resolve --use
agentic-board version
```

The skill manifest exports both `agentic-board` and `agentic-board-server`.
The [skill](SKILL.md) describes the Lead's role and worktree workflow.

## Build and verify

Use Go 1.25.5+ (stdlib-first; the only external module is the first-party
`github.com/relux-works/agentic-query/go` `v0.1.0` `agentquery` package,
which imports only the Go standard library). On the build host, run:

- `make build` — compile `bin/agentic-board` and `bin/agentic-board-server` (`-mod=readonly`)
- `make vet` — static checks (`go vet ./...`)
- `make test` — race-enabled unit and Local-vs-Remote differential conformance suite
- `make fuzz` — bounded native Go fuzzers across domain, storage, wire, DSL, and CLI boundaries
- `make mutate` — targeted native Go mutation gate (100% mutant kill-rate)
- `make skill-check` — validate Haligward schema-9 skill packaging
- `make spec-sync` — synchronize project specifications via configured `SPEC_SYNC_CMD`
