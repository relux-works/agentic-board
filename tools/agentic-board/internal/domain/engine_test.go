package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/relux-works/agentic-board/internal/model"
)

// memory implements the mandatory transactional StorageBackend contract.
type memory struct {
	state      model.BoardState
	blobs      map[string][]byte
	failCommit bool
}

type memStager struct {
	staged map[string][]byte
}

func (s *memStager) StageBlob(sha string, data []byte) error {
	if s.staged == nil {
		s.staged = map[string][]byte{}
	}
	s.staged[sha] = bytes.Clone(data)
	return nil
}

func (m *memory) Mode() string   { return "memory" }
func (m *memory) Target() string { return "fixture" }
func (m *memory) Close() error   { return nil }

func (m *memory) cloneState() (model.BoardState, error) {
	var s model.BoardState
	data, err := json.Marshal(m.state)
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if s.Counters == nil {
		s.Counters = map[string]uint64{}
	}
	if s.Elements == nil {
		s.Elements = []model.Element{}
	}
	return s, err
}

func (m *memory) ReadBlob(_ context.Context, sha string, expectedSize int64) (io.ReadCloser, error) {
	b, ok := m.blobs[sha]
	if !ok {
		return nil, model.NewError(model.CodeNotFound, "blob missing: "+sha)
	}
	if expectedSize >= 0 && int64(len(b)) != expectedSize {
		return nil, model.NewError(model.CodeStorageError, "blob size mismatch: "+sha)
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (m *memory) View(_ context.Context, fn func(*model.BoardState, BlobReader) error) error {
	s, err := m.cloneState()
	if err != nil {
		return err
	}
	return fn(&s, m)
}

func (m *memory) Update(_ context.Context, expected *model.Revision, fn func(*model.BoardState, BlobStager) error) (model.Revision, error) {
	s, err := m.cloneState()
	if err != nil {
		return 0, err
	}
	if expected != nil && *expected != s.Revision {
		return 0, model.ErrorWithDetails(model.CodeRevisionConflict, "stale", map[string]any{
			"expected": uint64(*expected),
			"actual":   uint64(s.Revision),
		})
	}
	st := &memStager{}
	if err := fn(&s, st); err != nil {
		return 0, err
	}
	if m.failCommit {
		return 0, model.NewError(model.CodeStorageError, "commit failed")
	}
	for sha, data := range st.staged {
		m.blobs[sha] = data
	}
	s.Revision++
	m.state = s
	// Post-commit GC derived exclusively from committed BoardState digest set.
	keep := map[string]bool{}
	for _, el := range m.state.Elements {
		for _, r := range el.Resources {
			if r.Kind == model.ResourceKindFile {
				keep[r.SHA256] = true
			}
		}
	}
	for sha := range m.blobs {
		if !keep[sha] {
			delete(m.blobs, sha)
		}
	}
	return s.Revision, nil
}

func fixture() (*Engine, *memory) {
	m := &memory{
		state: model.BoardState{
			Project:       "fixture",
			SchemaVersion: model.SchemaVersion,
			Counters:      map[string]uint64{},
			Elements:      []model.Element{},
		},
		blobs: map[string][]byte{},
	}
	now := time.Date(2025, 1, 2, 3, 4, 5, 0, time.FixedZone("test", 3600))
	return NewEngine(m, func() time.Time { return now }), m
}

func code(t *testing.T, err error, want *model.Error) *model.Error {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
	e, _ := model.AsError(err)
	return e
}

func clean(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func create(t *testing.T, e *Engine, typ string, parent string, blockers ...string) model.Element {
	t.Helper()
	el, _, err := e.Create(t.Context(), model.CreateInput{Type: typ, Title: "item", ParentID: parent, BlockedBy: blockers}, nil)
	clean(t, err)
	return el
}

func ptr[T any](v T) *T { return &v }

func TestHierarchyEdgesAndPatches(t *testing.T) {
	e, m := fixture()
	ctx := t.Context()
	ep := create(t, e, "epic", "")
	st := create(t, e, "story", strings.ToLower(ep.ID))
	task := create(t, e, "task", st.ID)
	bug, rev, err := e.Create(ctx, model.CreateInput{Type: "bug", Title: "defect", Description: "initial", AcceptanceCriteria: "check", ParentID: ep.ID, BlockedBy: []string{"task-001", "TASK-001"}, Priority: "critical", Repo: "lib", Labels: []string{" urgent ", "URGENT"}, Checklist: []string{"inspect"}}, nil)
	clean(t, err)
	if ep.ID != "EPIC-001" || st.ID != "STORY-001" || task.ID != "TASK-001" || bug.ID != "BUG-001" ||
		task.Priority != "medium" || !slices.Equal(bug.BlockedBy, []string{task.ID}) ||
		bug.Checklist[0].Text != "inspect" || bug.Priority != "critical" || bug.Repo != "lib" {
		t.Fatal(bug)
	}
	for _, in := range []model.CreateInput{{Type: "epic", ParentID: ep.ID}, {Type: "story", ParentID: task.ID}, {Type: "task", ParentID: bug.ID}, {Type: "bug", ParentID: "EPIC-404"}} {
		in.Title = "item"
		_, r, err := e.Create(ctx, in, nil)
		code(t, err, model.ErrInvalidParent)
		if r != 0 {
			t.Fatalf("expected rev=0 on error, got %d", r)
		}
	}
	_, _, err = e.Create(ctx, model.CreateInput{Type: "task", Title: "bad\x1btitle"}, nil)
	code(t, err, model.ErrInvalidRequest)
	_, _, err = e.Create(ctx, model.CreateInput{Type: "task", Title: "empty dep", BlockedBy: []string{""}}, nil)
	code(t, err, model.ErrInvalidRequest)
	_, _, err = e.Create(ctx, model.CreateInput{Type: "task", Title: "new", BlockedBy: []string{"bug-404"}}, nil)
	code(t, err, model.ErrNotFound)
	_, _, err = e.Create(ctx, model.CreateInput{Type: "task", Title: "new", BlockedBy: []string{"task-002"}}, nil)
	code(t, err, model.ErrDependencyCycle)
	for _, pair := range [][2]string{{ep.ID, task.ID}, {task.ID, ep.ID}} {
		_, _, err = e.Link(ctx, pair[0], pair[1], nil)
		code(t, err, model.ErrDependencyConflict)
	}
	_, _, err = e.Link(ctx, task.ID, bug.ID, nil)
	code(t, err, model.ErrDependencyCycle)
	_, _, err = e.Link(ctx, task.ID, task.ID, nil)
	code(t, err, model.ErrDependencyCycle)
	_, _, err = e.Link(ctx, task.ID, "TASK-404", nil)
	code(t, err, model.ErrNotFound)
	_, _, err = e.Link(ctx, task.ID, "absent", nil)
	code(t, err, model.ErrInvalidRequest)
	_, _, err = e.Link(ctx, task.ID, "", nil)
	code(t, err, model.ErrInvalidRequest)
	for _, status := range []string{"in_progress", "review", "done"} {
		_, _, err = e.Update(ctx, bug.ID, model.UpdatePatch{Status: &status}, nil)
		code(t, err, model.ErrBlocked)
	}
	// Cancelling task while bug depends on it MUST be refused.
	_, _, err = e.Update(ctx, task.ID, model.UpdatePatch{Status: ptr("cancelled")}, nil)
	code(t, err, model.ErrDependencyConflict)
	if m.state.Revision != rev {
		t.Fatal("failed mutations advanced revision")
	}
	_, err = e.Delete(ctx, "STORY-001", nil)
	if !strings.Contains(code(t, err, model.ErrDependencyConflict).Message, task.ID) {
		t.Fatal(err)
	}
	_, err = e.Delete(ctx, task.ID, nil)
	if !strings.Contains(code(t, err, model.ErrDependencyConflict).Message, bug.ID) {
		t.Fatal(err)
	}
	patch := model.UpdatePatch{Title: ptr("revised"), Description: ptr("description"), AcceptanceCriteria: ptr("criteria"), Repo: ptr("app"), Priority: ptr("low"), Assignee: ptr("worker"), Branch: ptr("fix"), CommitSHA: ptr("abc"), ParentID: ptr("story-001"), AddLabels: []string{" next "}, RemoveLabels: []string{"Urgent"}}
	bug, _, err = e.Update(ctx, "bug-001", patch, &rev)
	clean(t, err)
	if bug.Title != "revised" || bug.Description != "description" || bug.AcceptanceCriteria != "criteria" ||
		bug.Repo != "app" || bug.Priority != "low" || bug.Assignee != "worker" || bug.Branch != "fix" || bug.CommitSHA != "abc" ||
		bug.ParentID != st.ID || !slices.Equal(bug.Labels, []string{"next"}) {
		t.Fatal(bug)
	}
	// List filter validation
	_, _, err = e.List(ctx, model.ListFilter{Type: "bogus"})
	code(t, err, model.ErrInvalidRequest)
	_, _, err = e.List(ctx, model.ListFilter{Status: "bogus"})
	code(t, err, model.ErrInvalidRequest)
	found, _, err := e.List(ctx, model.ListFilter{Type: "bug", Status: "open", ParentID: "story-001", Repo: "app", Assignee: "worker", Label: "NEXT", Search: "CRITERIA", Blocked: ptr(true)})
	clean(t, err)
	if len(found) != 1 || found[0].ID != bug.ID {
		t.Fatal(found)
	}
	info, err := e.Info(ctx)
	clean(t, err)
	if info.TotalElements != 4 || info.ByType["bug"] != 1 || info.ByStatus["open"] != 4 || info.Project != "fixture" || info.Mode != "memory" {
		t.Fatal(info)
	}
	_, _, err = e.Update(ctx, task.ID, model.UpdatePatch{Status: ptr("done")}, nil)
	clean(t, err)
	_, _, err = e.Update(ctx, bug.ID, model.UpdatePatch{Status: ptr("done")}, nil)
	clean(t, err)
	// Reopening completed blocker while completed dependent relies on it MUST fail.
	_, _, err = e.Update(ctx, task.ID, model.UpdatePatch{Status: ptr("open")}, nil)
	code(t, err, model.ErrDependencyConflict)
	// Linking an unfinished blocker onto a completed element MUST fail with blocked.
	other := create(t, e, "task", "")
	_, _, err = e.Link(ctx, bug.ID, other.ID, nil)
	code(t, err, model.ErrBlocked)
	// Unlinking absent edge MUST fail with not_found without bumping revision.
	beforeUnlinkRev := m.state.Revision
	_, r, err := e.Unlink(ctx, bug.ID, other.ID, nil)
	code(t, err, model.ErrNotFound)
	if r != 0 || m.state.Revision != beforeUnlinkRev {
		t.Fatalf("absent unlink bumped revision: %d -> %d", beforeUnlinkRev, m.state.Revision)
	}
	_, _, err = e.Unlink(ctx, "bug-001", "task-001", nil)
	clean(t, err)
	_, err = e.Delete(ctx, "task-001", nil)
	clean(t, err)
	if next := create(t, e, "task", ""); next.ID != "TASK-003" {
		t.Fatal(next)
	}
	// Linking to a cancelled blocker MUST fail with dependency_conflict.
	cancelled := create(t, e, "task", "")
	_, _, err = e.Update(ctx, cancelled.ID, model.UpdatePatch{Status: ptr("cancelled")}, nil)
	clean(t, err)
	_, _, err = e.Link(ctx, other.ID, cancelled.ID, nil)
	code(t, err, model.ErrDependencyConflict)
}

func TestClaimReleaseNotesAndChecklist(t *testing.T) {
	e, _ := fixture()
	ctx := t.Context()
	dep := create(t, e, "task", "")
	task := create(t, e, "task", "", dep.ID)
	_, _, err := e.Claim(ctx, task.ID, model.ClaimInput{}, nil)
	code(t, err, model.ErrInvalidRequest)
	_, _, err = e.Claim(ctx, task.ID, model.ClaimInput{Assignee: "first", Note: "   "}, nil)
	code(t, err, model.ErrInvalidRequest)
	_, _, err = e.Claim(ctx, task.ID, model.ClaimInput{Assignee: "first"}, nil)
	code(t, err, model.ErrBlocked)
	_, _, err = e.Update(ctx, dep.ID, model.UpdatePatch{Status: ptr("done")}, nil)
	clean(t, err)
	_, _, err = e.Claim(ctx, dep.ID, model.ClaimInput{Assignee: "first"}, nil)
	code(t, err, model.ErrDependencyConflict)
	// Releasing a terminal element MUST fail with dependency_conflict.
	_, _, err = e.Release(ctx, dep.ID, model.ReleaseInput{}, nil)
	code(t, err, model.ErrDependencyConflict)
	// Named release on an unassigned element MUST fail with already_claimed.
	_, _, err = e.Release(ctx, task.ID, model.ReleaseInput{Assignee: "first"}, nil)
	code(t, err, model.ErrAlreadyClaimed)
	task, _, err = e.Claim(ctx, "task-002", model.ClaimInput{Assignee: "first", Branch: "work", Note: "starting"}, nil)
	clean(t, err)
	if task.Status != "in_progress" || task.Branch != "work" || task.Assignee != "first" ||
		task.Notes[0].Author != "first" || task.Notes[0].CreatedAt.Location() != time.UTC {
		t.Fatal(task)
	}
	_, _, err = e.Claim(ctx, task.ID, model.ClaimInput{Assignee: "second"}, nil)
	if code(t, err, model.ErrAlreadyClaimed).Details["current_assignee"] != "first" {
		t.Fatal(err)
	}
	_, _, err = e.Release(ctx, task.ID, model.ReleaseInput{Assignee: "second"}, nil)
	code(t, err, model.ErrAlreadyClaimed)
	_, _, err = e.Release(ctx, task.ID, model.ReleaseInput{Status: "done"}, nil)
	code(t, err, model.ErrInvalidRequest)
	_, _, err = e.Release(ctx, task.ID, model.ReleaseInput{Assignee: "first", Note: "  "}, nil)
	code(t, err, model.ErrInvalidRequest)
	task, _, err = e.Release(ctx, task.ID, model.ReleaseInput{Assignee: "first", Status: "blocked", Note: "paused"}, nil)
	clean(t, err)
	if task.Assignee != "" || task.Status != "blocked" || task.Notes[1].Text != "paused" {
		t.Fatal(task)
	}
	task, _, err = e.Claim(ctx, task.ID, model.ClaimInput{Assignee: "second"}, nil)
	clean(t, err)
	if task.Status != "in_progress" {
		t.Fatal(task)
	}
	task, _, err = e.Release(ctx, task.ID, model.ReleaseInput{}, nil)
	clean(t, err)
	if task.Status != "open" || task.Assignee != "" {
		t.Fatal(task)
	}
	task, _, err = e.AddNote(ctx, task.ID, "worker", "detail", nil)
	clean(t, err)
	if n := task.Notes[2]; n.ID != "N-003" || n.Author != "worker" || n.Text != "detail" || n.CreatedAt.Hour() != 2 {
		t.Fatal(n)
	}
	for _, a := range []model.ChecklistAction{{Op: "done", Index: 1}, {Op: "undo", Index: -1}, {Op: "rm", Index: 0}, {Op: "add"}, {Op: "unknown"}} {
		_, _, err = e.ChecklistOp(ctx, task.ID, a, nil)
		code(t, err, model.ErrInvalidRequest)
	}
	for _, op := range []string{"add", "done", "undo", "rm"} {
		task, _, err = e.ChecklistOp(ctx, task.ID, model.ChecklistAction{Op: op, Text: "check", Index: 1}, nil)
		clean(t, err)
		if op == "rm" {
			if len(task.Checklist) != 0 {
				t.Fatal(task)
			}
		} else if task.Checklist[0].Done != (op == "done") {
			t.Fatal(task)
		}
	}
}

func TestPlanScopeAndFrontier(t *testing.T) {
	e, _ := fixture()
	ctx := t.Context()
	ep := create(t, e, "epic", "")
	st := create(t, e, "story", ep.ID)
	a := create(t, e, "task", st.ID)
	b := create(t, e, "task", st.ID)
	last := create(t, e, "bug", "", b.ID, a.ID)
	leaf := create(t, e, "story", "")
	cancelled := create(t, e, "task", "")
	_, _, err := e.Update(ctx, cancelled.ID, model.UpdatePatch{Status: ptr("cancelled")}, nil)
	clean(t, err)
	_, _, err = e.Update(ctx, leaf.ID, model.UpdatePatch{Priority: ptr("critical")}, nil)
	clean(t, err)

	// Active plan MUST exclude cancelled elements!
	pActive, _, err := e.Plan(ctx, model.PlanOptions{Active: true})
	clean(t, err)
	if !pActive.Usable || pActive.TotalElements != 4 || pActive.TotalPhases != 2 || !slices.Equal(pActive.CriticalPath, []string{a.ID, last.ID}) {
		t.Fatalf("unexpected active plan: %+v", pActive)
	}
	// Non-active plan includes cancelled element.
	pAll, _, err := e.Plan(ctx, model.PlanOptions{})
	clean(t, err)
	if pAll.TotalElements != 5 {
		t.Fatalf("expected 5 elements in full plan, got %d", pAll.TotalElements)
	}
	// Container with explicit dependency edge MUST be retained in plan!
	_, _, err = e.Link(ctx, st.ID, leaf.ID, nil)
	clean(t, err)
	pDepContainer, _, err := e.Plan(ctx, model.PlanOptions{Active: true})
	clean(t, err)
	if pDepContainer.TotalElements != 5 {
		t.Fatalf("expected container with dependency edge retained in plan, got %d", pDepContainer.TotalElements)
	}
	_, _, err = e.Unlink(ctx, st.ID, leaf.ID, nil)
	clean(t, err)

	items, _, err := e.Frontier(ctx, model.FrontierOptions{})
	clean(t, err)
	if len(items) != 3 || items[0].Element.ID != leaf.ID || items[1].Element.ID != a.ID || !items[1].OnCriticalPath ||
		items[1].BlocksCount != 1 || items[2].OnCriticalPath {
		t.Fatal(items)
	}
	_, _, err = e.Frontier(ctx, model.FrontierOptions{Type: "bogus"})
	code(t, err, model.ErrInvalidRequest)
	_, _, err = e.Plan(ctx, model.PlanOptions{ScopeID: "missing"})
	code(t, err, model.ErrInvalidRequest)
	_, _, err = e.Plan(ctx, model.PlanOptions{ScopeID: "TASK-000"})
	code(t, err, model.ErrInvalidRequest)
	_, _, err = e.Plan(ctx, model.PlanOptions{ScopeID: "EPIC-999"})
	code(t, err, model.ErrNotFound)
}

func TestFullGraphDiagnosticsAndUnlinkRepair(t *testing.T) {
	e, m := fixture()
	ctx := t.Context()
	for i := 0; i < 5; i++ {
		create(t, e, "task", "")
	}
	// Inject corrupted graph & blob metadata directly on backing state.
	els := m.state.Elements
	els[0].BlockedBy = []string{els[1].ID}
	els[1].BlockedBy = []string{els[0].ID, els[2].ID}
	els[2].BlockedBy = []string{els[1].ID}
	els[0].Status = "in_progress"
	els[2].Status = "cancelled"
	els[1].Status = "done"
	els[3].ParentID = "TASK-404"
	els[3].BlockedBy = []string{"TASK-404"}
	badSHA := strings.Repeat("a", 64)
	corruptSHA := strings.Repeat("b", 64)
	m.blobs[corruptSHA] = []byte("tampered")
	els[3].Resources = []model.Resource{
		{Name: "lost", Kind: "file", SHA256: badSHA, Size: 3},
		{Name: "corrupt", Kind: "file", SHA256: corruptSHA, Size: 8},
	}
	els[4].BlockedBy = []string{els[4].ID}
	report, err := e.Diagnose(ctx)
	clean(t, err)
	if report.Healthy || len(report.Cycles) != 2 || len(report.Warnings) != 1 {
		t.Fatal(report)
	}
	for _, r := range []string{"dangling", "cancelled_blocker", "done_with_active_blocker", "invalid_parent", "missing_blob", "corrupt_blob"} {
		if !slices.ContainsFunc(report.Problems, func(p model.Problem) bool { return p.Reason == r }) {
			t.Fatalf("missing expected problem reason %q in %+v", r, report.Problems)
		}
	}
	// Unlink MUST repair dangling and self-edges even while other cycles exist!
	_, _, err = e.Unlink(ctx, els[3].ID, "TASK-404", nil)
	clean(t, err)
	_, _, err = e.Unlink(ctx, els[4].ID, els[4].ID, nil)
	clean(t, err)
}

func TestResourcesImportExportRollbackAndMonotonicCounters(t *testing.T) {
	e, m := fixture()
	ctx := t.Context()
	task := create(t, e, "task", "")
	file := model.ResourceInput{Kind: "file", Name: "docs/proof"}
	r, rev, err := e.AttachResource(ctx, "task-001", file, strings.NewReader("abc"), nil)
	clean(t, err)
	if r.Size != 3 || r.SHA256 != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal(r)
	}
	_, _, err = e.AttachResource(ctx, task.ID, file, nil, nil)
	code(t, err, model.ErrInvalidResource)
	_, _, err = e.AttachResource(ctx, task.ID, file, bytes.NewReader(make([]byte, model.MaxResourceBytes+1)), nil)
	code(t, err, model.ErrPayloadTooLarge)

	link := model.ResourceInput{Kind: "link", Name: file.Name, URI: "docs/readme"}
	_, _, err = e.AttachResource(ctx, task.ID, link, nil, &rev)
	clean(t, err)
	if len(m.blobs) != 0 {
		t.Fatal(m.blobs)
	}
	gotMeta, reader, readRev, err := e.ReadResource(ctx, "task-001", file.Name)
	clean(t, err)
	data, err := io.ReadAll(reader)
	clean(t, err)
	clean(t, reader.Close())
	if string(data) != link.URI || gotMeta.Kind != "link" || readRev != m.state.Revision {
		t.Fatal(string(data), readRev)
	}
	_, _, err = e.AttachResource(ctx, task.ID, file, strings.NewReader("old"), nil)
	clean(t, err)
	snap, err := e.Export(ctx)
	clean(t, err)
	if string(snap.Blobs[task.ID+"/"+file.Name]) != "old" {
		t.Fatal(snap)
	}
	m.failCommit = true
	_, _, err = e.AttachResource(ctx, task.ID, file, strings.NewReader("new"), nil)
	if !errors.Is(err, model.ErrStorageError) {
		t.Fatalf("expected failed commit, got %v", err)
	}
	m.failCommit = false
	if string(m.blobs[digest([]byte("old"))]) != "old" {
		t.Fatal(m.blobs)
	}
	// Create & delete TASK-002 to advance high-water counter to 2, then import older snap (counter 1).
	t2 := create(t, e, "task", "")
	_, err = e.Delete(ctx, t2.ID, nil)
	clean(t, err)
	current := m.state.Revision
	newRev, err := e.Import(ctx, snap, &current)
	clean(t, err)
	if newRev != current+1 {
		t.Fatal(newRev)
	}
	// Monotonic counter MUST NOT regress: next task MUST be TASK-003, not TASK-002.
	t3 := create(t, e, "task", "")
	if t3.ID != "TASK-003" {
		t.Fatalf("counter regressed across import: got %s, want TASK-003", t3.ID)
	}
}

func TestInvalidSnapshotsAreAtomic(t *testing.T) {
	e, _ := fixture()
	ctx := t.Context()
	create(t, e, "epic", "")
	create(t, e, "task", "")
	base, err := e.Export(ctx)
	clean(t, err)
	for _, edit := range []func(*model.Snapshot){
		func(s *model.Snapshot) { s.Project = "other-project" },
		func(s *model.Snapshot) { s.Project = "../bad" },
		func(s *model.Snapshot) { s.SchemaVersion = 0 },
		func(s *model.Snapshot) { s.Counters = nil },
		func(s *model.Snapshot) { s.Elements = nil },
		func(s *model.Snapshot) { s.Blobs = nil },
		func(s *model.Snapshot) { s.Elements[1].ID = s.Elements[0].ID },
		func(s *model.Snapshot) { s.Elements[1].ID = "TASK-1" },
		func(s *model.Snapshot) { s.Elements[0].ParentID = s.Elements[1].ID },
		func(s *model.Snapshot) { s.Elements[1].BlockedBy = []string{s.Elements[1].ID} },
		func(s *model.Snapshot) { s.Elements[1].BlockedBy = []string{"task-404"} },
		func(s *model.Snapshot) { s.Elements[1].Resources = []model.Resource{{Name: "../bad", Kind: "file"}} },
		func(s *model.Snapshot) { s.Blobs = map[string][]byte{"extra": {1}} },
		func(s *model.Snapshot) { s.Elements[1].Resources = []model.Resource{{Name: "file", Kind: "file"}} },
		func(s *model.Snapshot) {
			s.Elements[1].Resources = []model.Resource{{Name: "file", Kind: "file", Size: 1, SHA256: strings.Repeat("a", 64)}}
			s.Blobs = map[string][]byte{"TASK-001/file": {1}}
		},
	} {
		s, err := e.Export(ctx)
		clean(t, err)
		edit(&s)
		_, err = e.Import(ctx, s, nil)
		if err == nil {
			t.Fatal("accepted invalid snapshot")
		}
		got, err := e.Export(ctx)
		clean(t, err)
		if !reflect.DeepEqual(base, got) {
			t.Fatal(got)
		}
	}
}

func TestSnapshotTotalBlobBudgetAndSerializedCap(t *testing.T) {
	e, _ := fixture()
	ctx := t.Context()
	t1 := create(t, e, "task", "")
	t2 := create(t, e, "task", "")
	chunk11 := bytes.Repeat([]byte("a"), 11<<20) // 11 MiB
	_, _, err := e.AttachResource(ctx, t1.ID, model.ResourceInput{Kind: "file", Name: "a.bin"}, bytes.NewReader(chunk11), nil)
	clean(t, err)
	_, _, err = e.AttachResource(ctx, t2.ID, model.ResourceInput{Kind: "file", Name: "b.bin"}, bytes.NewReader(chunk11), nil)
	clean(t, err)
	// Total logical blobs = 22 MiB > 20 MiB MaxSnapshotBlobsBytes -> Export refuses with payload_too_large!
	_, err = e.Export(ctx)
	code(t, err, model.ErrPayloadTooLarge)

	// Two 10 MiB blobs + huge 6 MiB metadata exceeds 32 MiB serialized JSON cap -> Import refuses with payload_too_large!
	chunk10 := bytes.Repeat([]byte("x"), 10<<20)
	sha10 := digest(chunk10)
	snap := model.Snapshot{
		Project:       "fixture",
		SchemaVersion: model.SchemaVersion,
		Counters:      map[string]uint64{"task": 2},
		Elements: []model.Element{
			{ID: "TASK-001", Type: "task", Title: "a", Description: strings.Repeat("d", 6<<20), Status: "open", Priority: "medium", Resources: []model.Resource{{Name: "a", Kind: "file", SHA256: sha10, Size: int64(len(chunk10))}}},
			{ID: "TASK-002", Type: "task", Title: "b", Status: "open", Priority: "medium", Resources: []model.Resource{{Name: "b", Kind: "file", SHA256: sha10, Size: int64(len(chunk10))}}},
		},
		Blobs: map[string][]byte{"TASK-001/a": chunk10, "TASK-002/b": chunk10},
	}
	_, _, err = ValidateSnapshot(snap)
	code(t, err, model.ErrPayloadTooLarge)

	// Exact 20 MiB logical blob budget accepted vs 20 MiB + 1 refused!
	exact10 := bytes.Repeat([]byte("a"), 10<<20)
	shaExact10 := digest(exact10)
	exact20Snap := model.Snapshot{
		Project: "fixture", SchemaVersion: model.SchemaVersion,
		Counters: map[string]uint64{"task": 2},
		Elements: []model.Element{
			{ID: "TASK-001", Type: "task", Title: "a", Status: "open", Priority: "medium", Resources: []model.Resource{{Name: "a", Kind: "file", SHA256: shaExact10, Size: int64(len(exact10))}}},
			{ID: "TASK-002", Type: "task", Title: "b", Status: "open", Priority: "medium", Resources: []model.Resource{{Name: "b", Kind: "file", SHA256: shaExact10, Size: int64(len(exact10))}}},
		},
		Blobs: map[string][]byte{"TASK-001/a": exact10, "TASK-002/b": exact10},
	}
	if _, _, err := ValidateSnapshot(exact20Snap); err != nil {
		t.Fatalf("exact 20 MiB logical blob budget refused: %v", err)
	}
	overOne := append(slices.Clone(exact10), 'b')
	exact20Plus1 := exact20Snap
	exact20Plus1.Elements = slices.Clone(exact20Snap.Elements)
	exact20Plus1.Elements[1].Resources = []model.Resource{{Name: "b", Kind: "file", SHA256: digest(overOne), Size: int64(len(overOne))}}
	exact20Plus1.Blobs = map[string][]byte{"TASK-001/a": exact10, "TASK-002/b": overOne}
	_, _, err = ValidateSnapshot(exact20Plus1)
	code(t, err, model.ErrPayloadTooLarge)

	// Exact serialized 32 MiB boundary with TWO independently base64-padded blobs (len%3==1 and len%3==2):
	// cap-1 ACCEPTED, cap ACCEPTED, cap+1 REFUSED!
	makeExactSerialized := func(target int) model.Snapshot {
		blob1 := bytes.Repeat([]byte("a"), (7<<20)+1) // %3 == 1 -> "==" padding
		blob2 := bytes.Repeat([]byte("b"), (8<<20)+2) // %3 == 2 -> "=" padding
		s := model.Snapshot{
			Project: "fixture", SchemaVersion: model.SchemaVersion,
			Counters: map[string]uint64{"task": 1},
			Elements: []model.Element{{
				ID: "TASK-001", Type: "task", Title: "cap", Status: "open", Priority: "medium",
				Resources: []model.Resource{
					{Name: "b1.bin", Kind: "file", SHA256: digest(blob1), Size: int64(len(blob1))},
					{Name: "b2.bin", Kind: "file", SHA256: digest(blob2), Size: int64(len(blob2))},
				},
			}},
			Blobs: map[string][]byte{"TASK-001/b1.bin": blob1, "TASK-001/b2.bin": blob2},
		}
		baseRaw, mErr := json.Marshal(s)
		clean(t, mErr)
		pad := target - len(baseRaw)
		if pad < 0 {
			t.Fatalf("base snapshot %d exceeds target %d", len(baseRaw), target)
		}
		s.Elements[0].Description = strings.Repeat("p", pad)
		// Adjust once if description key itself was omitempty.
		raw, mErr := json.Marshal(s)
		clean(t, mErr)
		if delta := len(raw) - target; delta != 0 {
			s.Elements[0].Description = strings.Repeat("p", pad-delta)
		}
		raw, mErr = json.Marshal(s)
		clean(t, mErr)
		if len(raw) != target {
			t.Fatalf("constructed snapshot len=%d, want %d", len(raw), target)
		}
		return s
	}
	if _, _, err := ValidateSnapshot(makeExactSerialized(model.MaxSnapshotBytes - 1)); err != nil {
		t.Fatalf("cap-1 snapshot refused: %v", err)
	}
	if _, _, err := ValidateSnapshot(makeExactSerialized(model.MaxSnapshotBytes)); err != nil {
		t.Fatalf("exact 32 MiB snapshot refused: %v", err)
	}
	_, _, err = ValidateSnapshot(makeExactSerialized(model.MaxSnapshotBytes + 1))
	code(t, err, model.ErrPayloadTooLarge)
}

func TestDamagedHierarchyLinkScopedPlanAndCombinedPatchRegressions(t *testing.T) {
	ctx := t.Context()

	// 1. Damaged hierarchy (missing parent + cyclic parent chain) must NEVER panic or loop in Link!
	e, m := fixture()
	t1 := create(t, e, "task", "")
	t2 := create(t, e, "task", "")
	m.state.Elements[0].ParentID = "EPIC-999" // dangling parent
	if _, _, err := e.Link(ctx, t1.ID, t2.ID, nil); !errors.Is(err, model.ErrInvalidParent) {
		t.Fatalf("Link with missing parent = %v, want ErrInvalidParent", err)
	}
	// Cyclic parent chain (TASK-001 -> TASK-002 -> TASK-001)
	m.state.Elements[0].ParentID = t2.ID
	m.state.Elements[1].ParentID = t1.ID
	if _, _, err := e.Link(ctx, t1.ID, t2.ID, nil); !errors.Is(err, model.ErrInvalidParent) {
		t.Fatalf("Link with cyclic parents = %v, want ErrInvalidParent", err)
	}

	// 2. Scoped Plan MUST exclude cross-boundary SCC members & their dependents from phases and critical path!
	e2, m2 := fixture()
	ep := create(t, e2, "epic", "")
	inScopeA := create(t, e2, "task", ep.ID)
	inScopeDep := create(t, e2, "task", ep.ID, inScopeA.ID)
	inScopeClean := create(t, e2, "task", ep.ID)
	outScopeB := create(t, e2, "task", "")
	// Seed cross-boundary cycle: inScopeA <-> outScopeB
	for i := range m2.state.Elements {
		if m2.state.Elements[i].ID == inScopeA.ID {
			m2.state.Elements[i].BlockedBy = []string{outScopeB.ID}
		}
		if m2.state.Elements[i].ID == outScopeB.ID {
			m2.state.Elements[i].BlockedBy = []string{inScopeA.ID}
		}
	}
	plan, _, err := e2.Plan(ctx, model.PlanOptions{ScopeID: ep.ID})
	clean(t, err)
	if plan.Usable || len(plan.Cycles) == 0 {
		t.Fatalf("expected unusable plan with cross-boundary cycle: %+v", plan)
	}
	for _, ph := range plan.Phases {
		for _, el := range ph.Elements {
			if el.ID == inScopeA.ID || el.ID == inScopeDep.ID {
				t.Fatalf("scoped plan scheduled cycle participant or dependent %s: %+v", el.ID, plan)
			}
		}
	}
	if slices.Contains(plan.CriticalPath, inScopeA.ID) || slices.Contains(plan.CriticalPath, inScopeDep.ID) {
		t.Fatalf("scoped critical path included unschedulable node: %+v", plan.CriticalPath)
	}
	if !slices.Contains(plan.CriticalPath, inScopeClean.ID) {
		t.Fatalf("scoped plan dropped clean schedulable node %s: %+v", inScopeClean.ID, plan)
	}
	// TotalElements MUST count all eligible in-scope candidates (including unschedulable cycle members/dependents)!
	if plan.TotalElements != 3 {
		t.Fatalf("scoped plan TotalElements = %d, want 3 (2 unschedulable + 1 scheduled): %+v", plan.TotalElements, plan)
	}
	scheduledCount := 0
	for _, ph := range plan.Phases {
		scheduledCount += len(ph.Elements)
	}
	if scheduledCount != 1 {
		t.Fatalf("scoped plan scheduled %d elements, want 1", scheduledCount)
	}

	// 3. Combined patch (reopen done blocker + valid parent change) returns ErrDependencyConflict with blocking_ids!
	e3, _ := fixture()
	ep2 := create(t, e3, "epic", "")
	b1 := create(t, e3, "task", "")
	b2 := create(t, e3, "task", "", b1.ID)
	_, _, err = e3.Update(ctx, b1.ID, model.UpdatePatch{Status: ptr("done")}, nil)
	clean(t, err)
	_, _, err = e3.Update(ctx, b2.ID, model.UpdatePatch{Status: ptr("done")}, nil)
	clean(t, err)
	_, _, err = e3.Update(ctx, b1.ID, model.UpdatePatch{Status: ptr("open"), ParentID: ptr(ep2.ID)}, nil)
	me := code(t, err, model.ErrDependencyConflict)
	if deps, ok := me.Details["blocking_ids"].([]string); !ok || !slices.Equal(deps, []string{b2.ID}) {
		t.Fatalf("combined patch details = %+v, want blocking_ids=[%s]", me.Details, b2.ID)
	}

	// 4. Malformed element IDs fail with ErrInvalidRequest (not ErrNotFound).
	_, _, err = e3.Get(ctx, "TASK-000")
	code(t, err, model.ErrInvalidRequest)
	_, err = e3.Delete(ctx, "NOT-AN-ID", nil)
	code(t, err, model.ErrInvalidRequest)

	// 5. ValidateSnapshot rejects lowercase IDs AND normalizes note timestamps to UTC.
	snap, err := e3.Export(ctx)
	clean(t, err)
	badLower := snap
	badLower.Elements = slices.Clone(snap.Elements)
	badLower.Elements[0].ID = strings.ToLower(badLower.Elements[0].ID)
	if _, _, err := ValidateSnapshot(badLower); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("lowercase snapshot ID accepted: %v", err)
	}
	tz := time.FixedZone("UTC+3", 3*3600)
	withNote := snap
	withNote.Elements = slices.Clone(snap.Elements)
	withNote.Elements[0].Notes = []model.Note{{ID: "N-1", Author: "lead", Text: "tz test", CreatedAt: time.Date(2026, 12, 1, 15, 0, 0, 0, tz)}}
	st, _, err := ValidateSnapshot(withNote)
	clean(t, err)
	if st.Elements[0].Notes[0].CreatedAt.Location() != time.UTC || st.Elements[0].Notes[0].CreatedAt.Hour() != 12 {
		t.Fatalf("note timestamp not normalized to UTC: %v", st.Elements[0].Notes[0].CreatedAt)
	}
}

// Dedicated single-purpose mutation kill tests with unique MUTATION_KILL markers.

func TestMutKill_Domain_CycleRejected(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	b := create(t, e, "task", "", a.ID)
	if _, _, err := e.Link(t.Context(), a.ID, b.ID, nil); !errors.Is(err, model.ErrDependencyCycle) {
		t.Fatalf("MUTATION_KILL:domain-cycle-rejected expected ErrDependencyCycle, got %v", err)
	}
}

func TestMutKill_Domain_TarjanMultiNode(t *testing.T) {
	e, m := fixture()
	a := create(t, e, "task", "")
	b := create(t, e, "task", "", a.ID)
	m.state.Elements[0].BlockedBy = []string{b.ID}
	diag, err := e.Diagnose(t.Context())
	clean(t, err)
	if len(diag.Cycles) != 1 || !slices.Equal(diag.Cycles[0].Members, []string{a.ID, b.ID}) {
		t.Fatalf("MUTATION_KILL:domain-tarjan-multinode Tarjan missed 2-node cycle: %+v", diag.Cycles)
	}
}

func TestMutKill_Domain_TarjanSelfEdge(t *testing.T) {
	e, m := fixture()
	a := create(t, e, "task", "")
	m.state.Elements[0].BlockedBy = []string{a.ID}
	diag, err := e.Diagnose(t.Context())
	clean(t, err)
	if len(diag.Cycles) != 1 || !slices.Equal(diag.Cycles[0].Members, []string{a.ID}) {
		t.Fatalf("MUTATION_KILL:domain-tarjan-self-edge Tarjan missed self-edge cycle: %+v", diag.Cycles)
	}
}

func TestMutKill_Domain_AncestryBlockedEdge(t *testing.T) {
	e, _ := fixture()
	ep := create(t, e, "epic", "")
	t1 := create(t, e, "task", ep.ID)
	if _, _, err := e.Link(t.Context(), t1.ID, ep.ID, nil); !errors.Is(err, model.ErrDependencyConflict) {
		t.Fatalf("MUTATION_KILL:domain-ancestry-blocked-edge expected ErrDependencyConflict, got %v", err)
	}
}

func TestMutKill_Domain_BlockedPredicate(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	b := create(t, e, "task", "", a.ID)
	wantTrue := true
	items, _, err := e.List(t.Context(), model.ListFilter{Blocked: &wantTrue})
	clean(t, err)
	if len(items) != 1 || items[0].ID != b.ID {
		t.Fatalf("MUTATION_KILL:domain-blocked-predicate blocked() failed to detect unfinished blocker: %+v", items)
	}
}

func TestMutKill_Domain_BlockedGuard(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	b := create(t, e, "task", "", a.ID)
	if _, _, err := e.Update(t.Context(), b.ID, model.UpdatePatch{Status: ptr("in_progress")}, nil); !errors.Is(err, model.ErrBlocked) {
		t.Fatalf("MUTATION_KILL:domain-blocked-guard expected ErrBlocked, got %v", err)
	}
}

func TestMutKill_Domain_ClaimTerminalRefused(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	_, _, err := e.Update(t.Context(), a.ID, model.UpdatePatch{Status: ptr("done")}, nil)
	clean(t, err)
	if _, _, err := e.Claim(t.Context(), a.ID, model.ClaimInput{Assignee: "w1"}, nil); !errors.Is(err, model.ErrDependencyConflict) {
		t.Fatalf("MUTATION_KILL:domain-claim-terminal expected ErrDependencyConflict, got %v", err)
	}
}

func TestMutKill_Domain_ClaimBlockedRefused(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	b := create(t, e, "task", "", a.ID)
	if _, _, err := e.Claim(t.Context(), b.ID, model.ClaimInput{Assignee: "w1"}, nil); !errors.Is(err, model.ErrBlocked) {
		t.Fatalf("MUTATION_KILL:domain-claim-blocked expected ErrBlocked, got %v", err)
	}
}

func TestMutKill_Domain_ClaimOwnership(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	_, _, err := e.Claim(t.Context(), a.ID, model.ClaimInput{Assignee: "w1"}, nil)
	clean(t, err)
	if _, _, err := e.Claim(t.Context(), a.ID, model.ClaimInput{Assignee: "w2"}, nil); !errors.Is(err, model.ErrAlreadyClaimed) {
		t.Fatalf("MUTATION_KILL:domain-claim-ownership expected ErrAlreadyClaimed, got %v", err)
	}
}

func TestMutKill_Domain_ReleaseTerminalRefused(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	_, _, err := e.Update(t.Context(), a.ID, model.UpdatePatch{Status: ptr("done")}, nil)
	clean(t, err)
	if _, _, err := e.Release(t.Context(), a.ID, model.ReleaseInput{}, nil); !errors.Is(err, model.ErrDependencyConflict) {
		t.Fatalf("MUTATION_KILL:domain-release-terminal expected ErrDependencyConflict, got %v", err)
	}
}

func TestMutKill_Domain_ReleaseStatusRefused(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	if _, _, err := e.Release(t.Context(), a.ID, model.ReleaseInput{Status: "done"}, nil); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:domain-release-status expected ErrInvalidRequest, got %v", err)
	}
}

