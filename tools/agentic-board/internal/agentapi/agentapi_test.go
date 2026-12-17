package agentapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/relux-works/agentic-board/internal/agentapi"
	"github.com/relux-works/agentic-board/internal/localfs"
	"github.com/relux-works/agentic-board/internal/model"
	"github.com/relux-works/skill-agent-facing-api/agentquery"
)

func seedDeterministicBoard(t *testing.T) *localfs.Store {
	t.Helper()
	ctx := context.Background()
	store, err := localfs.Init(filepath.Join(t.TempDir(), ".agentic-board"), "demo")
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	noteContent := []byte("Line one about CAS\nLine two with \x1b[31mRED\x1b[0m and \u0085 C1\nLine three about <HTML> & stuff\n")
	sum := sha256.Sum256(noteContent)
	shaHex := hex.EncodeToString(sum[:])

	snap := model.Snapshot{
		Project:       "demo",
		SchemaVersion: model.SchemaVersion,
		Revision:      5,
		Counters:      map[string]uint64{model.TypeEpic: 1, model.TypeTask: 2},
		Elements: []model.Element{
			{
				ID: "EPIC-001", Type: model.TypeEpic, Title: "Core <Platform> & Auth",
				Status: model.StatusOpen, Priority: model.PriorityHigh, Repo: "backend",
				CreatedAt: t0, UpdatedAt: t0,
			},
			{
				ID: "TASK-001", Type: model.TypeTask, Title: "Build API",
				Description: "Handles \x1b[32mgreen\x1b[0m & <tags>",
				Status:      model.StatusOpen, Priority: model.PriorityCritical,
				ParentID: "EPIC-001", Repo: "backend", Assignee: "alice",
				Labels: []string{"api", "p0"},
				Notes: []model.Note{
					{ID: "N-1", Author: "lead", Text: "Watch \x1b[31mESC\x1b[0m in CAS path", CreatedAt: t0},
				},
				Resources: []model.Resource{
					{
						Name: "notes.txt", Kind: model.ResourceKindFile,
						SHA256: shaHex, Size: int64(len(noteContent)),
						Description: "Spec notes", CreatedAt: t0,
					},
				},
				CreatedAt: t0, UpdatedAt: t0,
			},
			{
				ID: "TASK-002", Type: model.TypeTask, Title: "Build UI",
				Status: model.StatusOpen, Priority: model.PriorityLow,
				ParentID: "EPIC-001", Repo: "frontend",
				BlockedBy: []string{"TASK-001"},
				CreatedAt: t0, UpdatedAt: t0,
			},
		},
		Blobs: map[string][]byte{
			"TASK-001/notes.txt": noteContent,
		},
	}
	if _, err := store.Import(ctx, snap, nil); err != nil {
		t.Fatalf("Import seed: %v", err)
	}
	return store
}

