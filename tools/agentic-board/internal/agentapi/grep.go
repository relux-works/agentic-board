package agentapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/relux-works/agentic-board/internal/model"
	"github.com/relux-works/skill-agent-facing-api/agentquery"
)

const (
	// MaxGrepPatternBytes caps regex pattern length before compilation.
	MaxGrepPatternBytes = 1024
	// MaxGrepFileBytes caps individual file resource size searched by grep (256 KiB).
	MaxGrepFileBytes int64 = 256 << 10
	// MaxGrepTotalBlobBytes caps cumulative bytes read from file resources per grep (4 MiB).
	MaxGrepTotalBlobBytes int64 = 4 << 20
)

// validateGlobSyntax validates the entire glob pattern eagerly (Go's filepath.Match
// evaluates lazily and stops before trailing malformed character classes like "?*[").
func validateGlobSyntax(glob string) error {
	if !utf8.ValidString(glob) {
		return filepath.ErrBadPattern
	}
	for i := 0; i < len(glob); {
		switch glob[i] {
		case '\\':
			i++
			if i >= len(glob) {
				return filepath.ErrBadPattern
			}
			_, sz := utf8.DecodeRuneInString(glob[i:])
			i += sz
		case '[':
			start := i
			i++
			if i < len(glob) && glob[i] == '^' {
				i++
			}
			closed := false
			for j := 0; i < len(glob); j++ {
				if glob[i] == ']' && j > 0 {
					i++
					closed = true
					break
				}
				if glob[i] == '\\' {
					i++
					if i >= len(glob) {
						return filepath.ErrBadPattern
					}
				}
				_, sz := utf8.DecodeRuneInString(glob[i:])
				i += sz
			}
			if !closed {
				return filepath.ErrBadPattern
			}
			// Verify Go's exact range/syntax rules on the isolated character class.
			if _, err := filepath.Match(glob[start:i], "x"); err != nil {
				return err
			}
		default:
			_, sz := utf8.DecodeRuneInString(glob[i:])
			i += sz
		}
	}
	_, err := filepath.Match(glob, "")
	return err
}

// ValidateSearchInput validates grep inputs BEFORE board discovery/open so
// malformed invocations fail with exit 2 and zero provider calls.
func ValidateSearchInput(pattern string, opts agentquery.SearchOptions) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, model.NewError(model.CodeInvalidRequest, "grep pattern cannot be empty")
	}
	if len(pattern) > MaxGrepPatternBytes {
		return nil, model.NewError(model.CodeInvalidRequest, fmt.Sprintf("grep pattern exceeds %d bytes", MaxGrepPatternBytes))
	}
	if opts.ContextLines < 0 {
		return nil, model.NewError(model.CodeInvalidRequest, "context lines must be >= 0")
	}
	if opts.FileGlob != "" {
		if err := validateGlobSyntax(opts.FileGlob); err != nil {
			return nil, model.NewError(model.CodeInvalidRequest, fmt.Sprintf("invalid --file glob %q: %v", opts.FileGlob, err))
		}
	}
	re, err := agentquery.CompilePattern(pattern, opts.CaseInsensitive)
	if err != nil {
		return nil, mapAgentQueryErr(err)
	}
	return re, nil
}

func matchesFileGlob(glob, virtualPath string) bool {
	if glob == "" {
		return true
	}
	if ok, _ := filepath.Match(glob, virtualPath); ok {
		return true
	}
	base := path.Base(virtualPath)
	if ok, _ := filepath.Match(glob, base); ok {
		return true
	}
	return false
}

// Search implements agentquery.SearchProvider strictly over model.DataProvider.
func (e *Engine) Search(pattern string, opts agentquery.SearchOptions) ([]agentquery.SearchResult, error) {
	ctx := e.curCtx
	if ctx == nil {
		ctx = context.Background()
	}
	return e.searchWithContext(ctx, pattern, opts)
}

