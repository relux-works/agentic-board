// Package domain implements board operations over a revisioned transactional storage backend.
package domain

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/relux-works/agentic-board/internal/model"
)

// BlobReader provides read-only access to immutable content-addressed blobs
// during a locked snapshot view. Passing expectedSize >= 0 enforces exact size
// verification alongside SHA-256 on the opened descriptor.
type BlobReader interface {
	ReadBlob(ctx context.Context, sha256 string, expectedSize int64) (io.ReadCloser, error)
}

// BlobStager records new immutable blobs to be published and dir-synced
// strictly before the manifest commits.
type BlobStager interface {
	StageBlob(sha256 string, data []byte) error
}

// StorageBackend coordinates revisioned board state and immutable blob
// persistence atomically.
type StorageBackend interface {
	Mode() string
	Target() string
	View(ctx context.Context, fn func(*model.BoardState, BlobReader) error) error
	Update(ctx context.Context, expected *model.Revision, fn func(*model.BoardState, BlobStager) error) (model.Revision, error)
	Close() error
}

type Engine struct {
	backend StorageBackend
	now     func() time.Time
}

var _ model.DataProvider = (*Engine)(nil)

func NewEngine(backend StorageBackend, now func() time.Time) *Engine {
	if now == nil {
		now = time.Now
	}
	return &Engine{backend: backend, now: now}
}

func (e *Engine) Close() error { return e.backend.Close() }

func (e *Engine) nowUTC() time.Time {
	return e.now().UTC().Round(0)
}

func (e *Engine) write(ctx context.Context, expected *model.Revision, fn func(*model.BoardState, BlobStager) error) (model.Revision, error) {
	rev, err := e.backend.Update(ctx, expected, func(s *model.BoardState, stager BlobStager) error {
		if err := fn(s, stager); err != nil {
			return err
		}
		s.UpdatedAt = e.nowUTC()
		return nil
	})
	if err != nil {
		return 0, err
	}
	return rev, nil
}

func key(id string) string     { return strings.ToUpper(id) }
func invalid(msg string) error { return model.NewError(model.CodeInvalidRequest, msg) }
func missing(id string) error  { return model.NewError(model.CodeNotFound, "not found: "+id) }

func lookup(s *model.BoardState, id string) (*model.Element, error) {
	for i := range s.Elements {
		if strings.EqualFold(s.Elements[i].ID, id) {
			return &s.Elements[i], nil
		}
	}
	return nil, missing(id)
}

func (e *Engine) Info(ctx context.Context) (model.BoardInfo, error) {
	var info model.BoardInfo
	err := e.backend.View(ctx, func(s *model.BoardState, _ BlobReader) error {
		info = model.BoardInfo{
			Project:       s.Project,
			Mode:          e.backend.Mode(),
			Target:        e.backend.Target(),
			Revision:      s.Revision,
			TotalElements: len(s.Elements),
			ByType:        map[string]int{},
			ByStatus:      map[string]int{},
		}
		for _, el := range s.Elements {
			info.ByType[el.Type]++
			info.ByStatus[el.Status]++
		}
		return nil
	})
	if err != nil {
		return model.BoardInfo{}, err
	}
	return info, nil
}

func (e *Engine) Get(ctx context.Context, id string) (model.Element, model.Revision, error) {
	if !model.ValidElementID(id) {
		return model.Element{}, 0, invalid("invalid element ID")
	}
	var (
		got model.Element
		rev model.Revision
	)
	err := e.backend.View(ctx, func(s *model.BoardState, _ BlobReader) error {
		el, err := lookup(s, id)
		if err != nil {
			return err
		}
		got = cloneElement(*el)
		rev = s.Revision
		return nil
	})
	if err != nil {
		return model.Element{}, 0, err
	}
	return got, rev, nil
}

// MatchesSearch reports whether el matches a case-insensitive substring needle
// across ID, title, description, and acceptance criteria (AB-DOM-015).
func MatchesSearch(el model.Element, needle string) bool {
	if needle == "" {
		return true
	}
	return strings.Contains(
		strings.ToLower(strings.Join([]string{el.ID, el.Title, el.Description, el.AcceptanceCriteria}, " ")),
		strings.ToLower(needle),
	)
}