func TestMutKill_Domain_ReleaseOwnership(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	_, _, err := e.Claim(t.Context(), a.ID, model.ClaimInput{Assignee: "w1"}, nil)
	clean(t, err)
	if _, _, err := e.Release(t.Context(), a.ID, model.ReleaseInput{Assignee: "w2"}, nil); !errors.Is(err, model.ErrAlreadyClaimed) {
		t.Fatalf("MUTATION_KILL:domain-release-ownership expected ErrAlreadyClaimed, got %v", err)
	}
}

func TestMutKill_Domain_ListInvalidFilter(t *testing.T) {
	e, _ := fixture()
	if _, _, err := e.List(t.Context(), model.ListFilter{Type: "bogus"}); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:domain-list-invalid-filter expected ErrInvalidRequest, got %v", err)
	}
}

func TestMutKill_Domain_ListInvalidStatus(t *testing.T) {
	e, _ := fixture()
	if _, _, err := e.List(t.Context(), model.ListFilter{Status: "bogus"}); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:domain-list-invalid-status expected ErrInvalidRequest, got %v", err)
	}
}

func TestMutKill_Domain_DeleteReferencedRefused(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	_ = create(t, e, "task", "", a.ID)
	if _, err := e.Delete(t.Context(), a.ID, nil); !errors.Is(err, model.ErrDependencyConflict) {
		t.Fatalf("MUTATION_KILL:domain-delete-referenced expected ErrDependencyConflict, got %v", err)
	}
}

