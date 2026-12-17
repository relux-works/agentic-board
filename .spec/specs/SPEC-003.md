<!-- axiloom-spec-sync: key=SPEC-003 type=spec state=accepted rev_no=2 rev_id=rev_al3egijksdxrsmesbajq5zrsfe -->

> **Key:** `SPEC-003` · **Type:** `spec` · **State:** `accepted` · **Support:** `supported` · **Revision:** `r2` (`rev_al3egijksdxrsmesbajq5zrsfe`)
> **Grounded On:** [AXIOM-001](./AXIOM-001.md)
> **Supports:** [CONF-002](./CONF-002.md)

# SPEC-003: DataProvider Interface & LocalFS Storage

## 1. Abstract, Scope & Non-Goals

This specification defines the single unified 22-method `DataProvider` interface, the zero-daemon `localfs` storage implementation (`.agentic-board/`), ordered atomic persistence **without application-level WALs or undo journals**, cross-process/cross-worktree OS locking (`flock`/`fcntl`), symlink-safe content-addressed blob containment (`os.Root` + `O_NOFOLLOW`), crash recovery, and multi-repo / linked Git worktree board auto-discovery.

**Scope:** `internal/model/provider.go` and `internal/localfs`.

**Explicit Non-Goals (Out of Scope):**
- Application-level write-ahead logs (WALs) or `.blob-transaction` undo journals (explicitly replaced by immutable content-addressed blobs + ordered atomic manifest commit).
- Network transport, HTTP/Unix serving, and bearer authentication (`SPEC-004`).
- Defending against a hostile adversary running under the same OS UID with write access to the local filesystem (trusted local developer/workspace boundary).
- External agent runtimes or session hosts (abstract external callers only).

## 2. Terminology & Numbered Rule Inventory

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHOULD", and "MAY" in this document are to be interpreted as described in BCP 14 (RFC 2119, RFC 8174). Every rule is tagged `decided` or `open`; implementations MUST fail closed on any `open` rule.

- **`AB-STO-001` [decided] — Unified `DataProvider` Interface:** Every storage and transport backend (`localfs.Store`, `remote.Client`) MUST implement the exact 22-method `model.DataProvider` interface: `Info`, `List`, `Get`, `Create`, `Update`, `Delete`, `Link`, `Unlink`, `Claim`, `Release`, `AddNote`, `ChecklistOp`, `AttachResource`, `ListResources`, `ReadResource`, `RemoveResource`, `Plan`, `Frontier`, `Diagnose`, `Export`, `Import`, `Close`. All backends MUST observe identical state transitions, revision increments, and closed sentinel error codes (`SPEC-001`).
- **`AB-STO-002` [decided] — On-Disk Directory Layout & Permissions:** A local store directory (default `.agentic-board/`) MUST be created with mode `0700` and contain:
  - `board.json` (mode `0600`): canonical JSON `BoardState`.
  - `board.lock` (mode `0600`): advisory OS lock file.
  - `blobs/` (mode `0700`): flat content-addressed immutable blob directory storing `<sha256>` files (mode `0600`) where `<sha256>` matches `^[0-9a-f]{64}$`.
  - Legacy pre-reboot store directories or `.blob-transaction/` undo-journal directories MUST NOT be created or read.
- **`AB-STO-003` [decided] — Ordered Atomic Persistence (Zero App-WAL):** Every mutating write under exclusive lock MUST execute in strict phase order:
  1. **Publish sibling blobs first:** For each file blob referenced by the next `BoardState` that is not already verified on disk at `blobs/<sha256>`, write payload to a same-directory unique temp file `blobs/.tmp-<rand>` (`O_CREATE|O_EXCL|O_WRONLY|O_NOFOLLOW`, mode `0600`), call `f.Sync()`, `f.Close()`, atomically `Rename` to `blobs/<sha256>`, and `Sync()` the `blobs/` directory FD. Existing blobs at `blobs/<sha256>` MUST be verified as regular non-symlink files whose SHA-256 matches `<sha256>` before reuse (fail closed on corrupt/non-regular existing path).
  2. **Commit manifest atomically:** Serialize next `BoardState` (with `Revision = base + 1`) to a same-directory unique temp file `.board-<rand>` (`O_CREATE|O_EXCL|O_WRONLY|O_NOFOLLOW`, mode `0600`), call `f.Sync()`, `f.Close()`, atomically `Rename` to `board.json`, and `Sync()` the store root directory FD. This `Rename` + root dir `Sync` is the single atomic commit point.
  3. **Fail-closed completeness gate before cleanup:** ONLY AFTER `board.json` rename and root dir `Sync` succeed, verify that every `kind == "file"` resource in the committed `BoardState` has its regular blob file present in `blobs/<sha256>`. If any referenced blob is missing or non-regular, MUST fail closed (skip cleanup and return `storage_error`).
  4. **Post-commit GC / retirement:** Remove any regular file in `blobs/` not referenced by the committed `BoardState` (including `.tmp-*` orphans) and any stray `.board-*` temp files in the store root, then `Sync()` affected directories.
