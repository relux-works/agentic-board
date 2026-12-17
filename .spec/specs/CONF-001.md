<!-- axiloom-spec-sync: key=CONF-001 type=conformance state=accepted rev_no=5 rev_id=rev_qdczdxwdu5gaepopdcihyfv6pa -->

> **Key:** `CONF-001` · **Type:** `conformance` · **State:** `accepted` · **Support:** `unsupported` · **Revision:** `r5` (`rev_qdczdxwdu5gaepopdcihyfv6pa`)
> **Grounded On:** [SPEC-001](./SPEC-001.md)

# CONF-001: Domain & DAG Engine Executable Conformance Suite

## 1. Governing Specification & Entrypoints

- **Governs:** `SPEC-001` (`AB-DOM-001` through `AB-DOM-020`)
- **Primary Test Paths:**
  - `tools/agentic-board/internal/domain/engine_test.go`
  - `tools/agentic-board/internal/model/validate_test.go`
  - `tools/agentic-board/internal/conformance/suite_test.go` (differential execution across `localfs`, `remote-http`, and `remote-unix`)
- **Runners:**
  - `go test -race -count=1 ./internal/model ./internal/domain ./internal/conformance`
  - Bounded native fuzzers (`-fuzztime=15s`): `FuzzValidateElementID`, `FuzzValidateResourceName`, `FuzzValidateLinkURI`, `FuzzValidateSnapshot`
  - Native Go mutation gate: `go run ./cmd/mutgate` (100% mutant kill-rate required; `0` survivors)

## 2. Positive & Negative / Anti-Vacuity Vector Matrix

| Vector | Rules | Positive Case (Anti-Vacuity Witness) | Negative / Exact Refusal Case |
| --- | --- | --- | --- |
| `V1-Hierarchy-IDs` | `AB-DOM-001..005` | Create `epic -> story -> task/bug`, case-insensitive `Get("task-001")`, normalized sorted labels, UTC timestamps | `epic` with parent -> `ErrInvalidParent`; `story` under `task` -> `ErrInvalidParent`; `TASK-000` -> `ErrInvalidRequest`; control char `ESC`/NUL in title -> `ErrInvalidRequest`; >10000 elements -> `ErrPayloadTooLarge` |
| `V2-DAG-Guards` | `AB-DOM-006..009` | Valid DAG `Link`, complete blocker -> dependent unblocks & transitions `in_progress`/`review`/`done`, `Unlink` removes edge (incl. repairing injected dangling/self edge) | Self-edge / 2-node / 3-node cycle -> `ErrDependencyCycle`; ancestor/descendant edge -> `ErrDependencyConflict`; blocked `Update`/`Claim` -> `ErrBlocked`; `Link` onto `done` element or `cancelled` blocker -> `ErrBlocked`/`ErrDependencyConflict`; `Delete` referenced node -> `ErrDependencyConflict` + `blocking_ids`; `Unlink` missing edge -> `ErrNotFound` |
| `V3-Claim-CAS` | `AB-DOM-010..012` | Unblocked `Claim` transitions `open`/`blocked` -> `in_progress`, idempotent same-owner re-claim, `Release` clears assignee to `open`/`blocked`, matching `expected` rev advances `+1` | Empty assignee -> `ErrInvalidRequest`; `Claim` or `Release` on `done`/`cancelled` -> `ErrDependencyConflict`; second worker claim/release -> `ErrAlreadyClaimed` + `current_assignee`; stale `expected` rev -> `ErrRevisionConflict` + `expected`/`actual` details with 0 mutations |
| `V4-Plan-Frontier-Diagnose` | `AB-DOM-013..016` | Deterministic Kahn phases, `Active: true` omits `done` AND `cancelled` and strips satisfied blockers, container with dep edges preserved, critical-path lexicographic tie-break, `Frontier` priority/critical/ID sort, `List` valid filters | Invalid `ListFilter.Type`/`Status` or `FrontierOptions.Type` -> `ErrInvalidRequest`; missing `ScopeID` -> `ErrNotFound`; injected cycle/dangling/cancelled -> `Plan.Usable=false` (unschedulable cycle nodes omitted from phases); injected missing/corrupt blob -> `Diagnose.Healthy=false` with exact `missing_blob`/`corrupt_blob` reasons |
| `V5-Resources-Snapshots-Sentinels` | `AB-DOM-017..020` | File attach (SHA-256 + exact size), description <=4096 B, link attach (`https://`, `file:///abs`, clean relative), `Export`/`Import` round-trip (retaining monotonic high-water counters), `errors.Is` + `errors.As` across all 18 closed sentinel codes | `../escape`, `" foo "`, `a//b`, `javascript:alert(1)`, `file://`, desc >4096 B -> `ErrInvalidResource`; nil file reader -> `ErrInvalidResource`; >16 MiB file -> `ErrPayloadTooLarge`; cross-project or omitted-collection snapshot (`counters`/`elements`/`blobs` nil) -> `ErrInvalidRequest`; total snapshot blobs >20 MiB on `Export` or `Import` -> `ErrPayloadTooLarge`; mismatched SHA-256 or extra blob -> `ErrInvalidResource` |