func TestMutKill_Domain_ActivePlanExcludesCancelled(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	_, _, err := e.Update(t.Context(), a.ID, model.UpdatePatch{Status: ptr("cancelled")}, nil)
	clean(t, err)
	p, _, err := e.Plan(t.Context(), model.PlanOptions{Active: true})
	clean(t, err)
	if p.TotalElements != 0 {
		t.Fatalf("MUTATION_KILL:domain-active-plan-cancelled active plan included cancelled task: %+v", p)
	}
}

func TestMutKill_Domain_ActivePlanExcludesDone(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	_, _, err := e.Update(t.Context(), a.ID, model.UpdatePatch{Status: ptr("done")}, nil)
	clean(t, err)
	p, _, err := e.Plan(t.Context(), model.PlanOptions{Active: true})
	clean(t, err)
	if p.TotalElements != 0 {
		t.Fatalf("MUTATION_KILL:domain-active-plan-done active plan included done task: %+v", p)
	}
}

func TestMutKill_Domain_ReopenDoneBlockerRefused(t *testing.T) {
	e, _ := fixture()
	a := create(t, e, "task", "")
	b := create(t, e, "task", "", a.ID)
	_, _, err := e.Update(t.Context(), a.ID, model.UpdatePatch{Status: ptr("done")}, nil)
	clean(t, err)
	_, _, err = e.Update(t.Context(), b.ID, model.UpdatePatch{Status: ptr("done")}, nil)
	clean(t, err)
	if _, _, err := e.Update(t.Context(), a.ID, model.UpdatePatch{Status: ptr("open")}, nil); !errors.Is(err, model.ErrDependencyConflict) {
		t.Fatalf("MUTATION_KILL:domain-reopen-done-blocker expected ErrDependencyConflict, got %v", err)
	}
}

