// Package agentapi implements the 3-layer Agent-Facing API (q, m, grep,
// schema(), guide()) backed by agentquery v1.8.0 strictly over model.DataProvider.
package agentapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/relux-works/agentic-board/internal/domain"
	"github.com/relux-works/agentic-board/internal/model"
	"github.com/relux-works/skill-agent-facing-api/agentquery"
)

var (
	allElementFields = []string{
		"id", "type", "title", "status", "priority", "parent_id", "repo",
		"assignee", "branch", "commit_sha", "labels", "blocked_by",
		"description", "acceptance_criteria", "checklist", "notes",
		"resources", "created_at", "updated_at",
	}
	validTypes      = []string{model.TypeEpic, model.TypeStory, model.TypeTask, model.TypeBug}
	validStatuses   = []string{model.StatusOpen, model.StatusInProgress, model.StatusBlocked, model.StatusReview, model.StatusDone, model.StatusCancelled}
	validPriorities = []string{model.PriorityLow, model.PriorityMedium, model.PriorityHigh, model.PriorityCritical}
	releaseStatuses = []string{model.StatusOpen, model.StatusBlocked}
	checklistOps    = []string{"add", "done", "undo", "rm"}
	priorityRank    = map[string]int{
		model.PriorityCritical: 0,
		model.PriorityHigh:     1,
		model.PriorityMedium:   2,
		model.PriorityLow:      3,
	}
)

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nonNilChecklist(s []model.ChecklistItem) []model.ChecklistItem {
	if s == nil {
		return []model.ChecklistItem{}
	}
	return s
}

func nonNilNotes(s []model.Note) []model.Note {
	if s == nil {
		return []model.Note{}
	}
	return s
}

func nonNilResources(s []model.Resource) []model.Resource {
	if s == nil {
		return []model.Resource{}
	}
	return s
}

func formatTS(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Round(0).Format(time.RFC3339Nano)
}

func splitCSV(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func splitStrictCSV(raw, field string) ([]string, error) {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, model.NewError(model.CodeInvalidRequest, field+" contains an empty entry")
		}
		out = append(out, part)
	}
	return out, nil
}

func (e *Engine) buildSchema() *agentquery.Schema[model.Element] {
	s := agentquery.NewSchema[model.Element](agentquery.WithSearchProvider(e))

	// 19 canonical fields in deterministic registration order.
	s.Field("id", func(el model.Element) any { return el.ID })
	s.Field("type", func(el model.Element) any { return el.Type })
	s.Field("title", func(el model.Element) any { return el.Title })
	s.Field("status", func(el model.Element) any { return el.Status })
	s.Field("priority", func(el model.Element) any { return el.Priority })
	s.Field("parent_id", func(el model.Element) any { return el.ParentID })
	s.Field("repo", func(el model.Element) any { return el.Repo })
	s.Field("assignee", func(el model.Element) any { return el.Assignee })
	s.Field("branch", func(el model.Element) any { return el.Branch })
	s.Field("commit_sha", func(el model.Element) any { return el.CommitSHA })
	s.Field("labels", func(el model.Element) any { return nonNilStrings(el.Labels) })
	s.Field("blocked_by", func(el model.Element) any { return nonNilStrings(el.BlockedBy) })
	s.Field("description", func(el model.Element) any { return el.Description })
	s.Field("acceptance_criteria", func(el model.Element) any { return el.AcceptanceCriteria })
	s.Field("checklist", func(el model.Element) any { return nonNilChecklist(el.Checklist) })
	s.Field("notes", func(el model.Element) any { return nonNilNotes(el.Notes) })
	s.Field("resources", func(el model.Element) any { return nonNilResources(el.Resources) })
	s.Field("created_at", func(el model.Element) any { return formatTS(el.CreatedAt) })
	s.Field("updated_at", func(el model.Element) any { return formatTS(el.UpdatedAt) })

	// 4 field presets.
	s.Preset("minimal", "id", "status")
	s.Preset("default", "id", "type", "title", "status", "priority", "assignee")
	s.Preset("overview", "id", "type", "title", "status", "priority", "parent_id", "repo", "assignee", "blocked_by", "labels")
	s.Preset("full", allElementFields...)
	s.DefaultFields("default")

	// 6 FilterableFields (also auto-registers distinct).
	agentquery.FilterableField(s, "type", func(el model.Element) string { return el.Type })
	agentquery.FilterableField(s, "status", func(el model.Element) string { return el.Status })
	agentquery.FilterableField(s, "priority", func(el model.Element) string { return el.Priority })
	agentquery.FilterableField(s, "parent_id", func(el model.Element) string { return el.ParentID })
	agentquery.FilterableField(s, "repo", func(el model.Element) string { return el.Repo })
	agentquery.FilterableField(s, "assignee", func(el model.Element) string { return el.Assignee })

	// Wrap distinct so 0 items returns []string{} (non-nil JSON array) and typed errors are captured.
	s.OperationWithMetadata("distinct", e.wrapRead(e.opDistinct), agentquery.OperationMetadata{
		Description: "Returns unique values for a registered filterable field in deterministic first-seen order.",
		Parameters: []agentquery.ParameterDef{
			{Name: "field", Type: "string", Optional: false, Enum: []string{"type", "status", "priority", "parent_id", "repo", "assignee"}, Description: "Filterable field name (positional or named)"},
		},
		Examples: []string{`distinct(status)`, `distinct(repo)`},
	})

	// 10 SortableFields.
	agentquery.SortableField(s, "id", func(el model.Element) string { return el.ID })
	agentquery.SortableField(s, "type", func(el model.Element) string { return el.Type })
	agentquery.SortableField(s, "title", func(el model.Element) string { return el.Title })
	agentquery.SortableField(s, "status", func(el model.Element) string { return el.Status })
	agentquery.SortableFieldFunc(s, "priority", func(a, b model.Element) int {
		ra, okA := priorityRank[a.Priority]
		if !okA {
			ra = 99
		}
		rb, okB := priorityRank[b.Priority]
		if !okB {
			rb = 99
		}
		return cmp.Compare(ra, rb)
	})
	agentquery.SortableField(s, "parent_id", func(el model.Element) string { return el.ParentID })
	agentquery.SortableField(s, "repo", func(el model.Element) string { return el.Repo })
	agentquery.SortableField(s, "assignee", func(el model.Element) string { return el.Assignee })
	agentquery.SortableField(s, "created_at", func(el model.Element) int64 { return el.CreatedAt.UTC().UnixNano() })
	agentquery.SortableField(s, "updated_at", func(el model.Element) int64 { return el.UpdatedAt.UTC().UnixNano() })

	// Lazy board element loader (caches per Engine call via curItems).
	s.SetLoader(func() ([]model.Element, error) {
		items, _, err := e.loadElements()
		return items, err
	})

	// Progressive English Playbook Guides (AB-CLI-012).
	e.registerGuides(s)

	// Read Operations (all registered with OperationWithMetadata).
	s.OperationWithMetadata("get", e.wrapRead(e.opGet), agentquery.OperationMetadata{
		Description: "Fetch a single board element by ID with optional field projection.",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Optional: false, Description: "Element ID (positional or named, ASCII case-insensitive)"},
		},
		Examples: []string{`get(TASK-001) { overview }`, `get(TASK-001) { status assignee blocked_by }`},
	})
	s.OperationWithMetadata("list", e.wrapRead(e.opList), agentquery.OperationMetadata{
		Description: "List board elements using domain-equivalent filters, sorting (sort_<field>=asc|desc), and pagination (skip, take).",
		Parameters: []agentquery.ParameterDef{
			{Name: "type", Type: "string", Optional: true, Enum: validTypes},
			{Name: "status", Type: "string", Optional: true, Enum: validStatuses},
			{Name: "priority", Type: "string", Optional: true, Enum: validPriorities},
			{Name: "parent_id", Type: "string", Optional: true, Description: "Parent ID (ASCII case-insensitive)"},
			{Name: "repo", Type: "string", Optional: true, Description: "Exact repository name"},
			{Name: "assignee", Type: "string", Optional: true, Description: "Exact assignee"},
			{Name: "label", Type: "string", Optional: true, Description: "Normalized label match"},
			{Name: "blocked", Type: "bool", Optional: true, Description: "true = has unfinished blockers, false = unblocked"},
			{Name: "search", Type: "string", Optional: true, Description: "Case-insensitive substring over id, title, description, acceptance_criteria"},
			{Name: "skip", Type: "int", Optional: true, Default: 0},
			{Name: "take", Type: "int", Optional: true},
		},
		Examples: []string{`list(status=open, sort_priority=asc, take=10) { overview }`, `list(repo=backend, blocked=false) { id title status }`},
	})
	s.OperationWithMetadata("count", e.wrapRead(e.opCount), agentquery.OperationMetadata{
		Description: "Count elements matching optional domain-equivalent filters.",
		Parameters: []agentquery.ParameterDef{
			{Name: "type", Type: "string", Optional: true, Enum: validTypes},
			{Name: "status", Type: "string", Optional: true, Enum: validStatuses},
			{Name: "priority", Type: "string", Optional: true, Enum: validPriorities},
			{Name: "parent_id", Type: "string", Optional: true},
			{Name: "repo", Type: "string", Optional: true},
			{Name: "assignee", Type: "string", Optional: true},
			{Name: "label", Type: "string", Optional: true},
			{Name: "blocked", Type: "bool", Optional: true},
			{Name: "search", Type: "string", Optional: true},
		},
		Examples: []string{`count()`, `count(type=task, status=open)`},
	})
	s.OperationWithMetadata("summary", e.wrapRead(e.opSummary), agentquery.OperationMetadata{
		Description: "Return board metadata, revision, counts by type/status, frontier count, and blocked count.",
		Examples:    []string{`summary()`},
	})
	s.OperationWithMetadata("frontier", e.wrapRead(e.opFrontier), agentquery.OperationMetadata{
		Description: "Return actionable unblocked open elements ordered by priority, unblocks count, depth, and ID.",
		Parameters: []agentquery.ParameterDef{
			{Name: "all", Type: "bool", Optional: true, Default: false, Description: "Include already-assigned open items"},
			{Name: "type", Type: "string", Optional: true, Enum: validTypes},
			{Name: "repo", Type: "string", Optional: true},
			{Name: "skip", Type: "int", Optional: true, Default: 0},
			{Name: "take", Type: "int", Optional: true},
		},
		Examples: []string{`frontier()`, `frontier(repo=backend, take=5)`},
	})
	s.OperationWithMetadata("plan", e.wrapRead(e.opPlan), agentquery.OperationMetadata{
		Description: "Compute topological execution phases and critical path.",
		Parameters: []agentquery.ParameterDef{
			{Name: "scope", Type: "string", Optional: true, Description: "Optional epic/story scope ID (positional or named)"},
			{Name: "active", Type: "bool", Optional: true, Default: false, Description: "Omit done and cancelled elements"},
		},
		Examples: []string{`plan()`, `plan(EPIC-001, active=true)`},
	})
	s.OperationWithMetadata("diagnose", e.wrapRead(e.opDiagnose), agentquery.OperationMetadata{
		Description: "Verify graph acyclicity, references, parent hierarchy, and blob integrity.",
		Examples:    []string{`diagnose()`},
	})
	s.OperationWithMetadata("resources", e.wrapRead(e.opResources), agentquery.OperationMetadata{
		Description: "List file and link resources attached to an element.",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Optional: false, Description: "Element ID (positional or named)"},
		},
		Examples: []string{`resources(TASK-001)`},
	})

	// 11 Write Mutations (AB-CLI-013).
	e.registerMutations(s)

	return s
}

