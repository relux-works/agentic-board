package agentapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/relux-works/agentic-board/internal/domain"
	"github.com/relux-works/agentic-board/internal/model"
	"github.com/relux-works/skill-agent-facing-api/agentquery"
)

// MutateOptions configures Layer-3 mutation execution.
type MutateOptions struct {
	Mode           agentquery.OutputMode
	DryRun         bool
	Confirm        bool
	ExplicitAuthor string // --author flag or AGENTIC_BOARD_AUTHOR env (precedes claim/release by and $USER)
	DefaultAuthor  string // final fallback author (including $USER)
	Expected       *model.Revision
}

// MutationOutcome is the serialized per-statement result of `m`, preserving
// agentquery.MutationResult fields plus typed domain error details.
type MutationOutcome struct {
	Ok      bool                       `json:"ok"`
	Result  any                        `json:"result,omitempty"`
	Errors  []agentquery.MutationError `json:"errors,omitempty"`
	Details map[string]any             `json:"details,omitempty"`
}

// Engine executes Agent-Facing API queries, mutations, and scoped grep purely
// over model.DataProvider. One Engine is single-threaded per CLI invocation.
type Engine struct {
	provider           model.DataProvider
	schema             *agentquery.Schema[model.Element]
	mutationNames      map[string]bool
	mutationPositional map[string]int

	// Per-call execution state (never shared across concurrent callers).
	curCtx             context.Context
	curItems           []model.Element
	curRev             model.Revision
	curItemsLoaded     bool
	curExpected        *model.Revision
	curReadErr         error
	curMutErr          error
	curMutRev          model.Revision
	curDryEngine       *domain.Engine
	curDryBaseRev      model.Revision
	curDryCountersAuth bool
	explicitAuthor     string
	defaultAuthor      string
}

func (e *Engine) wrapRead(fn agentquery.OperationHandler[model.Element]) agentquery.OperationHandler[model.Element] {
	return func(ctx agentquery.OperationContext[model.Element]) (any, error) {
		e.curReadErr = nil
		res, err := fn(ctx)
		if err != nil {
			e.curReadErr = err
			return nil, err
		}
		return res, nil
	}
}

// New constructs an Engine bound to provider (which may be nil for offline
// validation or pure schema()/guide() metadata queries).
func New(provider model.DataProvider) *Engine {
	e := &Engine{provider: provider}
	e.schema = e.buildSchema()
	return e
}

// Schema returns the underlying agentquery.Schema for inspection/testing.
func (e *Engine) Schema() *agentquery.Schema[model.Element] { return e.schema }

// ParseOutputMode parses --format values ("compact", "llm", "json").
func ParseOutputMode(raw string) (agentquery.OutputMode, error) {
	switch strings.ToLower(raw) {
	case "compact", "llm":
		return agentquery.LLMReadable, nil
	case "json":
		return agentquery.HumanReadable, nil
	default:
		return 0, model.NewError(model.CodeInvalidRequest, fmt.Sprintf("unknown format %q: use json, compact, or llm", raw))
	}
}

// SanitizeCompact neutralizes raw terminal control runes (C0 except \n/\t, DEL,
// and C1 U+0080..U+009F) so untrusted content cannot inject ANSI ESC sequences.
func SanitizeCompact(data []byte) []byte {
	s := string(data)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\t' {
			b.WriteRune(r)
			continue
		}
		if r == '\r' || r == 0x7f || unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return []byte(b.String())
}

// EncodeJSONNoEscape marshals v to compact JSON with HTML escaping disabled
// (preserving literal <, >, & per AB-CLI-006).
func EncodeJSONNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// exitSeverity ranks exit codes deterministically: 1 > 3 > 4 > 2 > 0.
func exitSeverity(code int) int {
	switch code {
	case 1:
		return 4
	case 3:
		return 3
	case 4:
		return 2
	case 2:
		return 1
	default:
		return 0
	}
}

func pickHigherError(current, next error) error {
	if next == nil {
		return current
	}
	if current == nil {
		return next
	}
	if exitSeverity(model.ExitCode(next)) > exitSeverity(model.ExitCode(current)) {
		return next
	}
	return current
}

