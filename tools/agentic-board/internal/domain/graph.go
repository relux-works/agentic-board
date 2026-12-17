package domain

import (
	"context"
	"errors"
	"slices"
	"sort"

	"github.com/relux-works/agentic-board/internal/model"
)

type graph struct {
	ids                            []string
	nodes                          map[string]*model.Element
	blockers, dependents, children map[string][]string
}

func newGraph(s *model.BoardState) *graph {
	g := &graph{
		nodes:      map[string]*model.Element{},
		blockers:   map[string][]string{},
		dependents: map[string][]string{},
		children:   map[string][]string{},
	}
	for i := range s.Elements {
		el := &s.Elements[i]
		id := key(el.ID)
		g.ids = append(g.ids, id)
		g.nodes[id] = el
		if el.ParentID != "" {
			p := key(el.ParentID)
			g.children[p] = append(g.children[p], id)
		}
		for _, b := range el.BlockedBy {
			g.blockers[id] = append(g.blockers[id], key(b))
		}
		g.blockers[id] = model.UniqueSorted(g.blockers[id])
	}
	slices.Sort(g.ids)
	for _, id := range g.ids {
		for _, b := range g.blockers[id] {
			g.dependents[b] = append(g.dependents[b], id)
		}
	}
	return g
}

func (g *graph) blocked(el *model.Element) bool {
	for _, id := range g.blockers[key(el.ID)] {
		if b := g.nodes[id]; b == nil || b.Status != model.StatusDone {
			return true
		}
	}
	return false
}

func (g *graph) validParent(el *model.Element) bool {
	if el.ParentID == "" {
		return true
	}
	p := g.nodes[key(el.ParentID)]
	return p != nil && model.AllowedParent(el.Type, p.Type)
}

// Nil-safe and cycle-bounded parent ancestry walk (safe even on damaged boards).
func (g *graph) ancestor(id, ancestor string) bool {
	cur := g.nodes[key(id)]
	if cur == nil {
		return false
	}
	want := key(ancestor)
	visited := map[string]bool{key(id): true}
	for p := key(cur.ParentID); p != ""; {
		if p == want {
			return true
		}
		if visited[p] {
			return false
		}
		visited[p] = true
		parent := g.nodes[p]
		if parent == nil {
			return false
		}
		p = key(parent.ParentID)
	}
	return false
}

func (g *graph) checkAncestry(id, blocker string) error {
	if g.ancestor(id, blocker) || g.ancestor(blocker, id) {
		return model.NewError(model.CodeDependencyConflict, "dependency within hierarchy: "+id+" and "+blocker)
	}
	return nil
}

func (g *graph) validate() error {
	for _, id := range g.ids {
		if !g.validParent(g.nodes[id]) {
			return model.NewError(model.CodeInvalidParent, "invalid parent for "+id)
		}
	}
	for _, id := range g.ids {
		el := g.nodes[id]
		for _, b := range g.blockers[id] {
			if b == "" {
				return invalid("empty blocker ID")
			}
			blocker := g.nodes[b]
			if blocker == nil {
				return missing(b)
			}
			if b == id {
				return model.ErrorWithDetails(model.CodeDependencyCycle, "dependency cycle", map[string]any{"cycles": g.cycles()})
			}
			if err := g.checkAncestry(id, b); err != nil {
				return err
			}
			if blocker.Status == model.StatusCancelled {
				return model.NewError(model.CodeDependencyConflict, "cannot depend on cancelled element "+b)
			}
			if el.Status == model.StatusDone && blocker.Status != model.StatusDone {
				return blockedError(el)
			}
		}
	}
	if cycles := g.cycles(); len(cycles) > 0 {
		return model.ErrorWithDetails(model.CodeDependencyCycle, "dependency cycle", map[string]any{"cycles": cycles})
	}
	return nil
}