- **`AB-STO-004` [decided] — Crash Recovery Invariants:**
  - Crash during Step 1 (before `board.json` rename): `board.json` still references the previous revision and all previous blobs remain untouched on disk; newly staged blobs and `.tmp-*` files are harmless orphans swept on the next `Open` or committed write.
  - Crash during Step 2 before `Rename("board.json")`: previous revision remains intact; `.board-*` temp file is swept on next `Open` or write.
  - Crash after `Rename("board.json")` and before Step 4 GC: committed `board.json` and every referenced blob are already durably on disk; unreferenced older blobs are swept on next `Open` or write only after the Step 3 completeness gate passes.
- **`AB-STO-005` [decided] — Cross-Worktree Locking & Single Lock Order:** Every store operation MUST acquire locks in one strict total order (zero AB-BA possible): (1) brief `registry.Mutex` to retain canonical-path `pathLock`, (2) per-canonical-path `pathLock` (`RLock` for read, `Lock` for write; promoted to `Lock` on process-scoped `fcntl` platforms), (3) OS advisory lock on `board.lock` (`LOCK_SH`/`F_RDLCK` for reads, `LOCK_EX`/`F_WRLCK` for writes, `LockFileEx` on Windows). Never acquire two stores' locks simultaneously. Unlock OS lock strictly before closing `board.lock` FD.
- **`AB-STO-006` [decided] — Bounded Lock Wait & Context Cancellation:** Lock acquisition MUST honor `ctx.Done()` and return `ctx.Err()` promptly when the caller's context cancels or expires. When the caller passes a context without a deadline, `localfs` MUST enforce a bounded default lock wait (`DefaultLockTimeout = 30s`) and fail closed with `unavailable` on expiration.
- **`AB-STO-007` [decided] — Symlink-Safe Root Containment (`os.Root` + `O_NOFOLLOW`):** Every open, stat, write, rename, and unlink inside `.agentic-board/` MUST execute through an `os.Root` handle anchored at the canonical store directory. All file opens (`board.json`, `board.lock`, `blobs/<sha256>`, and temp files) MUST pass `O_NOFOLLOW` on Unix and verify `info.Mode().IsRegular()` on the opened FD (`f.Stat()`). All directory opens (`blobs`) MUST verify non-symlink `IsDir()` via `Lstat` + `OpenRoot` + `os.SameFile`. Any symlink, FIFO, device node, or invalid blob key (`!^[0-9a-f]{64}$`) MUST be refused with `invalid_resource` (for blob operations) or `storage_error` (for `board.json`/`board.lock`).
- **`AB-STO-008` [decided] — Cross-Platform Case-Sensitivity Parity:** Because file blobs are stored under lowercase hex `blobs/<sha256>` and logical resource names exist exclusively in `board.json`, distinct-case logical names (e.g., `docs/file` and `docs/FILE`) MUST succeed without aliasing on BOTH case-insensitive filesystems (macOS APFS) and case-sensitive filesystems (Linux ext4), matching `RemoteProvider` identically.
- **`AB-STO-009` [decided] — Bounded Manifest Load & Fail-Closed Parsing:** Reading `board.json` MUST enforce a hard cap of `MaxJSONBytes` (`16 MiB`) prior to JSON unmarshaling. Any oversized file, invalid JSON, unsupported `SchemaVersion != 2`, or invalid `Project` ID MUST fail closed with `storage_error`.
- **`AB-STO-010` [decided] — Blob Read Integrity & Concurrent Reader Isolation:** `ReadBlob(ctx, sha256)` opens `blobs/<sha256>` through `os.Root` + `O_NOFOLLOW` under shared lock and returns the opened file handle; because blobs are immutable and unlinked only after a superseding `board.json` commit, an open reader FD continues reading original bytes cleanly across concurrent updates. `Diagnose` MUST verify both presence and full SHA-256 digest match of every `kind == "file"` resource, reporting `missing_blob` or `corrupt_blob`.
- **`AB-STO-011` [decided] — Store Lifecycle (`Init`, `Open`, `OpenOrCreate`, `Close`):** `Init(dir, project)` MUST validate `project` (`invalid_request`), refuse if `board.json` already exists (`already_exists`), create `0700` dir + `blobs/` + initial `board.json` (`Revision: 0`). `Open(dir)` MUST refuse if directory or `board.json` is missing (`not_found`), run safe post-crash orphan cleanup under exclusive lock if stray temp files exist (gated by completeness check), and validate manifest readability. `Close()` MUST close the underlying `os.Root` without leaking FDs.
- **`AB-STO-012` [decided] — `.agentic-board.json` & Local Store Auto-Discovery:** `Discover(cwd)` MUST walk upward from `filepath.Abs(cwd)` to filesystem root checking at each directory: (1) `.agentic-board.json` (capped at `64 KiB`, non-symlink regular file; parses `{"store":"...","project":"..."}` disallowing unknown fields; requires non-empty `store`; validates non-empty `project` via `ValidProjectID`; resolves relative filesystem `store` paths relative to config directory while preserving `http://`, `https://`, `unix://` verbatim as `Kind="remote"`; malformed config fails with `invalid_request`), then (2) `.agentic-board/board.json` (`Kind="store"`, capped at `MaxJSONBytes`).
- **`AB-STO-013` [decided] — Linked Git Worktree Discovery:** If the upward walk from `cwd` finds neither `.agentic-board.json` nor `.agentic-board/board.json`, `Discover` MUST walk upward for a non-symlink regular file `.git` containing `gitdir: <path>`, resolve `commondir` (falling back to parent of `worktrees/<name>` when `commondir` is absent), and run the exact upward board search starting from the parent directory of the Git common directory (`filepath.Dir(common)`), recording `WorktreeRoot`. This covers both single-repo worktrees and product-root boards above sibling repositories (`backend/`, `frontend/`).
- **`AB-STO-014` [decided] — Zero FD / Temp Leak Invariant:** All opened `os.Root`, `*os.File`, and temp files MUST be closed/removed on every error path.