func mapAgentQueryErr(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := model.AsError(err); ok {
		return err
	}
	var pe *agentquery.ParseError
	if errors.As(err, &pe) {
		return model.NewError(model.CodeInvalidRequest, pe.Error())
	}
	var ae *agentquery.Error
	if errors.As(err, &ae) {
		switch ae.Code {
		case agentquery.ErrNotFound:
			return model.NewError(model.CodeNotFound, ae.Message).WithDetails(ae.Details)
		case agentquery.ErrForbidden:
			return model.NewError(model.CodeForbidden, ae.Message).WithDetails(ae.Details)
		case agentquery.ErrConflict, agentquery.ErrPrecondition:
			return model.NewError(model.CodeRevisionConflict, ae.Message).WithDetails(ae.Details)
		case agentquery.ErrInternal:
			return model.NewError(model.CodeStorageError, ae.Message).WithDetails(ae.Details)
		default:
			return model.NewError(model.CodeInvalidRequest, ae.Message).WithDetails(ae.Details)
		}
	}
	return err
}

func errorObjectForStmt(err error) map[string]any {
	if me, ok := model.AsError(err); ok {
		obj := map[string]any{
			"code":    me.Code,
			"message": me.Message,
		}
		if len(me.Details) > 0 {
			obj["details"] = me.Details
		}
		return map[string]any{"error": obj}
	}
	var ae *agentquery.Error
	if errors.As(err, &ae) {
		obj := map[string]any{
			"code":    ae.Code,
			"message": ae.Message,
		}
		if len(ae.Details) > 0 {
			obj["details"] = ae.Details
		}
		return map[string]any{"error": obj}
	}
	return map[string]any{
		"error": map[string]any{
			"code":    model.CodeStorageError,
			"message": err.Error(),
		},
	}
}

func validateNoDuplicateKeys(stmt agentquery.Statement) error {
	seen := make(map[string]bool, len(stmt.Args))
	for _, a := range stmt.Args {
		if a.Key == "" {
			continue
		}
		if seen[a.Key] {
			return model.NewError(model.CodeInvalidRequest, fmt.Sprintf("duplicate argument %q in %s()", a.Key, stmt.Operation))
		}
		seen[a.Key] = true
	}
	return nil
}

// ValidateQuery parses and validates a Layer-1 `q` DSL string across ALL
// statements before execution (read-only isolation + duplicate-key check).
func (e *Engine) ValidateQuery(input string) (*agentquery.Query, error) {
	if strings.TrimSpace(input) == "" {
		return nil, model.NewError(model.CodeInvalidRequest, "query cannot be empty")
	}
	ast, err := e.schema.Parse(input)
	if err != nil {
		return nil, mapAgentQueryErr(err)
	}
	for _, stmt := range ast.Statements {
		if e.mutationNames[stmt.Operation] {
			return nil, model.NewError(model.CodeInvalidRequest, fmt.Sprintf("mutation %q is not allowed in q; use m instead", stmt.Operation))
		}
		if err := validateNoDuplicateKeys(stmt); err != nil {
			return nil, err
		}
	}
	return ast, nil
}

// IsPureMetadataQuery reports whether every statement in input is a pure
// metadata read (`schema` or `guide`) requiring no board provider.
func (e *Engine) IsPureMetadataQuery(input string) bool {
	ast, err := e.ValidateQuery(input)
	if err != nil || len(ast.Statements) == 0 {
		return false
	}
	for _, stmt := range ast.Statements {
		if stmt.Operation != "schema" && stmt.Operation != "guide" {
			return false
		}
	}
	return true
}