func TestQuerySchemaGuideFiltersSortBatchAndTypedErrors(t *testing.T) {
	ctx := context.Background()
	store := seedDeterministicBoard(t)
	eng := agentapi.New(store)

	// 1. schema() includes operations, fields, presets, filterable/sortable, mutations, and lightweight guides TOC.
	out, err := eng.Query(ctx, `schema()`, agentquery.HumanReadable)
	if err != nil {
		t.Fatalf("schema(): %v", err)
	}
	var sch map[string]any
	if err := json.Unmarshal(out, &sch); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	if _, ok := sch["guides"]; !ok {
		t.Fatalf("schema() missing guides TOC")
	}
	if _, ok := sch["mutationMetadata"]; !ok {
		t.Fatalf("schema() missing mutationMetadata")
	}

	// 2. guide() and guide(topic="worktree-workflow") succeed; unknown topic returns typed NOT_FOUND (exit 4).
	gAll, err := eng.Query(ctx, `guide()`, agentquery.HumanReadable)
	if err != nil || !strings.Contains(string(gAll), "worktree-workflow") {
		t.Fatalf("guide() failed: err=%v out=%s", err, gAll)
	}
	gOne, err := eng.Query(ctx, `guide(topic="worktree-workflow")`, agentquery.HumanReadable)
	if err != nil || !strings.Contains(string(gOne), "worker-task-lifecycle") ||
		!strings.Contains(string(gOne), "AGENTIC_BOARD_AUTHOR") ||
		!strings.Contains(string(gOne), ".git/info/exclude") ||
		!strings.Contains(string(gOne), "git commit -S") ||
		!strings.Contains(string(gOne), "solo Lead") {
		t.Fatalf("guide(topic) failed or missing DIR-172 workflow rules: err=%v out=%s", err, gOne)
	}
	gMiss, err := eng.Query(ctx, `guide(topic="missing")`, agentquery.HumanReadable)
	if !errors.Is(err, model.ErrNotFound) || model.ExitCode(err) != 4 {
		t.Fatalf("guide(missing) err=%v (exit %d), want ErrNotFound exit 4", err, model.ExitCode(err))
	}
	if !strings.Contains(string(gMiss), `"available_topics"`) || !strings.Contains(string(gMiss), `"NOT_FOUND"`) {
		t.Fatalf("guide(missing) lost typed error/details: %s", gMiss)
	}

	// 3. Domain-equivalent filtering: exact case-sensitive repo & assignee, case-insensitive parent_id.
	outRepoMatch, err := eng.Query(ctx, `list(repo=backend, assignee=alice) { id repo assignee }`, agentquery.HumanReadable)
	if err != nil || !strings.Contains(string(outRepoMatch), "TASK-001") {
		t.Fatalf("exact repo/assignee failed: err=%v out=%s", err, outRepoMatch)
	}
	outRepoCase, err := eng.Query(ctx, `list(repo=Backend) { id }`, agentquery.HumanReadable)
	if err != nil || string(outRepoCase) != "[]" {
		t.Fatalf("repo=Backend MUST be exact match (empty), got err=%v out=%s", err, outRepoCase)
	}
	outParentCI, err := eng.Query(ctx, `list(parent_id=epic-001, sort_priority=asc) { id priority }`, agentquery.HumanReadable)
	if err != nil {
		t.Fatalf("parent_id case-insensitive failed: %v", err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(outParentCI, &rows); err != nil || len(rows) != 2 || rows[0]["id"] != "TASK-001" || rows[1]["id"] != "TASK-002" {
		t.Fatalf("sort_priority=asc ordering wrong: %s", outParentCI)
	}

	// 4. HTML escaping disabled (<, >, & preserved literally in JSON).
	outHTML, err := eng.Query(ctx, `get(EPIC-001) { id title }`, agentquery.HumanReadable)
	if err != nil || !strings.Contains(string(outHTML), "Core <Platform> & Auth") {
		t.Fatalf("HTML escaping not disabled in JSON: %s", outHTML)
	}

	// 5. Compact output neutralizes raw ESC and C1 control bytes.
	outCompact, err := eng.Query(ctx, `get(TASK-001) { id description }`, agentquery.LLMReadable)
	if err != nil {
		t.Fatalf("compact get: %v", err)
	}
	if bytes.Contains(outCompact, []byte{0x1b}) {
		t.Fatalf("compact output leaked raw ESC: %q", outCompact)
	}

	// 6. Batch query with mixed error precedence (exit 4 not_found beats exit 2 validation).
	batchOut, batchErr := eng.Query(ctx, `list(bogus=1); get(TASK-999)`, agentquery.HumanReadable)
	if model.ExitCode(batchErr) != 4 {
		t.Fatalf("mixed batch precedence exit = %d (%v), want 4", model.ExitCode(batchErr), batchErr)
	}
	if !strings.Contains(string(batchOut), "not_found") || !strings.Contains(string(batchOut), "VALIDATION_ERROR") {
		t.Fatalf("batch output missing typed error objects: %s", batchOut)
	}

	// 7. summary() omits transport-specific mode field for local/remote parity.
	sumOut, err := eng.Query(ctx, `summary()`, agentquery.HumanReadable)
	if err != nil {
		t.Fatalf("summary(): %v", err)
	}
	var sumMap map[string]any
	if err := json.Unmarshal(sumOut, &sumMap); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if _, hasMode := sumMap["mode"]; hasMode {
		t.Fatalf("summary() must omit transport-specific mode field: %s", sumOut)
	}

	// 8. list(search=...) matches domain.List (ID, Title, Description, AcceptanceCriteria; NOT notes-only).
	outByID, err := eng.Query(ctx, `list(search="TASK-002") { id }`, agentquery.HumanReadable)
	if err != nil || !strings.Contains(string(outByID), "TASK-002") {
		t.Fatalf("search by ID failed: err=%v out=%s", err, outByID)
	}
	outNoteOnly, err := eng.Query(ctx, `list(search="CAS path") { id }`, agentquery.HumanReadable)
	if err != nil || string(outNoteOnly) != "[]" {
		t.Fatalf("search matched note-only text diverging from domain.List: err=%v out=%s", err, outNoteOnly)
	}
}

type churningSummaryProvider struct {
	model.DataProvider
	rev atomic.Uint64
}

func (p *churningSummaryProvider) Info(ctx context.Context) (model.BoardInfo, error) {
	info, err := p.DataProvider.Info(ctx)
	info.Revision = model.Revision(p.rev.Add(1))
	return info, err
}

func (p *churningSummaryProvider) Frontier(ctx context.Context, opts model.FrontierOptions) ([]model.FrontierItem, model.Revision, error) {
	items, _, err := p.DataProvider.Frontier(ctx, opts)
	return items, model.Revision(p.rev.Add(1)), err
}

func TestSummaryRevisionChurnAndDryRunValidationRegressions(t *testing.T) {
	ctx := context.Background()
	store := seedDeterministicBoard(t)

	// 1. summary() fails closed with ErrUnavailable under continuous revision churn.
	churn := &churningSummaryProvider{DataProvider: store}
	if _, err := agentapi.New(churn).Query(ctx, `summary()`, agentquery.HumanReadable); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("summary() under churn = %v, want ErrUnavailable", err)
	}

	// 2. Empty blocked_by CSV entries rejected cleanly before writes.
	eng := agentapi.New(store)
	infoBefore, _ := store.Info(ctx)
	for _, bad := range []string{
		`create(type=task, title="EmptyBlocker", blocked_by="")`,
		`create(type=task, title="TrailingComma", blocked_by="TASK-001,")`,
	} {
		if _, err := eng.Mutate(ctx, bad, agentapi.MutateOptions{Mode: agentquery.HumanReadable}); !errors.Is(err, model.ErrInvalidRequest) {
			t.Fatalf("%s = %v, want ErrInvalidRequest", bad, err)
		}
	}

	// 3. --dry-run rejects nonexistent parent/blocker, out-of-range checklist index, absent resource, and referenced delete with 0 writes!
	for _, tc := range []struct {
		expr string
		want *model.Error
	}{
		{`create(type=task, title="BadParent", parent=EPIC-999)`, model.ErrInvalidParent},
		{`create(type=task, title="BadBlocker", blocked_by="TASK-999")`, model.ErrNotFound},
		{`check(TASK-001, op=done, index=99)`, model.ErrInvalidRequest},
		{`remove_resource(TASK-001, name="absent.txt")`, model.ErrNotFound},
		{`delete(TASK-001)`, model.ErrDependencyConflict},
	} {
		if _, err := eng.Mutate(ctx, tc.expr, agentapi.MutateOptions{DryRun: true, Mode: agentquery.HumanReadable}); !errors.Is(err, tc.want) {
			t.Fatalf("dry-run %q = %v, want %v", tc.expr, err, tc.want)
		}
	}
	infoAfter, _ := store.Info(ctx)
	if infoAfter.Revision != infoBefore.Revision {
		t.Fatalf("dry-run/refused calls mutated board: rev %d -> %d", infoBefore.Revision, infoAfter.Revision)
	}

	// 4. Dry-run MUST use authoritative high-water counters (not fabricated max(existing)) after deletion AND enforce counter/revision exhaustion!
	delStore, err := localfs.Init(filepath.Join(t.TempDir(), ".agentic-board"), "cnt")
	if err != nil {
		t.Fatal(err)
	}
	defer delStore.Close()
	first, _, err := delStore.Create(ctx, model.CreateInput{Type: model.TypeTask, Title: "Temp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := delStore.Delete(ctx, first.ID, nil); err != nil {
		t.Fatal(err)
	}
	delEng := agentapi.New(delStore)
	// Because TASK-001 was deleted, high-water counter is 1 -> next create allocates TASK-002 (NOT TASK-001)!
	if _, err := delEng.Mutate(ctx, `create(type=task, title="Next"); update(TASK-001, priority=high)`, agentapi.MutateOptions{DryRun: true}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("dry-run fabricated TASK-001 after deletion: got %v, want ErrNotFound", err)
	}
	if _, err := delEng.Mutate(ctx, `create(type=task, title="Next"); update(TASK-002, priority=high)`, agentapi.MutateOptions{DryRun: true}); err != nil {
		t.Fatalf("dry-run authoritative TASK-002 allocation failed: %v", err)
	}
	// Counter exhaustion (99999999) MUST fail in dry-run just like real Create!
	maxSnap := model.Snapshot{
		Project: "cnt", SchemaVersion: model.SchemaVersion,
		Counters: map[string]uint64{model.TypeTask: 99999999},
		Elements: []model.Element{},
		Blobs:    map[string][]byte{},
	}
	if _, err := delStore.Import(ctx, maxSnap, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := delEng.Mutate(ctx, `create(type=task, title="Overflow")`, agentapi.MutateOptions{DryRun: true}); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("dry-run missed counter exhaustion: got %v, want ErrInvalidRequest", err)
	}
	// Revision exhaustion (^Revision(0)) MUST fail in dry-run with ErrStorageError!
	maxRevProv := &maxRevProvider{DataProvider: delStore}
	if _, err := agentapi.New(maxRevProv).Mutate(ctx, `create(type=epic, title="MaxRev")`, agentapi.MutateOptions{DryRun: true}); !errors.Is(err, model.ErrStorageError) {
		t.Fatalf("dry-run missed revision exhaustion: got %v, want ErrStorageError", err)
	}

	// 5. On a >20 MiB / degraded board where Export returns ErrPayloadTooLarge, dry-run create
	// MUST fail closed with ErrUnavailable (zero fabricated counters!), while non-allocating
	// dry-run statements (update/delete) continue to validate cleanly with 0 writes.
	overProv := &oversizedExportProvider{DataProvider: store}
	overEng := agentapi.New(overProv)
	if _, err := overEng.Mutate(ctx, `create(type=task, title="NoFabricate")`, agentapi.MutateOptions{DryRun: true}); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("dry-run create on >20MiB board = %v, want ErrUnavailable", err)
	}
	if _, err := overEng.Mutate(ctx, `update(TASK-001, priority=high); delete(TASK-002)`, agentapi.MutateOptions{DryRun: true}); err != nil {
		t.Fatalf("dry-run non-allocating batch on >20MiB board failed: %v", err)
	}

	// 6. Cached dry-run engine MUST re-check current board revision on subsequent statements in a batch!
	baseInfo, err := store.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	baseRev := baseInfo.Revision
	driftCAS := &bumpRevOnSubsequentInfoProvider{DataProvider: store}
	driftOut, driftErr := agentapi.New(driftCAS).Mutate(ctx, `update(TASK-001, priority=high); update(TASK-002, priority=high)`, agentapi.MutateOptions{
		DryRun:   true,
		Expected: &baseRev,
	})
	if !errors.Is(driftErr, model.ErrRevisionConflict) {
		t.Fatalf("cached dry-run batch CAS drift = %v (out=%s), want ErrRevisionConflict", driftErr, driftOut)
	}
	driftNoCAS := &bumpRevOnSubsequentInfoProvider{DataProvider: store}
	if _, err := agentapi.New(driftNoCAS).Mutate(ctx, `update(TASK-001, priority=high); update(TASK-002, priority=high)`, agentapi.MutateOptions{DryRun: true}); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("cached dry-run batch drift without --if-match = %v, want ErrUnavailable", err)
	}
}