## 3. State Machine, Commit Protocol & On-Disk Layout

### Crash & Recovery Transition Table

| Crash Point | `board.json` State | `blobs/` State | Next `Open` / Read / Write Outcome |
| --- | --- | --- | --- |
| Before blob `Rename` | Rev `N` (intact) | `.tmp-*` orphan; all Rev `N` blobs intact | Readers see Rev `N` cleanly; next write/open sweeps `.tmp-*` |
| After blob `Rename`, before `board.json` `Rename` | Rev `N` (intact) | New blob + all Rev `N` blobs intact | Readers see Rev `N` cleanly; next write/open sweeps unreferenced new blob after verifying Rev `N` completeness |
| After `board.json` `Rename`, before root dir `Sync` / GC | Rev `N+1` (intact) | All Rev `N+1` blobs already synced + old blobs intact | Readers see Rev `N+1` cleanly; next write/open sweeps unreferenced old blobs after verifying Rev `N+1` completeness |
| External deletion / corruption of referenced blob | Rev `N` references missing/corrupt `sha256` | Missing or altered file | `Diagnose` reports `missing_blob` / `corrupt_blob` (`Healthy: false`); completeness gate fails closed and skips GC |
| Symlink dropped at `board.json`, `board.lock`, or `blobs/<sha256>` | Symlink present | Symlink present | `O_NOFOLLOW` / `Lstat` refuses immediately (`storage_error` / `invalid_resource`); outside target untouched |

### On-Disk Layout