func (e *Engine) registerGuides(s *agentquery.Schema[model.Element]) {
	s.Guide("orientation", agentquery.GuideTopic{
		Topic:     "orientation",
		Purpose:   "Discover the board schema, active work, and dependency plan in minimal tokens.",
		WhenToUse: "At the start of a session or after switching worktrees.",
		Rules: []string{
			"Call q 'schema()' once to discover operations, fields, presets, mutations, and guide topics.",
			"Use compact output (default) and narrow projections like { overview } or { id status }.",
			"Batch independent reads with ';' in a single CLI call.",
		},
		Workflows: []agentquery.GuideWorkflow{
			{
				Name:    "cold-start-check",
				Trigger: "New session or post-compaction",
				Steps: []string{
					`agentic-board q 'summary(); frontier(take=10)'`,
					`agentic-board q 'plan(active=true)'`,
				},
			},
		},
		AntiPatterns: []string{
			"Do not fetch { full } across all items when { overview } or { minimal } suffices.",
		},
	})

	s.Guide("worktree-workflow", agentquery.GuideTopic{
		Topic:     "worktree-workflow",
		Purpose:   "Coordinate Lead-owned DAGs across isolated Git worktrees without race conditions.",
		WhenToUse: "When claiming, implementing, reviewing, or releasing tasks across parallel worktrees.",
		Rules: []string{
			"Lead owns the product DAG (epics, stories, tasks, blocked_by edges); workers claim unblocked tasks.",
			"Keep local .agentic-board/ out of Git by adding it to .gitignore or .git/info/exclude, and export AGENTIC_BOARD_AUTHOR so notes and transitions attribute cleanly.",
			"Claim atomically with your worker ID and branch before writing code.",
			"Create a signed commit with git commit -S when commit signing is configured, otherwise a clean git commit.",
			"Workers transition completed tasks to review --commit <sha> for Lead review and merge; a solo Lead may move verified self-implemented tasks directly to done --commit <sha>.",
			"Release back to open or blocked if you hit an external blocker so other workers stay informed.",
		},
		Workflows: []agentquery.GuideWorkflow{
			{
				Name:    "worker-task-lifecycle",
				Trigger: "Picking up an unblocked frontier task",
				Steps: []string{
					`export AGENTIC_BOARD_AUTHOR="worker-1"`,
					`agentic-board q 'frontier(take=5)'`,
					`agentic-board m 'claim(TASK-001, by="worker-1", branch="feat/task-001")'`,
					`agentic-board m 'status(TASK-001, status=review, commit="abc1234", note="Tests green; ready for Lead review")'`,
				},
			},
		},
		AntiPatterns: []string{
			"Do not start blocked tasks or overwrite another worker's claim.",
		},
	})

	s.Guide("mutations-and-cas", agentquery.GuideTopic{
		Topic:     "mutations-and-cas",
		Purpose:   "Execute safe batched writes with optimistic concurrency (--if-match) and confirmation guards.",
		WhenToUse: "Whenever modifying board state via m '<mutation>'.",
		Rules: []string{
			"Pass --if-match <rev> on contended mutations; batched m calls advance the expected revision after each succeeded step and fail-stop on error.",
			"Default compact/llm output emits minimal per-step receipts (ok, op, id, status, revision); pass --json or --format json for full element payloads.",
			"Pass --author NAME (or export AGENTIC_BOARD_AUTHOR) or inline author=\"...\" on note/status/claim/release for consistent attribution.",
			"Destructive mutations (delete, remove_resource) require --confirm (or --dry-run to preview).",
			"Never pass inline dry_run=... inside the DSL; always use the CLI --dry-run flag.",
		},
		Workflows: []agentquery.GuideWorkflow{
			{
				Name:    "atomic-batch-create",
				Trigger: "Creating multiple tasks from a known revision",
				Steps: []string{
					`agentic-board --if-match 3 m 'create(type=task, title="API schema", checks=["Write spec", "Add tests"]); create(type=task, title="Wire tests")'`,
					`agentic-board m 'delete(TASK-009)' --dry-run`,
					`agentic-board m 'delete(TASK-009)' --confirm`,
				},
			},
		},
		AntiPatterns: []string{
			"Do not pass mutations to q or read operations to m; read/write isolation rejects mixed batches before execution.",
		},
	})

	s.Guide("search-and-resources", agentquery.GuideTopic{
		Topic:     "search-and-resources",
		Purpose:   "Search unstructured board content and attach shared specifications or artifacts across worktrees.",
		WhenToUse: "When locating text across descriptions, notes, checklists, or UTF-8 file resources.",
		Rules: []string{
			"Use q for structured field queries and grep for regex text search across elements, notes, and text resources.",
			"Narrow grep with --file (e.g. --file 'notes.md' or --file '*.md') to minimize tokens.",
			"Use resource add / resource link / resource get for attaching and retrieving binary or large artifacts.",
		},
		Workflows: []agentquery.GuideWorkflow{
			{
				Name:    "scoped-search",
				Trigger: "Finding notes or attached docs mentioning a symbol",
				Steps: []string{
					`agentic-board grep "CAS" --file "notes.md" -i -C 1`,
					`agentic-board q 'resources(TASK-001)'`,
				},
			},
		},
		AntiPatterns: []string{
			"Do not use grep to list open tasks by status when q 'list(status=open) { overview }' is exact and cheaper.",
		},
	})
}

