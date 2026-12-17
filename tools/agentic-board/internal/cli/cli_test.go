package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/relux-works/agentic-board/internal/cli"
	"github.com/relux-works/agentic-board/internal/localfs"
	"github.com/relux-works/agentic-board/internal/model"
)

func runCLI(t *testing.T, cwd string, env map[string]string, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), args, cli.Options{
		Commit: "test-commit",
		CWD:    cwd,
		Env:    func(k string) string { return env[k] },
		In:     strings.NewReader(stdin),
		Out:    &out,
		Err:    &errOut,
		OpenLocal: func(dir string) (model.DataProvider, error) {
			return localfs.Open(dir)
		},
		InitLocal: func(dir, project string) (model.DataProvider, error) {
			return localfs.Init(dir, project)
		},
		Discover: func(dir string) (cli.Discovery, error) {
			d, err := localfs.Discover(dir)
			if err != nil {
				return cli.Discovery{}, err
			}
			return cli.Discovery{
				Kind: d.Kind, Store: d.Store, Project: d.Project,
				ConfigFile: d.ConfigFile, WorktreeRoot: d.WorktreeRoot,
			}, nil
		},
	})
	return code, out.String(), errOut.String()
}

func TestPreOpenMalformedFlagsZeroProviderCalls(t *testing.T) {
	called := 0
	cases := [][]string{
		{"---desc", "x", "list"},
		{"--store=", "info"},
		{"--project=", "info"},
		{"init", "--dir="},
		{"add", "task", "T", "--priority="},
		{"list", "--type="},
		{"list", "--status="},
		{"list", "--blocked", "--unblocked"},
		{"update", "TASK-001"},
		{"update", "TASK-001", "--title="},
		{"status", "TASK-001", "done", "--note="},
		{"claim", "TASK-001", "--by", "w1", "--note="},
		{"release", "TASK-001", "--note="},
		{"resource", "get", "TASK-001", "a.txt", "-o="},
		{"frontier", "--type="},
		{"plan", "--phase", "1", "--critical-path"},
		{"--if-match", `"7"`, "info"},
		{"--if-match", "bad", "info"},
		{"q", "list()", "--format="},
		{"q", "list()", "--json", "--format", "compact"},
		{"q", `list(); create(type=task, title="X")`},
		{"m", `create(type=task, title="X"); list()`},
		{"m", `delete(TASK-001)`},
		{"grep", "[bad"},
		{"grep", "ok", "--file="},
		{"grep", "ok", "--file", "["},
		{"grep", "ok", "-C", "-1"},
	}
	for _, argv := range cases {
		var out, errOut bytes.Buffer
		code := cli.Run(context.Background(), argv, cli.Options{
			CWD: t.TempDir(),
			Env: func(string) string { return "" },
			Out: &out, Err: &errOut,
			Discover: func(string) (cli.Discovery, error) {
				called++
				return cli.Discovery{}, nil
			},
			OpenLocal: func(string) (model.DataProvider, error) {
				called++
				return nil, nil
			},
			InitLocal: func(string, string) (model.DataProvider, error) {
				called++
				return nil, nil
			},
		})
		if code != 2 {
			t.Fatalf("argv %v exit = %d, want 2 (stderr=%s)", argv, code, errOut.String())
		}
	}
	if called != 0 {
		t.Fatalf("pre-open invalid flags invoked discover/provider %d times, want 0", called)
	}
}

