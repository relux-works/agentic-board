<!-- axiloom-spec-sync: key=CONF-001 type=conformance state=accepted rev_no=1 rev_id=rev_s2ykrtwrleas3a5zv3246e4i34 -->

> **Key:** `CONF-001` · **Type:** `conformance` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r1` (`rev_s2ykrtwrleas3a5zv3246e4i34`)
> **Grounded On:** [SPEC-001](./SPEC-001.md)

# CONF-001: Swarma Board v2 Executable Conformance Vector Suite

## Scope

Executable conformance suite verifying `SPEC-001` invariants identically across all three `DataProvider` transports (`LocalProvider`, `RemoteProvider` over loopback HTTP, and `RemoteProvider` over Unix-domain socket), plus CLI worktree discovery, server security boundaries, and Haligward skill packaging.

## Test Entrypoints & Acceptance Gates

1. **Unified Provider Conformance (`C1`–`C5`):**
   - Path: `tools/swarma-board/internal/conformance/suite_test.go`
   - Runs every CRUD, DAG cycle, blocked-guard, frontier, topological plan, critical-path, diagnose, resource blob/link round-trip, path-traversal refusal, export/import, CAS revision-conflict, and concurrent claim race vector against `localfs.Store`, `remote.Client` (HTTP), and `remote.Client` (Unix socket).
2. **CLI & Multi-Repo Worktree Discovery (`C6`):**
   - Path: `tools/swarma-board/internal/cli/cli_test.go`
   - Verifies zero-flag auto-discovery from product root, nested `backend/`/`frontend/` sub-repos, and linked Git worktrees pointing back to a sub-repo inside a product workspace, plus exit codes `0|1|2|3|4` and `--json` output stability.
3. **Remote Server Auth & Limits (`C7`):**
   - Path: `tools/swarma-board/internal/remote/server_test.go`
   - Verifies fail-closed non-loopback `--token` requirement, constant-time bearer auth (`401`), project ID traversal refusal, and payload size bounds (`413`).
4. **Haligward Native Packaging & Seating (`C8`):**
   - Command: `haligward skill check .` (0 errors, 0 warnings) + isolated `haligward` profile install under `/tmp/swarma-board-rsi/hw-home` invoking the installed `swarma-board` and `swarma-board-server` shims directly.
5. **Performance Budget:**
   - Full `go test -race -count=1 ./...` offloaded to secondary build host MUST pass in under 30 seconds.
