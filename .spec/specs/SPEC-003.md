<!-- axiloom-spec-sync: key=SPEC-003 type=spec state=accepted rev_no=5 rev_id=rev_bavlv374e274ycxla3lsmsknpm -->

> **Key:** `SPEC-003` · **Type:** `spec` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r5` (`rev_bavlv374e274ycxla3lsmsknpm`)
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

- **`AB-STO-001` [decided] — Unified `DataProvider` & Mandatory Transactional `StorageBackend`:** Every storage and transport backend (`localfs.Store`, `remote.Client`) MUST implement the exact 22-method `model.DataProvider` interface (`Info`, `List`, `Get`, `Create`, `Update`, `Delete`, `Link`, `Unlink`, `Claim`, `Release`, `AddNote`, `ChecklistOp`, `AttachResource`, `ListResources`, `ReadResource(ctx, id, name) (Resource, io.ReadCloser, Revision, error)`, `RemoveResource`, `Plan`, `Frontier`, `Diagnose`, `Export`, `Import`, `Close`). Internally, `domain.StorageBackend` MUST natively expose `View(ctx, fn)` and `UpdateWithBlobs(ctx, expected, fn)` where mutations stage immutable content-addressed blobs (`StageBlob(sha256, data)`) and NEVER eagerly delete blobs inside callbacks; all blob retirement is derived strictly post-commit from the committed `BoardState` digest set (zero undo journals, zero before-image rollback layers).
- **`AB-STO-002` [decided] — On-Disk Directory Layout & Permissions:** A local store directory (default `.agentic-board/`) MUST be created with mode `0700` and contain:
  - `board.json` (mode `0600`): canonical JSON `BoardState`.
  - `board.lock` (mode `0600`): advisory OS lock file.
  - `blobs/` (mode `0700`): flat content-addressed immutable blob directory storing `<sha256>` files (mode `0600`) where `<sha256>` matches `^[0-9a-f]{64}$`.
  - Legacy pre-reboot store directories or `.blob-transaction/` undo-journal directories MUST NOT be created or read.
- **`AB-STO-003` [decided] — Ordered Atomic Persistence, Durability Barriers & Post-Publication Outcomes (Zero App-WAL):** Every mutating write under exclusive lock MUST execute in strict phase order:
  1. **Serialize & bound manifest BEFORE publication:** Serialize next `BoardState` (`Revision = base + 1`) and verify `len(data) <= MaxJSONBytes` (`16 MiB`). If exceeded, refuse immediately with `payload_too_large` leaving previous revision and live blobs untouched.
  2. **Publish & dir-sync sibling blobs strictly before manifest rename:** For every staged blob `<sha256>` referenced by the next `BoardState`:
     - If `blobs/<sha256>` already exists, verify via safe no-symlink open (`AB-STO-007`) that it is a regular file matching exact size and full SHA-256 `<sha256>` (refuse corrupt/non-regular path with `storage_error`/`invalid_resource`).
     - Otherwise, write payload to a same-directory unique temp file `blobs/.tmp-<rand>` (`O_CREATE|O_EXCL|O_WRONLY`, mode `0600`), call `f.Sync()`, `f.Close()`, and atomically `Rename` to `blobs/<sha256>`.
     - **Mandatory durability barrier (including reused blobs):** Whenever the commit references ANY newly published OR reused blob (which could have been left unsynced by an interrupted earlier writer), call `Sync()` on the `blobs/` directory FD strictly BEFORE Step 3. During `Init`, sync `blobs/`, the store root directory FD, AND the store root's parent directory FD after creating the store root, `blobs/`, and initial `board.json`.
  3. **Commit manifest atomically:** Write serialized `BoardState` to a same-directory unique temp file `.board-<rand>` (`O_CREATE|O_EXCL|O_WRONLY`, mode `0600`), call `f.Sync()`, `f.Close()`, atomically `Rename` to `board.json`, and `Sync()` the store root directory FD.
     - **Pre-rename failure:** Rev `N` remains intact; return error with `Revision == 0` (safe to retry).
     - **Renamed-but-unsynced failure (`root.Sync()` fails after `Rename("board.json")`):** Rev `N+1` is already observable and MUST NOT be rolled back; skip GC (preserving BOTH blob generations) and return `storage_error` with `details: {"commit_uncertain": true, "revision": N+1}` (`uint64`). Callers MUST re-read `Info`/`Get` before retrying.
  4. **Fail-closed full-digest & structural completeness gate before ANY retirement:** ONLY AFTER `Rename("board.json")` AND root dir `Sync()` both succeed, validate that every element and every resource record in the committed `BoardState` is structurally complete (`kind` MUST be `"file"` or `"link"` — never empty/unknown; valid resource name; `file` MUST have valid canonical 64-hex `sha256` and `size >= 0`; `link` MUST have valid URI) AND for EVERY `kind == "file"` resource, verify `blobs/<sha256>` passes existing-file no-symlink verification (`AB-STO-007`), exact `size == resource.Size`, AND full recomputed SHA-256 equals `resource.SHA256`. Also verify `blobs/` directory enumeration succeeds cleanly. If ANY check fails, fail closed: skip ALL retirement, preserve every candidate blob on disk, and return `storage_error` with `details: {"committed": true, "revision": N+1, "incomplete_siblings": true}` (`uint64`).
  5. **Post-durability GC / retirement:** Remove any regular file in `blobs/` whose name is not in the committed `BoardState` digest set (including `.tmp-*` orphans) and any stray `.board-*` temp files in the store root, then `Sync()` `blobs/` and root directories. If non-critical post-durability unlink/sync fails after Step 4 passed, the commit at `N+1` IS durably committed and succeeds (orphans remain harmless for the next sweep).
- **`AB-STO-004` [decided] — Crash Recovery, Pre-GC Durability Barrier & Readable Degraded State:**
  - On `Open` (and on every committed write), recovery inspects ALL candidate orphans in `blobs/` (both `.tmp-*` AND unreferenced final-name `<sha256>` files) and stray `.board-*` files under exclusive lock — independently of whether any `.tmp-*` file exists.
  - **Mandatory pre-retirement durability barrier on `Open`:** Because a previous writer may have exited in `renamed-but-unsynced` (after `Rename("board.json")` for Rev `N+1` but before `root.Sync()`), `Open` recovery MUST FIRST execute `blobs/` dir `Sync()` AND store root dir `Sync()` under exclusive lock BEFORE retiring ANY unreferenced blob! If either directory sync fails, `Open` recovery MUST preserve both generations (skip all GC) and return `storage_error`.
  - Orphan retirement runs ONLY after that durability barrier succeeds AND `board.json` passes full structural validation (`AB-STO-009`, zero duplicate JSON keys, every element/resource structurally complete) AND the full-digest completeness gate (`AB-STO-003` Step 4) passes.
  - **Readable degraded state:** If `board.json` passes structural validation (`AB-STO-009`) but a referenced blob is missing or corrupted externally, `Open` MUST still succeed (skipping GC cleanly!) so operators can run `Diagnose`, `Get`, `AttachResource` (to restore a blob), or `RemoveResource`, while prohibiting destructive GC until completeness is restored.
- **`AB-STO-005` [decided] — Cross-Worktree Locking & Single Lock Order:** Every store operation MUST acquire locks in one strict total order (zero AB-BA possible): (1) brief `registry.Mutex` to retain canonical-path `pathLock`, (2) per-canonical-path `pathLock` (`RLock` for read, `Lock` for write; promoted to `Lock` on process-scoped `fcntl` platforms), (3) OS advisory lock on `board.lock` (`LOCK_SH`/`F_RDLCK` for reads, `LOCK_EX`/`F_WRLCK` for writes, `LockFileEx` on Windows). Never acquire two stores' locks simultaneously. Unlock OS lock strictly before closing `board.lock` FD.
- **`AB-STO-006` [decided] — Single End-to-End Lock Wait Budget & Context Cancellation:** All lifecycle (`InitWithContext`, `OpenWithContext`, `OpenOrCreateWithContext`) and `DataProvider` operations MUST propagate `context.Context` and apply ONE shared deadline across `pathLock` and OS lock acquisition. When the caller's context cancels or expires, return `ctx.Err()` promptly. When the caller passes a context without a deadline, enforce `DefaultLockTimeout = 10s` (leaving 20s headroom beneath HTTP 30s timeouts, `SPEC-004`) and fail closed with `unavailable` on expiration.
- **`AB-STO-007` [decided] — Defense-in-Depth Symlink-Safe Containment (`os.Root` + Existing-File vs Exclusive-Create Discipline):** Because Go 1.25 `os.Root.OpenFile` resolves in-root symlinks unless created exclusively, every file and directory access inside `.agentic-board/` MUST execute through an `os.Root` anchored at the canonical store directory using separate rules for existing paths vs new exclusive creations:
  - **Existing files (`board.json`, existing `board.lock`, `blobs/<sha256>`, `.agentic-board.json`):** (1) pre-open `Lstat(name)` rejecting any symlink or non-regular file; (2) `OpenFile(name, flags|O_NOFOLLOW|O_NONBLOCK, 0)` on Unix (preventing FIFO open hangs); (3) post-open `f.Stat()` verifying `Mode().IsRegular()` AND `os.SameFile(lstatInfo, fstatInfo)`.
  - **New exclusive files (`.tmp-*`, `.board-*`, initial `board.lock`):** MUST create unconditionally via `O_CREATE|O_EXCL|O_WRONLY` (or `O_CREATE|O_EXCL|O_RDWR` for initial `board.lock` when `Lstat` reports `ErrNotExist`, retrying existing-file open on `ErrExist`; mode `0600`) and verify post-open `f.Stat().Mode().IsRegular()` (never falling back to non-exclusive `O_CREATE`).
  - **Directories (`blobs`):** verify non-symlink `IsDir()` via `Lstat` + `OpenRoot` + `os.SameFile`.
  - Any symlink, FIFO, device node, identity mismatch, or invalid blob key (`!^[0-9a-f]{64}$`) MUST be refused with `invalid_resource` (blob ops) or `storage_error` (`board.json`/`board.lock`).
- **`AB-STO-008` [decided] — Cross-Platform Case-Sensitivity Parity:** Because file blobs are stored under lowercase hex `blobs/<sha256>` and logical resource names exist exclusively in `board.json`, distinct-case logical names (e.g., `docs/file` and `docs/FILE`) MUST succeed without aliasing on BOTH case-insensitive filesystems (macOS APFS) and case-sensitive filesystems (Linux ext4), matching `RemoteProvider` identically.
- **`AB-STO-009` [decided] — Bounded Manifest Load, Canonical Duplicate-Field Rejection & Structural Completeness:** Reading `board.json` MUST enforce a hard cap of `MaxJSONBytes` (`16 MiB`, read `MaxJSONBytes+1`) prior to decoding, reject duplicate JSON object keys including case-folded aliases (e.g. `"elements"` + `"Elements"`) and reject any non-canonical field casing (requiring exact canonical JSON field names at every nesting level via strict pre-decode validation + `DisallowUnknownFields`), reject invalid JSON, unsupported `SchemaVersion != 2`, invalid `Project` ID, omitted/null required collections (`Counters == nil` or `Elements == nil`), OR structurally invalid element/resource records (e.g. missing/unknown element `type`, missing/unknown resource `kind`, invalid resource `name`, invalid `file` `sha256`/`size < 0`) with `storage_error`. An incomplete or structurally invalid manifest MUST NEVER be served or authorize GC.
- **`AB-STO-010` [decided] — Blob Read Integrity & Concurrent Reader Isolation:** `ReadBlob(ctx, sha256)` opens `blobs/<sha256>` through `AB-STO-007` under shared lock and returns the opened file handle alongside the exact locked `Revision`; because blobs are immutable and unlinked only after a superseding `board.json` durable commit, an open reader FD continues reading original bytes cleanly across concurrent updates. `Diagnose` MUST verify presence, regularity, size, and full SHA-256 digest match of every `kind == "file"` resource, reporting `missing_blob` or `corrupt_blob`.
- **`AB-STO-011` [decided] — Store Lifecycle & Project Identity Check:** `InitWithContext(ctx, dir, project)` MUST validate `project` (`invalid_request`), refuse if `board.json` exists (`already_exists`), create `0700` dir + `blobs/` + initial `board.json` (`Revision: 0`, `Counters: {}`, `Elements: []`), and dir-sync `blobs/`, store root, and store root's parent directory. `OpenWithContext(ctx, dir)` refuses missing dir/manifest (`not_found`), runs safe post-crash orphan sweep (enforcing pre-GC `blobs/` + root dir `Sync()` barrier and full-digest completeness gate, tolerating readable degraded state), and validates manifest. `OpenOrCreateWithContext(ctx, dir, project)` and project-bound opens (such as remote server project stores) MUST verify `existing.Project == expectedProject` when `expectedProject != ""` (`invalid_request` / `storage_error` on mismatch before serving or mutating). `Close()` MUST close `os.Root` without leaking FDs.
- **`AB-STO-012` [decided] — `.agentic-board.json` & Local Store Auto-Discovery:** `Discover(cwd)` MUST walk upward from `filepath.Abs(cwd)` to filesystem root checking at each directory: (1) non-symlink regular file `.agentic-board.json` (verified via `Lstat` + `O_NOFOLLOW`/`O_NONBLOCK` + `SameFile`, capped at `64 KiB`; parses `{"store":"...","project":"..."}` with `DisallowUnknownFields` and single JSON object check; requires non-empty `store`; validates non-empty `project` via `ValidProjectID`; resolves relative filesystem `store` paths relative to config directory while preserving `http://`, `https://`, `unix://` verbatim as `Kind="remote"`; malformed/symlinked config fails with `invalid_request`), then (2) non-symlink `.agentic-board/board.json` (`Kind="store"`, capped at `MaxJSONBytes`).
- **`AB-STO-013` [decided] — Linked Git Worktree Discovery:** If the upward walk from `cwd` finds neither `.agentic-board.json` nor `.agentic-board/board.json`, `Discover` MUST walk upward for a non-symlink regular file `.git` containing `gitdir: <path>`, resolve `commondir` (falling back to parent of `worktrees/<name>` when `commondir` is absent), and run the exact upward board search starting from the parent directory of the Git common directory (`filepath.Dir(common)`), recording `WorktreeRoot`. This covers both single-repo worktrees and product-root boards above sibling repositories (`backend/`, `frontend/`).
- **`AB-STO-014` [decided] — Zero FD / Temp Leak Invariant:** All opened `os.Root`, `*os.File`, and temp files MUST be closed/removed on every error path.