func (e *Engine) registerMutations(s *agentquery.Schema[model.Element]) {
	e.mutationNames = map[string]bool{
		"create": true, "update": true, "status": true, "claim": true,
		"release": true, "link": true, "unlink": true, "note": true,
		"check": true, "delete": true, "remove_resource": true,
	}
	e.mutationPositional = map[string]int{
		"create": 0, "update": 1, "status": 1, "claim": 1,
		"release": 1, "link": 1, "unlink": 1, "note": 1,
		"check": 1, "delete": 1, "remove_resource": 1,
	}

	s.MutationWithMetadata("create", e.mutCreate, agentquery.MutationMetadata{
		Description: "Create a new board element (epic, story, task, or bug).",
		Parameters: []agentquery.ParameterDef{
			{Name: "type", Type: "string", Required: true, Enum: validTypes},
			{Name: "title", Type: "string", Required: true},
			{Name: "parent", Type: "string", Optional: true},
			{Name: "desc", Type: "string", Optional: true},
			{Name: "ac", Type: "string", Optional: true},
			{Name: "priority", Type: "string", Optional: true, Enum: validPriorities},
			{Name: "repo", Type: "string", Optional: true},
			{Name: "labels", Type: "string", Optional: true, Description: "Comma-separated labels"},
			{Name: "blocked_by", Type: "string", Optional: true, Description: "Comma-separated blocker IDs"},
			{Name: "checks", Type: "array", Optional: true, Description: `JSON array of checklist item strings, e.g. checks=["Write tests", "Run vet"]`},
		},
		Destructive: false,
		Idempotent:  false,
		Examples: []string{
			`create(type=task, title="Implement parser", priority=high, repo=backend)`,
			`create(type=task, title="Add API", checks=["Define types", "Add tests"])`,
		},
	})

	s.MutationWithMetadata("update", e.mutUpdate, agentquery.MutationMetadata{
		Description: "Update one or more fields on an existing element.",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Required: true, Description: "Element ID (positional)"},
			{Name: "title", Type: "string", Optional: true},
			{Name: "desc", Type: "string", Optional: true},
			{Name: "ac", Type: "string", Optional: true},
			{Name: "status", Type: "string", Optional: true, Enum: validStatuses},
			{Name: "priority", Type: "string", Optional: true, Enum: validPriorities},
			{Name: "parent", Type: "string", Optional: true},
			{Name: "repo", Type: "string", Optional: true},
			{Name: "assignee", Type: "string", Optional: true},
			{Name: "branch", Type: "string", Optional: true},
			{Name: "commit", Type: "string", Optional: true},
			{Name: "add_labels", Type: "string", Optional: true},
			{Name: "rm_labels", Type: "string", Optional: true},
		},
		Destructive: false,
		Idempotent:  true,
		Examples:    []string{`update(TASK-001, priority=critical, assignee="worker-1")`},
	})

	s.MutationWithMetadata("status", e.mutStatus, agentquery.MutationMetadata{
		Description: "Transition an element's status with optional commit SHA and atomic note.",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Required: true, Description: "Element ID (positional)"},
			{Name: "status", Type: "string", Required: true, Enum: validStatuses},
			{Name: "commit", Type: "string", Optional: true},
			{Name: "note", Type: "string", Optional: true},
			{Name: "author", Type: "string", Optional: true},
		},
		Destructive: false,
		Idempotent:  false,
		Examples:    []string{`status(TASK-001, status=done, commit="a1b2c3d", note="Verified")`},
	})

	s.MutationWithMetadata("claim", e.mutClaim, agentquery.MutationMetadata{
		Description: "Atomically claim an unblocked element for a worker.",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Required: true, Description: "Element ID (positional)"},
			{Name: "by", Type: "string", Required: true},
			{Name: "branch", Type: "string", Optional: true},
			{Name: "note", Type: "string", Optional: true},
			{Name: "author", Type: "string", Optional: true},
		},
		Destructive: false,
		Idempotent:  false,
		Examples:    []string{`claim(TASK-001, by="worker-1", branch="feat/task-1")`},
	})

	s.MutationWithMetadata("release", e.mutRelease, agentquery.MutationMetadata{
		Description: "Release a claimed element back to open or blocked.",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Required: true, Description: "Element ID (positional)"},
			{Name: "by", Type: "string", Optional: true},
			{Name: "status", Type: "string", Optional: true, Enum: releaseStatuses},
			{Name: "note", Type: "string", Optional: true},
			{Name: "author", Type: "string", Optional: true},
		},
		Destructive: false,
		Idempotent:  false,
		Examples:    []string{`release(TASK-001, by="worker-1", status=blocked, note="Waiting on API")`},
	})

	s.MutationWithMetadata("link", e.mutLink, agentquery.MutationMetadata{
		Description: "Add a blocked_by dependency edge to an element.",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Required: true, Description: "Element ID (positional)"},
			{Name: "blocked_by", Type: "string", Required: true},
		},
		Destructive: false,
		Idempotent:  false,
		Examples:    []string{`link(TASK-002, blocked_by=TASK-001)`},
	})

	s.MutationWithMetadata("unlink", e.mutUnlink, agentquery.MutationMetadata{
		Description: "Remove a blocked_by dependency edge from an element.",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Required: true, Description: "Element ID (positional)"},
			{Name: "blocked_by", Type: "string", Required: true},
		},
		Destructive: false,
		Idempotent:  true,
		Examples:    []string{`unlink(TASK-002, blocked_by=TASK-001)`},
	})

	s.MutationWithMetadata("note", e.mutNote, agentquery.MutationMetadata{
		Description: "Append a progress note to an element.",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Required: true, Description: "Element ID (positional)"},
			{Name: "text", Type: "string", Required: true},
			{Name: "author", Type: "string", Optional: true},
		},
		Destructive: false,
		Idempotent:  false,
		Examples:    []string{`note(TASK-001, text="Race suite green")`},
	})

	s.MutationWithMetadata("check", e.mutCheck, agentquery.MutationMetadata{
		Description: "Modify an element's checklist (add, done, undo, rm).",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Required: true, Description: "Element ID (positional)"},
			{Name: "op", Type: "string", Required: true, Enum: checklistOps},
			{Name: "text", Type: "string", Optional: true},
			{Name: "index", Type: "int", Optional: true},
		},
		Destructive: false,
		Idempotent:  false,
		Examples:    []string{`check(TASK-001, op=add, text="Add fuzz target")`, `check(TASK-001, op=done, index=1)`},
	})

	s.MutationWithMetadata("delete", e.mutDelete, agentquery.MutationMetadata{
		Description: "Delete an element that has no child or dependency references (destructive; requires --confirm).",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Required: true, Description: "Element ID (positional)"},
		},
		Destructive: true,
		Idempotent:  false,
		Examples:    []string{`delete(TASK-001)`},
	})

	s.MutationWithMetadata("remove_resource", e.mutRemoveResource, agentquery.MutationMetadata{
		Description: "Remove a named resource from an element (destructive; requires --confirm).",
		Parameters: []agentquery.ParameterDef{
			{Name: "id", Type: "string", Required: true, Description: "Element ID (positional)"},
			{Name: "name", Type: "string", Required: true},
		},
		Destructive: true,
		Idempotent:  false,
		Examples:    []string{`remove_resource(TASK-001, name="notes.txt")`},
	})
}