// normalizeBracketListArgs converts unquoted JSON string-array arguments such
// as `checks=["a", "b"]` into canonical quoted string literals before parsing
// via agentquery v1.8.0 (whose tokenizer does not define `[` / `]` tokens).
// Quoted string literals are never modified.
func normalizeBracketListArgs(input string) (string, error) {
	if !strings.ContainsRune(input, '[') {
		return input, nil
	}
	var out strings.Builder
	out.Grow(len(input) + 16)
	inStr := false
	for i := 0; i < len(input); {
		ch := input[i]
		if inStr {
			out.WriteByte(ch)
			if ch == '\\' && i+1 < len(input) {
				i++
				out.WriteByte(input[i])
			} else if ch == '"' {
				inStr = false
			}
			i++
			continue
		}
		if ch == '"' {
			inStr = true
			out.WriteByte(ch)
			i++
			continue
		}
		if ch == '[' && precededByNamedEquals(input[:i]) {
			end, err := findMatchingBracket(input, i)
			if err != nil {
				return "", err
			}
			raw := input[i : end+1]
			if !utf8.ValidString(raw) {
				return "", model.NewError(model.CodeInvalidRequest, "array argument must be valid UTF-8")
			}
			var items []string
			dec := json.NewDecoder(strings.NewReader(raw))
			if err := dec.Decode(&items); err != nil {
				return "", model.NewError(model.CodeInvalidRequest, "array argument must be a JSON array of strings")
			}
			if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
				return "", model.NewError(model.CodeInvalidRequest, "invalid trailing content in array argument")
			}
			if items == nil {
				items = []string{}
			}
			canon, err := EncodeJSONNoEscape(items)
			if err != nil {
				return "", model.WrapError(model.CodeInvalidRequest, "encode array argument", err)
			}
			out.WriteString(strconv.Quote(string(canon)))
			i = end + 1
			continue
		}
		out.WriteByte(ch)
		i++
	}
	return out.String(), nil
}

