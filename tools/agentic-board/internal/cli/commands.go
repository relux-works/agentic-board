package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/relux-works/agentic-board/internal/agentapi"
	"github.com/relux-works/agentic-board/internal/model"
	"github.com/relux-works/skill-agent-facing-api/agentquery"
)

func (s *commandRun) validate() error {
	spec := commands[s.command]
	if s.command == "resource" || len(s.args) < spec.min || len(s.args) > spec.max {
		return invalid("usage: agentic-board %s", spec.usage)
	}
	f := s.flags
	switch s.command {
	case "init":
		if p := f.valuePtr("dir"); p != nil && strings.TrimSpace(*p) == "" {
			return invalid("--dir must not be empty")
		}
	case "info":
		if f.enabled("revision") && s.output.json {
			return invalid("--revision and --json are mutually exclusive")
		}
	case "add":
		if !model.ValidType(s.args[0]) {
			return invalid("invalid type %q", s.args[0])
		}
		if strings.TrimSpace(s.args[1]) == "" {
			return invalid("title cannot be empty")
		}
		if err := checkChoice(f.valuePtr("priority"), "priority", model.ValidPriority); err != nil {
			return err
		}
		if p := f.valuePtr("parent"); p != nil && strings.TrimSpace(*p) == "" {
			return invalid("--parent must not be empty")
		}
		if _, err := f.csvStrict("blocked-by"); err != nil {
			return err
		}
	case "list":
		if err := checkChoice(f.valuePtr("type"), "type", model.ValidType); err != nil {
			return err
		}
		if err := checkChoice(f.valuePtr("status"), "status", model.ValidStatus); err != nil {
			return err
		}
		if f.enabled("blocked") && f.enabled("unblocked") {
			return invalid("--blocked and --unblocked are mutually exclusive")
		}
	case "update":
		if err := checkChoice(f.valuePtr("status"), "status", model.ValidStatus); err != nil {
			return err
		}
		if err := checkChoice(f.valuePtr("priority"), "priority", model.ValidPriority); err != nil {
			return err
		}
		if t := f.valuePtr("title"); t != nil && strings.TrimSpace(*t) == "" {
			return invalid("--title cannot be empty")
		}
		hasUpdate := false
		for _, name := range []string{"title", "desc", "ac", "status", "priority", "parent", "repo", "assignee", "branch", "commit", "add-label", "rm-label"} {
			if f.valuePtr(name) != nil {
				hasUpdate = true
				break
			}
		}
		if !hasUpdate {
			return invalid("no fields specified to update")
		}
	case "status":
		if !model.ValidStatus(s.args[1]) {
			return invalid("invalid status %q", s.args[1])
		}
		if note := f.valuePtr("note"); note != nil && strings.TrimSpace(*note) == "" {
			return invalid("note text cannot be empty")
		}
	case "claim":
		if strings.TrimSpace(f.value("by")) == "" {
			return invalid("--by is required for claim")
		}
		if note := f.valuePtr("note"); note != nil && strings.TrimSpace(*note) == "" {
			return invalid("note text cannot be empty")
		}
	case "release":
		if status := f.valuePtr("status"); status != nil && *status != model.StatusOpen && *status != model.StatusBlocked {
			return invalid("release status must be open or blocked")
		}
		if note := f.valuePtr("note"); note != nil && strings.TrimSpace(*note) == "" {
			return invalid("note text cannot be empty")
		}
	case "link", "unlink":
		if strings.TrimSpace(f.value("blocked-by")) == "" {
			return invalid("--blocked-by is required for %s", s.command)
		}
	case "note":
		if strings.TrimSpace(s.args[1]) == "" {
			return invalid("note text cannot be empty")
		}
	case "check":
		switch s.args[1] {
		case "add":
			if strings.TrimSpace(s.args[2]) == "" {
				return invalid("checklist text cannot be empty")
			}
		case "done", "undo", "rm":
			index, err := strconv.Atoi(s.args[2])
			if err != nil || index < 1 {
				return invalid("checklist index must be a positive integer")
			}
		default:
			return invalid("invalid checklist action %q", s.args[1])
		}
	case "resource add":
		content := f.valuePtr("content")
		stdin := f.enabled("stdin")
		hasFile := len(s.args) == 2
		if (content != nil && stdin) || (hasFile && (content != nil || stdin)) {
			return invalid("choose one resource source: file-path, --content, or --stdin")
		}
		if !hasFile && content == nil && !stdin {
			return invalid("provide a file-path, --content, or --stdin")
		}
		name := f.value("name")
		if hasFile && f.valuePtr("name") == nil {
			name = filepath.Base(s.args[1])
		}
		if err := model.ValidateResourceName(name); err != nil {
			return err
		}
		if err := model.ValidateResourceDescription(f.value("desc")); err != nil {
			return err
		}
	case "resource link":
		uri := strings.TrimSpace(s.args[1])
		if err := model.ValidateLinkURI(uri); err != nil {
			return err
		}
		name := f.value("name")
		if f.valuePtr("name") == nil {
			name = linkName(uri)
		}
		if err := model.ValidateResourceName(name); err != nil {
			return err
		}
		if err := model.ValidateResourceDescription(f.value("desc")); err != nil {
			return err
		}
	case "resource get":
		if err := model.ValidateResourceName(s.args[1]); err != nil {
			return err
		}
		if dest := f.valuePtr("o"); dest != nil && *dest == "" {
			return invalid("-o requires a file path")
		}
	case "resource rm":
		if err := model.ValidateResourceName(s.args[1]); err != nil {
			return err
		}
	case "frontier":
		if err := checkChoice(f.valuePtr("type"), "type", model.ValidType); err != nil {
			return err
		}
	case "plan":
		if raw := f.valuePtr("phase"); raw != nil {
			phase, err := strconv.Atoi(*raw)
			if err != nil || phase < 1 {
				return invalid("--phase must be a positive integer")
			}
			if f.enabled("critical-path") {
				return invalid("--phase and --critical-path are mutually exclusive")
			}
		}
	case "q":
		if _, err := s.agentOutputMode(); err != nil {
			return err
		}
		if _, err := agentapi.New(nil).ValidateQuery(s.args[0]); err != nil {
			return err
		}
	case "m":
		mode, err := s.agentOutputMode()
		if err != nil {
			return err
		}
		if author := f.valuePtr("author"); author != nil && strings.TrimSpace(*author) == "" {
			return invalid("--author must not be empty")
		}
		if _, err := agentapi.New(nil).ValidateMutation(s.args[0], agentapi.MutateOptions{
			Mode:    mode,
			DryRun:  f.enabled("dry-run"),
			Confirm: f.enabled("confirm"),
		}); err != nil {
			return err
		}
	case "grep":
		if _, err := s.agentOutputMode(); err != nil {
			return err
		}
		if fileGlob := f.valuePtr("file"); fileGlob != nil && *fileGlob == "" {
			return invalid("--file must not be empty")
		}
		ctxLines, err := s.grepContextLines()
		if err != nil {
			return err
		}
		if _, err := agentapi.ValidateSearchInput(s.args[0], agentquery.SearchOptions{
			FileGlob:        f.value("file"),
			CaseInsensitive: f.enabled("ignore-case"),
			ContextLines:    ctxLines,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *commandRun) init(ctx context.Context) (err error) {
	store := s.setting("store", "AGENTIC_BOARD_STORE")
	project := s.setting("project", "AGENTIC_BOARD_PROJECT")
	if project == "" {
		cwd, err := filepath.Abs(s.cwd())
		if err != nil {
			return err
		}
		project = projectFromDir(cwd)
	}
	if !model.ValidProjectID(project) {
		return invalid("invalid project ID %q", project)
	}

	dir := s.flags.value("dir")
	if remoteStore(store) {
		if s.flags.valuePtr("dir") != nil {
			return invalid("--dir applies to local init only")
		}
		remote, openErr := s.remote(store, project, true)
		if openErr != nil {
			return openErr
		}
		defer closeProvider(remote, &err)
		if err := remote.CreateProject(ctx, project); err != nil {
			return err
		}
		return s.initialized(project, "remote", store)
	}

	if dir == "" {
		dir = store
	}
	if dir == "" {
		dir = ".agentic-board"
	}
	if s.InitLocal == nil {
		return model.NewError(model.CodeUnavailable, "local initialization is unavailable")
	}
	dir = s.localPath(dir)
	local, err := s.InitLocal(dir, project)
	if err != nil {
		return err
	}
	defer closeProvider(local, &err)
	return s.initialized(project, "local", dir)
}

func projectFromDir(dir string) string {
	base := strings.ToLower(filepath.Base(dir))
	id := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-':
			return r
		default:
			return '-'
		}
	}, base)
	id = strings.Trim(id, "_-")
	if len(id) > 64 {
		id = id[:64]
	}
	if id == "" {
		return "board"
	}
	return id
}