func (e *Engine) loadElements() ([]model.Element, model.Revision, error) {
	if e.curItemsLoaded {
		return e.curItems, e.curRev, nil
	}
	if e.provider == nil {
		return nil, 0, model.NewError(model.CodeUnavailable, "board provider is unavailable")
	}
	items, rev, err := e.provider.List(e.curCtx, model.ListFilter{})
	if err != nil {
		return nil, 0, err
	}
	e.curItems = items
	e.curRev = rev
	e.curItemsLoaded = true
	return items, rev, nil
}

func (e *Engine) opDistinct(ctx agentquery.OperationContext[model.Element]) (any, error) {
	var field string
	for _, a := range ctx.Statement.Args {
		switch a.Key {
		case "":
			if field != "" {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "distinct accepts a single field argument"}
			}
			field = a.Value
		case "field":
			if field != "" {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "distinct field provided twice"}
			}
			field = a.Value
		default:
			return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "unknown argument " + strconv.Quote(a.Key) + " for distinct"}
		}
	}
	if field == "" {
		return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "distinct requires a field argument"}
	}
	accessors := map[string]func(model.Element) string{
		"type":      func(el model.Element) string { return el.Type },
		"status":    func(el model.Element) string { return el.Status },
		"priority":  func(el model.Element) string { return el.Priority },
		"parent_id": func(el model.Element) string { return el.ParentID },
		"repo":      func(el model.Element) string { return el.Repo },
		"assignee":  func(el model.Element) string { return el.Assignee },
	}
	acc, ok := accessors[field]
	if !ok {
		return nil, &agentquery.Error{
			Code:    agentquery.ErrValidation,
			Message: "unknown filterable field: " + field,
			Details: map[string]any{"field": field, "available": []string{"type", "status", "priority", "parent_id", "repo", "assignee"}},
		}
	}
	items, _, err := e.loadElements()
	if err != nil {
		return nil, err
	}
	out := agentquery.Distinct(items, acc)
	if out == nil {
		return []string{}, nil
	}
	return out, nil
}

func singleIDArg(args []agentquery.Arg, opName string) (string, error) {
	var id string
	for _, a := range args {
		switch a.Key {
		case "":
			if id != "" {
				return "", &agentquery.Error{Code: agentquery.ErrValidation, Message: opName + " accepts a single ID argument"}
			}
			id = a.Value
		case "id":
			if id != "" {
				return "", &agentquery.Error{Code: agentquery.ErrValidation, Message: opName + " id provided twice"}
			}
			id = a.Value
		default:
			return "", &agentquery.Error{Code: agentquery.ErrValidation, Message: "unknown argument " + strconv.Quote(a.Key) + " for " + opName}
		}
	}
	if strings.TrimSpace(id) == "" {
		return "", &agentquery.Error{Code: agentquery.ErrValidation, Message: opName + " requires an element ID"}
	}
	return id, nil
}

func (e *Engine) opGet(ctx agentquery.OperationContext[model.Element]) (any, error) {
	id, err := singleIDArg(ctx.Statement.Args, "get")
	if err != nil {
		return nil, err
	}
	if e.provider == nil {
		return nil, model.NewError(model.CodeUnavailable, "board provider is unavailable")
	}
	el, _, err := e.provider.Get(e.curCtx, id)
	if err != nil {
		return nil, err
	}
	return ctx.Selector.Apply(el), nil
}

func filterElementsDomainEquivalent(args []agentquery.Arg, items []model.Element, allowSortPage bool) ([]model.Element, error) {
	var (
		wantType, wantStatus, wantPriority, wantParent, wantRepo, wantAssignee, wantLabel, wantSearch string
		hasType, hasStatus, hasPriority, hasParent, hasRepo, hasAssignee, hasLabel, hasSearch         bool
		wantBlocked                                                                                   *bool
	)
	for _, a := range args {
		if a.Key == "" {
			return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "unexpected positional argument " + strconv.Quote(a.Value)}
		}
		if allowSortPage && (a.Key == "skip" || a.Key == "take" || strings.HasPrefix(a.Key, "sort_")) {
			continue
		}
		switch a.Key {
		case "type":
			if !model.ValidType(a.Value) {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "invalid type " + strconv.Quote(a.Value), Details: map[string]any{"allowed_values": validTypes}}
			}
			wantType, hasType = a.Value, true
		case "status":
			if !model.ValidStatus(a.Value) {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "invalid status " + strconv.Quote(a.Value), Details: map[string]any{"allowed_values": validStatuses}}
			}
			wantStatus, hasStatus = a.Value, true
		case "priority":
			if !model.ValidPriority(a.Value) {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "invalid priority " + strconv.Quote(a.Value), Details: map[string]any{"allowed_values": validPriorities}}
			}
			wantPriority, hasPriority = a.Value, true
		case "parent_id":
			wantParent, hasParent = a.Value, true
		case "repo":
			wantRepo, hasRepo = a.Value, true
		case "assignee":
			wantAssignee, hasAssignee = a.Value, true
		case "label":
			wantLabel, hasLabel = strings.ToLower(strings.TrimSpace(a.Value)), true
		case "blocked":
			b, err := strconv.ParseBool(a.Value)
			if err != nil {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "blocked must be true or false"}
			}
			wantBlocked = &b
		case "search":
			wantSearch, hasSearch = strings.ToLower(a.Value), true
		default:
			return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "unknown argument " + strconv.Quote(a.Key)}
		}
	}

	byID := make(map[string]model.Element, len(items))
	if wantBlocked != nil {
		for _, el := range items {
			byID[el.ID] = el
		}
	}

	out := make([]model.Element, 0, len(items))
	for _, el := range items {
		if hasType && el.Type != wantType {
			continue
		}
		if hasStatus && el.Status != wantStatus {
			continue
		}
		if hasPriority && el.Priority != wantPriority {
			continue
		}
		// AB-CLI-012 / AB-DOM-015: parent_id ASCII case-insensitive; repo & assignee exact match.
		if hasParent && !strings.EqualFold(el.ParentID, wantParent) {
			continue
		}
		if hasRepo && el.Repo != wantRepo {
			continue
		}
		if hasAssignee && el.Assignee != wantAssignee {
			continue
		}
		if hasLabel && !slices.Contains(el.Labels, wantLabel) {
			continue
		}
		if wantBlocked != nil && elementIsBlocked(el, byID) != *wantBlocked {
			continue
		}
		if hasSearch && !matchesSearchSubstring(el, wantSearch) {
			continue
		}
		out = append(out, el)
	}
	return out, nil
}