type maxRevProvider struct {
	model.DataProvider
}

func (p *maxRevProvider) Info(ctx context.Context) (model.BoardInfo, error) {
	info, err := p.DataProvider.Info(ctx)
	info.Revision = ^model.Revision(0)
	return info, err
}

type oversizedExportProvider struct {
	model.DataProvider
}

func (p *oversizedExportProvider) Export(context.Context) (model.Snapshot, error) {
	return model.Snapshot{}, model.NewError(model.CodePayloadTooLarge, "snapshot exceeds 32 MiB cap")
}

type bumpRevOnSubsequentInfoProvider struct {
	model.DataProvider
	calls atomic.Int64
}

func (p *bumpRevOnSubsequentInfoProvider) Info(ctx context.Context) (model.BoardInfo, error) {
	info, err := p.DataProvider.Info(ctx)
	if p.calls.Add(1) >= 2 {
		info.Revision++
	}
	return info, err
}

func TestMutationBatchCASFailStopDryRunConfirmAndAllowedValues(t *testing.T) {
	ctx := context.Background()
	store := seedDeterministicBoard(t)
	eng := agentapi.New(store)

	// 1. Layer-1 enum validation returns INVALID_VALUE with allowed_values and hint (exit 2).
	out, err := eng.Mutate(ctx, `create(type=bogus, title="X")`, agentapi.MutateOptions{Mode: agentquery.HumanReadable})
	if model.ExitCode(err) != 2 {
		t.Fatalf("invalid enum exit = %d, want 2", model.ExitCode(err))
	}
	var res agentapi.MutationOutcome
	if uerr := json.Unmarshal(out, &res); uerr != nil || res.Ok || len(res.Errors) == 0 ||
		res.Errors[0].Code != agentquery.ErrInvalidValue || len(res.Errors[0].AllowedValues) != 4 || res.Errors[0].Hint == "" {
		t.Fatalf("expected INVALID_VALUE + allowed_values + hint, got %s", out)
	}

	// 2. Inline dry_run and duplicate keys refused pre-execution with 0 mutations.
	infoBefore, _ := store.Info(ctx)
	for _, bad := range []string{
		`delete(TASK-001, dry_run=false)`,
		`create(type=task, type=bug, title="dup")`,
	} {
		if _, err := eng.Mutate(ctx, bad, agentapi.MutateOptions{DryRun: true}); model.ExitCode(err) != 2 {
			t.Fatalf("%q exit = %d, want 2", bad, model.ExitCode(err))
		}
	}
	infoAfter, _ := store.Info(ctx)
	if infoAfter.Revision != infoBefore.Revision {
		t.Fatalf("revision changed after refused inline dry_run/duplicate key")
	}

	// 3. Destructive AST anti-vacuity: valid batch with quoted semicolon + delete/remove_resource without --confirm -> exit 2, 0 mutations.
	for _, expr := range []string{
		`create(type=task, title="A;B"); delete(TASK-002)`,
		`create(type=task, title="A;B"); remove_resource(TASK-001, name="notes.txt")`,
	} {
		_, err := eng.Mutate(ctx, expr, agentapi.MutateOptions{Confirm: false, DryRun: false})
		if model.ExitCode(err) != 2 || !strings.Contains(err.Error(), "--confirm") {
			t.Fatalf("unconfirmed destructive %q got err=%v, want --confirm refusal exit 2", expr, err)
		}
	}
	infoAfter, _ = store.Info(ctx)
	if infoAfter.Revision != infoBefore.Revision {
		t.Fatalf("unconfirmed destructive batch mutated board: rev %d -> %d", infoBefore.Revision, infoAfter.Revision)
	}

	// 4. --dry-run checks CAS & target existence with zero mutations.
	stale := infoBefore.Revision + 99
	if _, err := eng.Mutate(ctx, `delete(TASK-002)`, agentapi.MutateOptions{DryRun: true, Expected: &stale}); !errors.Is(err, model.ErrRevisionConflict) {
		t.Fatalf("dry-run stale CAS = %v, want ErrRevisionConflict", err)
	}
	cur := infoBefore.Revision
	dryOut, err := eng.Mutate(ctx, `delete(TASK-002)`, agentapi.MutateOptions{DryRun: true, Expected: &cur})
	if err != nil || !strings.Contains(string(dryOut), `"dry_run":true`) {
		t.Fatalf("dry-run delete failed: err=%v out=%s", err, dryOut)
	}
	infoAfter, _ = store.Info(ctx)
	if infoAfter.Revision != infoBefore.Revision {
		t.Fatalf("dry-run mutated board")
	}

	// 5. Fail-stop CAS batch: statement 1 fails (missing TASK-999), statement 2 MUST be SKIPPED (zero mutations!).
	failOut, failErr := eng.Mutate(ctx, `update(TASK-999, title="X"); create(type=task, title="ShouldSkip")`, agentapi.MutateOptions{
		Mode:     agentquery.HumanReadable,
		Expected: &cur,
	})
	if !errors.Is(failErr, model.ErrNotFound) || model.ExitCode(failErr) != 4 {
		t.Fatalf("fail-stop batch err = %v, want ErrNotFound exit 4", failErr)
	}
	var outcomes []agentapi.MutationOutcome
	if err := json.Unmarshal(failOut, &outcomes); err != nil || len(outcomes) != 2 ||
		outcomes[0].Ok || outcomes[1].Ok || len(outcomes[1].Errors) == 0 || outcomes[1].Errors[0].Code != "SKIPPED" {
		t.Fatalf("expected stmt 2 SKIPPED, got %s", failOut)
	}
	infoAfter, _ = store.Info(ctx)
	if infoAfter.Revision != cur {
		t.Fatalf("failed batch still mutated board: rev %d -> %d", cur, infoAfter.Revision)
	}

	// 6. Valid batched CAS chaining: rev N -> N+1 -> N+2 with quoted semicolon intact.
	okOut, okErr := eng.Mutate(ctx, `create(type=task, title="A;B"); create(type=task, title="C")`, agentapi.MutateOptions{
		Mode:     agentquery.HumanReadable,
		Expected: &cur,
	})
	if okErr != nil {
		t.Fatalf("chained CAS batch failed: %v out=%s", okErr, okOut)
	}
	infoAfter, _ = store.Info(ctx)
	if infoAfter.Revision != cur+2 {
		t.Fatalf("chained CAS rev = %d, want %d", infoAfter.Revision, cur+2)
	}

	// 7. Confirmed destructive delete & remove_resource succeed (anti-vacuity positive counterparts).
	if _, err := eng.Mutate(ctx, `delete(TASK-002); remove_resource(TASK-001, name="notes.txt")`, agentapi.MutateOptions{Confirm: true}); err != nil {
		t.Fatalf("confirmed destructive batch failed: %v", err)
	}
}