func (s *commandRun) execute(ctx context.Context, p model.DataProvider) error {
	f := s.flags
	switch s.command {
	case "info":
		info, err := p.Info(ctx)
		if err != nil {
			return err
		}
		if f.enabled("revision") {
			_, err = fmt.Fprintf(s.Out, "%d\n", info.Revision)
			return err
		}
		return s.boardInfo(info)
	case "add":
		return s.add(ctx, p)
	case "show":
		return s.show(ctx, p)
	case "list":
		return s.list(ctx, p)
	case "update":
		return s.update(ctx, p)
	case "status":
		return s.status(ctx, p)
	case "claim":
		by := f.value("by")
		el, rev, err := p.Claim(ctx, s.args[0], model.ClaimInput{
			Assignee: by, Branch: f.value("branch"), Note: f.value("note"),
		}, s.expected)
		return s.elementAction(el, rev, err, f.value("branch") != "", false, f.value("note") != "")
	case "release":
		return s.element(p.Release(ctx, s.args[0], model.ReleaseInput{
			Assignee: f.value("by"), Status: f.value("status"), Note: f.value("note"),
		}, s.expected))
	case "link", "unlink":
		blocker := f.value("blocked-by")
		if s.command == "link" {
			return s.element(p.Link(ctx, s.args[0], blocker, s.expected))
		}
		return s.element(p.Unlink(ctx, s.args[0], blocker, s.expected))
	case "note":
		return s.elementNote(p.AddNote(ctx, s.args[0], s.author(), s.args[1], s.expected))
	case "check":
		return s.check(ctx, p)
	case "rm":
		return s.revision(p.Delete(ctx, s.args[0], s.expected))
	case "resource add":
		return s.attachFile(ctx, p)
	case "resource link":
		return s.attachLink(ctx, p)
	case "resource list":
		return s.resources(p.ListResources(ctx, s.args[0]))
	case "resource get":
		return s.getResource(ctx, p)
	case "resource rm":
		return s.revision(p.RemoveResource(ctx, s.args[0], s.args[1], s.expected))
	case "frontier":
		return s.frontier(p.Frontier(ctx, model.FrontierOptions{
			IncludeAssigned: f.enabled("all"), Type: f.value("type"), Repo: f.value("repo"),
		}))
	case "plan":
		return s.plan(ctx, p)
	case "diagnose":
		report, err := p.Diagnose(ctx)
		if err != nil {
			return err
		}
		if err := s.diagnosis(report); err != nil {
			return err
		}
		if !report.Healthy {
			return model.NewError(model.CodeUnhealthyBoard, "board diagnosis failed")
		}
		return nil
	case "export":
		return s.export(ctx, p)
	case "import":
		return s.importSnapshot(ctx, p)
	case "q":
		return s.agentQuery(ctx, p)
	case "m":
		return s.agentMutate(ctx, p)
	case "grep":
		return s.agentGrep(ctx, p)
	default:
		return invalid("unknown command %q", s.command)
	}
}

