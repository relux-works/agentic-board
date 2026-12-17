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
		ListProjects: func(context.Context) ([]string, error) {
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
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve shutdown: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("timed out waiting for conformance Serve shutdown")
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
	cycleCount   int
	casExpected  uint64
	casActual    uint64
	updatedTitle string
	updatedPrio  string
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

	// 3. Get (case-insensitive) & List (capturing and comparing returned revisions!)
	got, getRev, err := p.Get(ctx, strings.ToLower(t1.ID))
	if err != nil || got.ID != t1.ID || getRev != rev {
		t.Fatalf("Get lowercase failed: got=%+v getRev=%d wantRev=%d err=%v", got, getRev, rev, err)
	}
	tr.revisions = append(tr.revisions, getRev)
	listed, listRev0, err := p.List(ctx, model.ListFilter{Repo: "backend"})
	if err != nil || len(listed) != 3 || listRev0 != rev ||
		listed[0].ID != epic.ID || listed[1].ID != story.ID || listed[2].ID != t1.ID {
		t.Fatalf("List backend = %+v rev=%d want [%s %s %s]/%d err=%v", listed, listRev0, epic.ID, story.ID, t1.ID, rev, err)
	}
	tr.revisions = append(tr.revisions, listRev0)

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
	cycles, ok := me.Details["cycles"].([]model.Cycle)
	if !ok || len(cycles) == 0 {
		t.Fatalf("cycle details not typed []model.Cycle: %#v", me.Details)
	}
	tr.cycleCount = len(cycles)

	stale := rev + 5
	_, errRev, err = p.Update(ctx, t1.ID, model.UpdatePatch{Repo: ptrStr("backend")}, &stale)
	if !errors.Is(err, model.ErrRevisionConflict) || errRev != 0 {
		t.Fatalf("CAS Update = rev=%d err=%v", errRev, err)
	}
	me, _ = model.AsError(err)
	tr.errCodes = append(tr.errCodes, me.Code)
	tr.casExpected = me.Details["expected"].(uint64)
	tr.casActual = me.Details["actual"].(uint64)

	// Successful Update with CAS + verified updated fields.
	updT1, rev, err := p.Update(ctx, t1.ID, model.UpdatePatch{
		Title:    ptrStr("Build API v2"),
		Priority: ptrStr(model.PriorityHigh),
	}, &rev)
	if err != nil || updT1.Title != "Build API v2" || updT1.Priority != model.PriorityHigh {
		t.Fatalf("successful Update = %+v rev=%d err=%v", updT1, rev, err)
	}
	tr.revisions = append(tr.revisions, rev)
	tr.updatedTitle = updT1.Title
	tr.updatedPrio = updT1.Priority

	// 5. Blocked claim refusal (verify error revision == 0!)
	_, blockedRev, err := p.Claim(ctx, t2.ID, model.ClaimInput{Assignee: "w1"}, nil)
	if !errors.Is(err, model.ErrBlocked) || blockedRev != 0 {
		t.Fatalf("blocked Claim = rev=%d err=%v", blockedRev, err)
	}
	me, _ = model.AsError(err)
	tr.errCodes = append(tr.errCodes, me.Code)

	// 6. Concurrent claim barrier: exactly 1 winner (rev+1), rest ErrAlreadyClaimed (rev==0)!
	const workers = 4
	start := make(chan struct{})
	var wg sync.WaitGroup
	var wins, fails int
	var winRev model.Revision
	var mu sync.Mutex
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, cRev, cerr := p.Claim(ctx, t1.ID, model.ClaimInput{Assignee: "worker-" + string(rune('a'+idx))}, nil)
			mu.Lock()
			defer mu.Unlock()
			if cerr == nil {
				wins++
				winRev = cRev
			} else if errors.Is(cerr, model.ErrAlreadyClaimed) {
				if cRev != 0 {
					t.Errorf("losing concurrent claim returned nonzero rev %d", cRev)
				}
				fails++
			} else {
				t.Errorf("unexpected concurrent claim error: %v", cerr)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	tr.claimWins, tr.claimFails = wins, fails
	if wins != 1 || fails != workers-1 || winRev != rev+1 {
		t.Fatalf("concurrent claim wins=%d fails=%d winRev=%d want 1/%d/%d", wins, fails, winRev, workers-1, rev+1)
	}
	tr.revisions = append(tr.revisions, winRev)

	// 7. Release, AddNote, ChecklistOp (recording every revision and resulting state!)
	gotT1, rev, err := p.Get(ctx, t1.ID)
	if err != nil {
		t.Fatal(err)
	}
	tr.revisions = append(tr.revisions, rev)
	relT1, rev, err := p.Release(ctx, t1.ID, model.ReleaseInput{Assignee: gotT1.Assignee, Status: model.StatusOpen, Note: "handing off"}, &rev)
	if err != nil || relT1.Assignee != "" || relT1.Status != model.StatusOpen {
		t.Fatalf("Release = %+v err=%v", relT1, err)
	}
	tr.revisions = append(tr.revisions, rev)
	notedT1, rev, err := p.AddNote(ctx, t1.ID, "lead", "progress note", &rev)
	if err != nil || len(notedT1.Notes) != 2 {
		t.Fatalf("AddNote = %+v err=%v", notedT1, err)
	}
	tr.revisions = append(tr.revisions, rev)
	chkAdd, rev, err := p.ChecklistOp(ctx, t1.ID, model.ChecklistAction{Op: "add", Text: "verify parity"}, &rev)
	if err != nil || len(chkAdd.Checklist) != 1 || chkAdd.Checklist[0].Done {
		t.Fatalf("Checklist add = %+v err=%v", chkAdd, err)
	}
	tr.revisions = append(tr.revisions, rev)
	chkDone, rev, err := p.ChecklistOp(ctx, t1.ID, model.ChecklistAction{Op: "done", Index: 1}, &rev)
	if err != nil || len(chkDone.Checklist) != 1 || !chkDone.Checklist[0].Done {
		t.Fatalf("Checklist done = %+v err=%v", chkDone, err)
	}
	tr.revisions = append(tr.revisions, rev)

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
	tr.revisions = append(tr.revisions, listRev)
	rMeta, rc, rRev, err := p.ReadResource(ctx, t1.ID, resName)
	if err != nil || rRev != rev || rMeta.Name != resName || rMeta.Description != "50%+50% desc" {
		t.Fatalf("ReadResource file = %+v rev=%d err=%v", rMeta, rRev, err)
	}
	tr.revisions = append(tr.revisions, rRev)
	var readErr error
	tr.resBytes, readErr = io.ReadAll(rc)
	if closeErr := rc.Close(); readErr != nil || closeErr != nil || !bytes.Equal(tr.resBytes, payload) {
		t.Fatalf("ReadResource file read/close: got=%q want=%q read=%v close=%v", tr.resBytes, payload, readErr, closeErr)
	}

	zMeta, zrc, zRev, err := p.ReadResource(ctx, t1.ID, "empty.bin")
	if err != nil || zRev != rev || zMeta.Size != 0 {
		t.Fatalf("ReadResource 0-byte = %+v rev=%d err=%v", zMeta, zRev, err)
	}
	tr.revisions = append(tr.revisions, zRev)
	tr.resZeroBytes, readErr = io.ReadAll(zrc)
	if closeErr := zrc.Close(); readErr != nil || closeErr != nil || len(tr.resZeroBytes) != 0 {
		t.Fatalf("ReadResource 0-byte read/close: len=%d read=%v close=%v", len(tr.resZeroBytes), readErr, closeErr)
	}

	lMeta, lrc, lRev, err := p.ReadResource(ctx, t1.ID, "spec-link")
	if err != nil || lRev != rev || lrc == nil || lMeta.URI != "https://example.com/spec" {
		t.Fatalf("ReadResource link = %+v lrc=%v rev=%d err=%v", lMeta, lrc, lRev, err)
	}
	linkBytes, readErr := io.ReadAll(lrc)
	if closeErr := lrc.Close(); readErr != nil || closeErr != nil || string(linkBytes) != lMeta.URI {
		t.Fatalf("ReadResource link read/close: body=%q want=%q read=%v close=%v", string(linkBytes), lMeta.URI, readErr, closeErr)
	}
	tr.revisions = append(tr.revisions, lRev)
	tr.resLinkURI = string(linkBytes)

	// 9. Plan (including malformed scope parity + rev check!), Frontier, Diagnose
	if _, badScopeRev, badScopeErr := p.Plan(ctx, model.PlanOptions{ScopeID: "TASK-000"}); !errors.Is(badScopeErr, model.ErrInvalidRequest) || badScopeRev != 0 {
		t.Fatalf("Plan malformed scope = rev=%d err=%v, want rev=0 ErrInvalidRequest", badScopeRev, badScopeErr)
	} else {
		badME, _ := model.AsError(badScopeErr)
		tr.errCodes = append(tr.errCodes, badME.Code)
	}
	plan, planRev, err := p.Plan(ctx, model.PlanOptions{Active: true})
	if err != nil || !plan.Usable || planRev != rev {
		t.Fatalf("Plan = %+v rev=%d wantRev=%d err=%v", plan, planRev, rev, err)
	}
	tr.revisions = append(tr.revisions, planRev)
	tr.planPhases = plan.TotalPhases
	tr.critPath = plan.CriticalPath

	fr, frRev, err := p.Frontier(ctx, model.FrontierOptions{})
	if err != nil || frRev != rev {
		t.Fatalf("Frontier: rev=%d wantRev=%d err=%v", frRev, rev, err)
	}
	tr.revisions = append(tr.revisions, frRev)
	for _, item := range fr {
		tr.frontierIDs = append(tr.frontierIDs, item.Element.ID)
	}

	diag, err := p.Diagnose(ctx)
	if err != nil || !diag.Healthy || diag.Revision != rev {
		t.Fatalf("Diagnose = %+v wantRev=%d err=%v", diag, rev, err)
	}
	tr.revisions = append(tr.revisions, diag.Revision)
	tr.healthy = diag.Healthy

	// 10. Unlink, RemoveResource, Delete, Export, Import round-trip (recording all revisions)
	_, rev, err = p.Unlink(ctx, t2.ID, t1.ID, &rev)
	if err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	tr.revisions = append(tr.revisions, rev)
	rev, err = p.RemoveResource(ctx, t1.ID, "empty.bin", &rev)
	if err != nil {
		t.Fatalf("RemoveResource: %v", err)
	}
	tr.revisions = append(tr.revisions, rev)
	rev, err = p.Delete(ctx, t2.ID, &rev)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	tr.revisions = append(tr.revisions, rev)
	snap, err := p.Export(ctx)
	if err != nil || snap.Revision != rev {
		t.Fatalf("Export = rev=%d err=%v", snap.Revision, err)
	}
	tr.exportedRev = snap.Revision
	newRev, err := p.Import(ctx, snap, &rev)
	if err != nil || newRev != rev+1 {
		t.Fatalf("Import round-trip = %d want %d err=%v", newRev, rev+1, err)
	}
	tr.revisions = append(tr.revisions, newRev)
	finalInfo, err := p.Info(ctx)
	if err != nil || finalInfo.Revision != newRev {
		t.Fatalf("final Info = %+v wantRev=%d err=%v", finalInfo, newRev, err)
	}
	tr.revisions = append(tr.revisions, finalInfo.Revision)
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
	schemaJSON        string
	guideAllJSON      string
	guideOneJSON      string
	guideMissErr      int
	listCompact       string
	listJSON          string
	repoExact         string
	summaryJSON       string
	batchRead         string
	grepCompact       string
	grepJSON          string
	qMutRefuse        int
	mReadRefuse       int
	delNoConfirm      int
	failStopOut       string
	failStopExit      int
	interleaveOut     string
	interleaveExit    int
	enumHintOut       string
	enumHintExit      int
	dryRunOut         string
	chainedCreateOut  string
	compactBatchOut   string
	confirmedDestrOut string
	finalBoardIDs     []string
	finalTask1Res     int
	finalRev          model.Revision
}

func normalizeTimestamps(v any) any {
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			if k == "created_at" || k == "updated_at" {
				out[k] = "<TS>"
			} else {
				out[k] = normalizeTimestamps(item)
			}
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = normalizeTimestamps(item)
		}
		return out
	default:
		return v
	}
}