func precededByNamedEquals(prefix string) bool {
	j := len(prefix) - 1
	for j >= 0 && (prefix[j] == ' ' || prefix[j] == '\t' || prefix[j] == '\n' || prefix[j] == '\r') {
		j--
	}
	if j < 0 || prefix[j] != '=' {
		return false
	}
	j--
	for j >= 0 && (prefix[j] == ' ' || prefix[j] == '\t' || prefix[j] == '\n' || prefix[j] == '\r') {
		j--
	}
	if j < 0 {
		return false
	}
	c := prefix[j]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func findMatchingBracket(input string, start int) (int, error) {
	inStr := false
	for i := start + 1; i < len(input); i++ {
		ch := input[i]
		if inStr {
			if ch == '\\' && i+1 < len(input) {
				i++
				continue
			}
			if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '[':
			return 0, model.NewError(model.CodeInvalidRequest, "nested arrays are not supported")
		case ']':
			return i, nil
		}
	}
	return 0, model.NewError(model.CodeInvalidRequest, "unterminated '[' array argument")
}

// ValidateMutation parses and validates a Layer-3 `m` DSL string across ALL
// statements before execution (write-only isolation, reserved dry_run,
// duplicate-key refusal, positional bounds, and destructive --confirm check).
func (e *Engine) ValidateMutation(input string, opts MutateOptions) (*agentquery.Query, error) {
	if strings.TrimSpace(input) == "" {
		return nil, model.NewError(model.CodeInvalidRequest, "mutation cannot be empty")
	}
	normalized, err := normalizeBracketListArgs(input)
	if err != nil {
		return nil, err
	}
	ast, err := e.schema.Parse(normalized)
	if err != nil {
		return nil, mapAgentQueryErr(err)
	}
	for _, stmt := range ast.Statements {
		if !e.mutationNames[stmt.Operation] {
			return nil, model.NewError(model.CodeInvalidRequest, fmt.Sprintf("read operation %q is not allowed in m; use q instead", stmt.Operation))
		}
		if err := validateNoDuplicateKeys(stmt); err != nil {
			return nil, err
		}
		for _, a := range stmt.Args {
			if a.Key == "dry_run" {
				return nil, model.NewError(model.CodeInvalidRequest, "dry_run is reserved for the CLI --dry-run flag")
			}
		}
		if !opts.Confirm && !opts.DryRun && e.schema.IsMutationDestructive(stmt.Operation) {
			return nil, model.NewError(model.CodeInvalidRequest, fmt.Sprintf("destructive mutation %q requires --confirm (or --dry-run to preview)", stmt.Operation))
		}
	}
	return ast, nil
}

func (e *Engine) fieldOrderForStmt(stmt agentquery.Statement) []string {
	if len(stmt.Fields) == 0 {
		if stmt.Operation == "frontier" {
			return []string{"id", "type", "title", "status", "priority", "repo", "assignee", "on_critical_path", "blocks_count"}
		}
		return []string{"id", "type", "title", "status", "priority", "assignee"}
	}
	var out []string
	seen := map[string]bool{}
	for _, name := range stmt.Fields {
		expanded, err := e.schema.ResolveField(name)
		if err != nil {
			continue
		}
		for _, f := range expanded {
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	return out
}

func (e *Engine) formatQueryCompact(stmts []agentquery.Statement, results []any) ([]byte, error) {
	if len(results) == 1 {
		b, err := formatSingleCompactNoEscape(results[0], e.fieldOrderForStmt(stmts[0]))
		if err != nil {
			return nil, err
		}
		return SanitizeCompact(b), nil
	}
	var combined bytes.Buffer
	for i, res := range results {
		if i > 0 {
			combined.WriteByte('\n')
		}
		part, err := formatSingleCompactNoEscape(res, e.fieldOrderForStmt(stmts[i]))
		if err != nil {
			return nil, err
		}
		combined.Write(bytes.TrimRight(part, "\n"))
		combined.WriteByte('\n')
	}
	return SanitizeCompact(combined.Bytes()), nil
}

func formatSingleCompactNoEscape(res any, fieldOrder []string) ([]byte, error) {
	switch v := res.(type) {
	case []map[string]any, []any:
		return agentquery.FormatCompact(v, fieldOrder)
	case map[string]any:
		if _, hasErr := v["error"]; hasErr {
			return EncodeJSONNoEscape(v)
		}
		// Keep structured nested objects (plan, schema, guide, summary, resources) as clean JSON if nested.
		for _, val := range v {
			switch val.(type) {
			case map[string]any, []map[string]any, []any, model.Plan, []model.Resource, []agentquery.GuideTopic, agentquery.GuideTOC:
				return EncodeJSONNoEscape(v)
			}
		}
		return agentquery.FormatCompact(v, fieldOrder)
	default:
		return EncodeJSONNoEscape(v)
	}
}

// Query parses, validates, and executes a Layer-1 `q` DSL string, returning
// formatted output bytes (even on per-statement errors) and any typed error.
func (e *Engine) Query(ctx context.Context, input string, mode agentquery.OutputMode) ([]byte, error) {
	ast, err := e.ValidateQuery(input)
	if err != nil {
		return nil, err
	}
	e.curCtx = ctx
	e.curItems = nil
	e.curRev = 0
	e.curItemsLoaded = false

	results := make([]any, 0, len(ast.Statements))
	var batchErr error

	for _, stmt := range ast.Statements {
		res, stmtErr := e.execSingleReadStmt(stmt)
		if stmtErr != nil {
			mapped := mapAgentQueryErr(stmtErr)
			batchErr = pickHigherError(batchErr, mapped)
			results = append(results, errorObjectForStmt(stmtErr))
			continue
		}
		results = append(results, res)
	}

	var payload any
	if len(results) == 1 {
		payload = results[0]
	} else {
		payload = results
	}

	var out []byte
	if mode == agentquery.LLMReadable {
		out, err = e.formatQueryCompact(ast.Statements, results)
	} else {
		out, err = EncodeJSONNoEscape(payload)
	}
	if err != nil {
		return nil, err
	}
	return out, batchErr
}

// execSingleReadStmt executes one validated read statement via agentquery's
// Schema while capturing typed errors before framework stringification.
func (e *Engine) execSingleReadStmt(stmt agentquery.Statement) (any, error) {
	switch stmt.Operation {
	case "schema":
		if len(stmt.Args) > 0 {
			return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "schema takes no arguments"}
		}
		return e.schema.QueryAST(&agentquery.Query{Statements: []agentquery.Statement{stmt}})
	case "guide":
		return e.execGuideStmt(stmt)
	default:
		e.curReadErr = nil
		res, err := e.schema.QueryAST(&agentquery.Query{Statements: []agentquery.Statement{stmt}})
		if err != nil {
			return nil, err
		}
		if e.curReadErr != nil {
			return nil, e.curReadErr
		}
		return res, nil
	}
}

func (e *Engine) execGuideStmt(stmt agentquery.Statement) (any, error) {
	var want string
	for _, a := range stmt.Args {
		switch a.Key {
		case "":
			if want != "" {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "guide accepts at most one topic"}
			}
			want = a.Value
		case "topic":
			if want != "" {
				return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "guide topic provided twice"}
			}
			want = a.Value
		default:
			return nil, &agentquery.Error{Code: agentquery.ErrValidation, Message: "unknown argument " + strconv.Quote(a.Key) + " for guide"}
		}
	}
	res, err := e.schema.QueryAST(&agentquery.Query{Statements: []agentquery.Statement{stmt}})
	if err != nil {
		return nil, err
	}
	if m, ok := res.(map[string]any); ok {
		if _, hasErr := m["error"]; hasErr {
			toc := e.schema.GuideTOC()
			avail := make([]string, 0, len(toc.Topics))
			for _, t := range toc.Topics {
				avail = append(avail, t.Topic)
			}
			return nil, &agentquery.Error{
				Code:    agentquery.ErrNotFound,
				Message: fmt.Sprintf("unknown guide topic %q", want),
				Details: map[string]any{"available_topics": avail},
			}
		}
	}
	return res, nil
}