func (s *commandRun) show(ctx context.Context, p model.DataProvider) error {
	for range 3 {
		el, rev, err := p.Get(ctx, s.args[0])
		if err != nil {
			return err
		}
		if el.Type != model.TypeEpic && el.Type != model.TypeStory {
			return s.showWithChildren(el, rev, nil)
		}
		children, listRev, err := p.List(ctx, model.ListFilter{ParentID: el.ID})
		if err != nil {
			return err
		}
		if listRev == rev {
			return s.showWithChildren(el, rev, children)
		}
	}
	return model.NewError(model.CodeUnavailable, "board revision changed while loading element children; retry")
}

func (s *commandRun) add(ctx context.Context, p model.DataProvider) error {
	kind, title := s.args[0], s.args[1]
	f := s.flags
	blockedBy, err := f.csvStrict("blocked-by")
	if err != nil {
		return err
	}
	return s.element(p.Create(ctx, model.CreateInput{
		Type: kind, Title: title, ParentID: f.value("parent"),
		Description: f.value("desc"), AcceptanceCriteria: f.value("ac"),
		Priority: f.value("priority"), Repo: f.value("repo"),
		Labels: model.NormalizeLabels(f.csv("label")), BlockedBy: blockedBy,
		Checklist: f["check"],
	}, s.expected))
}