func TestMutKill_Domain_ImportProjectMismatch(t *testing.T) {
	e, _ := fixture()
	snap, err := e.Export(t.Context())
	clean(t, err)
	snap.Project = "other"
	if _, err := e.Import(t.Context(), snap, nil); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:domain-import-project-mismatch expected ErrInvalidRequest, got %v", err)
	}
}

func TestMutKill_Domain_SnapshotRequiredCollections(t *testing.T) {
	snap := model.Snapshot{Project: "fixture", SchemaVersion: model.SchemaVersion, Counters: nil, Elements: nil, Blobs: nil}
	if _, _, err := ValidateSnapshot(snap); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:domain-snapshot-required-collections accepted nil snapshot collections: %v", err)
	}
}

func TestMutKill_Domain_SnapshotSHAMismatch(t *testing.T) {
	payload := []byte("same-length-bytes")
	wrongSHA := digest([]byte("diff-length-bytes"))
	snap := model.Snapshot{
		Project: "fixture", SchemaVersion: model.SchemaVersion,
		Counters: map[string]uint64{"task": 1},
		Elements: []model.Element{{
			ID: "TASK-001", Type: "task", Title: "a", Status: "open", Priority: "medium",
			Resources: []model.Resource{{Name: "f.txt", Kind: "file", SHA256: wrongSHA, Size: int64(len(payload))}},
		}},
		Blobs: map[string][]byte{"TASK-001/f.txt": payload},
	}
	if _, _, err := ValidateSnapshot(snap); !errors.Is(err, model.ErrInvalidResource) {
		t.Fatalf("MUTATION_KILL:domain-snapshot-sha-mismatch accepted same-size wrong-SHA blob: %v", err)
	}
}

