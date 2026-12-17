package cli_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
		{"--version", "info"},
		{"info", "--version"},
		{"version", "--version"},
		{"-version", "info"},
		{"--version", "extra"},
		{"--version", "--", "extra"},
		{"--version", ""},
		{"--version", "--remote"},
		{"---version"},
		{"--version=nope"},
		{"info", "--revision", "--json"},
		{"--json", "info", "--revision"},
		{"info", "--revision=true", "--json"},
		{"info", "--revision=nope"},
		{"info", "--revision", "extra"},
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

	// DIR-172 CLI regressions: compact m receipts, consistent authorship (never leaking OS $USER),
	// and m create(..., checks=[...]) parity!
	leakEnv := map[string]string{"USER": "os-user-leak"}
	code, mCreateOut, errOut := runCLI(t, dir, leakEnv, "", "m", `create(type=task, title="DIR172 Task", desc="HIDDEN_DESC_BLOB", checks=["step 1", "step 2"])`)
	if code != 0 || strings.Contains(mCreateOut, "HIDDEN_DESC_BLOB") || !strings.Contains(mCreateOut, `"op":"create"`) {
		t.Fatalf("compact m create with checks failed or leaked desc: code=%d out=%s err=%s", code, mCreateOut, errOut)
	}
	// m 'claim(TASK-002, by="lead", note="claimed"); note(TASK-002, text="x")' --author lead
	code, mBatchOut, errOut := runCLI(t, dir, leakEnv, "", "m", `claim(TASK-002, by="lead", note="claimed"); note(TASK-002, text="x")`, "--author", "lead")
	if code != 0 || strings.Contains(mBatchOut, "HIDDEN_DESC_BLOB") || strings.Contains(mBatchOut, "os-user-leak") {
		t.Fatalf("compact m claim+note batch failed: code=%d out=%s err=%s", code, mBatchOut, errOut)
	}
	code, showOut, errOut := runCLI(t, dir, leakEnv, "", "--json", "show", "TASK-002")
	if code != 0 {
		t.Fatalf("show TASK-002: code=%d err=%s", code, errOut)
	}
	var shown model.Element
	if err := json.Unmarshal([]byte(showOut), &shown); err != nil || len(shown.Checklist) != 2 ||
		len(shown.Notes) != 2 || shown.Notes[0].Author != "lead" || shown.Notes[1].Author != "lead" {
		t.Fatalf("DIR-172 TASK-002 checklist/authorship mismatch: %+v raw=%s err=%v", shown, showOut, err)
	}
	// AGENTIC_BOARD_AUTHOR env propagates across batch without --author flag (still beating OS $USER!).
	authorEnv := map[string]string{"USER": "os-user-leak", "AGENTIC_BOARD_AUTHOR": "lead"}
	code, _, errOut = runCLI(t, dir, authorEnv, "", "m", `release(TASK-002, status=open, note="env author")`)
	if code != 0 {
		t.Fatalf("m release with AGENTIC_BOARD_AUTHOR failed: code=%d err=%s", code, errOut)
	}
	code, showOut, _ = runCLI(t, dir, authorEnv, "", "--json", "show", "TASK-002")
	shown = model.Element{}
	if err := json.Unmarshal([]byte(showOut), &shown); err != nil || len(shown.Notes) != 3 || shown.Notes[2].Author != "lead" {
		t.Fatalf("AGENTIC_BOARD_AUTHOR release attribution mismatch: %+v raw=%s", shown.Notes, showOut)
	}
	// Explicit empty --author="" on m MUST exit 2.
	if code, _, _ := runCLI(t, dir, leakEnv, "", "m", `note(TASK-002, text="x")`, "--author="); code != 2 {
		t.Fatalf("m --author= exit = %d, want 2", code)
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

	// 3. Exact 32 MiB snapshot CLI import/export round-trip (file AND stdout '-') with multi-blob independent base64 padding,
	//    plus 32 MiB + 1 refusal — single import + file/stdout export keeps race runtime well under 15s!
	dir := t.TempDir()
	if code, _, errStr := runCLI(t, dir, nil, "", "init", "--project", "capcli"); code != 0 {
		t.Fatalf("init capcli: %s", errStr)
	}
	blob1 := bytes.Repeat([]byte("a"), (7<<20)+1) // mod 3 == 2 -> base64 "=" padding
	blob2 := bytes.Repeat([]byte("b"), (8<<20)+2) // mod 3 == 1 -> base64 "==" padding
	sum1 := sha256.Sum256(blob1)
	sum2 := sha256.Sum256(blob2)
	makeSnapJSON := func(target int) []byte {
		s := model.Snapshot{
			Project: "capcli", SchemaVersion: model.SchemaVersion, Revision: 1,
			Counters: map[string]uint64{"task": 1},
			Elements: []model.Element{{
				ID: "TASK-001", Type: "task", Title: "exact", Description: "x", Status: "open", Priority: "medium",
				Resources: []model.Resource{
					{Name: "b1.bin", Kind: "file", SHA256: hex.EncodeToString(sum1[:]), Size: int64(len(blob1))},
					{Name: "b2.bin", Kind: "file", SHA256: hex.EncodeToString(sum2[:]), Size: int64(len(blob2))},
				},
			}},
			Blobs: map[string][]byte{"TASK-001/b1.bin": blob1, "TASK-001/b2.bin": blob2},
		}
		base, _ := json.Marshal(s)
		pad := target - len(base) + 1
		s.Elements[0].Description = strings.Repeat("p", pad)
		raw, _ := json.Marshal(s)
		if len(raw) != target {
			t.Fatalf("constructed snap len=%d, want %d", len(raw), target)
		}
		return raw
	}
	exactBytes := makeSnapJSON(model.MaxSnapshotBytes)
	exactPath := filepath.Join(dir, "exact.json")
	if err := os.WriteFile(exactPath, exactBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if code, _, errStr := runCLI(t, dir, nil, "", "import", exactPath); code != 0 {
		t.Fatalf("exact 32 MiB CLI import failed: code=%d err=%s", code, errStr)
	}
	reExpPath := filepath.Join(dir, "reexp.json")
	if code, _, errStr := runCLI(t, dir, nil, "", "export", reExpPath); code != 0 {
		t.Fatalf("exact 32 MiB CLI export file failed: code=%d err=%s", code, errStr)
	}
	reExpBytes, err := os.ReadFile(reExpPath)
	if err != nil || len(reExpBytes) != model.MaxSnapshotBytes || reExpBytes[len(reExpBytes)-1] == '\n' {
		t.Fatalf("exact 32 MiB CLI exported file len=%d err=%v, want %d", len(reExpBytes), err, model.MaxSnapshotBytes)
	}
	codeOut, stdoutExp, errStr := runCLI(t, dir, nil, "", "export", "-")
	if codeOut != 0 || len(stdoutExp) != model.MaxSnapshotBytes || stdoutExp[len(stdoutExp)-1] == '\n' {
		t.Fatalf("exact 32 MiB CLI export - len=%d code=%d err=%s, want %d", len(stdoutExp), codeOut, errStr, model.MaxSnapshotBytes)
	}
	overBytes := append(bytes.Clone(exactBytes), ' ')
	overPath := filepath.Join(dir, "over.json")
	if err := os.WriteFile(overPath, overBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runCLI(t, dir, nil, "", "import", overPath); code != 1 {
		t.Fatalf("32 MiB + 1 CLI import exit = %d, want 1", code)
	}
}

func FuzzCLIParse(f *testing.F) {
	f.Add("--if-match", "rev-1", "list", "--type", "task")
	f.Add("--if-match=bad", "info", "", "", "")
	f.Add("---bad", "update", "TASK-001", "--title=", "")
	f.Add("--", "-not-a-flag", "show", "TASK-001", "")
	f.Add("--version", "--json", "", "", "")
	f.Add("info", "--revision", "--json", "", "")
	f.Fuzz(func(t *testing.T, a, b, c, d, e string) {
		args := []string{a, b, c, d, e}
		runOnce := func() (int, int, int, int, int, int) {
			var out, errOut bytes.Buffer
			var disc, initL, openL, openR int
			code := cli.Run(context.Background(), args, cli.Options{
				CWD: t.TempDir(),
				Env: func(string) string { return "" },
				Out: &out, Err: &errOut,
				Discover: func(string) (cli.Discovery, error) {
					disc++
					return cli.Discovery{}, model.NewError(model.CodeInvalidRequest, "no board")
				},
				InitLocal: func(string, string) (model.DataProvider, error) {
					initL++
					return nil, model.NewError(model.CodeUnavailable, "stub")
				},
				OpenLocal: func(string) (model.DataProvider, error) {
					openL++
					return nil, model.NewError(model.CodeUnavailable, "stub")
				},
				OpenRemote: func(string, string, string) (cli.RemoteProvider, error) {
					openR++
					return nil, model.NewError(model.CodeUnavailable, "stub")
				},
			})
			return code, disc, initL, openL, openR, out.Len() + errOut.Len()
		}
		code, disc, initL, openL, openR, diagLen := runOnce()
		code2, disc2, initL2, openL2, openR2, _ := runOnce()
		if code != code2 || disc != disc2 || initL != initL2 || openL != openL2 || openR != openR2 {
			t.Fatalf("non-deterministic CLI run (%d,%d,%d,%d,%d) vs (%d,%d,%d,%d,%d) for %q", code, disc, initL, openL, openR, code2, disc2, initL2, openL2, openR2, args)
		}
		if code < 0 || code > 4 {
			t.Fatalf("invalid CLI exit code %d for args %q", code, args)
		}
		if code != 0 && diagLen == 0 {
			t.Fatalf("non-zero exit %d produced empty diagnostics for args %q", code, args)
		}
		// Independent value-aware global flag prefix check: leading malformed global flags
		// (before any subcommand and absent -h/--help) MUST fail exit 2 with 0 discovery/init/open calls!
		hasHelp := false
		for _, tok := range args {
			if tok == "-h" || tok == "--help" {
				hasHelp = true
				break
			}
			if tok == "--" {
				break
			}
		}
		if !hasHelp {
			valueFlags := map[string]bool{"--store": true, "--project": true, "--token": true, "--author": true, "--if-match": true}
			var badStore, badProject, badIfMatch bool
			var hasCmd bool
			cmdIdx := len(args)
			for i := 0; i < len(args); i++ {
				tok := args[i]
				if tok == "--" {
					break
				}
				if !strings.HasPrefix(tok, "-") || tok == "-" {
					if tok != "" {
						hasCmd = true
						cmdIdx = i
					}
					break // reached subcommand
				}
				if strings.HasPrefix(tok, "---") {
					// ---flag fails immediately in parse() even without a subcommand!
					if code != 2 || disc != 0 || initL != 0 || openL != 0 || openR != 0 {
						t.Fatalf("leading malformed flag %q in %q: code=%d disc=%d initL=%d openL=%d openR=%d", tok, args, code, disc, initL, openL, openR)
					}
					break
				}
				if name, val, hasEq := strings.Cut(tok, "="); hasEq {
					switch name {
					case "--store":
						badStore = strings.TrimSpace(val) == ""
					case "--project":
						badProject = strings.TrimSpace(val) == "" || !model.ValidProjectID(val)
					case "--if-match":
						_, ok := parseStrictRevCheck(val)
						badIfMatch = !ok
					}
					continue
				}
				if valueFlags[tok] {
					if i+1 >= len(args) {
						if code != 2 || disc != 0 || initL != 0 || openL != 0 || openR != 0 {
							t.Fatalf("missing value for %q in %q: code=%d", tok, args, code)
						}
						break
					}
					val := args[i+1]
					i++
					switch tok {
					case "--store":
						badStore = strings.TrimSpace(val) == ""
					case "--project":
						badProject = strings.TrimSpace(val) == "" || !model.ValidProjectID(val)
					case "--if-match":
						_, ok := parseStrictRevCheck(val)
						badIfMatch = !ok
					}
				}
			}
			laterOverride := false
			for _, rem := range args[min(cmdIdx+1, len(args)):] {
				if strings.HasPrefix(rem, "--store") || strings.HasPrefix(rem, "--project") || strings.HasPrefix(rem, "--if-match") {
					laterOverride = true
					break
				}
			}
			if hasCmd && !laterOverride && (badStore || badProject || badIfMatch) && (code != 2 || disc != 0 || initL != 0 || openL != 0 || openR != 0) {
				t.Fatalf("leading malformed global flag with subcommand in %q: code=%d disc=%d initL=%d openL=%d openR=%d", args, code, disc, initL, openL, openR)
			}
		}
	})
}

func parseStrictRevCheck(raw string) (uint64, bool) {
	s := raw
	if strings.HasPrefix(s, `"`) || strings.HasSuffix(s, `"`) {
		if !strings.HasPrefix(s, `"rev-`) || !strings.HasSuffix(s, `"`) {
			return 0, false
		}
		s = s[1 : len(s)-1]
	}
	s = strings.TrimPrefix(s, "rev-")
	if len(s) == 0 {
		return 0, false
	}
	var n uint64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		d := uint64(s[i] - '0')
		if n > (^uint64(0)-d)/10 {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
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

func TestMutKill_CLI_DoubleDashLiteral(t *testing.T) {
	dir := seedCLIBoard(t)
	code, _, errOut := runCLI(t, dir, nil, "", "add", "task", "--", "--literal-title")
	if code == 2 && strings.Contains(errOut, "unknown flag") {
		t.Fatalf("MUTATION_KILL:cli-double-dash-literal treated post--- argument as flag: %s", errOut)
	}
	if code != 0 {
		t.Fatalf("unexpected non-flag failure in add -- --literal-title: code=%d err=%s", code, errOut)
	}
}

func TestMutKill_CLI_EmptyStoreFlagRefusal(t *testing.T) {
	dir := seedCLIBoard(t)
	code, _, _ := runCLI(t, dir, map[string]string{"AGENTIC_BOARD_STORE": filepath.Join(dir, ".agentic-board")}, "", "--store=", "info")
	if code != 2 {
		t.Fatalf("MUTATION_KILL:cli-empty-store expected exit 2 on --store=, got %d", code)
	}
}

func TestMutKill_CLI_EmptyDirRefusal(t *testing.T) {
	dir := t.TempDir()
	code, _, _ := runCLI(t, dir, nil, "", "init", "--dir=")
	if code != 2 {
		t.Fatalf("MUTATION_KILL:cli-empty-dir-refusal expected exit 2 on init --dir=, got %d", code)
	}
}

func TestMutKill_CLI_EmptyNoteRefusal(t *testing.T) {
	dir := seedCLIBoard(t)
	var openCalls int
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), []string{"--store", filepath.Join(dir, ".agentic-board"), "note", "TASK-001", "   "}, cli.Options{
		CWD: dir, Env: func(string) string { return "" }, Out: &out, Err: &errOut,
		OpenLocal: func(string) (model.DataProvider, error) {
			openCalls++
			return nil, model.NewError(model.CodeUnavailable, "should not open")
		},
	})
	if code != 2 || openCalls != 0 {
		t.Fatalf("MUTATION_KILL:cli-empty-note-refusal expected pre-open exit 2 with 0 open calls, got code=%d openCalls=%d", code, openCalls)
	}
}

func TestMutKill_CLI_ClaimEmptyNote(t *testing.T) {
	dir := seedCLIBoard(t)
	var openCalls int
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), []string{"--store", filepath.Join(dir, ".agentic-board"), "claim", "TASK-001", "--by", "w1", "--note", "   "}, cli.Options{
		CWD: dir, Env: func(string) string { return "" }, Out: &out, Err: &errOut,
		OpenLocal: func(string) (model.DataProvider, error) {
			openCalls++
			return nil, model.NewError(model.CodeUnavailable, "should not open")
		},
	})
	if code != 2 || openCalls != 0 {
		t.Fatalf("MUTATION_KILL:cli-claim-empty-note expected pre-open exit 2 with 0 open calls, got code=%d openCalls=%d", code, openCalls)
	}
}