func elementIsBlocked(el model.Element, byID map[string]model.Element) bool {
	for _, bid := range el.BlockedBy {
		b, ok := byID[bid]
		if !ok || b.Status != model.StatusDone {
			return true
		}
	}
	return false
}

func matchesSearchSubstring(el model.Element, needle string) bool {
	return domain.MatchesSearch(el, needle)
}

func (e *Engine) opList(ctx agentquery.OperationContext[model.Element]) (any, error) {
	items, _, err := e.loadElements()
	if err != nil {
		return nil, err
	}
	filtered, err := filterElementsDomainEquivalent(ctx.Statement.Args, items, true)
	if err != nil {
		return nil, err
	}
	if err := agentquery.SortSlice(filtered, ctx.Statement.Args, e.schema.SortFields()); err != nil {
		return nil, err
	}
	paged, err := agentquery.PaginateSlice(filtered, ctx.Statement.Args)
	if err != nil {
		return nil, err
	}
	projected := make([]map[string]any, 0, len(paged))
	for _, el := range paged {
		projected = append(projected, ctx.Selector.Apply(el))
	}
	return projected, nil
}

func (e *Engine) opCount(ctx agentquery.OperationContext[model.Element]) (any, error) {
	items, rev, err := e.loadElements()
	if err != nil {
		return nil, err
	}
	filtered, err := filterElementsDomainEquivalent(ctx.Statement.Args, items, false)
	if err != nil {
		return nil, err
	}
	return map[string]any{"count": len(filtered), "revision": rev}, nil
}

func (e *Engine) opSummary(ctx agentquery.OperationContext[model.Element]) (any, error) {
	if len(ctx.Statement.Args) > 0 {
		return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "summary takes no arguments"}
	}
	if e.provider == nil {
		return nil, model.NewError(model.CodeUnavailable, "board provider is unavailable")
	}
	const maxAttempts = 3
	for attempt := range maxAttempts {
		info, err := e.provider.Info(e.curCtx)
		if err != nil {
			return nil, err
		}
		frontier, frontierRev, err := e.provider.Frontier(e.curCtx, model.FrontierOptions{})
		if err != nil {
			return nil, err
		}
		if frontierRev != info.Revision {
			continue
		}
		var (
			items   []model.Element
			listRev model.Revision
		)
		if attempt == 0 && e.curItemsLoaded && e.curRev == info.Revision {
			items, listRev = e.curItems, e.curRev
		} else {
			items, listRev, err = e.provider.List(e.curCtx, model.ListFilter{})
			if err != nil {
				return nil, err
			}
			e.curItems = items
			e.curRev = listRev
			e.curItemsLoaded = true
		}
		if listRev != info.Revision {
			continue
		}
		byID := make(map[string]model.Element, len(items))
		for _, el := range items {
			byID[el.ID] = el
		}
		blockedCount := 0
		for _, el := range items {
			if elementIsBlocked(el, byID) {
				blockedCount++
			}
		}
		byType := info.ByType
		if byType == nil {
			byType = map[string]int{}
		}
		byStatus := info.ByStatus
		if byStatus == nil {
			byStatus = map[string]int{}
		}
		return map[string]any{
			"project":        info.Project,
			"revision":       info.Revision,
			"total_elements": info.TotalElements,
			"by_type":        byType,
			"by_status":      byStatus,
			"frontier_count": len(frontier),
			"blocked_count":  blockedCount,
		}, nil
	}
	return nil, model.NewError(model.CodeUnavailable, "board revision changed while computing summary; retry")
}

func (e *Engine) opFrontier(ctx agentquery.OperationContext[model.Element]) (any, error) {
	opts := model.FrontierOptions{}
	for _, a := range ctx.Statement.Args {
		switch a.Key {
		case "":
			return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "frontier does not accept positional arguments"}
		case "all":
			b, err := strconv.ParseBool(a.Value)
			if err != nil {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "all must be true or false"}
			}
			opts.IncludeAssigned = b
		case "type":
			if !model.ValidType(a.Value) {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "invalid type " + strconv.Quote(a.Value), Details: map[string]any{"allowed_values": validTypes}}
			}
			opts.Type = a.Value
		case "repo":
			opts.Repo = a.Value
		case "skip", "take":
			continue
		default:
			return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "unknown argument " + strconv.Quote(a.Key) + " for frontier"}
		}
	}
	if e.provider == nil {
		return nil, model.NewError(model.CodeUnavailable, "board provider is unavailable")
	}
	items, _, err := e.provider.Frontier(e.curCtx, opts)
	if err != nil {
		return nil, err
	}
	paged, err := agentquery.PaginateSlice(items, ctx.Statement.Args)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(paged))
	hasExplicitFields := len(ctx.Statement.Fields) > 0
	for _, item := range paged {
		if hasExplicitFields {
			out = append(out, ctx.Selector.Apply(item.Element))
			continue
		}
		out = append(out, map[string]any{
			"id":               item.Element.ID,
			"type":             item.Element.Type,
			"title":            item.Element.Title,
			"status":           item.Element.Status,
			"priority":         item.Element.Priority,
			"repo":             item.Element.Repo,
			"assignee":         item.Element.Assignee,
			"on_critical_path": item.OnCriticalPath,
			"blocks_count":     item.BlocksCount,
		})
	}
	return out, nil
}

func (e *Engine) opPlan(ctx agentquery.OperationContext[model.Element]) (any, error) {
	opts := model.PlanOptions{}
	for _, a := range ctx.Statement.Args {
		switch a.Key {
		case "":
			if opts.ScopeID != "" {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "plan accepts at most one positional scope ID"}
			}
			opts.ScopeID = a.Value
		case "scope":
			if opts.ScopeID != "" {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "plan scope provided twice"}
			}
			opts.ScopeID = a.Value
		case "active":
			b, err := strconv.ParseBool(a.Value)
			if err != nil {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "active must be true or false"}
			}
			opts.Active = b
		default:
			return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "unknown argument " + strconv.Quote(a.Key) + " for plan"}
		}
	}
	if e.provider == nil {
		return nil, model.NewError(model.CodeUnavailable, "board provider is unavailable")
	}
	plan, rev, err := e.provider.Plan(e.curCtx, opts)
	if err != nil {
		return nil, err
	}
	return map[string]any{"revision": rev, "plan": plan}, nil
}

func (e *Engine) opDiagnose(ctx agentquery.OperationContext[model.Element]) (any, error) {
	if len(ctx.Statement.Args) > 0 {
		return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "diagnose takes no arguments"}
	}
	if e.provider == nil {
		return nil, model.NewError(model.CodeUnavailable, "board provider is unavailable")
	}
	return e.provider.Diagnose(e.curCtx)
}