func TestMutateCompactReceiptsAuthorshipAndCreateChecks(t *testing.T) {
	ctx := context.Background()
	store, err := localfs.Init(filepath.Join(t.TempDir(), ".agentic-board"), "ux")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	eng := agentapi.New(store)

	// 1. create(..., checks=[...]) positive + quoted semicolon + empty array + quoted string containing checks=[...]
	longDesc := "LONG_DESC_MARKER " + strings.Repeat("d", 1500)
	cOut, err := eng.Mutate(ctx, `create(type=task, title="Checks & Compact", desc="`+longDesc+`", checks=["Write spec", "Verify; test", "Run vet"]); create(type=task, title="Literal checks=[1,2]", checks=[])`, agentapi.MutateOptions{
		Mode: agentquery.LLMReadable,
	})
	if err != nil {
		t.Fatalf("create with checks failed: %v out=%s", err, cOut)
	}
	if strings.Contains(string(cOut), "LONG_DESC_MARKER") {
		t.Fatalf("compact create receipt leaked full description: %s", cOut)
	}
	var compactCreates []map[string]any
	if err := json.Unmarshal(cOut, &compactCreates); err != nil || len(compactCreates) != 2 ||
		compactCreates[0]["op"] != "create" || compactCreates[0]["id"] != "TASK-001" || compactCreates[0]["status"] != "open" || compactCreates[0]["ok"] != true {
		t.Fatalf("unexpected compact create receipts: %s (err=%v)", cOut, err)
	}
	el1, _, err := store.Get(ctx, "TASK-001")
	if err != nil || len(el1.Checklist) != 3 || el1.Checklist[0].Text != "Write spec" || el1.Checklist[1].Text != "Verify; test" || el1.Checklist[2].Text != "Run vet" {
		t.Fatalf("TASK-001 checklist mismatch: %+v err=%v", el1.Checklist, err)
	}
	el2, _, err := store.Get(ctx, "TASK-002")
	if err != nil || el2.Title != "Literal checks=[1,2]" || len(el2.Checklist) != 0 {
		t.Fatalf("TASK-002 mismatch: title=%q checks=%+v err=%v", el2.Title, el2.Checklist, err)
	}

	// Quoted JSON array form also accepted and validated in --dry-run (0 writes).
	infoBefore, _ := store.Info(ctx)
	if _, err := eng.Mutate(ctx, `create(type=task, title="DryChecks", checks=["step 1", "step 2"])`, agentapi.MutateOptions{DryRun: true, Mode: agentquery.LLMReadable}); err != nil {
		t.Fatalf("dry-run create with checks failed: %v", err)
	}
	if _, err := eng.Mutate(ctx, `create(type=task, title="QuotedChecks", checks="[\"a\",\"b\"]")`, agentapi.MutateOptions{DryRun: true}); err != nil {
		t.Fatalf("dry-run create with quoted JSON checks failed: %v", err)
	}
	// Negative checks validation cases -> ErrInvalidRequest, 0 writes.
	for _, bad := range []string{
		`create(type=task, title="Bad", checks=[""])`,
		`create(type=task, title="Bad", checks=["  "])`,
		`create(type=task, title="Bad", checks=[123])`,
		`create(type=task, title="Bad", checks=["unclosed)`,
		`create(type=task, title="Bad", checks=[["nested"]])`,
		`create(type=task, title="Bad", checks=["a",])`,
		`create(type=task, title="Bad", checks="not-array")`,
		`create(type=task, title="Bad", checks=["a"], checks=["b"])`,
	} {
		if _, err := eng.Mutate(ctx, bad, agentapi.MutateOptions{Mode: agentquery.LLMReadable}); !errors.Is(err, model.ErrInvalidRequest) {
			t.Fatalf("invalid checks %q = %v, want ErrInvalidRequest", bad, err)
		}
	}
	infoAfter, _ := store.Info(ctx)
	if infoAfter.Revision != infoBefore.Revision {
		t.Fatalf("refused/dry-run checks mutated board: %d -> %d", infoBefore.Revision, infoAfter.Revision)
	}

	// 2. Consistent authorship across batch (claim + note + status + release) + compact receipt size check!
	// Seed an initial accumulated note so we verify compact output never echoes note history.
	if _, _, err := store.AddNote(ctx, "TASK-001", "seed", "ACCUMULATED_NOTE_BODY "+strings.Repeat("n", 800), nil); err != nil {
		t.Fatal(err)
	}
	batchExpr := `claim(TASK-001, by="lead", note="claimed work"); note(TASK-001, text="progress x"); status(TASK-001, status=review, note="ready for review"); release(TASK-001, status=open, note="handing off")`
	compactOut, err := eng.Mutate(ctx, batchExpr, agentapi.MutateOptions{
		Mode:           agentquery.LLMReadable,
		ExplicitAuthor: "lead",
		DefaultAuthor:  "os-user-must-not-leak",
	})
	if err != nil {
		t.Fatalf("authorship batch failed: %v out=%s", err, compactOut)
	}
	if strings.Contains(string(compactOut), "LONG_DESC_MARKER") || strings.Contains(string(compactOut), "ACCUMULATED_NOTE_BODY") {
		t.Fatalf("compact batch receipt leaked element body or note history: %s", compactOut)
	}
	if len(compactOut) > 450 {
		t.Fatalf("compact 4-step receipt too verbose (%d bytes): %s", len(compactOut), compactOut)
	}
	var compactBatch []map[string]any
	if err := json.Unmarshal(compactOut, &compactBatch); err != nil || len(compactBatch) != 4 ||
		compactBatch[0]["op"] != "claim" || compactBatch[0]["assignee"] != "lead" ||
		compactBatch[1]["op"] != "note" || compactBatch[2]["op"] != "status" || compactBatch[2]["status"] != "review" ||
		compactBatch[3]["op"] != "release" || compactBatch[3]["status"] != "open" {
		t.Fatalf("unexpected compact 4-step receipts: %s", compactOut)
	}
	// Verify ALL 4 new notes attributed to "lead" (never "os-user-must-not-leak")!
	got1, _, err := store.Get(ctx, "TASK-001")
	if err != nil || len(got1.Notes) != 5 {
		t.Fatalf("expected 5 notes on TASK-001, got %+v err=%v", got1.Notes, err)
	}
	for i := 1; i < 5; i++ {
		if got1.Notes[i].Author != "lead" {
			t.Fatalf("note[%d] author = %q, want %q (full=%+v)", i, got1.Notes[i].Author, "lead", got1.Notes[i])
		}
	}

	// Verify inline author="..." overrides by/default on claim/release/status/note,
	// and without ExplicitAuthor, claim/release with by="w1" uses "w1" rather than OS $USER!
	if _, err := eng.Mutate(ctx, `claim(TASK-002, by="w1", note="w1 claim"); release(TASK-002, by="w1", note="lead override", author="lead")`, agentapi.MutateOptions{
		Mode:          agentquery.LLMReadable,
		DefaultAuthor: "os-user-must-not-leak",
	}); err != nil {
		t.Fatalf("inline author override batch failed: %v", err)
	}
	got2, _, err := store.Get(ctx, "TASK-002")
	if err != nil || len(got2.Notes) != 2 || got2.Notes[0].Author != "w1" || got2.Notes[1].Author != "lead" {
		t.Fatalf("inline author precedence mismatch: %+v err=%v", got2.Notes, err)
	}
	// Explicit empty author="" in DSL MUST be refused with ErrInvalidRequest.
	for _, bad := range []string{
		`note(TASK-002, text="x", author="")`,
		`status(TASK-002, status=open, note="x", author="  ")`,
		`release(TASK-002, note="x", author="")`,
	} {
		if _, err := eng.Mutate(ctx, bad, agentapi.MutateOptions{}); !errors.Is(err, model.ErrInvalidRequest) {
			t.Fatalf("empty author %q = %v, want ErrInvalidRequest", bad, err)
		}
	}
	// HumanReadable (--json) MUST still return full element payload.
	jsonOut, err := eng.Mutate(ctx, `note(TASK-001, text="json full")`, agentapi.MutateOptions{
		Mode:           agentquery.HumanReadable,
		ExplicitAuthor: "lead",
	})
	if err != nil || !strings.Contains(string(jsonOut), "LONG_DESC_MARKER") {
		t.Fatalf("HumanReadable (--json) m output lost full element receipt: err=%v out=%s", err, jsonOut)
	}
}