func (e *Engine) List(ctx context.Context, f model.ListFilter) ([]model.Element, model.Revision, error) {
	if f.Type != "" && !model.ValidType(f.Type) {
		return nil, 0, invalid("invalid type filter")
	}
	if f.Status != "" && !model.ValidStatus(f.Status) {
		return nil, 0, invalid("invalid status filter")
	}
	result := []model.Element{}
	var rev model.Revision
	err := e.backend.View(ctx, func(s *model.BoardState, _ BlobReader) error {
		g := newGraph(s)
		for _, id := range g.ids {
			el := g.nodes[id]
			if f.Type != "" && el.Type != f.Type || f.Status != "" && el.Status != f.Status ||
				f.ParentID != "" && !strings.EqualFold(el.ParentID, f.ParentID) || f.Repo != "" && el.Repo != f.Repo ||
				f.Assignee != "" && el.Assignee != f.Assignee {
				continue
			}
			if f.Label != "" && !slices.Contains(el.Labels, strings.ToLower(strings.TrimSpace(f.Label))) {
				continue
			}
			if f.Search != "" && !MatchesSearch(*el, f.Search) {
				continue
			}
			if f.Blocked != nil && g.blocked(el) != *f.Blocked {
				continue
			}
			result = append(result, cloneElement(*el))
		}
		rev = s.Revision
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return result, rev, nil
}

func (e *Engine) mutate(ctx context.Context, id string, expected *model.Revision, fn func(*model.BoardState, *model.Element) error) (model.Element, model.Revision, error) {
	if !model.ValidElementID(id) {
		return model.Element{}, 0, invalid("invalid element ID")
	}
	var result model.Element
	rev, err := e.write(ctx, expected, func(s *model.BoardState, _ BlobStager) error {
		el, err := lookup(s, id)
		if err != nil {
			return err
		}
		if err = fn(s, el); err != nil {
			return err
		}
		el.UpdatedAt = e.nowUTC()
		result = cloneElement(*el)
		return nil
	})
	if err != nil {
		return model.Element{}, 0, err
	}
	return result, rev, nil
}

func validateSingleLines(pairs ...[2]string) error {
	for _, p := range pairs {
		if err := model.ValidateSingleLine(p[0], p[1]); err != nil {
			return err
		}
	}
	return nil
}

func validateLabels(labels []string) error {
	for _, l := range labels {
		if err := model.ValidateSingleLine("label", l); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) Create(ctx context.Context, in model.CreateInput, expected *model.Revision) (model.Element, model.Revision, error) {
	if !model.ValidType(in.Type) || strings.TrimSpace(in.Title) == "" {
		return model.Element{}, 0, invalid("valid type and title required")
	}
	if err := validateSingleLines([2]string{"title", in.Title}, [2]string{"repo", in.Repo}); err != nil {
		return model.Element{}, 0, err
	}
	if err := validateLabels(in.Labels); err != nil {
		return model.Element{}, 0, err
	}
	if in.Priority == "" {
		in.Priority = model.PriorityMedium
	}
	if !model.ValidPriority(in.Priority) {
		return model.Element{}, 0, invalid("invalid priority")
	}
	for _, text := range in.Checklist {
		if strings.TrimSpace(text) == "" {
			return model.Element{}, 0, invalid("empty checklist item")
		}
	}
	rawDeps := make([]string, 0, len(in.BlockedBy))
	for _, dep := range in.BlockedBy {
		if strings.TrimSpace(dep) == "" {
			return model.Element{}, 0, invalid("empty blocker ID")
		}
		rawDeps = append(rawDeps, key(dep))
	}
	var result model.Element
	rev, err := e.write(ctx, expected, func(s *model.BoardState, _ BlobStager) error {
		if len(s.Elements) >= model.MaxElements {
			return model.NewError(model.CodePayloadTooLarge, "element limit reached")
		}
		if s.Counters == nil {
			s.Counters = map[string]uint64{}
		}
		if s.Counters[in.Type] >= 99999999 {
			return invalid("ID counter exhausted")
		}
		n := s.Counters[in.Type] + 1
		id := fmt.Sprintf("%s-%03d", key(in.Type), n)
		if _, err := lookup(s, id); err == nil {
			return model.NewError(model.CodeAlreadyExists, id)
		}
		now := e.nowUTC()
		el := model.Element{
			ID:                 id,
			Type:               in.Type,
			Title:              in.Title,
			Description:        in.Description,
			AcceptanceCriteria: in.AcceptanceCriteria,
			Status:             model.StatusOpen,
			Priority:           in.Priority,
			ParentID:           key(in.ParentID),
			Repo:               in.Repo,
			Labels:             model.NormalizeLabels(in.Labels),
			BlockedBy:          model.UniqueSorted(rawDeps),
			CreatedAt:          now,
			UpdatedAt:          now,
		}
		for _, text := range in.Checklist {
			el.Checklist = append(el.Checklist, model.ChecklistItem{Text: text})
		}
		s.Elements = append(s.Elements, el)
		if err := newGraph(s).validate(); err != nil {
			return err
		}
		s.Counters[in.Type] = n
		result = cloneElement(el)
		return nil
	})
	if err != nil {
		return model.Element{}, 0, err
	}
	return result, rev, nil
}

func set(dst *string, v *string) {
	if v != nil {
		*dst = *v
	}
}

func (e *Engine) Update(ctx context.Context, id string, p model.UpdatePatch, expected *model.Revision) (model.Element, model.Revision, error) {
	if p.Title != nil {
		if strings.TrimSpace(*p.Title) == "" {
			return model.Element{}, 0, invalid("title cannot be empty")
		}
		if err := model.ValidateSingleLine("title", *p.Title); err != nil {
			return model.Element{}, 0, err
		}
	}
	if p.Status != nil && !model.ValidStatus(*p.Status) {
		return model.Element{}, 0, invalid("invalid status")
	}
	if p.Priority != nil && !model.ValidPriority(*p.Priority) {
		return model.Element{}, 0, invalid("invalid priority")
	}
	for field, ptr := range map[string]*string{
		"repo":       p.Repo,
		"assignee":   p.Assignee,
		"branch":     p.Branch,
		"commit_sha": p.CommitSHA,
	} {
		if ptr != nil {
			if err := model.ValidateSingleLine(field, *ptr); err != nil {
				return model.Element{}, 0, err
			}
		}
	}
	if err := validateLabels(p.AddLabels); err != nil {
		return model.Element{}, 0, err
	}
	if err := validateLabels(p.RemoveLabels); err != nil {
		return model.Element{}, 0, err
	}
	if p.Note != nil {
		if strings.TrimSpace(*p.Note) == "" {
			return model.Element{}, 0, invalid("note text required")
		}
		if err := model.ValidateSingleLine("note_author", p.NoteAuthor); err != nil {
			return model.Element{}, 0, err
		}
	}
	return e.mutate(ctx, id, expected, func(s *model.BoardState, el *model.Element) error {
		oldStatus := el.Status
		set(&el.Title, p.Title)
		set(&el.Description, p.Description)
		set(&el.AcceptanceCriteria, p.AcceptanceCriteria)
		set(&el.Status, p.Status)
		set(&el.Priority, p.Priority)
		set(&el.Repo, p.Repo)
		set(&el.Assignee, p.Assignee)
		set(&el.Branch, p.Branch)
		set(&el.CommitSHA, p.CommitSHA)
		if strings.TrimSpace(el.Title) == "" || !model.ValidStatus(el.Status) || !model.ValidPriority(el.Priority) {
			return invalid("invalid title, status, or priority")
		}
		if oldStatus != el.Status {
			g := newGraph(s)
			if (el.Status == model.StatusInProgress || el.Status == model.StatusReview || el.Status == model.StatusDone) && g.blocked(el) {
				return blockedError(el)
			}
			if el.Status == model.StatusCancelled && len(g.dependents[el.ID]) > 0 {
				return model.ErrorWithDetails(model.CodeDependencyConflict, el.ID+" cannot be cancelled while depended on by "+strings.Join(g.dependents[el.ID], ", "), map[string]any{"blocking_ids": slices.Clone(g.dependents[el.ID])})
			}
			if oldStatus == model.StatusDone && el.Status != model.StatusDone {
				var doneDeps []string
				for _, depID := range g.dependents[el.ID] {
					if dep := g.nodes[depID]; dep != nil && dep.Status == model.StatusDone {
						doneDeps = append(doneDeps, depID)
					}
				}
				if len(doneDeps) > 0 {
					return model.ErrorWithDetails(model.CodeDependencyConflict, el.ID+" cannot be reopened while completed dependents rely on it: "+strings.Join(doneDeps, ", "), map[string]any{"blocking_ids": doneDeps})
				}
			}
		}
		if p.ParentID != nil {
			el.ParentID = key(*p.ParentID)
			if err := newGraph(s).validate(); err != nil {
				return err
			}
		}
		labels := model.NormalizeLabels(append(slices.Clone(el.Labels), p.AddLabels...))
		remove := model.NormalizeLabels(p.RemoveLabels)
		el.Labels = slices.DeleteFunc(labels, func(l string) bool { return slices.Contains(remove, l) })
		if len(el.Labels) == 0 {
			el.Labels = nil
		}
		if p.Note != nil {
			e.note(el, p.NoteAuthor, *p.Note)
		}
		return nil
	})
}

func (e *Engine) Delete(ctx context.Context, id string, expected *model.Revision) (model.Revision, error) {
	if !model.ValidElementID(id) {
		return 0, invalid("invalid element ID")
	}
	return e.write(ctx, expected, func(s *model.BoardState, _ BlobStager) error {
		el, err := lookup(s, id)
		if err != nil {
			return err
		}
		g := newGraph(s)
		refs := model.UniqueSorted(append(slices.Clone(g.children[el.ID]), g.dependents[el.ID]...))
		if len(refs) > 0 {
			return model.ErrorWithDetails(model.CodeDependencyConflict, "referenced by "+strings.Join(refs, ", "), map[string]any{"blocking_ids": refs})
		}
		s.Elements = slices.DeleteFunc(s.Elements, func(item model.Element) bool { return strings.EqualFold(item.ID, el.ID) })
		return nil
	})
}

func (e *Engine) Link(ctx context.Context, id, dep string, expected *model.Revision) (model.Element, model.Revision, error) {
	if !model.ValidElementID(id) || !model.ValidElementID(dep) {
		return model.Element{}, 0, invalid("valid element ID and blocker ID required")
	}
	return e.mutate(ctx, id, expected, func(s *model.BoardState, el *model.Element) error {
		blocker, err := lookup(s, dep)
		if err != nil {
			return err
		}
		if strings.EqualFold(el.ID, blocker.ID) {
			return model.NewError(model.CodeDependencyCycle, "cannot link element to itself")
		}
		gBefore := newGraph(s)
		if !gBefore.validParent(el) {
			return model.NewError(model.CodeInvalidParent, "invalid parent for "+el.ID)
		}
		if !gBefore.validParent(blocker) {
			return model.NewError(model.CodeInvalidParent, "invalid parent for "+blocker.ID)
		}
		if err := gBefore.checkAncestry(el.ID, blocker.ID); err != nil {
			return err
		}
		if blocker.Status == model.StatusCancelled {
			return model.NewError(model.CodeDependencyConflict, "cannot depend on cancelled element "+blocker.ID)
		}
		if el.Status == model.StatusDone && blocker.Status != model.StatusDone {
			return blockedError(el)
		}
		el.BlockedBy = model.UniqueSorted(append(el.BlockedBy, blocker.ID))
		return newGraph(s).validate()
	})
}

func (e *Engine) Unlink(ctx context.Context, id, dep string, expected *model.Revision) (model.Element, model.Revision, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(dep) == "" {
		return model.Element{}, 0, invalid("element ID and blocker ID required")
	}
	return e.mutate(ctx, id, expected, func(_ *model.BoardState, el *model.Element) error {
		found := false
		el.BlockedBy = slices.DeleteFunc(el.BlockedBy, func(b string) bool {
			if strings.EqualFold(b, dep) {
				found = true
				return true
			}
			return false
		})
		if !found {
			return missing("link " + key(dep))
		}
		if len(el.BlockedBy) == 0 {
			el.BlockedBy = nil
		}
		return nil
	})
}

func blockedError(el *model.Element) error {
	return model.NewError(model.CodeBlocked, el.ID+" has unfinished blockers")
}

func (e *Engine) note(el *model.Element, author, text string) {
	el.Notes = append(el.Notes, model.Note{
		ID:        fmt.Sprintf("N-%03d", len(el.Notes)+1),
		Author:    author,
		Text:      text,
		CreatedAt: e.nowUTC(),
	})
}

func (e *Engine) Claim(ctx context.Context, id string, in model.ClaimInput, expected *model.Revision) (model.Element, model.Revision, error) {
	if strings.TrimSpace(in.Assignee) == "" {
		return model.Element{}, 0, invalid("assignee required")
	}
	if err := validateSingleLines([2]string{"assignee", in.Assignee}, [2]string{"branch", in.Branch}); err != nil {
		return model.Element{}, 0, err
	}
	if in.Note != "" {
		if strings.TrimSpace(in.Note) == "" {
			return model.Element{}, 0, invalid("note text cannot be empty")
		}
		if err := model.ValidateSingleLine("note_author", in.NoteAuthor); err != nil {
			return model.Element{}, 0, err
		}
	}
	return e.mutate(ctx, id, expected, func(s *model.BoardState, el *model.Element) error {
		if model.IsTerminal(el.Status) {
			return model.NewError(model.CodeDependencyConflict, "cannot claim a terminal element")
		}
		if newGraph(s).blocked(el) {
			return blockedError(el)
		}
		if el.Assignee != "" && el.Assignee != in.Assignee {
			return model.ErrorWithDetails(model.CodeAlreadyClaimed, el.ID+" already assigned", map[string]any{"current_assignee": el.Assignee})
		}
		el.Assignee = in.Assignee
		if in.Branch != "" {
			el.Branch = in.Branch
		}
		if el.Status == model.StatusOpen || el.Status == model.StatusBlocked {
			el.Status = model.StatusInProgress
		}
		if in.Note != "" {
			noteAuthor := in.NoteAuthor
			if noteAuthor == "" {
				noteAuthor = in.Assignee
			}
			e.note(el, noteAuthor, in.Note)
		}
		return nil
	})
}

func (e *Engine) Release(ctx context.Context, id string, in model.ReleaseInput, expected *model.Revision) (model.Element, model.Revision, error) {
	targetStatus := in.Status
	if targetStatus == "" {
		targetStatus = model.StatusOpen
	}
	if targetStatus != model.StatusOpen && targetStatus != model.StatusBlocked {
		return model.Element{}, 0, invalid("release status must be open or blocked")
	}
	if err := model.ValidateSingleLine("assignee", in.Assignee); err != nil {
		return model.Element{}, 0, err
	}
	if in.Note != "" {
		if strings.TrimSpace(in.Note) == "" {
			return model.Element{}, 0, invalid("note text cannot be empty")
		}
		if err := model.ValidateSingleLine("note_author", in.NoteAuthor); err != nil {
			return model.Element{}, 0, err
		}
	}
	return e.mutate(ctx, id, expected, func(_ *model.BoardState, el *model.Element) error {
		if model.IsTerminal(el.Status) {
			return model.NewError(model.CodeDependencyConflict, "cannot release a terminal element")
		}
		if in.Assignee != "" && el.Assignee != in.Assignee {
			return model.ErrorWithDetails(model.CodeAlreadyClaimed, el.ID+" is not claimed by "+in.Assignee, map[string]any{"current_assignee": el.Assignee})
		}
		el.Assignee = ""
		el.Status = targetStatus
		if in.Note != "" {
			noteAuthor := in.NoteAuthor
			if noteAuthor == "" {
				noteAuthor = in.Assignee
			}
			e.note(el, noteAuthor, in.Note)
		}
		return nil
	})
}

func (e *Engine) AddNote(ctx context.Context, id, author, text string, expected *model.Revision) (model.Element, model.Revision, error) {
	if strings.TrimSpace(text) == "" {
		return model.Element{}, 0, invalid("empty note")
	}
	if err := model.ValidateSingleLine("author", author); err != nil {
		return model.Element{}, 0, err
	}
	return e.mutate(ctx, id, expected, func(_ *model.BoardState, el *model.Element) error {
		e.note(el, author, text)
		return nil
	})
}

func (e *Engine) ChecklistOp(ctx context.Context, id string, a model.ChecklistAction, expected *model.Revision) (model.Element, model.Revision, error) {
	switch a.Op {
	case "add":
		if strings.TrimSpace(a.Text) == "" {
			return model.Element{}, 0, invalid("empty checklist item")
		}
	case "done", "undo", "rm":
		if a.Index < 1 {
			return model.Element{}, 0, invalid("checklist index out of range")
		}
	default:
		return model.Element{}, 0, invalid("unknown checklist operation")
	}
	return e.mutate(ctx, id, expected, func(_ *model.BoardState, el *model.Element) error {
		switch a.Op {
		case "add":
			el.Checklist = append(el.Checklist, model.ChecklistItem{Text: a.Text})
		case "done", "undo", "rm":
			if a.Index > len(el.Checklist) {
				return invalid("checklist index out of range")
			}
			i := a.Index - 1
			if a.Op == "rm" {
				el.Checklist = slices.Delete(el.Checklist, i, i+1)
				if len(el.Checklist) == 0 {
					el.Checklist = nil
				}
			} else {
				el.Checklist[i].Done = a.Op == "done"
			}
		}
		return nil
	})
}

func cloneElement(el model.Element) model.Element {
	el.Labels = slices.Clone(el.Labels)
	el.BlockedBy = slices.Clone(el.BlockedBy)
	el.Checklist = slices.Clone(el.Checklist)
	el.Notes = slices.Clone(el.Notes)
	el.Resources = slices.Clone(el.Resources)
	return el
}