func (e *Engine) opResources(ctx agentquery.OperationContext[model.Element]) (any, error) {
	id, err := singleIDArg(ctx.Statement.Args, "resources")
	if err != nil {
		return nil, err
	}
	if e.provider == nil {
		return nil, model.NewError(model.CodeUnavailable, "board provider is unavailable")
	}
	items, rev, err := e.provider.ListResources(e.curCtx, id)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"element_id": strings.ToUpper(id),
		"revision":   rev,
		"resources":  nonNilResources(items),
	}, nil
}

// --- In-memory dry-run backend (reuses exact domain.Engine validators with 0 writes) ---

type noopBlobStager struct{}

func (noopBlobStager) StageBlob(string, []byte) error { return nil }

type dryRunBackend struct {
	state model.BoardState
}

func (b *dryRunBackend) Mode() string   { return "dry-run" }
func (b *dryRunBackend) Target() string { return "dry-run" }
func (b *dryRunBackend) Close() error   { return nil }

func (b *dryRunBackend) View(ctx context.Context, fn func(*model.BoardState, domain.BlobReader) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	snap := cloneBoardState(b.state)
	return fn(&snap, nil)
}

func (b *dryRunBackend) Update(ctx context.Context, expected *model.Revision, fn func(*model.BoardState, domain.BlobStager) error) (model.Revision, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if expected != nil && b.state.Revision != *expected {
		return 0, model.NewError(model.CodeRevisionConflict, "board revision changed").WithDetails(map[string]any{
			"expected": uint64(*expected),
			"actual":   uint64(b.state.Revision),
		})
	}
	if b.state.Revision == ^model.Revision(0) {
		return 0, model.NewError(model.CodeStorageError, "revision exhausted")
	}
	next := cloneBoardState(b.state)
	if err := fn(&next, noopBlobStager{}); err != nil {
		return 0, err
	}
	next.Revision++
	b.state = next
	return next.Revision, nil
}

func cloneElementDeep(el model.Element) model.Element {
	el.Labels = slices.Clone(el.Labels)
	el.BlockedBy = slices.Clone(el.BlockedBy)
	el.Checklist = slices.Clone(el.Checklist)
	el.Notes = slices.Clone(el.Notes)
	el.Resources = slices.Clone(el.Resources)
	return el
}

func cloneBoardState(s model.BoardState) model.BoardState {
	out := s
	out.Counters = make(map[string]uint64, len(s.Counters))
	for k, v := range s.Counters {
		out.Counters[k] = v
	}
	out.Elements = make([]model.Element, len(s.Elements))
	for i, el := range s.Elements {
		out.Elements[i] = cloneElementDeep(el)
	}
	return out
}

func buildDryRunBoardState(items []model.Element, rev model.Revision) model.BoardState {
	cloned := make([]model.Element, len(items))
	for i, el := range items {
		cloned[i] = cloneElementDeep(el)
	}
	return model.BoardState{
		SchemaVersion: model.SchemaVersion,
		Revision:      rev,
		Elements:      cloned,
	}
}

func buildDryRunStateFromSnapshot(snap model.Snapshot) model.BoardState {
	counters := make(map[string]uint64, len(snap.Counters))
	for k, v := range snap.Counters {
		counters[k] = v
	}
	cloned := make([]model.Element, len(snap.Elements))
	for i, el := range snap.Elements {
		cloned[i] = cloneElementDeep(el)
	}
	return model.BoardState{
		Project:       snap.Project,
		SchemaVersion: snap.SchemaVersion,
		Revision:      snap.Revision,
		Counters:      counters,
		Elements:      cloned,
	}
}

func (e *Engine) dryRunEngine(ctx context.Context) (*domain.Engine, model.Revision, error) {
	if e.provider == nil {
		return nil, 0, model.NewError(model.CodeUnavailable, "board provider is unavailable")
	}
	if e.curDryEngine != nil {
		// Re-check current board revision on subsequent statements in a dry-run batch
		// so CAS drift mid-batch is surfaced immediately.
		info, err := e.provider.Info(ctx)
		if err != nil {
			return nil, 0, err
		}
		if e.curExpected != nil && info.Revision != *e.curExpected {
			return nil, 0, model.NewError(model.CodeRevisionConflict, "board revision changed").WithDetails(map[string]any{
				"expected": uint64(*e.curExpected),
				"actual":   uint64(info.Revision),
			})
		}
		if info.Revision != e.curDryBaseRev {
			return nil, 0, model.NewError(model.CodeUnavailable, "board revision changed during dry-run; retry")
		}
		return e.curDryEngine, e.curDryBaseRev, nil
	}
	const maxAttempts = 3
	for range maxAttempts {
		info, err := e.provider.Info(ctx)
		if err != nil {
			return nil, 0, err
		}
		if e.curExpected != nil && info.Revision != *e.curExpected {
			return nil, 0, model.NewError(model.CodeRevisionConflict, "board revision changed").WithDetails(map[string]any{
				"expected": uint64(*e.curExpected),
				"actual":   uint64(info.Revision),
			})
		}
		if info.Revision == ^model.Revision(0) {
			return nil, 0, model.NewError(model.CodeStorageError, "revision exhausted")
		}
		snap, expErr := e.provider.Export(ctx)
		if expErr == nil {
			if snap.Revision != info.Revision {
				continue
			}
			be := &dryRunBackend{state: buildDryRunStateFromSnapshot(snap)}
			e.curDryEngine = domain.NewEngine(be, nil)
			e.curDryBaseRev = info.Revision
			e.curDryCountersAuth = true
			return e.curDryEngine, info.Revision, nil
		}
		if !errors.Is(expErr, model.ErrPayloadTooLarge) && !errors.Is(expErr, model.ErrStorageError) && !errors.Is(expErr, model.ErrNotFound) {
			return nil, 0, expErr
		}
		// Degraded or >20 MiB blob board: fall back to List matching Info revision
		// strictly for non-allocating previews (create fails closed without fabricating counters).
		items, listRev, listErr := e.provider.List(ctx, model.ListFilter{})
		if listErr != nil {
			return nil, 0, listErr
		}
		if listRev != info.Revision {
			continue
		}
		be := &dryRunBackend{state: buildDryRunBoardState(items, info.Revision)}
		e.curDryEngine = domain.NewEngine(be, nil)
		e.curDryBaseRev = info.Revision
		e.curDryCountersAuth = false
		return e.curDryEngine, info.Revision, nil
	}
	return nil, 0, model.NewError(model.CodeUnavailable, "board revision changed while preparing dry-run; retry")
}

// --- Mutation handlers (all record typed errors & new revision on e.curMut*) ---

func (e *Engine) recordMut(rev model.Revision, err error) error {
	if err != nil {
		e.curMutErr = err
		return err
	}
	e.curMutRev = rev
	e.curItemsLoaded = false // invalidate cached read snapshot after mutation
	return nil
}

func mutID(mctx agentquery.MutationContext[model.Element]) string {
	if v, ok := mctx.ArgMap["id"]; ok && v != "" {
		return v
	}
	return mctx.PositionalArg()
}

func parseChecksArg(raw string) ([]string, error) {
	if !utf8.ValidString(raw) {
		return nil, model.NewError(model.CodeInvalidRequest, "checks must be valid UTF-8")
	}
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "[") {
		return nil, model.NewError(model.CodeInvalidRequest, "checks must be a JSON array of strings")
	}
	var items []string
	dec := json.NewDecoder(strings.NewReader(trimmed))
	if err := dec.Decode(&items); err != nil {
		return nil, model.NewError(model.CodeInvalidRequest, "checks must be a JSON array of strings")
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, model.NewError(model.CodeInvalidRequest, "checks contains trailing content")
	}
	for _, item := range items {
		if strings.TrimSpace(item) == "" {
			return nil, model.NewError(model.CodeInvalidRequest, "checklist item cannot be empty")
		}
	}
	return items, nil
}