type countingReader struct {
	r         io.Reader
	total     *atomic.Int64
	bytesRead atomic.Int64
	closed    atomic.Bool
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.bytesRead.Add(int64(n))
	c.total.Add(int64(n))
	return n, err
}

func (c *countingReader) Close() error {
	c.closed.Store(true)
	return nil
}

// grepFixtureProvider lets us test instrumented reader caps, concurrent
// oversized/same-size replacement, invalid UTF-8, NUL binary, and non-matching glob zero fetches.
type grepFixtureProvider struct {
	model.DataProvider
	listRev       model.Revision
	elements      []model.Element
	readCalls     atomic.Int64
	bytesConsumed atomic.Int64
	readers       []*countingReader
	readersByName map[string]*countingReader
	readFn        func(id, name string) (model.Resource, io.ReadCloser, model.Revision, error)
}

func (p *grepFixtureProvider) List(context.Context, model.ListFilter) ([]model.Element, model.Revision, error) {
	return p.elements, p.listRev, nil
}

func (p *grepFixtureProvider) ReadResource(_ context.Context, id, name string) (model.Resource, io.ReadCloser, model.Revision, error) {
	p.readCalls.Add(1)
	res, rc, rev, err := p.readFn(id, name)
	if rc != nil {
		cr := &countingReader{r: rc, total: &p.bytesConsumed}
		p.readers = append(p.readers, cr)
		if p.readersByName == nil {
			p.readersByName = map[string]*countingReader{}
		}
		p.readersByName[name] = cr
		return res, cr, rev, err
	}
	return res, nil, rev, err
}

