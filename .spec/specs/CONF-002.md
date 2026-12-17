<!-- axiloom-spec-sync: key=CONF-002 type=conformance state=accepted rev_no=1 rev_id=rev_m7kzzbcba3mq2hsk7l4rj2t77e -->

> **Key:** `CONF-002` · **Type:** `conformance` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r1` (`rev_m7kzzbcba3mq2hsk7l4rj2t77e`)
> **Grounded On:** [SPEC-003](./SPEC-003.md)

# CONF-002: DataProvider & LocalFS Storage Executable Conformance Suite

## 1. Governing Specification & Entrypoints

- **Governs:** `SPEC-003` (`AB-STO-001` through `AB-STO-014`)
- **Primary Test Paths:**
  - `tools/agentic-board/internal/localfs/store_test.go`
  - `tools/agentic-board/internal/conformance/suite_test.go`
- **Runners:**
  - `go test -race -count=1 ./internal/localfs ./internal/conformance`
  - Bounded native fuzzer (`-fuzztime=15s`): `FuzzDiscoverConfig` (`internal/localfs`)
  - Native Go mutation gate: `go run ./cmd/mutgate` (100% mutant kill-rate required; `0` survivors)

## 2. Positive & Negative / Anti-Vacuity Vector Matrix

| Vector | Rules | Positive Case (Anti-Vacuity Witness) | Negative / Exact Refusal Case |
| --- | --- | --- | --- |
| `V1-Layout-Atomic-Commit` | `AB-STO-001..004` | `Init`/`Open`/`OpenOrCreate` create `0700` store & `blobs/`, `0600` `board.json`/`board.lock`/blobs; zero `.blob-transaction` or legacy pre-reboot store dirs; committed write publishes blobs before `board.json` rename + dir sync and sweeps old unreferenced blobs afterward | `Init` on existing board -> `ErrAlreadyExists`; `Open` missing dir/manifest -> `ErrNotFound`; crash before `board.json` rename preserves old rev & sweeps orphan `.tmp-*`/blobs; crash after rename preserves new rev & sweeps old blobs; missing referenced blob trips fail-closed completeness gate (`ErrStorageError`) and preserves disk state without destructive GC |
| `V2-Locking-CAS-Context` | `AB-STO-005..006` | 24 concurrent goroutines across 2 `Store` handles + deterministic channel barrier achieve exact 1 `Claim` winner & 23 `ErrAlreadyClaimed`, and exact 1 CAS winner & 23 `ErrRevisionConflict`; subprocess holding `board.lock` releases and waiter proceeds | Subprocess holding `board.lock` causes caller with short deadline to fail with `context.DeadlineExceeded`; bounded default lock timeout (overridden small in test) returns `ErrUnavailable` |
| `V3-Symlink-Case-Integrity` | `AB-STO-007..010` | `docs/file` and `docs/FILE` with distinct payloads coexist and round-trip losslessly on BOTH macOS APFS and Linux ext4; concurrent open reader on old blob completes intact after overwrite & GC; `Diagnose` passes when blobs match SHA-256 | Symlink dropped at `board.json`, `board.lock`, `blobs/`, or `blobs/<sha256>` refused via `os.Root`+`O_NOFOLLOW` (`ErrStorageError`/`ErrInvalidResource`) leaving outside target untouched; corrupt `board.json` or wrong `schema_version` -> `ErrStorageError`; altered blob bytes -> `Diagnose` reports `corrupt_blob` & `ReadResource`/reuse fails closed (`ErrStorageError`) |
| `V4-Discovery-Worktrees` | `AB-STO-012..014` | Auto-discovery from product root, nested `backend/pkg`, `.agentic-board.json` (local relative + `http://`/`https://`/`unix://`), linked Git worktrees (with and without `commondir`) | Malformed `.agentic-board.json`, unknown config field, empty `store`, or invalid `project` -> `ErrInvalidRequest`; symlinked `.git` file ignored safely; legacy pre-reboot store/config files ignored |

## 3. Bounded Fuzz & 100%-Kill Mutation Targets

- **Fuzz Targets:** `FuzzDiscoverConfig` (`internal/localfs`) fuzzing `.agentic-board.json` JSON parsing and store/project validation.
- **Mutation Targets (`mutgate` — 100% kill-rate):**
  1. `internal/localfs/store.go`: CAS `expected != nil && *expected != rev` guard; `load()` schema version & project ID fail-closed guard; `open()` `already_exists` / `not_found` guards.
  2. `internal/localfs/blobs.go`: blob SHA-256 regex/length check; `O_NOFOLLOW`/regular-file check; completeness gate before GC (skipping GC when a referenced blob is missing).
  3. `internal/localfs/discover.go`: remote URL preservation check; malformed config -> `ErrInvalidRequest` check; invalid config project check.

## 4. Approximation & Boundary Ledger

- Process crash boundaries are tested deterministically by constructing exact pre-rename and post-rename on-disk filesystem states (orphan `.tmp-*`, pre-commit unreferenced blobs, post-commit stale blobs, missing/corrupt blobs) under real `os.Root` + `flock`, rather than kernel power-fail virtualization.
- Windows `LockFileEx` and non-Unix fallback paths compile under build tags but live race execution targets macOS/Linux (`darwin/arm64` build host).