func TestLocalBoardFullCLIWorkflowAgentAPIAndSanitization(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"AGENTIC_BOARD_AUTHOR": "lead-bot"}

	// Offline q 'schema()' works even before init when --store is omitted!
	code, out, errOut := runCLI(t, dir, env, "", "q", "schema()", "--format", "json")
	if code != 0 || !strings.Contains(out, `"guides"`) {
		t.Fatalf("offline q schema() = %d stderr=%s out=%s", code, errOut, out)
	}

	// init + info
	code, out, errOut = runCLI(t, dir, env, "", "init", "--project", "alpha")
	if code != 0 || !strings.Contains(out, "alpha") {
		t.Fatalf("init = %d stderr=%s out=%s", code, errOut, out)
	}

	// Local --project identity mismatch MUST fail post-open / pre-mutation with exit 2.
	code, _, errOut = runCLI(t, dir, env, "", "--project", "wrong-proj", "add", "task", "ShouldNotCreate")
	if code != 2 || !strings.Contains(errOut, "does not match") {
		t.Fatalf("local --project mismatch = %d stderr=%s, want exit 2", code, errOut)
	}

	// add epic + task (with ANSI ESC in description & note) + show child rollup
	code, _, errOut = runCLI(t, dir, env, "", "add", "epic", "Main <Epic> & Scope")
	if code != 0 {
		t.Fatalf("add epic: %d %s", code, errOut)
	}
	code, _, errOut = runCLI(t, dir, env, "", "add", "task", "Task One", "--parent", "EPIC-001", "--desc", "Safe \x1b[31mRED\x1b[0m text")
	if code != 0 {
		t.Fatalf("add task: %d %s", code, errOut)
	}
	code, out, errOut = runCLI(t, dir, env, "", "show", "EPIC-001")
	if code != 0 || !strings.Contains(out, "CHILDREN") || !strings.Contains(out, "0/1 done") {
		t.Fatalf("show epic rollup = %d out=%s err=%s", code, out, errOut)
	}

	// ESC neutralization in text output
	code, out, _ = runCLI(t, dir, env, "", "show", "TASK-001")
	if code != 0 || strings.Contains(out, "\x1b") {
		t.Fatalf("show text leaked raw ESC: %q", out)
	}

	// Attach file containing raw ESC bytes: `resource get` stdout MUST preserve raw bytes even under --json!
	rawEscPayload := "RAW \x1b[31mKEEP\x1b[0m\n"
	code, _, errOut = runCLI(t, dir, env, "", "resource", "add", "TASK-001", "--name", "esc.txt", "--content", rawEscPayload)
	if code != 0 {
		t.Fatalf("resource add: %d %s", code, errOut)
	}
	code, out, _ = runCLI(t, dir, env, "", "--json", "resource", "get", "TASK-001", "esc.txt")
	if code != 0 || out != rawEscPayload {
		t.Fatalf("resource get stdout altered raw ESC payload: code=%d got=%q want=%q", code, out, rawEscPayload)
	}

	// Meanwhile `grep` compact output MUST neutralize raw ESC from that exact file!
	code, out, errOut = runCLI(t, dir, env, "", "grep", "KEEP", "--file", "esc.txt")
	if code != 0 || strings.Contains(out, "\x1b") || !strings.Contains(out, "KEEP") {
		t.Fatalf("grep compact leaked ESC or missed match: code=%d out=%q err=%s", code, out, errOut)
	}

	// status --commit --note --author atomic update
	code, out, errOut = runCLI(t, dir, env, "", "--json", "status", "TASK-001", "done", "--commit", "abc1234", "--note", "Landed", "--author", "worker-9")
	if code != 0 || !strings.Contains(out, `"worker-9"`) || !strings.Contains(out, `"abc1234"`) {
		t.Fatalf("status atomic: code=%d out=%s err=%s", code, out, errOut)
	}

	// export FILE atomic write (exact JSON without trailing newline) + import oversized & duplicate-key refusal
	expPath := filepath.Join(dir, "snap.json")
	code, _, errOut = runCLI(t, dir, env, "", "export", expPath)
	if code != 0 {
		t.Fatalf("export file: %d %s", code, errOut)
	}
	rawExp, err := os.ReadFile(expPath)
	if err != nil || len(rawExp) == 0 || rawExp[len(rawExp)-1] == '\n' {
		t.Fatalf("exported file invalid or appended trailing newline: len=%d err=%v", len(rawExp), err)
	}
	code, rawStdout, errOut := runCLI(t, dir, env, "", "export", "-")
	if code != 0 || len(rawStdout) == 0 || rawStdout[len(rawStdout)-1] == '\n' {
		t.Fatalf("export - invalid or appended trailing newline: code=%d err=%s", code, errOut)
	}
	// Empty --blocked-by= or trailing comma MUST fail with exit 2.
	for _, badFlag := range []string{"--blocked-by=", "--blocked-by=TASK-001,"} {
		code, _, _ = runCLI(t, dir, env, "", "add", "task", "BadBlocker", badFlag)
		if code != 2 {
			t.Fatalf("add with %s exit = %d, want 2", badFlag, code)
		}
	}
	code, _, errOut = runCLI(t, dir, env, `{"project":"alpha","project":"alpha"}`, "import", "-")
	if code != 2 {
		t.Fatalf("duplicate key import = %d (%s), want 2", code, errOut)
	}
	// Agent-Facing API `m` with --if-match CAS conflict -> exit 4 + structured MutationOutcome JSON
	code, out, _ = runCLI(t, dir, env, "", "--if-match", "999", "m", `create(type=task, title="Stale")`, "--format", "json")
	if code != 4 || !strings.Contains(out, `"revision_conflict"`) {
		t.Fatalf("m stale CAS: code=%d out=%s", code, out)
	}
	// Valid `q` HTML-unescaped JSON
	code, out, _ = runCLI(t, dir, env, "", "q", `get(EPIC-001) { id title }`, "--format", "json")
	if code != 0 || !strings.Contains(out, "Main <Epic> & Scope") {
		t.Fatalf("q json HTML unescaped: code=%d out=%s", code, out)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(out), &obj); err != nil {
		t.Fatalf("q json invalid: %v (%s)", err, out)
	}
}