// Tarjan's low-link search reports every cyclic strongly connected component,
// including single-element components with a self-edge.
func (g *graph) cycles() []model.Cycle {
	cycles := []model.Cycle{}
	index, low := map[string]int{}, map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	next := 0
	var visit func(string)
	visit = func(id string) {
		next++
		index[id] = next
		low[id] = next
		stack = append(stack, id)
		onStack[id] = true
		for _, b := range g.blockers[id] {
			if g.nodes[b] == nil {
				continue
			}
			if index[b] == 0 {
				visit(b)
				low[id] = min(low[id], low[b])
			} else if onStack[b] {
				low[id] = min(low[id], index[b])
			}
		}
		if low[id] != index[id] {
			return
		}
		var members []string
		for {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[n] = false
			members = append(members, n)
			if n == id {
				break
			}
		}
		if len(members) > 1 || slices.Contains(g.blockers[id], id) {
			cycles = append(cycles, g.describeCycle(members))
		}
	}
	for _, id := range g.ids {
		if index[id] == 0 {
			visit(id)
		}
	}
	sort.Slice(cycles, func(i, j int) bool { return cycles[i].Members[0] < cycles[j].Members[0] })
	return cycles
}

func (g *graph) describeCycle(members []string) model.Cycle {
	slices.Sort(members)
	inside := map[string]bool{}
	for _, id := range members {
		inside[id] = true
	}
	c := model.Cycle{Members: members, Chain: []string{}, Edges: []model.Edge{}}
	for _, id := range members {
		for _, b := range g.blockers[id] {
			if inside[b] {
				c.Edges = append(c.Edges, model.Edge{BlockedID: id, BlockerID: b})
			}
		}
	}
	start := members[0]
	visited := map[string]bool{}
	var chain func(string) bool
	chain = func(id string) bool {
		visited[id] = true
		c.Chain = append(c.Chain, id)
		for _, b := range g.blockers[id] {
			if b == start {
				c.Chain = append(c.Chain, start)
				return true
			}
			if inside[b] && !visited[b] && chain(b) {
				return true
			}
		}
		c.Chain = c.Chain[:len(c.Chain)-1]
		return false
	}
	chain(start)
	return c
}

func (g *graph) scope(id string) (map[string]bool, error) {
	scope := map[string]bool{}
	if id == "" {
		for _, n := range g.ids {
			scope[n] = true
		}
		return scope, nil
	}
	el := g.nodes[id]
	if el == nil {
		return nil, missing(id)
	}
	hierarchy := el.Type == model.TypeEpic || el.Type == model.TypeStory
	pending := []string{id}
	scope[id] = true
	for len(pending) > 0 {
		n := pending[0]
		pending = pending[1:]
		add := func(ids []string) {
			for _, v := range ids {
				if !scope[v] && g.nodes[v] != nil {
					scope[v] = true
					pending = append(pending, v)
				}
			}
		}
		if hierarchy {
			add(g.children[n])
		} else {
			add(g.blockers[n])
			add(g.dependents[n])
		}
	}
	return scope, nil
}

func (g *graph) problems(scope map[string]bool) []model.Problem {
	out := []model.Problem{}
	for _, id := range g.ids {
		if scope != nil && !scope[id] {
			continue
		}
		for _, b := range g.blockers[id] {
			el := g.nodes[b]
			add := func(reason string) { out = append(out, model.Problem{ElementID: id, TargetID: b, Reason: reason}) }
			if el == nil {
				add("dangling")
				continue
			}
			if scope != nil && !scope[b] {
				add("out_of_scope")
			}
			if el.Status == model.StatusCancelled {
				add("cancelled_blocker")
			}
			if g.nodes[id].Status == model.StatusDone && !model.IsTerminal(el.Status) {
				add("done_with_active_blocker")
			}
		}
	}
	return out
}