func injectDryRunAST(ast *agentquery.Query) {
	for i := range ast.Statements {
		ast.Statements[i].Args = append(ast.Statements[i].Args, agentquery.Arg{Key: "dry_run", Value: "true"})
	}
}

func (e *Engine) checkPositionalBounds(stmt agentquery.Statement) *agentquery.MutationError {
	maxPos := e.mutationPositional[stmt.Operation]
	posCount := 0
	for _, a := range stmt.Args {
		if a.Key != "" {
			continue
		}
		posCount++
		if posCount > maxPos {
			return &agentquery.MutationError{
				Field:   fmt.Sprintf("$%d", posCount),
				Message: fmt.Sprintf("unexpected positional argument %q for %s", a.Value, stmt.Operation),
				Code:    agentquery.ErrUnexpectedArgument,
			}
		}
	}
	return nil
}

// Mutate parses, validates, and executes a Layer-3 `m` DSL string sequentially
// with fail-stop batching, chained CAS --if-match advancement, dry-run AST
// injection, and destructive --confirm enforcement.
func (e *Engine) Mutate(ctx context.Context, input string, opts MutateOptions) ([]byte, error) {
	ast, err := e.ValidateMutation(input, opts)
	if err != nil {
		return nil, err
	}
	if opts.DryRun {
		injectDryRunAST(ast)
	}

	e.curCtx = ctx
	e.curItems = nil
	e.curRev = 0
	e.curItemsLoaded = false
	e.curDryEngine = nil
	e.curDryBaseRev = 0
	e.curDryCountersAuth = false
	e.explicitAuthor = opts.ExplicitAuthor
	e.defaultAuthor = opts.DefaultAuthor

	var currentExpected *model.Revision
	if opts.Expected != nil {
		revCopy := *opts.Expected
		currentExpected = &revCopy
	}

	outcomes := make([]MutationOutcome, len(ast.Statements))
	var batchErr error
	failedAt := -1

	for i, stmt := range ast.Statements {
		if posErr := e.checkPositionalBounds(stmt); posErr != nil {
			outcomes[i] = MutationOutcome{Ok: false, Errors: []agentquery.MutationError{*posErr}}
			batchErr = model.NewError(model.CodeInvalidRequest, posErr.Message)
			failedAt = i
			break
		}

		e.curExpected = currentExpected
		e.curMutErr = nil
		e.curMutRev = 0

		rawRes, execErr := e.schema.QueryAST(&agentquery.Query{Statements: []agentquery.Statement{stmt}})
		if execErr != nil {
			mapped := mapAgentQueryErr(execErr)
			outcomes[i] = MutationOutcome{
				Ok:     false,
				Errors: []agentquery.MutationError{{Code: model.CodeInvalidRequest, Message: execErr.Error()}},
			}
			batchErr = mapped
			failedAt = i
			break
		}

		mr, ok := rawRes.(agentquery.MutationResult)
		if !ok {
			outcomes[i] = MutationOutcome{
				Ok:     false,
				Errors: []agentquery.MutationError{{Code: model.CodeStorageError, Message: "unexpected mutation response type"}},
			}
			batchErr = model.NewError(model.CodeStorageError, "unexpected mutation response type")
			failedAt = i
			break
		}

		if mr.Ok {
			outcomes[i] = MutationOutcome{Ok: true, Result: mr.Result}
			// Advance CAS expected revision strictly on non-dry-run success.
			if !opts.DryRun && currentExpected != nil && e.curMutRev > 0 {
				*currentExpected = e.curMutRev
			}
			continue
		}

		// Statement failed: enrich with typed model.Error & details (never advance CAS, never retry).
		outcome := MutationOutcome{Ok: false, Errors: mr.Errors}
		if e.curMutErr != nil {
			mapped := mapAgentQueryErr(e.curMutErr)
			batchErr = mapped
			if me, ok := model.AsError(mapped); ok {
				outcome.Errors = []agentquery.MutationError{{
					Code:    me.Code,
					Message: me.Message,
				}}
				if len(me.Details) > 0 {
					outcome.Details = me.Details
				}
			}
		} else {
			// Layer-1 framework validation failure (REQUIRED / INVALID_VALUE / UNKNOWN_ARGUMENT / UNEXPECTED_ARGUMENT).
			msg := "mutation validation failed"
			if len(mr.Errors) > 0 {
				msg = mr.Errors[0].Message
			}
			batchErr = model.NewError(model.CodeInvalidRequest, msg)
		}
		outcomes[i] = outcome
		failedAt = i
		break
	}

	if failedAt >= 0 {
		for j := failedAt + 1; j < len(ast.Statements); j++ {
			outcomes[j] = MutationOutcome{
				Ok: false,
				Errors: []agentquery.MutationError{{
					Code:    "SKIPPED",
					Message: "skipped after earlier failure",
				}},
			}
		}
	}

	var payload any
	if opts.Mode == agentquery.LLMReadable {
		compact := make([]map[string]any, len(outcomes))
		for i, o := range outcomes {
			compact[i] = compactMutationOutcome(ast.Statements[i].Operation, o)
		}
		if len(compact) == 1 {
			payload = compact[0]
		} else {
			payload = compact
		}
	} else {
		if len(outcomes) == 1 {
			payload = outcomes[0]
		} else {
			payload = outcomes
		}
	}
	out, encErr := EncodeJSONNoEscape(payload)
	if encErr != nil {
		return nil, encErr
	}
	if opts.Mode == agentquery.LLMReadable {
		out = SanitizeCompact(out)
	}
	return out, batchErr
}