func TestDiagnoseUnhealthyExits1AfterPrintingReport(t *testing.T) {
	dir := t.TempDir()
	code, _, errOut := runCLI(t, dir, nil, "", "init", "--project", "diag")
	if code != 0 {
		t.Fatalf("init: %s", errOut)
	}
	code, _, _ = runCLI(t, dir, nil, "", "add", "task", "WithBlob")
	if code != 0 {
		t.Fatal("add failed")
	}
	code, _, _ = runCLI(t, dir, nil, "", "resource", "add", "TASK-001", "--name", "doc.txt", "--content", "hello")
	if code != 0 {
		t.Fatal("resource add failed")
	}
	// Corrupt blob on disk so diagnose reports unhealthy!
	blobsDir := filepath.Join(dir, ".agentic-board", "blobs")
	entries, err := os.ReadDir(blobsDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected blob in %s", blobsDir)
	}
	if err := os.WriteFile(filepath.Join(blobsDir, entries[0].Name()), []byte("corrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, dir, nil, "", "--json", "diagnose")
	if code != 1 || !strings.Contains(out, `"healthy":false`) || !strings.Contains(errOut, `"unhealthy_board"`) {
		t.Fatalf("unhealthy diagnose: code=%d out=%s err=%s", code, out, errOut)
	}
}

type showChurnProvider struct {
	model.DataProvider
}

func (p *showChurnProvider) Get(context.Context, string) (model.Element, model.Revision, error) {
	return model.Element{ID: "EPIC-001", Type: model.TypeEpic, Title: "E", Status: model.StatusOpen, Priority: model.PriorityMedium}, 1, nil
}

func (p *showChurnProvider) List(context.Context, model.ListFilter) ([]model.Element, model.Revision, error) {
	return []model.Element{{ID: "TASK-001", Type: model.TypeTask, Title: "T", ParentID: "EPIC-001", Status: model.StatusOpen, Priority: model.PriorityMedium}}, 2, nil
}

func (p *showChurnProvider) Close() error { return nil }

func TestInvalidProjectPreDiscoveryAndShowRevisionChurn(t *testing.T) {
	// 1. Invalid explicit --project or AGENTIC_BOARD_PROJECT MUST fail exit 2 with ZERO Discover/Open calls.
	for _, tc := range []struct {
		args []string
		env  map[string]string
	}{
		{[]string{"--project", "../bad", "info"}, nil},
		{[]string{"info"}, map[string]string{"AGENTIC_BOARD_PROJECT": "BAD!"}},
	} {
		var discoverCalls, openCalls int
		var out, errOut bytes.Buffer
		code := cli.Run(context.Background(), tc.args, cli.Options{
			CWD: t.TempDir(),
			Env: func(k string) string { return tc.env[k] },
			Out: &out, Err: &errOut,
			Discover: func(string) (cli.Discovery, error) {
				discoverCalls++
				return cli.Discovery{}, nil
			},
			OpenLocal: func(string) (model.DataProvider, error) {
				openCalls++
				return nil, nil
			},
		})
		if code != 2 || discoverCalls != 0 || openCalls != 0 {
			t.Fatalf("invalid project %v/%v: code=%d discover=%d open=%d", tc.args, tc.env, code, discoverCalls, openCalls)
		}
	}

	// 2. show on container under continuous revision churn MUST fail with exit 1 instead of printing mixed-revision children.
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), []string{"--store", "/tmp/x", "show", "EPIC-001"}, cli.Options{
		CWD:       t.TempDir(),
		Env:       func(string) string { return "" },
		Out:       &out,
		Err:       &errOut,
		OpenLocal: func(string) (model.DataProvider, error) { return &showChurnProvider{}, nil },
	})
	if code != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), "unavailable") {
		t.Fatalf("show under churn: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}

func FuzzCLIParse(f *testing.F) {
	f.Add("--if-match", "rev-1", "list", "--type", "task")
	f.Add("---bad", "", "update", "TASK-001", "--title=")
	f.Add("--", "-not-a-flag", "show", "TASK-001", "")
	f.Fuzz(func(t *testing.T, a, b, c, d, e string) {
		var out, errOut bytes.Buffer
		code := cli.Run(context.Background(), []string{a, b, c, d, e}, cli.Options{
			CWD: t.TempDir(),
			Env: func(string) string { return "" },
			Out: &out, Err: &errOut,
			Discover: func(string) (cli.Discovery, error) {
				return cli.Discovery{}, model.NewError(model.CodeInvalidRequest, "no board")
			},
		})
		if code < 0 || code > 4 {
			t.Fatalf("invalid CLI exit code %d for args %q", code, []string{a, b, c, d, e})
		}
		if code != 0 && errOut.Len() == 0 && out.Len() == 0 {
			t.Fatalf("non-zero exit %d produced empty diagnostics for args %q", code, []string{a, b, c, d, e})
		}
	})
}

// --- Targeted Mutation Gate Tests (CONF-004 V1/V2) ---

func seedCLIBoard(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	code, _, errOut := runCLI(t, dir, nil, "", "init", "--project", "mut")
	if code != 0 {
		t.Fatalf("seed init: %s", errOut)
	}
	code, _, errOut = runCLI(t, dir, nil, "", "add", "task", "Seed Task")
	if code != 0 {
		t.Fatalf("seed add: %s", errOut)
	}
	return dir
}

func TestMutKill_CLI_TripleDashRefusal(t *testing.T) {
	dir := seedCLIBoard(t)
	code, _, _ := runCLI(t, dir, nil, "", "list", "---type", "task")
	if code != 2 {
		t.Fatalf("MUTATION_KILL:cli-triple-dash expected exit 2, got %d", code)
	}
}

func TestMutKill_CLI_EmptyStoreFlagRefusal(t *testing.T) {
	dir := seedCLIBoard(t)
	code, _, _ := runCLI(t, dir, map[string]string{"AGENTIC_BOARD_STORE": filepath.Join(dir, ".agentic-board")}, "", "--store=", "info")
	if code != 2 {
		t.Fatalf("MUTATION_KILL:cli-empty-store expected exit 2 on --store=, got %d", code)
	}
}

func TestMutKill_CLI_IfMatchStrict(t *testing.T) {
	dir := seedCLIBoard(t)
	code, _, _ := runCLI(t, dir, nil, "", "--if-match", `"1"`, "info")
	if code != 2 {
		t.Fatalf("MUTATION_KILL:cli-ifmatch-strict accepted quoted bare integer, exit=%d", code)
	}
}

func TestMutKill_CLI_UpdateBareRefusal(t *testing.T) {
	dir := seedCLIBoard(t)
	code, _, _ := runCLI(t, dir, nil, "", "update", "TASK-001")
	if code != 2 {
		t.Fatalf("MUTATION_KILL:cli-update-bare accepted 0-flag update, exit=%d", code)
	}
}

func TestMutKill_CLI_PlanPhaseCriticalExclusive(t *testing.T) {
	dir := seedCLIBoard(t)
	code, _, _ := runCLI(t, dir, nil, "", "plan", "--phase", "1", "--critical-path")
	if code != 2 {
		t.Fatalf("MUTATION_KILL:cli-plan-exclusive accepted --phase + --critical-path, exit=%d", code)
	}
}