func shaHexOf(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestGrepCapsSnapshotConsistencyBinarySkipAndSanitization(t *testing.T) {
	ctx := context.Background()

	// 1. Pre-open validation rejects empty, >1024 B pattern, invalid regex, invalid glob, negative -C.
	for _, tc := range []struct {
		pat  string
		opts agentquery.SearchOptions
	}{
		{"", agentquery.SearchOptions{}},
		{strings.Repeat("a", agentapi.MaxGrepPatternBytes+1), agentquery.SearchOptions{}},
		{"[unclosed", agentquery.SearchOptions{}},
		{"ok", agentquery.SearchOptions{FileGlob: "["}},
		{"ok", agentquery.SearchOptions{FileGlob: "?*0[\xd70"}},
		{"ok", agentquery.SearchOptions{FileGlob: "?*[unclosed"}},
		{"ok", agentquery.SearchOptions{ContextLines: -1}},
	} {
		if _, err := agentapi.ValidateSearchInput(tc.pat, tc.opts); !errors.Is(err, model.ErrInvalidRequest) {
			t.Fatalf("ValidateSearchInput(%q, %+v) = %v, want ErrInvalidRequest", tc.pat, tc.opts, err)
		}
	}

	// 2. Exact 256 KiB matched vs exact 256 KiB + 1 skipped, invalid UTF-8 without NUL skipped, NUL binary skipped,
	//    concurrent oversized replacement skipped, independent revision-only mismatch (same SHA!) AND digest-only
	//    mismatch (same rev!) skipped, nonmatching --file triggers 0 ReadResource calls, every opened reader is closed,
	//    and compact output neutralizes raw ESC/C1.
	exact256K := append(bytes.Repeat([]byte("a"), int(agentapi.MaxGrepFileBytes)-7), []byte("NEEDLE\n")...)
	over256K := append([]byte("NEEDLE\n"), bytes.Repeat([]byte("a"), int(agentapi.MaxGrepFileBytes)+1-7)...)
	if int64(len(over256K)) != agentapi.MaxGrepFileBytes+1 {
		t.Fatalf("over256K length = %d, want %d", len(over256K), agentapi.MaxGrepFileBytes+1)
	}
	invalidUTF8 := []byte("NEEDLE \xff\xfe invalid utf8 no nul\n")
	nulBinary := []byte("NEEDLE \x00 binary\n")
	escText := []byte("NEEDLE \x1b[31mRED\x1b[0m \u0085 end\n")
	revOnlyContent := []byte("NEEDLE_REV_ONLY_1")
	origDigestContent := []byte("ORIG_DIGEST_12345")
	replacedDigestContent := []byte("NEEDLE_DIGEST_999") // exact same length!

	blobs := map[string][]byte{
		"exact.txt":      exact256K,
		"over.txt":       over256K,
		"badutf8.txt":    invalidUTF8,
		"nulbin.txt":     nulBinary,
		"esc.txt":        escText,
		"revonly.txt":    revOnlyContent,
		"digestonly.txt": origDigestContent,
		"overswap.txt":   []byte("small"),
	}
	var resources []model.Resource
	for name, b := range blobs {
		resources = append(resources, model.Resource{
			Name: name, Kind: model.ResourceKindFile, SHA256: shaHexOf(b), Size: int64(len(b)),
		})
	}
	fp := &grepFixtureProvider{
		listRev: 10,
		elements: []model.Element{
			{ID: "TASK-001", Type: model.TypeTask, Title: "T", Status: model.StatusOpen, Priority: model.PriorityMedium, Resources: resources},
		},
	}
	fp.readFn = func(id, name string) (model.Resource, io.ReadCloser, model.Revision, error) {
		switch name {
		case "revonly.txt":
			// Independent revision-only mismatch: SAME SHA & size, different revision (11 != 10)!
			return model.Resource{Name: name, Kind: model.ResourceKindFile, SHA256: shaHexOf(revOnlyContent), Size: int64(len(revOnlyContent))},
				io.NopCloser(bytes.NewReader(revOnlyContent)), 11, nil
		case "digestonly.txt":
			// Independent digest-only mismatch: SAME revision (10) & size, different SHA!
			return model.Resource{Name: name, Kind: model.ResourceKindFile, SHA256: shaHexOf(replacedDigestContent), Size: int64(len(replacedDigestContent))},
				io.NopCloser(bytes.NewReader(replacedDigestContent)), 10, nil
		case "overswap.txt":
			// Concurrent oversized replacement (16 MiB) at same rev!
			big := bytes.Repeat([]byte("NEEDLE\n"), 50000)
			return model.Resource{Name: name, Kind: model.ResourceKindFile, SHA256: shaHexOf(blobs[name]), Size: int64(len(big))},
				io.NopCloser(bytes.NewReader(big)), 10, nil
		default:
			b := blobs[name]
			return model.Resource{Name: name, Kind: model.ResourceKindFile, SHA256: shaHexOf(b), Size: int64(len(b))},
				io.NopCloser(bytes.NewReader(b)), 10, nil
		}
	}

	eng := agentapi.New(fp)

	// Non-matching --file glob MUST trigger 0 ReadResource calls.
	if _, err := eng.Grep(ctx, "NEEDLE", agentquery.SearchOptions{FileGlob: "*.nomatch"}, agentquery.HumanReadable); err != nil {
		t.Fatalf("non-matching glob grep: %v", err)
	}
	if fp.readCalls.Load() != 0 {
		t.Fatalf("non-matching glob still called ReadResource %d times, want 0", fp.readCalls.Load())
	}

	// Full grep across resources: only exact.txt and esc.txt should match!
	compactOut, err := eng.Grep(ctx, "NEEDLE", agentquery.SearchOptions{}, agentquery.LLMReadable)
	if err != nil {
		t.Fatalf("grep compact: %v", err)
	}
	outStr := string(compactOut)
	if !strings.Contains(outStr, "exact.txt") || !strings.Contains(outStr, "esc.txt") {
		t.Fatalf("expected exact.txt and esc.txt matches, got:\n%s", outStr)
	}
	for _, forbidden := range []string{"over.txt", "badutf8.txt", "nulbin.txt", "revonly.txt", "digestonly.txt", "overswap.txt"} {
		if strings.Contains(outStr, forbidden) {
			t.Fatalf("forbidden resource %s appeared in grep output:\n%s", forbidden, outStr)
		}
	}
	if bytes.Contains(compactOut, []byte{0x1b}) || strings.ContainsRune(outStr, '\u0085') {
		t.Fatalf("compact grep output leaked raw ESC or C1 control: %q", compactOut)
	}
	for i, cr := range fp.readers {
		if !cr.closed.Load() {
			t.Fatalf("reader %d was not closed after grep", i)
		}
	}
	// Verify ZERO bytes were consumed from revision-mismatched, digest-mismatched, and oversized-replaced readers!
	for _, zeroName := range []string{"revonly.txt", "digestonly.txt", "overswap.txt"} {
		cr := fp.readersByName[zeroName]
		if cr == nil {
			t.Fatalf("expected ReadResource to be invoked for %s", zeroName)
		}
		if got := cr.bytesRead.Load(); got != 0 {
			t.Fatalf("disallowed replacement %s consumed %d bytes before skip, want 0", zeroName, got)
		}
		if !cr.closed.Load() {
			t.Fatalf("disallowed replacement %s reader was not closed", zeroName)
		}
	}

	// 3. Hard 4 MiB aggregate budget test with instrumented reader (including binary byte charging):
	// 16 x 256 KiB = exactly 4 MiB (15 binary + 1 text = 4 MiB), then 1 more 2-byte text file MUST NOT be read!
	binChunk := append([]byte{0x00}, bytes.Repeat([]byte("b"), int(agentapi.MaxGrepFileBytes)-1)...)
	txtChunk := append(bytes.Repeat([]byte("t"), int(agentapi.MaxGrepFileBytes)-8), []byte("HIT4MIB\n")...)
	extra2B := []byte("HI")
	var capRes []model.Resource
	capBlobs := map[string][]byte{}
	for i := range 15 {
		name := "0" + string(rune('a'+i)) + "_bin.dat"
		capBlobs[name] = binChunk
		capRes = append(capRes, model.Resource{Name: name, Kind: model.ResourceKindFile, SHA256: shaHexOf(binChunk), Size: int64(len(binChunk))})
	}
	// 16th file: 256 KiB - 1 byte so cumulative is 4 MiB - 1 byte!
	almostFull := txtChunk[:len(txtChunk)-1]
	capBlobs["16_hit.txt"] = almostFull
	capRes = append(capRes, model.Resource{Name: "16_hit.txt", Kind: model.ResourceKindFile, SHA256: shaHexOf(almostFull), Size: int64(len(almostFull))})
	// 17th file: 2 bytes — exceeds remaining 1 byte, MUST be skipped before reading!
	capBlobs["17_over.txt"] = extra2B
	capRes = append(capRes, model.Resource{Name: "17_over.txt", Kind: model.ResourceKindFile, SHA256: shaHexOf(extra2B), Size: int64(len(extra2B))})

	fpCap := &grepFixtureProvider{
		listRev: 1,
		elements: []model.Element{
			{ID: "TASK-001", Type: model.TypeTask, Title: "Cap", Status: model.StatusOpen, Priority: model.PriorityMedium, Resources: capRes},
		},
	}
	fpCap.readFn = func(id, name string) (model.Resource, io.ReadCloser, model.Revision, error) {
		b := capBlobs[name]
		return model.Resource{Name: name, Kind: model.ResourceKindFile, SHA256: shaHexOf(b), Size: int64(len(b))},
			io.NopCloser(bytes.NewReader(b)), 1, nil
	}
	capOut, err := agentapi.New(fpCap).Grep(ctx, "HI", agentquery.SearchOptions{}, agentquery.HumanReadable)
	if err != nil {
		t.Fatalf("cap grep: %v", err)
	}
	if fpCap.bytesConsumed.Load() > agentapi.MaxGrepTotalBlobBytes {
		t.Fatalf("aggregate grep bytes consumed %d > hard cap %d", fpCap.bytesConsumed.Load(), agentapi.MaxGrepTotalBlobBytes)
	}
	if !strings.Contains(string(capOut), "16_hit.txt") || strings.Contains(string(capOut), "17_over.txt") {
		t.Fatalf("4 MiB boundary mismatch: %s", capOut)
	}
}

func FuzzAgentQueryDSL(f *testing.F) {
	f.Add(`schema()`, `create(type=task, title="x", checks=["a", "b"])`, `NEEDLE`, `*.md`)
	f.Add(`list(); create(type=task, title="x")`, `create(type=task, title="a;b", checks=["unclosed); delete(TASK-001)`, `[bad`, `[bad`)
	f.Add(`get(TASK-001) { overview }`, `delete(TASK-001, dry_run=false)`, strings.Repeat("a", 1025), ``)
	eng := agentapi.New(nil)
	// Derive complete registered mutation set dynamically from schema() metadata.
	rawSchema, err := eng.Query(context.Background(), `schema()`, agentquery.HumanReadable)
	if err != nil {
		f.Fatalf("schema(): %v", err)
	}
	var sch struct {
		MutationMetadata map[string]struct {
			Destructive bool `json:"destructive"`
		} `json:"mutationMetadata"`
	}
	if err := json.Unmarshal(rawSchema, &sch); err != nil || len(sch.MutationMetadata) != 11 {
		f.Fatalf("unexpected mutationMetadata: err=%v count=%d", err, len(sch.MutationMetadata))
	}
	errCodeOf := func(err error) string {
		if err == nil {
			return ""
		}
		if me, ok := model.AsError(err); ok {
			return me.Code
		}
		return "non-model:" + err.Error()
	}
	f.Fuzz(func(t *testing.T, q, m, pat, glob string) {
		astQ, errQ := eng.ValidateQuery(q)
		_, errQ2 := eng.ValidateQuery(q)
		if errCodeOf(errQ) != errCodeOf(errQ2) {
			t.Fatalf("ValidateQuery non-deterministic for %q: %v vs %v", q, errQ, errQ2)
		}
		if errQ == nil {
			for _, st := range astQ.Statements {
				if _, isMut := sch.MutationMetadata[st.Operation]; isMut {
					t.Fatalf("ValidateQuery admitted mutation %q from %q", st.Operation, q)
				}
				seen := map[string]bool{}
				for _, a := range st.Args {
					if a.Key != "" {
						if seen[a.Key] {
							t.Fatalf("ValidateQuery admitted duplicate key %q from %q", a.Key, q)
						}
						seen[a.Key] = true
					}
				}
			}
		} else if !errors.Is(errQ, model.ErrInvalidRequest) {
			t.Fatalf("ValidateQuery returned non-ErrInvalidRequest: %v", errQ)
		}
		astM, errM := eng.ValidateMutation(m, agentapi.MutateOptions{})
		_, errM2 := eng.ValidateMutation(m, agentapi.MutateOptions{})
		if errCodeOf(errM) != errCodeOf(errM2) {
			t.Fatalf("ValidateMutation non-deterministic for %q: %v vs %v", m, errM, errM2)
		}
		if errM == nil {
			for _, st := range astM.Statements {
				meta, isMut := sch.MutationMetadata[st.Operation]
				if !isMut {
					t.Fatalf("ValidateMutation admitted non-mutation %q from %q", st.Operation, m)
				}
				if meta.Destructive {
					t.Fatalf("ValidateMutation admitted unconfirmed destructive %q from %q", st.Operation, m)
				}
				seen := map[string]bool{}
				for _, a := range st.Args {
					if a.Key == "dry_run" {
						t.Fatalf("ValidateMutation admitted inline dry_run from %q", m)
					}
					if a.Key != "" {
						if seen[a.Key] {
							t.Fatalf("ValidateMutation admitted duplicate key %q from %q", a.Key, m)
						}
						seen[a.Key] = true
					}
				}
			}
		} else if !errors.Is(errM, model.ErrInvalidRequest) {
			t.Fatalf("ValidateMutation returned non-ErrInvalidRequest: %v", errM)
		}
		re, errS := agentapi.ValidateSearchInput(pat, agentquery.SearchOptions{FileGlob: glob})
		_, errS2 := agentapi.ValidateSearchInput(pat, agentquery.SearchOptions{FileGlob: glob})
		if errCodeOf(errS) != errCodeOf(errS2) {
			t.Fatalf("ValidateSearchInput non-deterministic for pat=%q glob=%q: %v vs %v", pat, glob, errS, errS2)
		}
		if errS == nil {
			if pat == "" || len(pat) > agentapi.MaxGrepPatternBytes || re == nil {
				t.Fatalf("ValidateSearchInput admitted invalid pattern %q", pat)
			}
			if _, rerr := regexp.Compile(pat); rerr != nil {
				t.Fatalf("ValidateSearchInput admitted uncompilable regex %q: %v", pat, rerr)
			}
			if glob != "" {
				if _, gerr := filepath.Match(glob, "x"); gerr != nil {
					t.Fatalf("ValidateSearchInput admitted invalid glob %q: %v", glob, gerr)
				}
			}
		} else if !errors.Is(errS, model.ErrInvalidRequest) {
			t.Fatalf("ValidateSearchInput returned non-ErrInvalidRequest: %v", errS)
		}
	})
}

// --- Targeted Mutation Gate Tests (CONF-004 V4) ---

func TestMutKill_AgentAPI_QueryReadOnlyWholeBatch(t *testing.T) {
	eng := agentapi.New(nil)
	if _, err := eng.ValidateQuery(`list(); create(type=task, title="A")`); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:agentapi-q-readonly accepted mutation in batch: %v", err)
	}
}