func (g *graph) plan(opts model.PlanOptions) (model.Plan, error) {
	scope, err := g.scope(key(opts.ScopeID))
	if err != nil {
		return model.Plan{}, err
	}
	p := model.Plan{
		ScopeID:      key(opts.ScopeID),
		Active:       opts.Active,
		Phases:       []model.PlanPhase{},
		CriticalPath: []string{},
		Cycles:       g.cycles(),
		Problems:     g.problems(scope),
	}
	p.Usable = len(p.Cycles) == 0 && len(p.Problems) == 0
	// Exclude all global SCC cycle members AND their transitive dependents from
	// scheduled phases and critical path, even when a cycle crosses scope bounds.
	unschedulable := map[string]bool{}
	var q []string
	for _, c := range p.Cycles {
		for _, m := range c.Members {
			if !unschedulable[m] {
				unschedulable[m] = true
				q = append(q, m)
			}
		}
	}
	for len(q) > 0 {
		n := q[0]
		q = q[1:]
		for _, dep := range g.dependents[n] {
			if !unschedulable[dep] {
				unschedulable[dep] = true
				q = append(q, dep)
			}
		}
	}
	degree := map[string]int{}
	eligibleTotal := 0
	for _, id := range g.ids {
		el := g.nodes[id]
		if !scope[id] || (opts.Active && model.IsTerminal(el.Status)) {
			continue
		}
		// Pure container nodes (epic/story with children and no explicit dependency edges)
		// are omitted from phases; containers with dependency edges are retained so
		// constraints are never silently dropped.
		if (el.Type == model.TypeEpic || el.Type == model.TypeStory) && len(g.children[id]) > 0 &&
			len(g.blockers[id]) == 0 && len(g.dependents[id]) == 0 {
			continue
		}
		eligibleTotal++
		if unschedulable[id] {
			continue
		}
		degree[id] = 0
	}
	var wave []string
	for _, id := range g.ids {
		if _, ok := degree[id]; !ok {
			continue
		}
		for _, b := range g.blockers[id] {
			if _, ok := degree[b]; ok {
				degree[id]++
			}
		}
		if degree[id] == 0 {
			wave = append(wave, id)
		}
	}
	p.TotalElements = eligibleTotal
	var order []string
	for len(wave) > 0 {
		slices.Sort(wave)
		phase := model.PlanPhase{Phase: len(p.Phases) + 1, Elements: []model.Element{}}
		var next []string
		for _, id := range wave {
			item := cloneElement(*g.nodes[id])
			if opts.Active && len(item.BlockedBy) > 0 {
				var activeBlockers []string
				for _, b := range item.BlockedBy {
					if target := g.nodes[key(b)]; target == nil || target.Status != model.StatusDone {
						activeBlockers = append(activeBlockers, b)
					}
				}
				item.BlockedBy = activeBlockers
			}
			phase.Elements = append(phase.Elements, item)
			order = append(order, id)
			for _, d := range g.dependents[id] {
				if _, ok := degree[d]; ok {
					degree[d]--
					if degree[d] == 0 {
						next = append(next, d)
					}
				}
			}
		}
		p.Phases = append(p.Phases, phase)
		wave = next
	}
	p.TotalPhases = len(p.Phases)
	length := map[string]int{}
	successor := map[string]string{}
	start := ""
	for i := len(order) - 1; i >= 0; i-- {
		id := order[i]
		length[id] = 1
		for _, d := range g.dependents[id] {
			if length[d] > 0 && length[d]+1 > length[id] {
				length[id] = length[d] + 1
				successor[id] = d
			}
		}
		if length[id] > length[start] || length[id] == length[start] && id < start {
			start = id
		}
	}
	for n := start; n != ""; n = successor[n] {
		p.CriticalPath = append(p.CriticalPath, n)
	}
	return p, nil
}

func (e *Engine) Plan(ctx context.Context, opts model.PlanOptions) (model.Plan, model.Revision, error) {
	if opts.ScopeID != "" && !model.ValidElementID(opts.ScopeID) {
		return model.Plan{}, 0, invalid("invalid scope element ID")
	}
	var (
		p   model.Plan
		rev model.Revision
	)
	err := e.backend.View(ctx, func(s *model.BoardState, _ BlobReader) error {
		var err error
		p, err = newGraph(s).plan(opts)
		if err != nil {
			return err
		}
		rev = s.Revision
		return nil
	})
	if err != nil {
		return model.Plan{}, 0, err
	}
	return p, rev, nil
}

