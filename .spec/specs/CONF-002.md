<!-- axiloom-spec-sync: key=CONF-002 type=conformance state=accepted rev_no=4 rev_id=rev_tfs5yqfk6gfurvncitj3ghhtzm -->

> **Key:** `CONF-002` · **Type:** `conformance` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r4` (`rev_tfs5yqfk6gfurvncitj3ghhtzm`)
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
| `V1-Layout-Atomic-Commit` | `AB-STO-001..004` | `Init`/`Open`/`OpenOrCreate` create `0700` store & `blobs/`, `0600` `board.json`/`board.lock`/blobs; zero `.blob-transaction` or legacy pre-reboot store dirs; injectable FS event hooks prove exact ordering (`manifest bound check <= 16 MiB -> blob write -> blob sync -> blob close -> blob rename -> blobs dir sync [incl. reused blobs] -> manifest write -> manifest sync -> manifest close -> manifest rename -> root dir sync -> full-digest & structural completeness verify -> GC unlink -> post-GC dir sync`, plus parent dir sync on `Init`) | Exact boundary-by-boundary failure matrix asserting returned revision, error code/details, retained generations, and repeated recovery idempotence: (a) manifest >16 MiB -> `ErrPayloadTooLarge`, `rev=0`, 0 blob events, Rev `N` intact; (b) blob write/sync/close/rename or `blobs/` dir sync or manifest write/sync/close/rename failure -> `ErrStorageError`, `rev=0`, Rev `N` + old blobs intact; (c) `root.Sync()` failure after manifest rename -> `ErrStorageError` (`commit_uncertain:true`, `revision:N+1`), `rev=0`, BOTH blob generations retained; (d) fresh `Open` recovery `blobs/`/`root.Sync()` barrier failure -> `ErrStorageError`, 0 unlinks, BOTH generations retained; (e) dir enumeration or completeness gate failure -> `ErrStorageError` (`committed:true, revision:N+1, incomplete_siblings:true`), `rev=0`, 0 unlinks; (f) post-durability GC unlink/sync failure -> **commit SUCCEEDS returning `rev=N+1`**, orphans swept cleanly on repeated recovery; (g) orphan final-name blob swept even with 0 `.tmp-*` files; (h) missing/corrupt referenced blob enters readable degraded state on `Open` skipping GC |
| `V2-Locking-CAS-Context` | `AB-STO-005..006` | 24 concurrent goroutines across 2 `Store` handles + deterministic channel barrier achieve exact 1 `Claim` winner & 23 `ErrAlreadyClaimed`, and exact 1 CAS winner & 23 `ErrRevisionConflict`; subprocess holding `board.lock` releases and waiter proceeds; shared digest across 2 logical resources survives removing 1 resource | Subprocess holding `board.lock` causes caller with short deadline (`OpenWithContext` / `Info` / `Create`) to fail with `context.DeadlineExceeded`; bounded default lock timeout (`DefaultLockTimeout = 10s`, overridden short in test) returns `ErrUnavailable` |
| `V3-Symlink-Case-Integrity` | `AB-STO-007..010` | `docs/file` and `docs/FILE` with distinct payloads coexist and round-trip losslessly on BOTH macOS APFS and Linux ext4; concurrent open reader on old blob completes intact after overwrite & GC; `ReadResource` returns exact locked `Revision`; `Diagnose` passes when blobs match SHA-256 | In-root AND out-of-root symlinks (plus FIFO test where supported) dropped at `board.json`, `board.lock`, `blobs/`, or `blobs/<sha256>` refused via `Lstat`+`O_NOFOLLOW|O_NONBLOCK`+`f.Stat`+`SameFile` (`ErrStorageError`/`ErrInvalidResource`) leaving target untouched; incomplete/corrupt `board.json` (omitted `counters`/`elements` or wrong `schema_version`) -> `ErrStorageError`; altered blob bytes -> `Diagnose` reports `corrupt_blob` & completeness gate fails closed |
| `V4-Discovery-Worktrees` | `AB-STO-012..014` | Auto-discovery from product root, nested `backend/pkg`, `.agentic-board.json` (local relative + `http://`/`https://`/`unix://`), linked Git worktrees (with and without `commondir`) | Malformed `.agentic-board.json`, unknown config field, empty `store`, or invalid `project` -> `ErrInvalidRequest`; symlinked `.git` file ignored safely; legacy pre-reboot store/config files ignored |

## 3. Bounded Fuzz & 100%-Kill Mutation Targets

- **Fuzz Targets:** `FuzzDiscoverConfig` (`internal/localfs`) fuzzing `.agentic-board.json` JSON parsing and store/project validation.
- **Mutation Targets (`mutgate` — non-vacuous 100% kill-rate per `CONF-001` contract):**
  1. `internal/localfs/store.go`: CAS `expected != nil && *expected != rev` guard; commit-time `MaxJSONBytes` guard; `load()` schema version, project ID, and non-nil `Counters`/`Elements` fail-closed guards; `open()` `already_exists` / `not_found` guards.
  2. `internal/localfs/blobs.go`: blob SHA-256 regex/length check; `Lstat` + `O_NOFOLLOW` + `SameFile` check; mandatory `blobs/` dir `Sync()` barrier (including reused blobs); full-digest completeness gate before GC (skipping GC when a referenced blob is missing or corrupted).
  3. `internal/localfs/discover.go`: remote URL preservation check; malformed/symlinked config -> `ErrInvalidRequest` check; invalid config project check.

## 4. Approximation & Boundary Ledger

- Process crash & ordering boundaries are verified deterministically via injectable filesystem hooks covering every write, sync, close, rename, dir-sync, recovery-sync, enumeration, completeness, and retirement step under real `os.Root` + `flock`, rather than kernel power-fail virtualization.
- Windows `LockFileEx` and non-Unix fallback paths compile under build tags but live race execution targets macOS/Linux (`darwin/arm64` build host).