func TestMutKill_AgentAPI_MutateWriteOnlyWholeBatch(t *testing.T) {
	eng := agentapi.New(nil)
	if _, err := eng.ValidateMutation(`create(type=task, title="A"); list()`, agentapi.MutateOptions{}); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:agentapi-m-writeonly accepted read op in batch: %v", err)
	}
}

func TestMutKill_AgentAPI_DestructiveConfirmGuard(t *testing.T) {
	eng := agentapi.New(nil)
	if _, err := eng.ValidateMutation(`create(type=task, title="A;B"); delete(TASK-001)`, agentapi.MutateOptions{Confirm: false, DryRun: false}); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:agentapi-destructive-confirm allowed unconfirmed delete: %v", err)
	}
}

func TestMutKill_AgentAPI_ReservedDryRunAndDupKeys(t *testing.T) {
	eng := agentapi.New(nil)
	if _, err := eng.ValidateMutation(`delete(TASK-001, dry_run=false)`, agentapi.MutateOptions{DryRun: true}); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:agentapi-reserved-dryrun accepted inline dry_run: %v", err)
	}
}

func TestMutKill_AgentAPI_DupKeyRefusal(t *testing.T) {
	eng := agentapi.New(nil)
	if _, err := eng.ValidateMutation(`create(type=task, type=bug, title="X")`, agentapi.MutateOptions{}); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:agentapi-dup-key-refusal accepted duplicate key: %v", err)
	}
}