## 3. State Machine, Commit Protocol & On-Disk Layout

### Crash & Recovery Transition Table

| State / Crash Point | `board.json` Visibility & Durability | `blobs/` State | Next `Open` / Read / Write Outcome |
| --- | --- | --- | --- |
| `pre-rename` (before blob `Rename` or after blob `Rename` / `blobs` dir `Sync`, before `board.json` `Rename`) | Rev `N` visible & durable | `.tmp-*` or newly published unreferenced blobs + ALL Rev `N` blobs intact | Readers see Rev `N` cleanly; next `Open`/write verifies Rev `N` full-digest completeness and sweeps orphan `.tmp-*` and unreferenced blobs (if a subsequent writer reuses an orphan blob, it MUST re-verify digest and `Sync` `blobs/` before manifest rename) |
| `renamed-but-unsynced` (after `board.json` `Rename`, before root dir `Sync` confirms) | Rev `N+1` visible; durability unconfirmed (power loss may revert to Rev `N` or keep Rev `N+1`) | BOTH Rev `N` AND Rev `N+1` blobs MUST remain intact (NO retirement permitted before root dir `Sync` succeeds!) | On `root.Sync()` error: return `storage_error` (`commit_uncertain: true`, `revision: N+1`), skip GC. On fresh `Open`: MUST execute `blobs/` + root dir `Sync()` durability barrier FIRST (preserving both generations if sync fails), then verify full-digest completeness before sweeping the unreferenced generation |
| `durably-committed` (after `board.json` `Rename` AND root dir `Sync`) | Rev `N+1` visible & durable | All Rev `N+1` blobs already dir-synced; older unreferenced blobs still present | Full-digest completeness gate validates every Rev `N+1` blob (key, no-symlink regular, size, SHA-256) before transitioning to `cleanup` |
| `cleanup` (during/after unreferenced blob unlink & dir `Sync`) | Rev `N+1` visible & durable | Unreferenced older blobs & stray temps being retired | Readers see Rev `N+1` cleanly; any remaining orphans swept on next `Open`/write |
| External deletion or byte corruption of referenced blob | Rev `N` references missing/corrupt `sha256` | Missing or altered file | `Open` enters readable degraded state (skipping GC); `Diagnose` reports `missing_blob` / `corrupt_blob` (`Healthy: false`); completeness gate fails closed and preserves all candidate blobs |
| Symlink/FIFO dropped at `board.json`, `board.lock`, `blobs/`, or `blobs/<sha256>` | Unsafe path present | Unsafe path present | `Lstat` + `O_NOFOLLOW|O_NONBLOCK` + `f.Stat` + `os.SameFile` refuses immediately (`storage_error` / `invalid_resource`); outside target untouched |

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