// interleaveAfterFirstCreate performs one external concurrent board write
// immediately after the first Create succeeds so a 3-statement --if-match batch
// hits revision_conflict on statement 2 and marks statement 3 SKIPPED identically
// across localfs, remote HTTP, and remote Unix backends.
type interleaveAfterFirstCreate struct {
	model.DataProvider
	fired bool
}

func (p *interleaveAfterFirstCreate) Create(ctx context.Context, in model.CreateInput, expected *model.Revision) (model.Element, model.Revision, error) {
	el, rev, err := p.DataProvider.Create(ctx, in, expected)
	if err == nil && !p.fired {
		p.fired = true
		_, _, _ = p.DataProvider.AddNote(ctx, "TASK-001", "peer", "concurrent external write", nil)
	}
	return el, rev, err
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

	b, err = eng.Query(ctx, `summary()`, agentquery.HumanReadable)
	if err != nil || strings.Contains(string(b), `"mode"`) {
		t.Fatalf("summary(): err=%v out=%s", err, b)
	}
	var sumObj struct {
		Project       string         `json:"project"`
		Revision      model.Revision `json:"revision"`
		TotalElements int            `json:"total_elements"`
		ByType        map[string]int `json:"by_type"`
		ByStatus      map[string]int `json:"by_status"`
		FrontierCount int            `json:"frontier_count"`
		BlockedCount  int            `json:"blocked_count"`
	}
	if err := json.Unmarshal(b, &sumObj); err != nil || sumObj.Project != "agentparity" ||
		sumObj.Revision != rev || sumObj.TotalElements != 3 || sumObj.FrontierCount != 0 || sumObj.BlockedCount != 1 ||
		sumObj.ByType["epic"] != 1 || sumObj.ByType["task"] != 2 || sumObj.ByStatus["open"] != 3 {
		t.Fatalf("unexpected summary payload: %s", b)
	}
	out.summaryJSON = string(b)

	b, err = eng.Query(ctx, `summary(); distinct(status); count(type=task); frontier(); plan(active=true); diagnose(); resources(TASK-001)`, agentquery.HumanReadable)
	if err != nil {
		t.Fatalf("batch read: err=%v out=%s", err, b)
	}
	var batchParts []json.RawMessage
	if err := json.Unmarshal(b, &batchParts); err != nil || len(batchParts) != 7 {
		t.Fatalf("batch read expected 7 JSON items, got len=%d err=%v out=%s", len(batchParts), err, b)
	}
	var batchSum struct {
		Project       string         `json:"project"`
		Revision      model.Revision `json:"revision"`
		TotalElements int            `json:"total_elements"`
	}
	var distVals []string
	var countObj struct {
		Count    int            `json:"count"`
		Revision model.Revision `json:"revision"`
	}
	var planWrap struct {
		Revision model.Revision `json:"revision"`
		Plan     model.Plan     `json:"plan"`
	}
	var diagObj model.DiagnoseReport
	var resWrap struct {
		ElementID string           `json:"element_id"`
		Revision  model.Revision   `json:"revision"`
		Resources []model.Resource `json:"resources"`
	}
	if err := json.Unmarshal(batchParts[0], &batchSum); err != nil || batchSum.Project != "agentparity" || batchSum.Revision != rev || batchSum.TotalElements != 3 {
		t.Fatalf("batch[0] summary() = %s err=%v", batchParts[0], err)
	}
	if err := json.Unmarshal(batchParts[1], &distVals); err != nil || !reflect.DeepEqual(distVals, []string{"open"}) {
		t.Fatalf("batch[1] distinct(status) = %s err=%v", batchParts[1], err)
	}
	if err := json.Unmarshal(batchParts[2], &countObj); err != nil || countObj.Count != 2 || countObj.Revision != rev {
		t.Fatalf("batch[2] count(type=task) = %s err=%v", batchParts[2], err)
	}
	if strings.TrimSpace(string(batchParts[3])) != "[]" {
		t.Fatalf("batch[3] frontier() = %s, want non-null empty array []", batchParts[3])
	}
	if err := json.Unmarshal(batchParts[4], &planWrap); err != nil || planWrap.Revision != rev ||
		!planWrap.Plan.Usable || planWrap.Plan.TotalPhases != 2 ||
		!reflect.DeepEqual(planWrap.Plan.CriticalPath, []string{"TASK-001", "TASK-002"}) {
		t.Fatalf("batch[4] plan(active=true) = %s err=%v", batchParts[4], err)
	}
	if err := json.Unmarshal(batchParts[5], &diagObj); err != nil || !diagObj.Healthy || diagObj.Revision != rev {
		t.Fatalf("batch[5] diagnose() = %s err=%v", batchParts[5], err)
	}
	if err := json.Unmarshal(batchParts[6], &resWrap); err != nil || resWrap.ElementID != "TASK-001" ||
		resWrap.Revision != rev || len(resWrap.Resources) != 1 ||
		resWrap.Resources[0].Name != "spec.md" || resWrap.Resources[0].Kind != model.ResourceKindFile || resWrap.Resources[0].Size <= 0 {
		t.Fatalf("batch[6] resources(TASK-001) = %s err=%v", batchParts[6], err)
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

	// Chained CAS batch create + exact expected IDs, titles, revisions + full normalized JSON parity!
	createOut, err := eng.Mutate(ctx, `create(type=task, title="A;B"); create(type=task, title="C")`, agentapi.MutateOptions{Mode: agentquery.HumanReadable, Expected: &rev})
	if err != nil {
		t.Fatalf("chained CAS create: %v out=%s", err, createOut)
	}
	var createOutcomes []struct {
		Ok     bool `json:"ok"`
		Result struct {
			Element struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"element"`
			Revision model.Revision `json:"revision"`
		} `json:"result"`
	}
	if err := json.Unmarshal(createOut, &createOutcomes); err != nil || len(createOutcomes) != 2 ||
		!createOutcomes[0].Ok || !createOutcomes[1].Ok ||
		createOutcomes[0].Result.Element.ID != "TASK-003" || createOutcomes[0].Result.Element.Title != "A;B" || createOutcomes[0].Result.Revision != rev+1 ||
		createOutcomes[1].Result.Element.ID != "TASK-004" || createOutcomes[1].Result.Element.Title != "C" || createOutcomes[1].Result.Revision != rev+2 {
		t.Fatalf("unexpected chained create output: %s", createOut)
	}
	var rawCreateAny any
	_ = json.Unmarshal(createOut, &rawCreateAny)
	normCreate, _ := json.Marshal(normalizeTimestamps(rawCreateAny))
	out.chainedCreateOut = string(normCreate)

	// Compact m receipts + create checks=[...] + consistent authorship parity across localfs/HTTP/Unix!
	compactOut, err := eng.Mutate(ctx, `create(type=task, title="ChecksParity", checks=["step 1", "step 2"]); claim(TASK-005, by="lead", note="claimed"); note(TASK-005, text="noted"); release(TASK-005, status=open, note="released")`, agentapi.MutateOptions{
		Mode:           agentquery.LLMReadable,
		ExplicitAuthor: "lead",
		DefaultAuthor:  "os-leak",
	})
	if err != nil {
		t.Fatalf("compact checks+authorship batch: %v out=%s", err, compactOut)
	}
	out.compactBatchOut = string(compactOut)
	if strings.Contains(out.compactBatchOut, "claimed") || strings.Contains(out.compactBatchOut, "step 1") {
		t.Fatalf("compact m batch leaked note or checklist body: %s", compactOut)
	}
	el5, _, err := p.Get(ctx, "TASK-005")
	if err != nil || len(el5.Checklist) != 2 || len(el5.Notes) != 3 ||
		el5.Notes[0].Author != "lead" || el5.Notes[1].Author != "lead" || el5.Notes[2].Author != "lead" {
		t.Fatalf("TASK-005 checks/authorship parity failed: %+v err=%v", el5, err)
	}

	// Interleaved concurrent external write mid-batch -> stmt 1 ok (full result preserved!),
	// stmt 2 revision_conflict with exact expected/actual details (exit 4), stmt 3 SKIPPED!
	curInfo, err := p.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	interleaveRev := curInfo.Revision
	interleaveEng := agentapi.New(&interleaveAfterFirstCreate{DataProvider: p})
	ib, ierr := interleaveEng.Mutate(ctx, `create(type=task, title="BeforeRace"); create(type=task, title="HitsRace"); create(type=task, title="AfterRace")`, agentapi.MutateOptions{
		Mode:     agentquery.HumanReadable,
		Expected: &interleaveRev,
	})
	out.interleaveExit = model.ExitCode(ierr)
	if !errors.Is(ierr, model.ErrRevisionConflict) || out.interleaveExit != 4 {
		t.Fatalf("interleaved CAS batch err=%v exit=%d out=%s, want ErrRevisionConflict exit 4", ierr, out.interleaveExit, ib)
	}
	var interOutcomes []agentapi.MutationOutcome
	if err := json.Unmarshal(ib, &interOutcomes); err != nil || len(interOutcomes) != 3 ||
		!interOutcomes[0].Ok || interOutcomes[1].Ok || interOutcomes[2].Ok ||
		len(interOutcomes[1].Errors) == 0 || interOutcomes[1].Errors[0].Code != model.CodeRevisionConflict ||
		interOutcomes[1].Details["expected"] != float64(interleaveRev+1) || interOutcomes[1].Details["actual"] != float64(interleaveRev+2) ||
		len(interOutcomes[2].Errors) == 0 || interOutcomes[2].Errors[0].Code != "SKIPPED" {
		t.Fatalf("unexpected interleaved CAS outcomes: %s", ib)
	}
	// Assert exact successful prefix element ID, title, and revision before normalizing timestamps.
	prefixBytes, _ := json.Marshal(interOutcomes[0].Result)
	var prefixRes struct {
		Element struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"element"`
		Revision model.Revision `json:"revision"`
	}
	if err := json.Unmarshal(prefixBytes, &prefixRes); err != nil ||
		prefixRes.Element.ID != "TASK-006" || prefixRes.Element.Title != "BeforeRace" || prefixRes.Revision != interleaveRev+1 {
		t.Fatalf("unexpected interleaved CAS prefix outcome[0]: %s", prefixBytes)
	}
	var rawInterAny any
	_ = json.Unmarshal(ib, &rawInterAny)
	normInter, _ := json.Marshal(normalizeTimestamps(rawInterAny))
	out.interleaveOut = string(normInter)

	destrOut, err := eng.Mutate(ctx, `delete(TASK-002); remove_resource(TASK-001, name="spec.md")`, agentapi.MutateOptions{Mode: agentquery.HumanReadable, Confirm: true})
	if err != nil {
		t.Fatalf("confirmed destructive: %v out=%s", err, destrOut)
	}
	out.confirmedDestrOut = string(destrOut)
	info, err := p.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out.finalRev = info.Revision
	if out.finalRev != rev+10 {
		t.Fatalf("finalRev = %d, want %d", out.finalRev, rev+10)
	}
	finalEls, finalListRev, err := p.List(ctx, model.ListFilter{})
	if err != nil || finalListRev != out.finalRev {
		t.Fatalf("final List: rev=%d want %d err=%v", finalListRev, out.finalRev, err)
	}
	for _, el := range finalEls {
		out.finalBoardIDs = append(out.finalBoardIDs, el.ID)
		if el.ID == "TASK-001" {
			out.finalTask1Res = len(el.Resources)
		}
	}
	if !reflect.DeepEqual(out.finalBoardIDs, []string{"EPIC-001", "TASK-001", "TASK-003", "TASK-004", "TASK-005", "TASK-006"}) || out.finalTask1Res != 0 {
		t.Fatalf("unexpected final board state: ids=%v task1Res=%d", out.finalBoardIDs, out.finalTask1Res)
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
	type cmdDef struct {
		Type      string `json:"type"`
		Driver    string `json:"driver"`
		SourceDir string `json:"source_dir"`
	}
	var manifest struct {
		SchemaVersion int      `json:"schema_version"`
		Name          string   `json:"name"`
		Version       string   `json:"version"`
		RuntimeRoots  []string `json:"runtime_roots"`
		BuildRoots    []string `json:"build_roots"`
		Files         struct {
			Include []string `json:"include"`
			Exclude []string `json:"exclude"`
		} `json:"files"`
		Capabilities struct {
			Network    []string `json:"network"`
			Filesystem string   `json:"filesystem"`
			Exec       []string `json:"exec"`
			EnvRead    []string `json:"env_read"`
		} `json:"capabilities"`
		Commands     map[string]cmdDef `json:"commands"`
		Dependencies map[string]any    `json:"dependencies"`
	}
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		t.Fatalf("parse agent-skill.json: %v", err)
	}
	// Require explicit non-null presence of runtime_roots ([]) and dependencies ({})!
	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(rawManifest, &rawFields); err != nil {
		t.Fatalf("parse raw manifest fields: %v", err)
	}
	if strings.TrimSpace(string(rawFields["runtime_roots"])) != "[]" {
		t.Fatalf("runtime_roots must be explicit non-null [], got %q", string(rawFields["runtime_roots"]))
	}
	if strings.TrimSpace(string(rawFields["dependencies"])) != "{}" {
		t.Fatalf("dependencies must be explicit non-null {}, got %q", string(rawFields["dependencies"]))
	}
	if manifest.SchemaVersion != 9 || manifest.Name != "agentic-board" || manifest.Version != "0.2.0" {
		t.Fatalf("manifest header schema=%d name=%q version=%q, want 9 / agentic-board / 0.2.0", manifest.SchemaVersion, manifest.Name, manifest.Version)
	}
	if !reflect.DeepEqual(manifest.BuildRoots, []string{"tools/agentic-board"}) {
		t.Fatalf("roots build=%v", manifest.BuildRoots)
	}
	wantInclude := []string{"SKILL.md", "agent-skill.json", "references/**", "tools/agentic-board/**"}
	wantExclude := []string{"**/*_test.go", "tools/agentic-board/cmd/mutgate/**"}
	if !reflect.DeepEqual(manifest.Files.Include, wantInclude) || !reflect.DeepEqual(manifest.Files.Exclude, wantExclude) {
		t.Fatalf("files include=%v exclude=%v", manifest.Files.Include, manifest.Files.Exclude)
	}
	wantEnvRead := []string{
		"AGENTIC_BOARD_STORE", "AGENTIC_BOARD_PROJECT", "AGENTIC_BOARD_TOKEN", "AGENTIC_BOARD_AUTHOR",
		"AGENTIC_BOARD_DATA_DIR", "AGENTIC_BOARD_LISTEN", "AGENTIC_BOARD_UNIX_SOCKET", "USER",
	}
	if !reflect.DeepEqual(manifest.Capabilities.Network, []string{"127.0.0.1", "localhost"}) ||
		manifest.Capabilities.Filesystem != "repo" ||
		!reflect.DeepEqual(manifest.Capabilities.Exec, []string{"git"}) ||
		!reflect.DeepEqual(manifest.Capabilities.EnvRead, wantEnvRead) {
		t.Fatalf("unexpected capabilities: %+v", manifest.Capabilities)
	}
	wantCommands := map[string]cmdDef{
		"agentic-board":        {Type: "build", Driver: "go-v1", SourceDir: "tools/agentic-board/cmd/agentic-board"},
		"agentic-board-server": {Type: "build", Driver: "go-v1", SourceDir: "tools/agentic-board/cmd/agentic-board-server"},
	}
	if !reflect.DeepEqual(manifest.Commands, wantCommands) {
		t.Fatalf("commands = %+v, want %+v", manifest.Commands, wantCommands)
	}

	// 2. Validate exact go.mod module, Go version, single first-party agentquery v1.8.0 dep, and runtime-import allowlist.
	modDir := filepath.Join(repoRoot, "tools", "agentic-board")
	rawMod, err := os.ReadFile(filepath.Join(modDir, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	var modDecl, goDecl string
	var requires []string
	for _, line := range strings.Split(string(rawMod), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "//") || trim == "require (" || trim == ")" {
			continue
		}
		switch {
		case strings.HasPrefix(trim, "module "):
			modDecl = strings.TrimSpace(strings.TrimPrefix(trim, "module "))
		case strings.HasPrefix(trim, "go "):
			goDecl = strings.TrimSpace(strings.TrimPrefix(trim, "go "))
		default:
			requires = append(requires, strings.TrimPrefix(trim, "require "))
		}
	}
	if modDecl != "github.com/relux-works/agentic-board" {
		t.Fatalf("go.mod module = %q, want github.com/relux-works/agentic-board", modDecl)
	}
	if goDecl != "1.25.5" {
		t.Fatalf("go.mod go version = %q, want 1.25.5", goDecl)
	}
	wantRequires := []string{"github.com/relux-works/skill-agent-facing-api/agentquery v1.8.0"}
	if !reflect.DeepEqual(requires, wantRequires) {
		t.Fatalf("go.mod requires = %v, want exact %v", requires, wantRequires)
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
			if !strings.Contains(p, ".") {
				continue // Go standard library
			}
			if strings.HasPrefix(p, "github.com/relux-works/agentic-board/") {
				continue // local module packages
			}
			if p == "github.com/relux-works/skill-agent-facing-api/agentquery" {
				continue // sole approved first-party pure-stdlib root package
			}
			t.Fatalf("forbidden external import %q in %s", p, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