func (s *commandRun) list(ctx context.Context, p model.DataProvider) error {
	f := s.flags
	isBlocked, isUnblocked := f.enabled("blocked"), f.enabled("unblocked")
	var blocked *bool
	if isBlocked || isUnblocked {
		blocked = &isBlocked
	}
	return s.elements(p.List(ctx, model.ListFilter{
		Type: f.value("type"), Status: f.value("status"), ParentID: f.value("parent"),
		Repo: f.value("repo"), Assignee: f.value("assignee"), Label: f.value("label"),
		Search: f.value("search"), Blocked: blocked,
	}))
}

func (s *commandRun) update(ctx context.Context, p model.DataProvider) error {
	f := s.flags
	return s.element(p.Update(ctx, s.args[0], model.UpdatePatch{
		Title: f.valuePtr("title"), Description: f.valuePtr("desc"), AcceptanceCriteria: f.valuePtr("ac"),
		Status: f.valuePtr("status"), Priority: f.valuePtr("priority"), ParentID: f.valuePtr("parent"), Repo: f.valuePtr("repo"),
		Assignee: f.valuePtr("assignee"), Branch: f.valuePtr("branch"), CommitSHA: f.valuePtr("commit"),
		AddLabels:    model.NormalizeLabels(f.csv("add-label")),
		RemoveLabels: model.NormalizeLabels(f.csv("rm-label")),
	}, s.expected))
}

func (s *commandRun) status(ctx context.Context, p model.DataProvider) error {
	id, status := s.args[0], s.args[1]
	note := s.flags.valuePtr("note")
	patch := model.UpdatePatch{
		Status: &status, CommitSHA: s.flags.valuePtr("commit"),
	}
	if note != nil {
		patch.Note = note
		patch.NoteAuthor = s.author()
	}
	el, rev, err := p.Update(ctx, id, patch, s.expected)
	return s.elementAction(el, rev, err, false, s.flags.valuePtr("commit") != nil, note != nil)
}

func (s *commandRun) explicitAuthor() string {
	if author := s.flags.valuePtr("author"); author != nil {
		return *author
	}
	return s.Env("AGENTIC_BOARD_AUTHOR")
}

func (s *commandRun) author() string {
	if author := s.explicitAuthor(); author != "" {
		return author
	}
	return s.Env("USER")
}

func (s *commandRun) check(ctx context.Context, p model.DataProvider) error {
	id, op, arg := s.args[0], s.args[1], s.args[2]
	action := model.ChecklistAction{Op: op}
	switch op {
	case "add":
		action.Text = arg
	case "done", "undo", "rm":
		index, _ := strconv.Atoi(arg)
		action.Index = index
	}
	return s.elementChecklist(p.ChecklistOp(ctx, id, action, s.expected))
}

func (s *commandRun) plan(ctx context.Context, p model.DataProvider) error {
	opts := model.PlanOptions{Active: s.flags.enabled("active")}
	if len(s.args) != 0 {
		opts.ScopeID = s.args[0]
	}
	var phase int
	if raw := s.flags.valuePtr("phase"); raw != nil {
		phase, _ = strconv.Atoi(*raw)
	}
	plan, revision, err := p.Plan(ctx, opts)
	if err != nil {
		return err
	}
	// Preserve complete report details when plan is unusable.
	if plan.Usable {
		if phase > 0 {
			phases := make([]model.PlanPhase, 0, 1)
			for _, entry := range plan.Phases {
				if entry.Phase == phase {
					phases = append(phases, entry)
					break
				}
			}
			plan.Phases = phases
		} else if s.flags.enabled("critical-path") {
			plan.Phases = nil
		}
	}
	if err := s.planResult(plan, revision); err != nil {
		return err
	}
	if !plan.Usable {
		return model.NewError(model.CodeUnusablePlan, "dependency plan is unusable")
	}
	return nil
}