func TestMutKill_Domain_SnapshotBlobBudget(t *testing.T) {
	chunk11 := bytes.Repeat([]byte("a"), 11<<20)
	sha11 := digest(chunk11)
	snap := model.Snapshot{
		Project: "fixture", SchemaVersion: model.SchemaVersion,
		Counters: map[string]uint64{"task": 2},
		Elements: []model.Element{
			{ID: "TASK-001", Type: "task", Title: "a", Status: "open", Priority: "medium", Resources: []model.Resource{{Name: "a", Kind: "file", SHA256: sha11, Size: int64(len(chunk11))}}},
			{ID: "TASK-002", Type: "task", Title: "b", Status: "open", Priority: "medium", Resources: []model.Resource{{Name: "b", Kind: "file", SHA256: sha11, Size: int64(len(chunk11))}}},
		},
		Blobs: map[string][]byte{"TASK-001/a": chunk11, "TASK-002/b": chunk11},
	}
	if _, _, err := ValidateSnapshot(snap); !errors.Is(err, model.ErrPayloadTooLarge) {
		t.Fatalf("MUTATION_KILL:domain-snapshot-blob-budget accepted >20MiB logical blob budget: %v", err)
	}
}

func FuzzValidateSnapshot(f *testing.F) {
	f.Add([]byte(`{"project":"demo","schema_version":2,"revision":0,"counters":{},"elements":[],"blobs":{}}`))
	f.Add([]byte(`{"project":"demo","schema_version":2}`))
	f.Add([]byte(`{"project":"../bad","schema_version":2,"counters":{},"elements":[],"blobs":{}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		var snap model.Snapshot
		if err := model.DecodeStrictJSONObject(data, &snap, map[string]bool{"blobs": true}); err != nil {
			return
		}
		s, byDigest, err := ValidateSnapshot(snap)
		if err == nil {
			if !model.ValidProjectID(s.Project) || s.SchemaVersion != model.SchemaVersion {
				t.Fatalf("invalid snapshot accepted: %+v", s)
			}
			for sha := range byDigest {
				if !model.ValidSHA256(sha) {
					t.Fatalf("invalid digest accepted: %q", sha)
				}
			}
		}
	})
}