// Grep validates, executes scoped full-text search over model.DataProvider,
// and formats output in JSON (HTML escaping disabled) or sanitized compact mode.
func (e *Engine) Grep(ctx context.Context, pattern string, opts agentquery.SearchOptions, mode agentquery.OutputMode) ([]byte, error) {
	if _, err := ValidateSearchInput(pattern, opts); err != nil {
		return nil, err
	}
	results, err := e.searchWithContext(ctx, pattern, opts)
	if err != nil {
		return nil, err
	}
	if mode == agentquery.LLMReadable {
		return SanitizeCompact(agentquery.FormatSearchCompact(results)), nil
	}
	return EncodeJSONNoEscape(results)
}

func (e *Engine) searchWithContext(ctx context.Context, pattern string, opts agentquery.SearchOptions) ([]agentquery.SearchResult, error) {
	re, err := ValidateSearchInput(pattern, opts)
	if err != nil {
		return nil, err
	}
	if e.provider == nil {
		return nil, model.NewError(model.CodeUnavailable, "board provider is unavailable")
	}
	elements, listRev, err := e.provider.List(ctx, model.ListFilter{})
	if err != nil {
		return nil, err
	}
	// Ensure deterministic element ordering by ID regardless of provider quirks.
	sort.Slice(elements, func(i, j int) bool { return elements[i].ID < elements[j].ID })

	results := make([]agentquery.SearchResult, 0)
	remaining := MaxGrepTotalBlobBytes

	for _, el := range elements {
		// 1. elements/<ID>.md
		elPath := "elements/" + el.ID + ".md"
		if matchesFileGlob(opts.FileGlob, elPath) {
			results = append(results, agentquery.MatchLines(renderElementLines(el), elPath, re, opts.ContextLines)...)
		}

		// 2. elements/<ID>/notes.md
		if len(el.Notes) > 0 {
			notesPath := "elements/" + el.ID + "/notes.md"
			if matchesFileGlob(opts.FileGlob, notesPath) {
				results = append(results, agentquery.MatchLines(renderNoteLines(el.Notes), notesPath, re, opts.ContextLines)...)
			}
		}

		// 3. elements/<ID>/resources.md + eligible file resource payloads
		if len(el.Resources) == 0 {
			continue
		}
		resList := append([]model.Resource(nil), el.Resources...)
		sort.Slice(resList, func(i, j int) bool { return resList[i].Name < resList[j].Name })

		resIndexPath := "elements/" + el.ID + "/resources.md"
		if matchesFileGlob(opts.FileGlob, resIndexPath) {
			results = append(results, agentquery.MatchLines(renderResourceMetaLines(resList), resIndexPath, re, opts.ContextLines)...)
		}

		for _, listed := range resList {
			if remaining <= 0 {
				break
			}
			if listed.Kind != model.ResourceKindFile {
				continue
			}
			if listed.Size < 0 || listed.Size > MaxGrepFileBytes || listed.Size > remaining {
				continue
			}
			vpath := "elements/" + el.ID + "/resources/" + listed.Name
			if !matchesFileGlob(opts.FileGlob, vpath) {
				continue
			}

			gotRes, rc, readRev, err := e.provider.ReadResource(ctx, el.ID, listed.Name)
			if err != nil {
				if rc != nil {
					_ = rc.Close()
				}
				if errors.Is(err, model.ErrNotFound) {
					// Resource deleted concurrently between List and ReadResource: skip cleanly.
					continue
				}
				return nil, err
			}
			data, ok, consumed, readErr := readBoundedTextResource(gotRes, rc, listed, listRev, readRev, remaining)
			remaining -= consumed
			if readErr != nil {
				return nil, readErr
			}
			if !ok {
				continue
			}
			lines := splitLines(string(data))
			results = append(results, agentquery.MatchLines(lines, vpath, re, opts.ContextLines)...)
		}
	}

	return results, nil
}