func checkChoice(value *string, field string, valid func(string) bool) error {
	if value != nil && !valid(*value) {
		return invalid("invalid %s %q", field, *value)
	}
	return nil
}

func (s *commandRun) export(ctx context.Context, p model.DataProvider) error {
	snapshot, err := p.Export(ctx)
	if err != nil {
		return err
	}
	dest := s.args[0]
	if dest == "-" {
		return writeJSONExact(s.Out, snapshot)
	}
	if err := writeFile(s.localPath(dest), func(file *os.File) error {
		return writeJSONExact(file, snapshot)
	}); err != nil {
		return err
	}
	return s.exported(dest, snapshot.Revision)
}

func (s *commandRun) agentOutputMode() (agentquery.OutputMode, error) {
	if raw := s.flags.valuePtr("format"); raw != nil {
		if strings.TrimSpace(*raw) == "" {
			return 0, invalid("--format must not be empty")
		}
		mode, err := agentapi.ParseOutputMode(*raw)
		if err != nil {
			return 0, err
		}
		if s.output.json && mode == agentquery.LLMReadable {
			return 0, invalid("--json and --format %s are mutually exclusive", *raw)
		}
		return mode, nil
	}
	if s.output.json {
		return agentquery.HumanReadable, nil
	}
	return agentquery.LLMReadable, nil
}

func (s *commandRun) grepContextLines() (int, error) {
	raw := s.flags.valuePtr("context")
	if raw == nil {
		return 0, nil
	}
	n, err := strconv.Atoi(*raw)
	if err != nil || n < 0 {
		return 0, invalid("--context (-C) must be a non-negative integer")
	}
	return n, nil
}

func writeOutputBytes(out *commandRun, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if data[len(data)-1] != '\n' {
		_, err := fmt.Fprintf(out.Out, "%s\n", data)
		return err
	}
	_, err := out.Out.Write(data)
	return err
}

func (s *commandRun) agentQuery(ctx context.Context, p model.DataProvider) error {
	mode, err := s.agentOutputMode()
	if err != nil {
		return err
	}
	out, queryErr := agentapi.New(p).Query(ctx, s.args[0], mode)
	if len(out) > 0 {
		if werr := writeOutputBytes(s, out); werr != nil {
			return werr
		}
	}
	return queryErr
}

func (s *commandRun) agentMutate(ctx context.Context, p model.DataProvider) error {
	mode, err := s.agentOutputMode()
	if err != nil {
		return err
	}
	out, mutErr := agentapi.New(p).Mutate(ctx, s.args[0], agentapi.MutateOptions{
		Mode:           mode,
		DryRun:         s.flags.enabled("dry-run"),
		Confirm:        s.flags.enabled("confirm"),
		ExplicitAuthor: s.explicitAuthor(),
		DefaultAuthor:  s.author(),
		Expected:       s.expected,
	})
	if len(out) > 0 {
		if werr := writeOutputBytes(s, out); werr != nil {
			return werr
		}
	}
	return mutErr
}

func (s *commandRun) agentGrep(ctx context.Context, p model.DataProvider) error {
	mode, err := s.agentOutputMode()
	if err != nil {
		return err
	}
	ctxLines, err := s.grepContextLines()
	if err != nil {
		return err
	}
	out, grepErr := agentapi.New(p).Grep(ctx, s.args[0], agentquery.SearchOptions{
		FileGlob:        s.flags.value("file"),
		CaseInsensitive: s.flags.enabled("ignore-case"),
		ContextLines:    ctxLines,
	}, mode)
	if len(out) > 0 {
		if werr := writeOutputBytes(s, out); werr != nil {
			return werr
		}
	}
	return grepErr
}