func TestMutKill_AgentAPI_BatchCASAdvancement(t *testing.T) {
	ctx := context.Background()
	store := seedDeterministicBoard(t)
	info, err := store.Info(ctx)
	if err != nil {
		t.Fatalf("setup Info failed: %v", err)
	}
	rev := info.Revision
	if _, err := agentapi.New(store).Mutate(ctx, `create(type=task, title="A"); create(type=task, title="B")`, agentapi.MutateOptions{Expected: &rev}); err != nil {
		if errors.Is(err, model.ErrRevisionConflict) {
			t.Fatalf("MUTATION_KILL:agentapi-batch-cas-advance batched --if-match hit revision_conflict without advancing CAS: %v", err)
		}
		t.Fatalf("unexpected non-CAS mutation error: %v", err)
	}
}

func TestMutKill_AgentAPI_GrepFileSizeCap(t *testing.T) {
	const limit int64 = 256 << 10
	over := append([]byte("HIT\n"), bytes.Repeat([]byte("a"), int(limit)+1-4)...)
	fp := &grepFixtureProvider{
		listRev: 1,
		elements: []model.Element{{
			ID: "TASK-001", Type: model.TypeTask, Title: "T", Status: model.StatusOpen, Priority: model.PriorityMedium,
			Resources: []model.Resource{{Name: "big.txt", Kind: model.ResourceKindFile, SHA256: shaHexOf(over), Size: int64(len(over))}},
		}},
		readFn: func(string, string) (model.Resource, io.ReadCloser, model.Revision, error) {
			return model.Resource{Name: "big.txt", Kind: model.ResourceKindFile, SHA256: shaHexOf(over), Size: int64(len(over))},
				io.NopCloser(bytes.NewReader(over)), 1, nil
		},
	}
	out, err := agentapi.New(fp).Grep(context.Background(), "HIT", agentquery.SearchOptions{}, agentquery.HumanReadable)
	if err != nil {
		t.Fatalf("unexpected grep error: %v", err)
	}
	if strings.Contains(string(out), "big.txt") {
		t.Fatalf("MUTATION_KILL:agentapi-grep-file-cap >256KiB file was not skipped: out=%s", out)
	}
}

func TestMutKill_AgentAPI_GrepAggregateCap(t *testing.T) {
	const fileCap int64 = 256 << 10
	const totalCap int64 = 4 << 20
	chunk := append(bytes.Repeat([]byte("x"), int(fileCap)-4), []byte("HIT\n")...)
	var res []model.Resource
	for i := range 17 {
		name := string(rune('a'+i)) + ".txt"
		res = append(res, model.Resource{Name: name, Kind: model.ResourceKindFile, SHA256: shaHexOf(chunk), Size: int64(len(chunk))})
	}
	fp := &grepFixtureProvider{
		listRev: 1,
		elements: []model.Element{{
			ID: "TASK-001", Type: model.TypeTask, Title: "T", Status: model.StatusOpen, Priority: model.PriorityMedium, Resources: res,
		}},
		readFn: func(_, name string) (model.Resource, io.ReadCloser, model.Revision, error) {
			return model.Resource{Name: name, Kind: model.ResourceKindFile, SHA256: shaHexOf(chunk), Size: int64(len(chunk))},
				io.NopCloser(bytes.NewReader(chunk)), 1, nil
		},
	}
	out, err := agentapi.New(fp).Grep(context.Background(), "HIT", agentquery.SearchOptions{}, agentquery.HumanReadable)
	if err != nil {
		t.Fatalf("unexpected grep error: %v", err)
	}
	if fp.bytesConsumed.Load() > totalCap || strings.Contains(string(out), "q.txt") {
		t.Fatalf("MUTATION_KILL:agentapi-grep-total-cap 4MiB cap breached: bytes=%d", fp.bytesConsumed.Load())
	}
}

func TestMutKill_AgentAPI_GrepBinaryAndUTF8Skip(t *testing.T) {
	bin := []byte("HIT \x00 binary")
	badUTF8 := []byte("HIT \xff\xfe invalid")
	fp := &grepFixtureProvider{
		listRev: 1,
		elements: []model.Element{{
			ID: "TASK-001", Type: model.TypeTask, Title: "T", Status: model.StatusOpen, Priority: model.PriorityMedium,
			Resources: []model.Resource{
				{Name: "a.bin", Kind: model.ResourceKindFile, SHA256: shaHexOf(bin), Size: int64(len(bin))},
				{Name: "b.txt", Kind: model.ResourceKindFile, SHA256: shaHexOf(badUTF8), Size: int64(len(badUTF8))},
			},
		}},
		readFn: func(_, name string) (model.Resource, io.ReadCloser, model.Revision, error) {
			b := bin
			if name == "b.txt" {
				b = badUTF8
			}
			return model.Resource{Name: name, Kind: model.ResourceKindFile, SHA256: shaHexOf(b), Size: int64(len(b))},
				io.NopCloser(bytes.NewReader(b)), 1, nil
		},
	}
	out, err := agentapi.New(fp).Grep(context.Background(), "HIT", agentquery.SearchOptions{}, agentquery.HumanReadable)
	if err != nil {
		t.Fatalf("unexpected grep error: %v", err)
	}
	if strings.Contains(string(out), "a.bin") || strings.Contains(string(out), "b.txt") {
		t.Fatalf("MUTATION_KILL:agentapi-grep-binary-skip binary/invalid-UTF8 matched: out=%s", out)
	}
}

func TestMutKill_AgentAPI_MutateCompactReceipt(t *testing.T) {
	ctx := context.Background()
	store := seedDeterministicBoard(t)
	out, err := agentapi.New(store).Mutate(ctx, `note(TASK-001, text="compact receipt check")`, agentapi.MutateOptions{
		Mode:           agentquery.LLMReadable,
		ExplicitAuthor: "lead",
	})
	if err != nil {
		t.Fatalf("unexpected mutate error: %v", err)
	}
	if strings.Contains(string(out), "Handles") || strings.Contains(string(out), `"element"`) {
		t.Fatalf("MUTATION_KILL:agentapi-m-compact-receipt compact mode echoed full element body: %s", out)
	}
}

func TestMutKill_AgentAPI_CreateChecksBracketList(t *testing.T) {
	eng := agentapi.New(nil)
	if _, err := eng.ValidateMutation(`create(type=task, title="Check", checks=["step 1", "step 2"])`, agentapi.MutateOptions{}); err != nil {
		t.Fatalf("MUTATION_KILL:agentapi-create-checks-bracket bracket checks=[...] rejected: %v", err)
	}
}