// compactMutationOutcome distills a MutationOutcome for --format compact / llm
// into a minimal per-step receipt (ok, op, id, status, revision) without
// echoing full element descriptions, checklists, resources, or note histories.
func compactMutationOutcome(op string, outcome MutationOutcome) map[string]any {
	if !outcome.Ok {
		rec := map[string]any{
			"ok":     false,
			"op":     op,
			"errors": outcome.Errors,
		}
		if len(outcome.Details) > 0 {
			rec["details"] = outcome.Details
		}
		return rec
	}
	res, ok := outcome.Result.(map[string]any)
	if !ok {
		return map[string]any{"ok": true, "op": op}
	}
	if dry, _ := res["dry_run"].(bool); dry {
		rec := map[string]any{
			"ok":      true,
			"dry_run": true,
			"op":      op,
		}
		for _, k := range []string{"id", "type", "title", "status", "by", "blocked_by", "author", "name", "revision"} {
			if v, exists := res[k]; exists && v != "" {
				rec[k] = v
			}
		}
		return rec
	}
	if el, hasEl := res["element"].(model.Element); hasEl {
		rec := map[string]any{
			"ok":       true,
			"op":       op,
			"id":       el.ID,
			"status":   el.Status,
			"revision": res["revision"],
		}
		switch op {
		case "create":
			rec["title"] = el.Title
		case "claim":
			if el.Assignee != "" {
				rec["assignee"] = el.Assignee
			}
		}
		return rec
	}
	if delID, hasDel := res["deleted"].(string); hasDel {
		return map[string]any{
			"ok":       true,
			"op":       op,
			"id":       delID,
			"revision": res["revision"],
		}
	}
	if remName, hasRem := res["removed"].(string); hasRem {
		return map[string]any{
			"ok":       true,
			"op":       op,
			"id":       res["element_id"],
			"name":     remName,
			"revision": res["revision"],
		}
	}
	return map[string]any{"ok": true, "op": op, "revision": res["revision"]}
}
