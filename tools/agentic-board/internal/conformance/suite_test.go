package conformance_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/relux-works/agentic-board/internal/agentapi"
	"github.com/relux-works/agentic-board/internal/localfs"
	"github.com/relux-works/agentic-board/internal/model"
	"github.com/relux-works/agentic-board/internal/remote"
	"github.com/relux-works/skill-agent-facing-api/agentquery"
)

type backendFactory func(t *testing.T, project string) model.DataProvider

func makeBackends(t *testing.T) map[string]backendFactory {
	t.Helper()
	return map[string]backendFactory{
		"localfs": func(t *testing.T, project string) model.DataProvider {
			t.Helper()
			s, err := localfs.Init(filepath.Join(t.TempDir(), ".agentic-board"), project)
			if err != nil {
				t.Fatalf("localfs.Init: %v", err)
			}
			t.Cleanup(func() { _ = s.Close() })
			return s
		},
		"remote-http": func(t *testing.T, project string) model.DataProvider {
			t.Helper()
			return startRemoteBackend(t, project, false)
		},
		"remote-unix": func(t *testing.T, project string) model.DataProvider {
			t.Helper()
			return startRemoteBackend(t, project, true)
		},
	}
}

func startRemoteBackend(t *testing.T, project string, useUnix bool) model.DataProvider {
	t.Helper()
	ctx := context.Background()
	dataRoot := t.TempDir()
	opts := remote.ServerOptions{
		Token:  "diff-token-123",
		Commit: "diffsha",
		OpenProject: func(ctx context.Context, projectID string, create bool) (model.DataProvider, error) {
			dir := filepath.Join(dataRoot, projectID)
			if create {
				return localfs.InitWithContext(ctx, dir, projectID)
			}
			return localfs.OpenWithProject(ctx, dir, projectID)
		},
		ListProjects: func() ([]string, error) {
			entries, err := os.ReadDir(dataRoot)
			if err != nil {
				return nil, err
			}
			var out []string
			for _, e := range entries {
				if e.IsDir() {
					out = append(out, e.Name())
				}
			}
			return out, nil
		},
	}
	var sockDir, sockPath string
	if useUnix {
		var err error
		sockDir, err = os.MkdirTemp("/tmp", "ab-conf-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
		sockPath = filepath.Join(sockDir, "b.sock")
		opts.UnixSocket = sockPath
	} else {
		opts.ListenAddr = "127.0.0.1:0"
	}

	srv, err := remote.NewServer(opts)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	lns, err := srv.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	serveCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(serveCtx, lns) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve shutdown: %v", err)
		}
	})

	endpoint := "http://" + lns[0].Addr().String()
	if useUnix {
		endpoint = "unix://" + sockPath
	}
	cli, err := remote.NewClient(remote.ClientOptions{
		Endpoint: endpoint,
		Project:  project,
		Token:    "diff-token-123",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := cli.CreateProject(ctx, project); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })
	return cli
}

type traceResult struct {
	infoRev      model.Revision
	total        int
	revisions    []model.Revision
	errCodes     []string
	casExpected  uint64
	casActual    uint64
	planPhases   int
	critPath     []string
	frontierIDs  []string
	healthy      bool
	resBytes     []byte
	resZeroBytes []byte
	resLinkURI   string
	exportedRev  model.Revision
	claimWins    int
	claimFails   int
}