func (e *Engine) Frontier(ctx context.Context, opts model.FrontierOptions) ([]model.FrontierItem, model.Revision, error) {
	if opts.Type != "" && !model.ValidType(opts.Type) {
		return nil, 0, invalid("invalid type filter")
	}
	items := []model.FrontierItem{}
	var rev model.Revision
	err := e.backend.View(ctx, func(s *model.BoardState, _ BlobReader) error {
		g := newGraph(s)
		p, err := g.plan(model.PlanOptions{Active: true})
		if err != nil {
			return err
		}
		critical := map[string]bool{}
		for _, id := range p.CriticalPath {
			critical[id] = true
		}
		for _, id := range g.ids {
			el := g.nodes[id]
			if model.IsTerminal(el.Status) || g.blocked(el) || !opts.IncludeAssigned && el.Assignee != "" ||
				opts.Type != "" && el.Type != opts.Type || opts.Repo != "" && el.Repo != opts.Repo {
				continue
			}
			if el.Type != model.TypeTask && el.Type != model.TypeBug && !(el.Type == model.TypeStory && len(g.children[id]) == 0) {
				continue
			}
			item := model.FrontierItem{Element: cloneElement(*el), OnCriticalPath: critical[id]}
			for _, d := range g.dependents[id] {
				if !model.IsTerminal(g.nodes[d].Status) {
					item.BlocksCount++
				}
			}
			items = append(items, item)
		}
		sort.Slice(items, func(i, j int) bool {
			a, b := items[i], items[j]
			if x, y := model.PriorityRank(a.Element.Priority), model.PriorityRank(b.Element.Priority); x != y {
				return x < y
			}
			if a.OnCriticalPath != b.OnCriticalPath {
				return a.OnCriticalPath
			}
			return a.Element.ID < b.Element.ID
		})
		rev = s.Revision
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return items, rev, nil
}

func (e *Engine) Diagnose(ctx context.Context) (model.DiagnoseReport, error) {
	var report model.DiagnoseReport
	err := e.backend.View(ctx, func(s *model.BoardState, b BlobReader) error {
		g := newGraph(s)
		report = model.DiagnoseReport{
			Revision: s.Revision,
			Cycles:   g.cycles(),
			Problems: g.problems(nil),
			Warnings: []model.Problem{},
		}
		for _, id := range g.ids {
			el := g.nodes[id]
			if !g.validParent(el) {
				report.Problems = append(report.Problems, model.Problem{ElementID: id, TargetID: el.ParentID, Reason: "invalid_parent"})
			}
			if el.Status == model.StatusInProgress && el.Assignee == "" {
				report.Warnings = append(report.Warnings, model.Problem{ElementID: id, Reason: "in_progress_without_assignee"})
			}
			for _, r := range el.Resources {
				if r.Kind != model.ResourceKindFile {
					continue
				}
				if !model.ValidSHA256(r.SHA256) {
					report.Problems = append(report.Problems, model.Problem{ElementID: id, TargetID: r.Name, Reason: "corrupt_blob"})
					continue
				}
				data, err := readBytes(ctx, b, r.SHA256)
				if err != nil {
					if errors.Is(err, model.ErrNotFound) {
						report.Problems = append(report.Problems, model.Problem{ElementID: id, TargetID: r.Name, Reason: "missing_blob"})
						continue
					}
					if errors.Is(err, model.ErrInvalidResource) || errors.Is(err, model.ErrStorageError) || errors.Is(err, model.ErrPayloadTooLarge) {
						report.Problems = append(report.Problems, model.Problem{ElementID: id, TargetID: r.Name, Reason: "corrupt_blob"})
						continue
					}
					return err
				}
				if int64(len(data)) != r.Size || digest(data) != r.SHA256 {
					report.Problems = append(report.Problems, model.Problem{ElementID: id, TargetID: r.Name, Reason: "corrupt_blob"})
				}
			}
		}
		report.Healthy = len(report.Problems) == 0 && len(report.Cycles) == 0
		return nil
	})
	if err != nil {
		return model.DiagnoseReport{}, err
	}
	return report, nil
}