// readBoundedTextResource enforces AB-CLI-014 snapshot revision consistency,
// per-file 256 KiB cap, aggregate 4 MiB hard cap, and UTF-8/non-binary checks.
// Always closes rc and returns the exact number of bytes consumed from rc.
func readBoundedTextResource(
	gotRes model.Resource,
	rc io.ReadCloser,
	listed model.Resource,
	listRev, readRev model.Revision,
	remaining int64,
) (data []byte, ok bool, consumed int64, err error) {
	if rc != nil {
		defer rc.Close()
	}
	if readRev != listRev {
		return nil, false, 0, nil
	}
	if gotRes.Kind != model.ResourceKindFile || gotRes.SHA256 != listed.SHA256 {
		return nil, false, 0, nil
	}
	if gotRes.Size < 0 || gotRes.Size > MaxGrepFileBytes || gotRes.Size > remaining {
		return nil, false, 0, nil
	}
	if rc == nil {
		if gotRes.Size == 0 {
			return nil, true, 0, nil
		}
		return nil, false, 0, nil
	}
	capBytes := MaxGrepFileBytes
	if remaining < capBytes {
		capBytes = remaining
	}
	raw, readErr := io.ReadAll(io.LimitReader(rc, capBytes))
	consumed = int64(len(raw))
	if readErr != nil {
		return nil, false, consumed, model.WrapError(model.CodeStorageError, "read resource content", readErr)
	}
	if int64(len(raw)) != gotRes.Size {
		return nil, false, consumed, nil
	}
	if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		return nil, false, consumed, nil
	}
	return raw, true, consumed, nil
}

func renderElementLines(el model.Element) []string {
	lines := []string{
		fmt.Sprintf("id: %s", el.ID),
		fmt.Sprintf("type: %s", el.Type),
		fmt.Sprintf("title: %s", el.Title),
		fmt.Sprintf("status: %s", el.Status),
		fmt.Sprintf("priority: %s", el.Priority),
	}
	if el.ParentID != "" {
		lines = append(lines, "parent_id: "+el.ParentID)
	}
	if el.Repo != "" {
		lines = append(lines, "repo: "+el.Repo)
	}
	if el.Assignee != "" {
		lines = append(lines, "assignee: "+el.Assignee)
	}
	if el.Branch != "" {
		lines = append(lines, "branch: "+el.Branch)
	}
	if el.CommitSHA != "" {
		lines = append(lines, "commit_sha: "+el.CommitSHA)
	}
	if len(el.Labels) > 0 {
		lines = append(lines, "labels: "+strings.Join(el.Labels, ", "))
	}
	if len(el.BlockedBy) > 0 {
		lines = append(lines, "blocked_by: "+strings.Join(el.BlockedBy, ", "))
	}
	if el.Description != "" {
		lines = append(lines, "description:")
		lines = append(lines, splitLines(el.Description)...)
	}
	if el.AcceptanceCriteria != "" {
		lines = append(lines, "acceptance_criteria:")
		lines = append(lines, splitLines(el.AcceptanceCriteria)...)
	}
	for _, item := range el.Checklist {
		mark := "[ ]"
		if item.Done {
			mark = "[x]"
		}
		lines = append(lines, fmt.Sprintf("checklist: %s %s", mark, item.Text))
	}
	return lines
}

func renderNoteLines(notes []model.Note) []string {
	var lines []string
	for _, n := range notes {
		ts := formatTS(n.CreatedAt)
		for _, part := range splitLines(n.Text) {
			lines = append(lines, fmt.Sprintf("[%s] %s: %s", ts, n.Author, part))
		}
	}
	return lines
}

func renderResourceMetaLines(resources []model.Resource) []string {
	lines := make([]string, 0, len(resources))
	for _, r := range resources {
		parts := []string{r.Name, "(" + r.Kind + ")"}
		if r.URI != "" {
			parts = append(parts, r.URI)
		}
		if r.Description != "" {
			parts = append(parts, strings.ReplaceAll(r.Description, "\n", " "))
		}
		lines = append(lines, strings.Join(parts, " "))
	}
	return lines
}

func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	return strings.Split(text, "\n")
}