func run22MethodTrace(t *testing.T, p model.DataProvider) traceResult {
	t.Helper()
	ctx := context.Background()
	var tr traceResult

	// 1. Info on fresh board
	info, err := p.Info(ctx)
	if err != nil || info.Revision != 0 || info.TotalElements != 0 {
		t.Fatalf("fresh Info = %+v err=%v", info, err)
	}
	tr.infoRev = info.Revision

	// 2. Create hierarchy (epic -> story -> task1, task2)
	epic, rev, err := p.Create(ctx, model.CreateInput{Type: model.TypeEpic, Title: "Product Epic", Priority: model.PriorityHigh, Repo: "backend"}, nil)
	if err != nil {
		t.Fatalf("Create epic: %v", err)
	}
	tr.revisions = append(tr.revisions, rev)
	story, rev, err := p.Create(ctx, model.CreateInput{Type: model.TypeStory, Title: "API Story", ParentID: epic.ID, Repo: "backend"}, &rev)
	if err != nil {
		t.Fatalf("Create story: %v", err)
	}
	tr.revisions = append(tr.revisions, rev)
	t1, rev, err := p.Create(ctx, model.CreateInput{Type: model.TypeTask, Title: "Build API", ParentID: story.ID, Priority: model.PriorityCritical, Repo: "backend", Labels: []string{"api"}}, &rev)
	if err != nil {
		t.Fatalf("Create t1: %v", err)
	}
	tr.revisions = append(tr.revisions, rev)
	t2, rev, err := p.Create(ctx, model.CreateInput{Type: model.TypeTask, Title: "Build UI", ParentID: story.ID, Priority: model.PriorityMedium, Repo: "frontend"}, &rev)
	if err != nil {
		t.Fatalf("Create t2: %v", err)
	}
	tr.revisions = append(tr.revisions, rev)

	// 3. Get (case-insensitive) & List
	got, _, err := p.Get(ctx, strings.ToLower(t1.ID))
	if err != nil || got.ID != t1.ID {
		t.Fatalf("Get lowercase failed: got=%+v err=%v", got, err)
	}
	listed, _, err := p.List(ctx, model.ListFilter{Repo: "backend"})
	if err != nil || len(listed) != 3 {
		t.Fatalf("List backend = %d err=%v", len(listed), err)
	}

	// 4. Link + cycle refusal + CAS revision_conflict with uint64 details
	_, rev, err = p.Link(ctx, t2.ID, t1.ID, &rev)
	if err != nil {
		t.Fatalf("Link: %v", err)
	}
	tr.revisions = append(tr.revisions, rev)

	_, errRev, err := p.Link(ctx, t1.ID, t2.ID, nil)
	if !errors.Is(err, model.ErrDependencyCycle) || errRev != 0 {
		t.Fatalf("cycle Link = rev=%d err=%v", errRev, err)
	}
	me, _ := model.AsError(err)
	tr.errCodes = append(tr.errCodes, me.Code)

	stale := rev + 5
	_, errRev, err = p.Update(ctx, t1.ID, model.UpdatePatch{Repo: ptrStr("backend")}, &stale)
	if !errors.Is(err, model.ErrRevisionConflict) || errRev != 0 {
		t.Fatalf("CAS Update = rev=%d err=%v", errRev, err)
	}
	me, _ = model.AsError(err)
	tr.errCodes = append(tr.errCodes, me.Code)
	tr.casExpected = me.Details["expected"].(uint64)
	tr.casActual = me.Details["actual"].(uint64)

	// 5. Blocked claim refusal
	_, _, err = p.Claim(ctx, t2.ID, model.ClaimInput{Assignee: "w1"}, nil)
	if !errors.Is(err, model.ErrBlocked) {
		t.Fatalf("blocked Claim = %v", err)
	}
	me, _ = model.AsError(err)
	tr.errCodes = append(tr.errCodes, me.Code)

	// 6. Concurrent claim barrier: exactly 1 winner, rest ErrAlreadyClaimed!
	const workers = 4
	start := make(chan struct{})
	var wg sync.WaitGroup
	var wins, fails int
	var mu sync.Mutex
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, _, cerr := p.Claim(ctx, t1.ID, model.ClaimInput{Assignee: "worker-" + string(rune('a'+idx))}, nil)
			mu.Lock()
			defer mu.Unlock()
			if cerr == nil {
				wins++
			} else if errors.Is(cerr, model.ErrAlreadyClaimed) {
				fails++
			} else {
				t.Errorf("unexpected concurrent claim error: %v", cerr)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	tr.claimWins, tr.claimFails = wins, fails
	if wins != 1 || fails != workers-1 {
		t.Fatalf("concurrent claim wins=%d fails=%d, want 1 / %d", wins, fails, workers-1)
	}

	// 7. Release, AddNote, ChecklistOp, Update
	gotT1, rev, err := p.Get(ctx, t1.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, rev, err = p.Release(ctx, t1.ID, model.ReleaseInput{Assignee: gotT1.Assignee, Status: model.StatusOpen, Note: "handing off"}, &rev)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	_, rev, err = p.AddNote(ctx, t1.ID, "lead", "progress note", &rev)
	if err != nil {
		t.Fatalf("AddNote: %v", err)
	}
	_, rev, err = p.ChecklistOp(ctx, t1.ID, model.ChecklistAction{Op: "add", Text: "verify parity"}, &rev)
	if err != nil {
		t.Fatalf("Checklist add: %v", err)
	}
	_, rev, err = p.ChecklistOp(ctx, t1.ID, model.ChecklistAction{Op: "done", Index: 1}, &rev)
	if err != nil {
		t.Fatalf("Checklist done: %v", err)
	}

	// 8. Resources: non-empty UTF-8/percent/plus file, 0-byte file, link, ListResources, ReadResource, RemoveResource
	resName := "docs/100%+café.txt"
	payload := []byte("hello café 100% + parity")
	_, rev, err = p.AttachResource(ctx, t1.ID, model.ResourceInput{Name: resName, Kind: model.ResourceKindFile, Description: "50%+50% desc"}, bytes.NewReader(payload), &rev)
	if err != nil {
		t.Fatalf("AttachResource file: %v", err)
	}
	_, rev, err = p.AttachResource(ctx, t1.ID, model.ResourceInput{Name: "empty.bin", Kind: model.ResourceKindFile}, bytes.NewReader(nil), &rev)
	if err != nil {
		t.Fatalf("AttachResource 0-byte: %v", err)
	}
	_, rev, err = p.AttachResource(ctx, t1.ID, model.ResourceInput{Name: "spec-link", Kind: model.ResourceKindLink, URI: "https://example.com/spec"}, nil, &rev)
	if err != nil {
		t.Fatalf("AttachResource link: %v", err)
	}
	resList, listRev, err := p.ListResources(ctx, t1.ID)
	if err != nil || len(resList) != 3 || listRev != rev {
		t.Fatalf("ListResources = %d rev=%d want 3/%d err=%v", len(resList), listRev, rev, err)
	}
	rMeta, rc, rRev, err := p.ReadResource(ctx, t1.ID, resName)
	if err != nil || rRev != rev || rMeta.Name != resName || rMeta.Description != "50%+50% desc" {
		t.Fatalf("ReadResource file = %+v rev=%d err=%v", rMeta, rRev, err)
	}
	tr.resBytes, _ = io.ReadAll(rc)
	_ = rc.Close()

	zMeta, zrc, zRev, err := p.ReadResource(ctx, t1.ID, "empty.bin")
	if err != nil || zRev != rev || zMeta.Size != 0 {
		t.Fatalf("ReadResource 0-byte = %+v rev=%d err=%v", zMeta, zRev, err)
	}
	tr.resZeroBytes, _ = io.ReadAll(zrc)
	_ = zrc.Close()

	lMeta, lrc, _, err := p.ReadResource(ctx, t1.ID, "spec-link")
	if err != nil || lMeta.URI != "https://example.com/spec" {
		t.Fatalf("ReadResource link = %+v err=%v", lMeta, err)
	}
	if lrc != nil {
		_ = lrc.Close()
	}
	tr.resLinkURI = lMeta.URI

	// 9. Plan, Frontier, Diagnose
	plan, _, err := p.Plan(ctx, model.PlanOptions{Active: true})
	if err != nil || !plan.Usable {
		t.Fatalf("Plan = %+v err=%v", plan, err)
	}
	tr.planPhases = plan.TotalPhases
	tr.critPath = plan.CriticalPath

	fr, _, err := p.Frontier(ctx, model.FrontierOptions{})
	if err != nil {
		t.Fatalf("Frontier: %v", err)
	}
	for _, item := range fr {
		tr.frontierIDs = append(tr.frontierIDs, item.Element.ID)
	}

	diag, err := p.Diagnose(ctx)
	if err != nil || !diag.Healthy {
		t.Fatalf("Diagnose = %+v err=%v", diag, err)
	}
	tr.healthy = diag.Healthy

	// 10. Unlink, RemoveResource, Delete, Export, Import round-trip
	_, rev, err = p.Unlink(ctx, t2.ID, t1.ID, &rev)
	if err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	rev, err = p.RemoveResource(ctx, t1.ID, "empty.bin", &rev)
	if err != nil {
		t.Fatalf("RemoveResource: %v", err)
	}
	rev, err = p.Delete(ctx, t2.ID, &rev)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	snap, err := p.Export(ctx)
	if err != nil || snap.Revision != rev {
		t.Fatalf("Export = rev=%d err=%v", snap.Revision, err)
	}
	tr.exportedRev = snap.Revision
	newRev, err := p.Import(ctx, snap, &rev)
	if err != nil || newRev != rev+1 {
		t.Fatalf("Import round-trip = %d want %d err=%v", newRev, rev+1, err)
	}
	finalInfo, err := p.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tr.total = finalInfo.TotalElements
	return tr
}

func ptrStr(s string) *string { return &s }

func TestDifferentialParity22MethodsLocalHTTPUnix(t *testing.T) {
	backends := makeBackends(t)
	results := make(map[string]traceResult, len(backends))
	for name, factory := range backends {
		t.Run(name, func(t *testing.T) {
			p := factory(t, "parity")
			results[name] = run22MethodTrace(t, p)
		})
	}
	base := results["localfs"]
	for _, peer := range []string{"remote-http", "remote-unix"} {
		if !reflect.DeepEqual(base, results[peer]) {
			t.Fatalf("22-method differential divergence localfs vs %s:\nlocalfs: %+v\n%s: %+v", peer, base, peer, results[peer])
		}
	}
}

func seedIdenticalSnapshot(t *testing.T, p model.DataProvider) model.Revision {
	t.Helper()
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	doc := []byte("Parity spec line\nWatch \x1b[31mESC\x1b[0m and \u0085 C1\nFinal CAS token\n")
	sum := sha256.Sum256(doc)
	snap := model.Snapshot{
		Project:       "agentparity",
		SchemaVersion: model.SchemaVersion,
		Revision:      10,
		Counters:      map[string]uint64{model.TypeEpic: 1, model.TypeTask: 2},
		Elements: []model.Element{
			{
				ID: "EPIC-001", Type: model.TypeEpic, Title: "Root <Epic> & Plan",
				Status: model.StatusOpen, Priority: model.PriorityHigh, Repo: "backend",
				CreatedAt: t0, UpdatedAt: t0,
			},
			{
				ID: "TASK-001", Type: model.TypeTask, Title: "Backend API",
				Description: "Uses \x1b[32mESC\x1b[0m in desc",
				Status:      model.StatusOpen, Priority: model.PriorityCritical,
				ParentID: "EPIC-001", Repo: "backend", Assignee: "alice",
				Labels: []string{"api"},
				Notes:  []model.Note{{ID: "N-1", Author: "lead", Text: "CAS note \x1b[31mred\x1b[0m", CreatedAt: t0}},
				Resources: []model.Resource{{
					Name: "spec.md", Kind: model.ResourceKindFile,
					SHA256: hex.EncodeToString(sum[:]), Size: int64(len(doc)),
					Description: "API spec", CreatedAt: t0,
				}},
				CreatedAt: t0, UpdatedAt: t0,
			},
			{
				ID: "TASK-002", Type: model.TypeTask, Title: "Frontend UI",
				Status: model.StatusOpen, Priority: model.PriorityLow,
				ParentID: "EPIC-001", Repo: "frontend",
				BlockedBy: []string{"TASK-001"},
				CreatedAt: t0, UpdatedAt: t0,
			},
		},
		Blobs: map[string][]byte{"TASK-001/spec.md": doc},
	}
	rev, err := p.Import(context.Background(), snap, nil)
	if err != nil {
		t.Fatalf("seed Import: %v", err)
	}
	return rev
}

type agentParitySnapshot struct {
	schemaJSON   string
	guideAllJSON string
	guideOneJSON string
	guideMissErr int
	listCompact  string
	listJSON     string
	repoExact    string
	batchRead    string
	grepCompact  string
	grepJSON     string
	qMutRefuse   int
	mReadRefuse  int
	delNoConfirm int
	failStopOut  string
	failStopExit int
	enumHintOut  string
	enumHintExit int
	dryRunOut    string
	finalRev     model.Revision
}

func runAgentFacingAPITrace(t *testing.T, p model.DataProvider) agentParitySnapshot {
	t.Helper()
	ctx := context.Background()
	rev := seedIdenticalSnapshot(t, p)
	eng := agentapi.New(p)
	var out agentParitySnapshot

	b, err := eng.Query(ctx, `schema()`, agentquery.HumanReadable)
	if err != nil || !strings.Contains(string(b), `"guides"`) {
		t.Fatalf("schema(): err=%v out=%s", err, b)
	}
	out.schemaJSON = string(b)

	b, err = eng.Query(ctx, `guide()`, agentquery.HumanReadable)
	if err != nil || !strings.Contains(string(b), "worktree-workflow") {
		t.Fatalf("guide(): err=%v", err)
	}
	out.guideAllJSON = string(b)

	b, err = eng.Query(ctx, `guide(topic="mutations-and-cas")`, agentquery.HumanReadable)
	if err != nil || !strings.Contains(string(b), "atomic-batch-create") {
		t.Fatalf("guide(topic): err=%v", err)
	}
	out.guideOneJSON = string(b)

	_, err = eng.Query(ctx, `guide(topic="missing")`, agentquery.HumanReadable)
	out.guideMissErr = model.ExitCode(err)
	if out.guideMissErr != 4 {
		t.Fatalf("guide(missing) exit = %d, want 4", out.guideMissErr)
	}

	b, err = eng.Query(ctx, `list(parent_id=epic-001, sort_priority=asc) { id title status priority repo assignee }`, agentquery.LLMReadable)
	if err != nil || !strings.Contains(string(b), "TASK-001") || strings.Contains(string(b), "\x1b") {
		t.Fatalf("list compact: err=%v out=%q", err, b)
	}
	out.listCompact = string(b)

	b, err = eng.Query(ctx, `list(repo=backend, assignee=alice) { id title repo }`, agentquery.HumanReadable)
	if err != nil || !strings.Contains(string(b), "TASK-001") {
		t.Fatalf("list json: err=%v out=%s", err, b)
	}
	out.listJSON = string(b)

	b, err = eng.Query(ctx, `list(repo=Backend) { id }`, agentquery.HumanReadable)
	if err != nil || string(b) != "[]" {
		t.Fatalf("exact repo case-sensitivity violated: err=%v out=%s", err, b)
	}
	out.repoExact = string(b)

	b, err = eng.Query(ctx, `distinct(status); count(type=task); frontier(); plan(active=true); diagnose(); resources(TASK-001)`, agentquery.HumanReadable)
	if err != nil || !strings.Contains(string(b), "spec.md") || !strings.Contains(string(b), `"healthy":true`) {
		t.Fatalf("batch read: err=%v out=%s", err, b)
	}
	out.batchRead = string(b)

	b, err = eng.Grep(ctx, "CAS", agentquery.SearchOptions{CaseInsensitive: true, ContextLines: 1}, agentquery.LLMReadable)
	if err != nil || !strings.Contains(string(b), "spec.md") || strings.Contains(string(b), "\x1b") || strings.ContainsRune(string(b), '\u0085') {
		t.Fatalf("grep compact: err=%v out=%q", err, b)
	}
	out.grepCompact = string(b)

	b, err = eng.Grep(ctx, "CAS", agentquery.SearchOptions{FileGlob: "*.md"}, agentquery.HumanReadable)
	if err != nil || !strings.Contains(string(b), "TASK-001/notes.md") {
		t.Fatalf("grep json: err=%v out=%s", err, b)
	}
	out.grepJSON = string(b)

	// Whole-batch read/write isolation across all 3 backends
	_, err = eng.Query(ctx, `list(); create(type=task, title="Bad")`, agentquery.HumanReadable)
	out.qMutRefuse = model.ExitCode(err)
	_, err = eng.Mutate(ctx, `create(type=task, title="Bad"); list()`, agentapi.MutateOptions{Mode: agentquery.HumanReadable})
	out.mReadRefuse = model.ExitCode(err)
	_, err = eng.Mutate(ctx, `create(type=task, title="A;B"); delete(TASK-002)`, agentapi.MutateOptions{Mode: agentquery.HumanReadable})
	out.delNoConfirm = model.ExitCode(err)
	if out.qMutRefuse != 2 || out.mReadRefuse != 2 || out.delNoConfirm != 2 {
		t.Fatalf("isolation/confirm refusals = %d/%d/%d, want 2/2/2", out.qMutRefuse, out.mReadRefuse, out.delNoConfirm)
	}

	// Enum allowed_values + hint
	b, err = eng.Mutate(ctx, `create(type=bogus, title="X")`, agentapi.MutateOptions{Mode: agentquery.HumanReadable})
	out.enumHintOut = string(b)
	out.enumHintExit = model.ExitCode(err)
	if out.enumHintExit != 2 || !strings.Contains(out.enumHintOut, `"allowed_values"`) {
		t.Fatalf("enum hint mismatch: exit=%d out=%s", out.enumHintExit, out.enumHintOut)
	}

	// Fail-stop CAS batch
	b, err = eng.Mutate(ctx, `update(TASK-999, title="X"); create(type=task, title="Skip")`, agentapi.MutateOptions{Mode: agentquery.HumanReadable, Expected: &rev})
	out.failStopOut = string(b)
	out.failStopExit = model.ExitCode(err)
	if out.failStopExit != 4 || !strings.Contains(out.failStopOut, `"SKIPPED"`) {
		t.Fatalf("fail-stop batch mismatch: exit=%d out=%s", out.failStopExit, out.failStopOut)
	}

	// Dry-run destructive
	b, err = eng.Mutate(ctx, `delete(TASK-002)`, agentapi.MutateOptions{Mode: agentquery.HumanReadable, DryRun: true, Expected: &rev})
	if err != nil {
		t.Fatalf("dry-run delete: %v", err)
	}
	out.dryRunOut = string(b)

	// Chained CAS batch create + confirmed destructive delete & remove_resource
	if _, err := eng.Mutate(ctx, `create(type=task, title="A;B"); create(type=task, title="C")`, agentapi.MutateOptions{Expected: &rev}); err != nil {
		t.Fatalf("chained CAS create: %v", err)
	}
	if _, err := eng.Mutate(ctx, `delete(TASK-002); remove_resource(TASK-001, name="spec.md")`, agentapi.MutateOptions{Confirm: true}); err != nil {
		t.Fatalf("confirmed destructive: %v", err)
	}
	info, err := p.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out.finalRev = info.Revision
	if out.finalRev != rev+4 {
		t.Fatalf("finalRev = %d, want %d", out.finalRev, rev+4)
	}
	return out
}

func TestDifferentialParityAgentFacingAPILocalHTTPUnix(t *testing.T) {
	backends := makeBackends(t)
	results := make(map[string]agentParitySnapshot, len(backends))
	for name, factory := range backends {
		t.Run(name, func(t *testing.T) {
			p := factory(t, "agentparity")
			results[name] = runAgentFacingAPITrace(t, p)
		})
	}
	base := results["localfs"]
	for _, peer := range []string{"remote-http", "remote-unix"} {
		if !reflect.DeepEqual(base, results[peer]) {
			t.Fatalf("Agent-Facing API differential divergence localfs vs %s:\nlocalfs: %+v\n%s: %+v", peer, base, peer, results[peer])
		}
	}
}

func TestPackagingManifestSchema9AndDependencyHygiene(t *testing.T) {
	// Resolve repository root (supports isolated module copy via AGENTIC_BOARD_REPO_ROOT).
	repoRoot := os.Getenv("AGENTIC_BOARD_REPO_ROOT")
	if repoRoot == "" {
		var err error
		repoRoot, err = filepath.Abs(filepath.Join("..", "..", "..", ".."))
		if err != nil {
			t.Fatal(err)
		}
	}

	// 1. Validate agent-skill.json exact schema-9 contract (AB-CLI-009).
	rawManifest, err := os.ReadFile(filepath.Join(repoRoot, "agent-skill.json"))
	if err != nil {
		t.Fatalf("read agent-skill.json: %v", err)
	}
	var manifest struct {
		SchemaVersion int    `json:"schema_version"`
		Name          string `json:"name"`
		BuildRoots    []string `json:"build_roots"`
		Files         struct {
			Include []string `json:"include"`
			Exclude []string `json:"exclude"`
		} `json:"files"`
		Capabilities struct {
			EnvRead []string `json:"env_read"`
		} `json:"capabilities"`
		Commands map[string]struct {
			Type      string `json:"type"`
			Driver    string `json:"driver"`
			SourceDir string `json:"source_dir"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		t.Fatalf("parse agent-skill.json: %v", err)
	}
	if manifest.SchemaVersion != 9 || manifest.Name != "agentic-board" {
		t.Fatalf("manifest schema=%d name=%q, want 9 / agentic-board", manifest.SchemaVersion, manifest.Name)
	}
	if !reflect.DeepEqual(manifest.BuildRoots, []string{"tools/agentic-board"}) {
		t.Fatalf("build_roots = %v, want [tools/agentic-board]", manifest.BuildRoots)
	}
	if manifest.Commands["agentic-board"].Driver != "go-v1" || manifest.Commands["agentic-board-server"].Driver != "go-v1" || len(manifest.Commands) != 2 {
		t.Fatalf("unexpected commands: %+v", manifest.Commands)
	}
	hasMutgateExclude := false
	for _, ex := range manifest.Files.Exclude {
		if ex == "tools/agentic-board/cmd/mutgate/**" {
			hasMutgateExclude = true
		}
	}
	if !hasMutgateExclude {
		t.Fatalf("agent-skill.json missing mutgate exclusion: %v", manifest.Files.Exclude)
	}
	if len(manifest.Capabilities.EnvRead) != 8 {
		t.Fatalf("env_read count = %d, want 8: %v", len(manifest.Capabilities.EnvRead), manifest.Capabilities.EnvRead)
	}

	// 2. Validate go.mod permits ONLY first-party agentquery v1.8.0 (AB-CLI-008) and ZERO cobraext imports.
	modDir := filepath.Join(repoRoot, "tools", "agentic-board")
	rawMod, err := os.ReadFile(filepath.Join(modDir, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	for _, line := range strings.Split(string(rawMod), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "require ") || (strings.Contains(trim, " v") && !strings.HasPrefix(trim, "module ") && !strings.HasPrefix(trim, "go ")) {
			if strings.Contains(trim, "// indirect") {
				continue
			}
			if !strings.Contains(trim, "github.com/relux-works/skill-agent-facing-api/agentquery v1.8.0") {
				t.Fatalf("unexpected direct dependency in go.mod: %q", trim)
			}
		}
	}
	fset := token.NewFileSet()
	err = filepath.WalkDir(modDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".go") {
			return err
		}
		af, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if perr != nil {
			return perr
		}
		for _, imp := range af.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(p, "github.com/spf13/") || strings.Contains(p, "agentquery/cobraext") {
				t.Fatalf("forbidden third-party/cobraext import %q in %s", p, path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