func (e *Engine) resolveNoteAuthor(argAuthor string) string {
	if argAuthor != "" {
		return argAuthor
	}
	if e.explicitAuthor != "" {
		return e.explicitAuthor
	}
	return e.defaultAuthor
}

func (e *Engine) resolveClaimReleaseAuthor(argAuthor, by string) string {
	if argAuthor != "" {
		return argAuthor
	}
	if e.explicitAuthor != "" {
		return e.explicitAuthor
	}
	if by != "" {
		return by
	}
	return e.defaultAuthor
}

func validateOptionalAuthorArg(mctx agentquery.MutationContext[model.Element]) (string, error) {
	v, ok := mctx.ArgMap["author"]
	if !ok {
		return "", nil
	}
	if strings.TrimSpace(v) == "" {
		return "", model.NewError(model.CodeInvalidRequest, "author cannot be empty")
	}
	if err := model.ValidateSingleLine("author", v); err != nil {
		return "", err
	}
	return v, nil
}

func (e *Engine) mutCreate(mctx agentquery.MutationContext[model.Element]) (any, error) {
	var blockedBy []string
	if rawBlocked, ok := mctx.ArgMap["blocked_by"]; ok {
		parsed, err := splitStrictCSV(rawBlocked, "blocked_by")
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		blockedBy = parsed
	}
	var checks []string
	if rawChecks, ok := mctx.ArgMap["checks"]; ok {
		parsed, err := parseChecksArg(rawChecks)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		checks = parsed
	}
	in := model.CreateInput{
		Type:               strings.ToLower(mctx.ArgMap["type"]),
		Title:              mctx.ArgMap["title"],
		ParentID:           mctx.ArgMap["parent"],
		Description:        mctx.ArgMap["desc"],
		AcceptanceCriteria: mctx.ArgMap["ac"],
		Priority:           strings.ToLower(mctx.ArgMap["priority"]),
		Repo:               mctx.ArgMap["repo"],
		Labels:             model.NormalizeLabels(splitCSV(mctx.ArgMap["labels"])),
		BlockedBy:          blockedBy,
		Checklist:          checks,
	}
	if strings.TrimSpace(in.Title) == "" {
		return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "title cannot be empty"))
	}
	if mctx.DryRun {
		dry, rev, err := e.dryRunEngine(e.curCtx)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		if !e.curDryCountersAuth {
			return nil, e.recordMut(0, model.NewError(model.CodeUnavailable, "cannot preview create without authoritative counters on degraded or >20MiB board"))
		}
		if _, _, err := dry.Create(e.curCtx, in, nil); err != nil {
			return nil, e.recordMut(0, err)
		}
		return map[string]any{"dry_run": true, "action": "create", "type": in.Type, "title": in.Title, "revision": rev}, nil
	}
	el, rev, err := e.provider.Create(e.curCtx, in, e.curExpected)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	_ = e.recordMut(rev, nil)
	return map[string]any{"element": el, "revision": rev}, nil
}

func (e *Engine) mutUpdate(mctx agentquery.MutationContext[model.Element]) (any, error) {
	id := mutID(mctx)
	patch := model.UpdatePatch{}
	hasField := false
	setPtr := func(key string, dst **string, lower bool) {
		if v, ok := mctx.ArgMap[key]; ok {
			if lower {
				v = strings.ToLower(v)
			}
			val := v
			*dst = &val
			hasField = true
		}
	}
	setPtr("title", &patch.Title, false)
	setPtr("desc", &patch.Description, false)
	setPtr("ac", &patch.AcceptanceCriteria, false)
	setPtr("status", &patch.Status, true)
	setPtr("priority", &patch.Priority, true)
	setPtr("parent", &patch.ParentID, false)
	setPtr("repo", &patch.Repo, false)
	setPtr("assignee", &patch.Assignee, false)
	setPtr("branch", &patch.Branch, false)
	setPtr("commit", &patch.CommitSHA, false)
	if v, ok := mctx.ArgMap["add_labels"]; ok {
		patch.AddLabels = model.NormalizeLabels(splitCSV(v))
		hasField = true
	}
	if v, ok := mctx.ArgMap["rm_labels"]; ok {
		patch.RemoveLabels = model.NormalizeLabels(splitCSV(v))
		hasField = true
	}
	if !hasField {
		return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "no fields specified to update"))
	}
	if patch.Title != nil && strings.TrimSpace(*patch.Title) == "" {
		return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "title cannot be empty"))
	}
	if mctx.DryRun {
		dry, rev, err := e.dryRunEngine(e.curCtx)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		if _, _, err := dry.Update(e.curCtx, id, patch, nil); err != nil {
			return nil, e.recordMut(0, err)
		}
		return map[string]any{"dry_run": true, "action": "update", "id": strings.ToUpper(id), "revision": rev}, nil
	}
	el, rev, err := e.provider.Update(e.curCtx, id, patch, e.curExpected)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	_ = e.recordMut(rev, nil)
	return map[string]any{"element": el, "revision": rev}, nil
}

func (e *Engine) mutStatus(mctx agentquery.MutationContext[model.Element]) (any, error) {
	id := mutID(mctx)
	st := strings.ToLower(mctx.ArgMap["status"])
	patch := model.UpdatePatch{Status: &st}
	if v, ok := mctx.ArgMap["commit"]; ok {
		val := v
		patch.CommitSHA = &val
	}
	argAuthor, err := validateOptionalAuthorArg(mctx)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	if v, ok := mctx.ArgMap["note"]; ok {
		if strings.TrimSpace(v) == "" {
			return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "note text cannot be empty"))
		}
		val := v
		patch.Note = &val
		patch.NoteAuthor = e.resolveNoteAuthor(argAuthor)
	}
	if mctx.DryRun {
		dry, rev, err := e.dryRunEngine(e.curCtx)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		if _, _, err := dry.Update(e.curCtx, id, patch, nil); err != nil {
			return nil, e.recordMut(0, err)
		}
		return map[string]any{"dry_run": true, "action": "status", "id": strings.ToUpper(id), "status": st, "revision": rev}, nil
	}
	el, rev, err := e.provider.Update(e.curCtx, id, patch, e.curExpected)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	_ = e.recordMut(rev, nil)
	return map[string]any{"element": el, "revision": rev}, nil
}

func (e *Engine) mutClaim(mctx agentquery.MutationContext[model.Element]) (any, error) {
	id := mutID(mctx)
	by := mctx.ArgMap["by"]
	if strings.TrimSpace(by) == "" {
		return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "by cannot be empty"))
	}
	if v, ok := mctx.ArgMap["note"]; ok && strings.TrimSpace(v) == "" {
		return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "note text cannot be empty"))
	}
	argAuthor, err := validateOptionalAuthorArg(mctx)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	in := model.ClaimInput{
		Assignee:   by,
		Branch:     mctx.ArgMap["branch"],
		Note:       mctx.ArgMap["note"],
		NoteAuthor: e.resolveClaimReleaseAuthor(argAuthor, by),
	}
	if mctx.DryRun {
		dry, rev, err := e.dryRunEngine(e.curCtx)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		if _, _, err := dry.Claim(e.curCtx, id, in, nil); err != nil {
			return nil, e.recordMut(0, err)
		}
		return map[string]any{"dry_run": true, "action": "claim", "id": strings.ToUpper(id), "by": by, "revision": rev}, nil
	}
	el, rev, err := e.provider.Claim(e.curCtx, id, in, e.curExpected)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	_ = e.recordMut(rev, nil)
	return map[string]any{"element": el, "revision": rev}, nil
}