## 3. Bounded Fuzz & 100%-Kill Mutation Targets

- **Fuzz Targets:** `FuzzValidateElementID`, `FuzzValidateResourceName`, `FuzzValidateLinkURI` (`internal/model`), `FuzzValidateSnapshot` (`internal/domain`).
- **Mutation Gate Execution Contract (`mutgate` — Non-Vacuous 100% Kill-Rate):** Fixed nonempty registry (`>= 20` uniquely named mutants spanning `SPEC-001`, `SPEC-003`, `SPEC-004`, `SPEC-005`), each paired with an exact package, an exact single-purpose test function (`TestName`), AND a unique killing-assertion marker (`MUTATION_KILL:<mutant-id>` emitted ONLY by the specific guard assertion on failure, never by fixture setup). Runner MUST: (1) verify clean baseline passes `go test -count=1 ./...` AND verify each mutant's named `TestName` passes (`--- PASS: <TestName>`) in an equivalent unmutated isolated workspace, (2) verify every mutant's source anchor matches exact count `== 1`, (3) copy module into an isolated `0700` temp workspace per mutant and verify mutant compiles cleanly (`go test -c` — compilation error is a gate FAILURE, never a kill), (4) run `-run ^<TestName>$` with `-v` and require BOTH `--- FAIL: <TestName>` AND the exact unique marker `MUTATION_KILL:<mutant-id>` within bounded timeout (rejecting unrelated fixture failures or missing assertion markers), (5) fail the gate if ANY mutant is skipped, unmatched, uncompilable, timed out, fails without its unique marker, or survives (`killed == total && total >= 20`).
- **Mutation Targets (`CONF-001` subset):**
  1. `internal/model/validate.go`: `AllowedParent` epic/story/task guards; `ValidateResourceName` traversal/whitespace checks; `ValidateLinkURI` scheme-smuggling (`:` in first segment) & `..` checks; `ValidElementID` zero-ordinal check.
  2. `internal/domain/graph.go`: Tarjan SCC self-edge & multi-node cycle check; `blocked()` non-done guard; `checkAncestry()` ancestor/descendant guard; `Plan` `Active` terminal (`done`/`cancelled`) filter.
  3. `internal/domain/engine.go`: `Claim` terminal/blocked/owner guards; `Release` terminal/owner/status guards; `Delete` dependent/child reference guard; `List` invalid type/status guard.
  4. `internal/domain/resources.go`: `validateSnapshot` project-match check, required-collection non-nil check, SHA-256 mismatch check, total blob bytes (`20 MiB`) cap check.

## 4. Approximation & Boundary Ledger

- Domain verification proves invariants via deterministic unit suites, three-backend differential suites, 15s bounded Go fuzzing per target, and targeted guard mutation testing (not unbounded machine-checked theorem proofs).
- `MaxElements` (`10000`), `MaxSnapshotBlobsBytes` (`20 MiB`), and `MaxSnapshotBytes` (`32 MiB`) boundary tests exercise exact limit and limit+1 inputs (including multi-blob base64 padding + large metadata combinations) on synthetic fixtures.