func TestMutKill_CLI_ReleaseEmptyNote(t *testing.T) {
	dir := seedCLIBoard(t)
	var openCalls int
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), []string{"--store", filepath.Join(dir, ".agentic-board"), "release", "TASK-001", "--note", "   "}, cli.Options{
		CWD: dir, Env: func(string) string { return "" }, Out: &out, Err: &errOut,
		OpenLocal: func(string) (model.DataProvider, error) {
			openCalls++
			return nil, model.NewError(model.CodeUnavailable, "should not open")
		},
	})
	if code != 2 || openCalls != 0 {
		t.Fatalf("MUTATION_KILL:cli-release-empty-note expected pre-open exit 2 with 0 open calls, got code=%d openCalls=%d", code, openCalls)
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

func TestVersionFlagAliasAndInfoRevision(t *testing.T) {
	dir := t.TempDir()

	// 1. --version and -version match `agentic-board version` (text and --json) with 0 provider calls.
	baseCode, baseText, baseErr := runCLI(t, dir, nil, "", "version")
	if baseCode != 0 || baseErr != "" || !strings.Contains(baseText, "test-commit") {
		t.Fatalf("baseline version: code=%d out=%q err=%q", baseCode, baseText, baseErr)
	}
	baseJSONCode, baseJSON, baseJSONErr := runCLI(t, dir, nil, "", "version", "--json")
	if baseJSONCode != 0 || baseJSONErr != "" || !strings.Contains(baseJSON, `"test-commit"`) {
		t.Fatalf("baseline version --json: code=%d out=%q err=%q", baseJSONCode, baseJSON, baseJSONErr)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--version"}, baseText},
		{[]string{"-version"}, baseText},
		{[]string{"--version=true"}, baseText},
		{[]string{"-version=true"}, baseText},
		{[]string{"--version", "--json"}, baseJSON},
		{[]string{"--json", "--version"}, baseJSON},
		{[]string{"-version", "--json"}, baseJSON},
		{[]string{"--json", "-version"}, baseJSON},
	} {
		var calls int
		var out, errOut bytes.Buffer
		code := cli.Run(context.Background(), tc.args, cli.Options{
			Commit: "test-commit",
			CWD:    dir,
			Env:    func(string) string { return "" },
			Out:    &out, Err: &errOut,
			Discover: func(string) (cli.Discovery, error) {
				calls++
				return cli.Discovery{}, nil
			},
			OpenLocal: func(string) (model.DataProvider, error) {
				calls++
				return nil, nil
			},
			OpenRemote: func(string, string, string) (cli.RemoteProvider, error) {
				calls++
				return nil, nil
			},
		})
		if code != 0 || calls != 0 || errOut.Len() != 0 || out.String() != tc.want {
			t.Fatalf("args %v: code=%d calls=%d out=%q want=%q err=%q", tc.args, code, calls, out.String(), tc.want, errOut.String())
		}
	}

	// --version=false alone and --version --help print help cleanly with exit 0.
	for _, argv := range [][]string{{"--version=false"}, {"--version", "--help"}, {"--help", "--version"}} {
		code, out, errOut := runCLI(t, dir, nil, "", argv...)
		if code != 0 || errOut != "" || !strings.Contains(out, "Usage: agentic-board") {
			t.Fatalf("help/false-version %v: code=%d out=%q err=%q", argv, code, out, errOut)
		}
	}

	// Conflicting --version + subcommand with --json returns structured invalid_request JSON on stderr.
	code, out, errOut := runCLI(t, dir, nil, "", "--version", "info", "--json")
	if code != 2 || out != "" || !strings.Contains(errOut, `"invalid_request"`) {
		t.Fatalf("--version info --json: code=%d out=%q err=%q", code, out, errOut)
	}

	// 2. info --revision prints bare decimal revision + newline for --if-match CAS scripting.
	code, _, errOut = runCLI(t, dir, nil, "", "init", "--project", "revcli")
	if code != 0 {
		t.Fatalf("init revcli: code=%d err=%s", code, errOut)
	}
	code, rev0, errOut := runCLI(t, dir, nil, "", "info", "--revision")
	if code != 0 || errOut != "" || rev0 != "0\n" {
		t.Fatalf("fresh info --revision: code=%d out=%q err=%q, want \"0\\n\"", code, rev0, errOut)
	}
	code, _, errOut = runCLI(t, dir, nil, "", "--if-match", strings.TrimSpace(rev0), "add", "task", "CAS scripted")
	if code != 0 {
		t.Fatalf("add with --if-match from info --revision failed: code=%d err=%s", code, errOut)
	}
	code, rev1, errOut := runCLI(t, dir, nil, "", "info", "--revision")
	if code != 0 || errOut != "" || rev1 != "1\n" {
		t.Fatalf("post-write info --revision: code=%d out=%q err=%q, want \"1\\n\"", code, rev1, errOut)
	}
	// Stale revision from earlier info --revision MUST fail exit 4 (revision_conflict).
	code, _, errOut = runCLI(t, dir, nil, "", "--if-match", strings.TrimSpace(rev0), "add", "task", "Stale CAS")
	if code != 4 || !strings.Contains(errOut, "revision_conflict") {
		t.Fatalf("stale CAS write: code=%d err=%q, want exit 4", code, errOut)
	}
	// Explicit --revision=false --json succeeds and emits standard BoardInfo JSON.
	code, infoJSON, errOut := runCLI(t, dir, nil, "", "info", "--revision=false", "--json")
	if code != 0 || errOut != "" || !strings.Contains(infoJSON, `"revision":1`) {
		t.Fatalf("info --revision=false --json: code=%d out=%q err=%q", code, infoJSON, errOut)
	}
	// Conflicting info --revision --json emits structured invalid_request JSON on stderr and exits 2.
	code, out, errOut = runCLI(t, dir, nil, "", "info", "--revision", "--json")
	if code != 2 || out != "" || !strings.Contains(errOut, `"invalid_request"`) {
		t.Fatalf("info --revision --json: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestMutKill_CLI_PlanPhaseCriticalExclusive(t *testing.T) {
	dir := seedCLIBoard(t)
	code, _, _ := runCLI(t, dir, nil, "", "plan", "--phase", "1", "--critical-path")
	if code != 2 {
		t.Fatalf("MUTATION_KILL:cli-plan-exclusive accepted --phase + --critical-path, exit=%d", code)
	}
}

func TestMutKill_CLI_VersionFlagConflict(t *testing.T) {
	dir := seedCLIBoard(t)
	var calls int
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), []string{"--version", "info"}, cli.Options{
		Commit: "test-commit",
		CWD:    dir,
		Env:    func(string) string { return "" },
		Out:    &out, Err: &errOut,
		Discover: func(string) (cli.Discovery, error) {
			calls++
			return cli.Discovery{}, nil
		},
		OpenLocal: func(string) (model.DataProvider, error) {
			calls++
			return localfs.Open(filepath.Join(dir, ".agentic-board"))
		},
	})
	if code != 2 || calls != 0 {
		t.Fatalf("MUTATION_KILL:cli-version-flag-conflict expected exit 2 with 0 calls, got code=%d calls=%d out=%q", code, calls, out.String())
	}
}

func TestMutKill_CLI_InfoRevisionJSONConflict(t *testing.T) {
	dir := seedCLIBoard(t)
	var openCalls int
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), []string{"--store", filepath.Join(dir, ".agentic-board"), "info", "--revision", "--json"}, cli.Options{
		CWD: dir,
		Env: func(string) string { return "" },
		Out: &out, Err: &errOut,
		OpenLocal: func(p string) (model.DataProvider, error) {
			openCalls++
			return localfs.Open(p)
		},
	})
	if code != 2 || openCalls != 0 {
		t.Fatalf("MUTATION_KILL:cli-info-revision-json-conflict expected exit 2 with 0 open calls, got code=%d openCalls=%d out=%q", code, openCalls, out.String())
	}
}