```text
.agentic-board/           (0700)
  board.json              (0600, atomic rename + root dir sync)
  board.lock              (0600, advisory flock/fcntl)
  blobs/                  (0700)
    <64-hex-sha256>       (0600, immutable, atomic rename + blobs dir sync)
```

## 4. Closed Contract & Deterministic Refusal Codes

- `Init` existing board -> `already_exists` (`409` / exit `4`); invalid project -> `invalid_request` (`400` / exit `2`).
- `Open` missing dir or `board.json` -> `not_found` (`404` / exit `4`).
- Corrupt/oversized/wrong-schema `board.json` or symlinked `board.json`/`board.lock` -> `storage_error` (`500` / exit `1`).
- Invalid blob key, symlinked `blobs/` or `blobs/<sha256>`, or non-regular blob file -> `invalid_resource` (`400` / exit `2`).
- Missing referenced blob on `ReadResource` -> `not_found` (`404` / exit `4`); corrupt digest on `ReadResource` / reuse -> `storage_error` (`500` / exit `1`).
- CAS mismatch -> `revision_conflict` (`412` / exit `4`) with `details: {"expected": uint64, "actual": uint64}`.
- Lock wait timeout (no caller deadline) -> `unavailable` (`503` / exit `1`); caller deadline/cancel -> `ctx.Err()`.
- Malformed `.agentic-board.json` or invalid config `project`/`store` -> `invalid_request` (`400` / exit `2`).

## 5. Honest Threat Model & Security Invariants

- **Trusted Local UID Boundary:** Local mode protects against concurrent multi-worktree race corruption, crash tearing, double-claiming, accidental symlink traversal, and malformed configs; it does NOT defend against a malicious same-UID process intentionally modifying `board.json` directly.
- **Symlink & Traversal Containment:** `os.Root` + `O_NOFOLLOW` + `f.Stat().Mode().IsRegular()` + `^[0-9a-f]{64}$` blob naming eliminate path-traversal and TOCTOU symlink redirection outside `.agentic-board/`.
- **Least-Privilege Local Permissions:** Store root (`0700`), `blobs/` (`0700`), `board.json` (`0600`), `board.lock` (`0600`), and blob files (`0600`) prevent local other-user read/write exposure.

## 6. Conformance Matrix & Verification Gates

| Vector ID | Governing Rules | Positive & Negative Verification | Execution Target |
| --- | --- | --- | --- |
| `CONF-002-V1` | `AB-STO-001..004` | Init/Open/OpenOrCreate, `0700`/`0600` perms, ordered atomic commit, crash-before-rename & crash-after-rename recovery, fail-closed completeness gate | `internal/localfs` |
| `CONF-002-V2` | `AB-STO-005..006` | Multi-goroutine & subprocess OS `flock` contention, CAS races, `ctx` cancel/deadline & bounded timeout | `internal/localfs`, `internal/conformance` |
| `CONF-002-V3` | `AB-STO-007..010` | Symlink attacks on `board.json`, `board.lock`, `blobs/`, `blobs/<sha256>`; case-distinct names (`docs/file` vs `docs/FILE`); corrupt manifest & corrupt blob detection; concurrent open reader isolation | `internal/localfs` |
| `CONF-002-V4` | `AB-STO-012..014` | `.agentic-board.json` (local relative + `http`/`https`/`unix`), `.agentic-board/`, linked Git worktrees across multi-repo workspaces, malformed config -> `invalid_request` | `internal/localfs` |

**Verification Gates (`CONF-002`):** `go vet ./...`, `go test -race -count=1 ./internal/localfs ./internal/conformance`, bounded native fuzzer `FuzzDiscoverConfig`, and targeted native Go mutation gate (`mutgate`, 100% kill-rate on CAS check, completeness gate, `O_NOFOLLOW`/regular-file check, manifest schema check, and config validation guards).

**Approximation Ledger:** Crash-point tests simulate process termination deterministically at filesystem boundaries (orphan `.tmp-*`, pre-rename unreferenced blobs, post-rename un-GC'd blobs, missing/corrupt blobs) rather than hardware power-cut kernel emulation; directory `fsync` is invoked unconditionally on supported POSIX filesystems and treated as best-effort only where the OS returns `EINVAL` on non-syncable pseudo-filesystems.