func (e *Engine) mutRelease(mctx agentquery.MutationContext[model.Element]) (any, error) {
	id := mutID(mctx)
	if v, ok := mctx.ArgMap["note"]; ok && strings.TrimSpace(v) == "" {
		return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "note text cannot be empty"))
	}
	argAuthor, err := validateOptionalAuthorArg(mctx)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	by := mctx.ArgMap["by"]
	in := model.ReleaseInput{
		Assignee:   by,
		Status:     strings.ToLower(mctx.ArgMap["status"]),
		Note:       mctx.ArgMap["note"],
		NoteAuthor: e.resolveClaimReleaseAuthor(argAuthor, by),
	}
	if mctx.DryRun {
		dry, rev, err := e.dryRunEngine(e.curCtx)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		if _, _, err := dry.Release(e.curCtx, id, in, nil); err != nil {
			return nil, e.recordMut(0, err)
		}
		return map[string]any{"dry_run": true, "action": "release", "id": strings.ToUpper(id), "revision": rev}, nil
	}
	el, rev, err := e.provider.Release(e.curCtx, id, in, e.curExpected)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	_ = e.recordMut(rev, nil)
	return map[string]any{"element": el, "revision": rev}, nil
}

func (e *Engine) mutLink(mctx agentquery.MutationContext[model.Element]) (any, error) {
	id := mutID(mctx)
	blocker := mctx.ArgMap["blocked_by"]
	if strings.TrimSpace(blocker) == "" {
		return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "blocked_by cannot be empty"))
	}
	if mctx.DryRun {
		dry, rev, err := e.dryRunEngine(e.curCtx)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		if _, _, err := dry.Link(e.curCtx, id, blocker, nil); err != nil {
			return nil, e.recordMut(0, err)
		}
		return map[string]any{"dry_run": true, "action": "link", "id": strings.ToUpper(id), "blocked_by": strings.ToUpper(blocker), "revision": rev}, nil
	}
	el, rev, err := e.provider.Link(e.curCtx, id, blocker, e.curExpected)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	_ = e.recordMut(rev, nil)
	return map[string]any{"element": el, "revision": rev}, nil
}

func (e *Engine) mutUnlink(mctx agentquery.MutationContext[model.Element]) (any, error) {
	id := mutID(mctx)
	blocker := mctx.ArgMap["blocked_by"]
	if strings.TrimSpace(blocker) == "" {
		return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "blocked_by cannot be empty"))
	}
	if mctx.DryRun {
		dry, rev, err := e.dryRunEngine(e.curCtx)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		if _, _, err := dry.Unlink(e.curCtx, id, blocker, nil); err != nil {
			return nil, e.recordMut(0, err)
		}
		return map[string]any{"dry_run": true, "action": "unlink", "id": strings.ToUpper(id), "blocked_by": strings.ToUpper(blocker), "revision": rev}, nil
	}
	el, rev, err := e.provider.Unlink(e.curCtx, id, blocker, e.curExpected)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	_ = e.recordMut(rev, nil)
	return map[string]any{"element": el, "revision": rev}, nil
}

func (e *Engine) mutNote(mctx agentquery.MutationContext[model.Element]) (any, error) {
	id := mutID(mctx)
	text := mctx.ArgMap["text"]
	if strings.TrimSpace(text) == "" {
		return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "note text cannot be empty"))
	}
	argAuthor, err := validateOptionalAuthorArg(mctx)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	author := e.resolveNoteAuthor(argAuthor)
	if mctx.DryRun {
		dry, rev, err := e.dryRunEngine(e.curCtx)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		if _, _, err := dry.AddNote(e.curCtx, id, author, text, nil); err != nil {
			return nil, e.recordMut(0, err)
		}
		return map[string]any{"dry_run": true, "action": "note", "id": strings.ToUpper(id), "author": author, "revision": rev}, nil
	}
	el, rev, err := e.provider.AddNote(e.curCtx, id, author, text, e.curExpected)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	_ = e.recordMut(rev, nil)
	return map[string]any{"element": el, "revision": rev}, nil
}

func (e *Engine) mutCheck(mctx agentquery.MutationContext[model.Element]) (any, error) {
	id := mutID(mctx)
	op := strings.ToLower(mctx.ArgMap["op"])
	action := model.ChecklistAction{Op: op}
	switch op {
	case "add":
		text := mctx.ArgMap["text"]
		if strings.TrimSpace(text) == "" {
			return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "checklist text cannot be empty"))
		}
		action.Text = text
	case "done", "undo", "rm":
		rawIdx := mctx.ArgMap["index"]
		idx, err := strconv.Atoi(rawIdx)
		if err != nil || idx < 1 {
			return nil, e.recordMut(0, model.NewError(model.CodeInvalidRequest, "checklist index must be a positive integer"))
		}
		action.Index = idx
	}
	if mctx.DryRun {
		dry, rev, err := e.dryRunEngine(e.curCtx)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		if _, _, err := dry.ChecklistOp(e.curCtx, id, action, nil); err != nil {
			return nil, e.recordMut(0, err)
		}
		return map[string]any{"dry_run": true, "action": "check", "id": strings.ToUpper(id), "op": op, "revision": rev}, nil
	}
	el, rev, err := e.provider.ChecklistOp(e.curCtx, id, action, e.curExpected)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	_ = e.recordMut(rev, nil)
	return map[string]any{"element": el, "revision": rev}, nil
}

func (e *Engine) mutDelete(mctx agentquery.MutationContext[model.Element]) (any, error) {
	id := mutID(mctx)
	if mctx.DryRun {
		dry, rev, err := e.dryRunEngine(e.curCtx)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		if _, err := dry.Delete(e.curCtx, id, nil); err != nil {
			return nil, e.recordMut(0, err)
		}
		return map[string]any{"dry_run": true, "action": "delete", "id": strings.ToUpper(id), "revision": rev}, nil
	}
	rev, err := e.provider.Delete(e.curCtx, id, e.curExpected)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	_ = e.recordMut(rev, nil)
	return map[string]any{"deleted": strings.ToUpper(id), "revision": rev}, nil
}

func (e *Engine) mutRemoveResource(mctx agentquery.MutationContext[model.Element]) (any, error) {
	id := mutID(mctx)
	name := mctx.ArgMap["name"]
	if err := model.ValidateResourceName(name); err != nil {
		return nil, e.recordMut(0, err)
	}
	if mctx.DryRun {
		dry, rev, err := e.dryRunEngine(e.curCtx)
		if err != nil {
			return nil, e.recordMut(0, err)
		}
		if _, err := dry.RemoveResource(e.curCtx, id, name, nil); err != nil {
			return nil, e.recordMut(0, err)
		}
		return map[string]any{"dry_run": true, "action": "remove_resource", "id": strings.ToUpper(id), "name": name, "revision": rev}, nil
	}
	rev, err := e.provider.RemoveResource(e.curCtx, id, name, e.curExpected)
	if err != nil {
		return nil, e.recordMut(0, err)
	}
	_ = e.recordMut(rev, nil)
	return map[string]any{"removed": name, "element_id": strings.ToUpper(id), "revision": rev}, nil
}
