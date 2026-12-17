package model

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestClosedSentinelErrorsAndMappings(t *testing.T) {
	cases := []struct {
		code   string
		sent   *Error
		status int
		exit   int
	}{
		{CodeInvalidRequest, ErrInvalidRequest, http.StatusBadRequest, 2},
		{CodeInvalidParent, ErrInvalidParent, http.StatusBadRequest, 2},
		{CodeInvalidResource, ErrInvalidResource, http.StatusBadRequest, 2},
		{CodeUnauthorized, ErrUnauthorized, http.StatusUnauthorized, 3},
		{CodeForbidden, ErrForbidden, http.StatusForbidden, 3},
		{CodeNotFound, ErrNotFound, http.StatusNotFound, 4},
		{CodeAlreadyExists, ErrAlreadyExists, http.StatusConflict, 4},
		{CodeAlreadyClaimed, ErrAlreadyClaimed, http.StatusConflict, 4},
		{CodeBlocked, ErrBlocked, http.StatusConflict, 4},
		{CodeDependencyCycle, ErrDependencyCycle, http.StatusConflict, 4},
		{CodeDependencyConflict, ErrDependencyConflict, http.StatusConflict, 4},
		{CodeRevisionConflict, ErrRevisionConflict, http.StatusPreconditionFailed, 4},
		{CodePayloadTooLarge, ErrPayloadTooLarge, http.StatusRequestEntityTooLarge, 1},
		{CodeStorageError, ErrStorageError, http.StatusInternalServerError, 1},
		{CodeTransportError, ErrTransportError, http.StatusInternalServerError, 1},
		{CodeUnavailable, ErrUnavailable, http.StatusServiceUnavailable, 1},
		{CodeUnusablePlan, ErrUnusablePlan, http.StatusInternalServerError, 1},
		{CodeUnhealthyBoard, ErrUnhealthyBoard, http.StatusInternalServerError, 1},
	}
	if len(cases) != len(AllErrorCodes) {
		t.Fatalf("tested %d error codes, want %d", len(cases), len(AllErrorCodes))
	}
	cause := errors.New("root cause")
	for _, tc := range cases {
		err := WrapError(tc.code, "msg", cause)
		if !errors.Is(err, tc.sent) {
			t.Fatalf("errors.Is(%v, %v) = false", err, tc.sent)
		}
		if !errors.Is(err, cause) {
			t.Fatalf("errors.Is(%v, cause) = false", err)
		}
		if errors.Is(err, ErrForbidden) && tc.code != CodeForbidden {
			t.Fatalf("false positive sentinel match for %s", tc.code)
		}
		me, ok := AsError(err)
		if !ok || me.Code != tc.code {
			t.Fatalf("AsError(%v) = (%v, %v)", err, me, ok)
		}
		if got := HTTPStatus(tc.code); got != tc.status {
			t.Fatalf("HTTPStatus(%s) = %d, want %d", tc.code, got, tc.status)
		}
		if got := ExitCode(err); got != tc.exit {
			t.Fatalf("ExitCode(%s) = %d, want %d", tc.code, got, tc.exit)
		}
	}
	if ExitCode(nil) != 0 || ExitCode(errors.New("plain")) != 1 {
		t.Fatal("unexpected fallback exit code")
	}
}

func TestValidationAndStrictJSON(t *testing.T) {
	if !ValidElementID("TASK-001") || !ValidElementID("bug-99999999") {
		t.Fatal("rejected valid element ID")
	}
	for _, bad := range []string{"", "TASK-0", "TASK-000", "TASK-100000000", "TASK-261126-abc123", "FOO-001"} {
		if ValidElementID(bad) {
			t.Fatalf("accepted invalid element ID %q", bad)
		}
	}
	if _, _, ok := ParseCanonicalElementID("TASK-1"); ok {
		t.Fatal("accepted non-canonical unpadded ID")
	}
	if prefix, n, ok := ParseCanonicalElementID("TASK-001"); !ok || prefix != "TASK" || n != 1 {
		t.Fatalf("rejected canonical ID: %q %d %v", prefix, n, ok)
	}

	for _, bad := range []string{"", " foo", "foo ", "../a", "/a", "a/", "a\\b", "a//b", "a/./b", "a\x00b", "a\x1bb"} {
		if err := ValidateResourceName(bad); !errors.Is(err, ErrInvalidResource) {
			t.Fatalf("ValidateResourceName(%q) = %v, want ErrInvalidResource", bad, err)
		}
	}
	if err := ValidateResourceName("docs/API Contract.md"); err != nil {
		t.Fatalf("ValidateResourceName valid failed: %v", err)
	}
	if err := ValidateResourceDescription(strings.Repeat("a", MaxResourceDescriptionBytes+1)); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("expected oversized description refusal, got %v", err)
	}
	if err := ValidateResourceDescription("bad\x1b[31m"); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("expected ESC description refusal, got %v", err)
	}

	for _, bad := range []string{"", " https://example.com", "https://example.com\n", "javascript:alert(1)", "data:text/plain,hi", "C:foo", "file://", "https://", "/abs/path", "../rel", "a/./b", "a//b"} {
		if err := ValidateLinkURI(bad); !errors.Is(err, ErrInvalidResource) {
			t.Fatalf("ValidateLinkURI(%q) = %v, want ErrInvalidResource", bad, err)
		}
	}
	for _, good := range []string{"https://example.com/spec", "http://127.0.0.1:8080/x", "file:///tmp/spec.md", "docs/api-contract.md"} {
		if err := ValidateLinkURI(good); err != nil {
			t.Fatalf("ValidateLinkURI(%q) failed: %v", good, err)
		}
	}

	// Strict JSON decoding: reject exact duplicate, case-folded duplicate, non-canonical key, unknown field, trailing token, null.
	type sample struct {
		Elements []string          `json:"elements"`
		Blobs    map[string][]byte `json:"blobs,omitempty"`
	}
	for _, bad := range []string{
		`null`,
		`[]`,
		`{"elements":["a"],"elements":[]}`,
		`{"elements":["a"],"Elements":[]}`,
		`{"Elements":["a"]}`,
		`{"unknown":1}`,
		`{"elements":[]} {}`,
		`{"elements":[],"blobs":{"TASK-001/a":"AQ==","TASK-001/a":"Ag=="}}`,
	} {
		var dst sample
		if err := DecodeStrictJSONObject([]byte(bad), &dst, map[string]bool{"blobs": true}); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("DecodeStrictJSONObject(%s) = %v, want ErrInvalidRequest", bad, err)
		}
	}
	// Distinct-case keys inside blobs map MUST succeed.
	var okDst sample
	if err := DecodeStrictJSONObject([]byte(`{"elements":["a"],"blobs":{"TASK-001/docs/file":"AQ==","TASK-001/docs/FILE":"Ag=="}}`), &okDst, map[string]bool{"blobs": true}); err != nil {
		t.Fatalf("case-distinct blobs rejected: %v", err)
	}
	if len(okDst.Blobs) != 2 {
		t.Fatalf("unexpected blobs: %+v", okDst.Blobs)
	}
	// Unicode case-folding struct keys (e.g. U+017F Latin small letter long s 'ſ' folding to 's') MUST be rejected!
	var statusDst struct {
		Status string `json:"status"`
	}
	for _, badUni := range []string{
		`{"statu` + "\u017f" + `":"done"}`,
		`{"status":"open","statu` + "\u017f" + `":"done"}`,
	} {
		if err := DecodeStrictJSONObject([]byte(badUni), &statusDst, nil); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("DecodeStrictJSONObject(%q) = %v, want ErrInvalidRequest", badUni, err)
		}
	}

	// ValidateBoardStateStructure enforces checklist, note, and single-line structural invariants matching Import.
	validState := func() *BoardState {
		return &BoardState{
			Project:       "demo",
			SchemaVersion: SchemaVersion,
			Counters:      map[string]uint64{"task": 1},
			Elements: []Element{{
				ID: "TASK-001", Type: TypeTask, Title: "ok", Status: StatusOpen, Priority: PriorityMedium,
			}},
		}
	}
	if err := ValidateBoardStateStructure(validState()); err != nil {
		t.Fatalf("valid state failed: %v", err)
	}
	for name, mutate := range map[string]func(*BoardState){
		"empty-checklist": func(s *BoardState) { s.Elements[0].Checklist = []ChecklistItem{{Text: "   "}} },
		"empty-note":      func(s *BoardState) { s.Elements[0].Notes = []Note{{ID: "N-1", Author: "a", Text: " \t "}} },
		"multiline-title": func(s *BoardState) { s.Elements[0].Title = "line1\nline2" },
		"multiline-label": func(s *BoardState) { s.Elements[0].Labels = []string{"bad\nlabel"} },
		"multiline-author": func(s *BoardState) {
			s.Elements[0].Notes = []Note{{ID: "N-1", Author: "bad\nauthor", Text: "ok"}}
		},
		"noncanonical-parent": func(s *BoardState) {
			s.Elements[0].ParentID = "epic-001"
		},
		"noncanonical-blocker": func(s *BoardState) {
			s.Elements[0].BlockedBy = []string{"task-002"}
		},
	} {
		st := validState()
		mutate(st)
		if err := ValidateBoardStateStructure(st); !errors.Is(err, ErrStorageError) {
			t.Fatalf("ValidateBoardStateStructure(%s) = %v, want ErrStorageError", name, err)
		}
	}
}

// Dedicated single-purpose mutation kill tests with unique MUTATION_KILL markers.

func TestMutKill_Model_AllowedParentEpic(t *testing.T) {
	if AllowedParent(TypeEpic, TypeEpic) {
		t.Fatalf("MUTATION_KILL:model-allowed-parent-epic epic must not allow a parent")
	}
}

func TestMutKill_Model_AllowedParentStory(t *testing.T) {
	if AllowedParent(TypeStory, TypeTask) {
		t.Fatalf("MUTATION_KILL:model-allowed-parent-story story must not allow task parent")
	}
}

func TestMutKill_Model_AllowedParentTask(t *testing.T) {
	if AllowedParent(TypeTask, TypeTask) {
		t.Fatalf("MUTATION_KILL:model-allowed-parent-task task must not allow task parent")
	}
}

func TestMutKill_Model_ValidElementIDZero(t *testing.T) {
	if ValidElementID("TASK-000") {
		t.Fatalf("MUTATION_KILL:model-valid-element-id-zero TASK-000 must be rejected")
	}
}

func TestMutKill_Model_BlobDigestGrammar(t *testing.T) {
	if ValidSHA256(strings.Repeat("A", 64)) || ValidSHA256("abcd") {
		t.Fatalf("MUTATION_KILL:model-blob-digest-grammar non-canonical uppercase/short SHA256 accepted")
	}
}

func TestMutKill_Model_ResourceNameWhitespace(t *testing.T) {
	if err := ValidateResourceName(" file.txt "); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("MUTATION_KILL:model-resource-name-whitespace leading/trailing space must be rejected, got %v", err)
	}
}

func TestMutKill_Model_ResourceNameTraversal(t *testing.T) {
	// path.Clean("..") == "..", so this isolates the explicit dot-segment check!
	if err := ValidateResourceName(".."); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("MUTATION_KILL:model-resource-name-traversal dot-dot traversal must be rejected, got %v", err)
	}
}

func TestMutKill_Model_LinkURISchemeSmuggling(t *testing.T) {
	if err := ValidateLinkURI("javascript:alert(1)"); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("MUTATION_KILL:model-link-uri-scheme-smuggling colon in first segment must be rejected, got %v", err)
	}
}

func TestMutKill_Model_LinkURIDotSegments(t *testing.T) {
	if err := ValidateLinkURI("../secret.md"); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("MUTATION_KILL:model-link-uri-dot-segments relative dot-dot link must be rejected, got %v", err)
	}
}

func TestDecodeStrictJSONObjectScannerEdges(t *testing.T) {
	type payload struct {
		Type  string            `json:"type"`
		Title string            `json:"title"`
		Blobs map[string][]byte `json:"blobs,omitempty"`
	}
	// Escaped quotes and even/odd backslash runs in string values decode cleanly.
	var okDst payload
	if err := DecodeStrictJSONObject([]byte(`{"type":"task","title":"a\\\"b\\\\","blobs":{"TASK-001/a":"YWJj"}}`), &okDst, map[string]bool{"blobs": true}); err != nil {
		t.Fatalf("valid escaped payload rejected: %v", err)
	}
	if okDst.Title != `a\"b\\` || string(okDst.Blobs["TASK-001/a"]) != "abc" {
		t.Fatalf("unexpected decoded payload: %+v", okDst)
	}
	// Invalid UTF-8 in string value or map key, Unicode-escaped duplicate keys,
	// duplicate case-sensitive blob keys, trailing comma, trailing token MUST fail.
	for _, raw := range []string{
		"{\"type\":\"task\",\"title\":\"bad\xff\"}",
		"{\"type\":\"task\",\"blobs\":{\"bad\xff\":\"YQ==\"}}",
		`{"type":"task","\u0074ype":"bug"}`,
		`{"type":"task","blobs":{"A":"YQ==","A":"Yg=="}}`,
		`{"type":"task",}`,
		`{"type":"task"} {}`,
		`{"type":"task","title":"unterminated`,
	} {
		var dst payload
		if err := DecodeStrictJSONObject([]byte(raw), &dst, map[string]bool{"blobs": true}); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("invalid strict JSON %q = %v, want ErrInvalidRequest", raw, err)
		}
	}
	// Non-vacuous nesting depth boundary test using map[string]any (no unknown-field masking):
	// depth 60 objects & arrays succeed, while depth 65 objects & arrays fail!
	okObj := strings.Repeat(`{"a":`, 60) + `1` + strings.Repeat(`}`, 60)
	overObj := strings.Repeat(`{"a":`, 65) + `1` + strings.Repeat(`}`, 65)
	okArr := `{"a":` + strings.Repeat(`[`, 60) + `1` + strings.Repeat(`]`, 60) + `}`
	overArr := `{"a":` + strings.Repeat(`[`, 65) + `1` + strings.Repeat(`]`, 65) + `}`
	var anyDst map[string]any
	if err := DecodeStrictJSONObject([]byte(okObj), &anyDst, nil); err != nil {
		t.Fatalf("valid depth-60 object rejected: %v", err)
	}
	anyDst = nil
	if err := DecodeStrictJSONObject([]byte(okArr), &anyDst, nil); err != nil {
		t.Fatalf("valid depth-60 array rejected: %v", err)
	}
	anyDst = nil
	if err := DecodeStrictJSONObject([]byte(overObj), &anyDst, nil); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("depth-65 object = %v, want ErrInvalidRequest", err)
	}
	anyDst = nil
	if err := DecodeStrictJSONObject([]byte(overArr), &anyDst, nil); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("depth-65 array = %v, want ErrInvalidRequest", err)
	}
}

func TestMutKill_Model_StrictJSONUTF8(t *testing.T) {
	var dst struct {
		Title string `json:"title"`
	}
	if err := DecodeStrictJSONObject([]byte("{\"title\":\"bad\xff\"}"), &dst, nil); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:model-strict-json-utf8 invalid UTF-8 byte accepted: %v", err)
	}
}

func TestMutKill_Model_ExitCodeOK(t *testing.T) {
	if code := ExitCode(nil); code != 0 {
		t.Fatalf("MUTATION_KILL:model-exit-code-ok got %d, want 0", code)
	}
}

func TestMutKill_Model_ExitCodeInternal(t *testing.T) {
	if code := ExitCode(NewError(CodeStorageError, "io")); code != 1 {
		t.Fatalf("MUTATION_KILL:model-exit-code-internal got %d, want 1", code)
	}
}

func TestMutKill_Model_ExitCodeValidation(t *testing.T) {
	if code := ExitCode(NewError(CodeInvalidRequest, "bad")); code != 2 {
		t.Fatalf("MUTATION_KILL:model-exit-code-validation got %d, want 2", code)
	}
}

func TestMutKill_Model_StrictJSONCaseFold(t *testing.T) {
	var dst struct {
		Status string `json:"status"`
	}
	if err := DecodeStrictJSONObject([]byte(`{"Status":"open"}`), &dst, nil); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:model-strict-json-casefold non-canonical uppercase key must be rejected, got %v", err)
	}
	if err := DecodeStrictJSONObject([]byte(`{"statu`+"\u017f"+`":"done"}`), &dst, nil); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:model-strict-json-casefold unicode-folded key must be rejected, got %v", err)
	}
}

func TestMutKill_Model_ExitCodeAuth(t *testing.T) {
	if code := ExitCode(NewError(CodeUnauthorized, "denied")); code != 3 {
		t.Fatalf("MUTATION_KILL:model-exit-code-auth got %d, want 3", code)
	}
}

func TestMutKill_Model_ExitCodeConflict(t *testing.T) {
	if code := ExitCode(NewError(CodeRevisionConflict, "stale")); code != 4 {
		t.Fatalf("MUTATION_KILL:model-exit-code-conflict got %d, want 4", code)
	}
}

func TestMutKill_Model_ManifestSchemaVersion(t *testing.T) {
	s := &BoardState{Project: "demo", SchemaVersion: SchemaVersion + 1, Counters: map[string]uint64{}, Elements: []Element{}}
	if err := ValidateBoardStateStructure(s); !errors.Is(err, ErrStorageError) {
		t.Fatalf("MUTATION_KILL:model-manifest-schema-version unsupported schema version accepted: %v", err)
	}
}

func TestMutKill_Model_ManifestRequiredCollections(t *testing.T) {
	s := &BoardState{Project: "demo", SchemaVersion: SchemaVersion, Counters: nil, Elements: nil}
	if err := ValidateBoardStateStructure(s); !errors.Is(err, ErrStorageError) {
		t.Fatalf("MUTATION_KILL:model-manifest-required-collections nil collections accepted: %v", err)
	}
}

func FuzzValidateElementID(f *testing.F) {
	for _, seed := range []string{"", "TASK-001", "TASK-000", "epic-1", "BUG-99999999", "TASK-100000000", "STORY-010"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, id string) {
		valid := ValidElementID(id)
		_, n, canonical := ParseCanonicalElementID(id)
		if canonical && (!valid || n < 1 || id != strings.ToUpper(id)) {
			t.Fatalf("invariant violation for %q: valid=%v canonical=%v n=%d", id, valid, canonical, n)
		}
	})
}

func FuzzValidateResourceName(f *testing.F) {
	for _, seed := range []string{"", "a", "docs/api.md", "../escape", " lead", "a//b", "a/./b", "a\\b", "x\x00y", strings.Repeat("a", 256)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		err := ValidateResourceName(name)
		if err == nil {
			if name == "" || len(name) > 255 || strings.TrimSpace(name) != name || strings.Contains(name, "..") && (name == ".." || strings.HasPrefix(name, "../") || strings.HasSuffix(name, "/..") || strings.Contains(name, "/../")) || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") {
				t.Fatalf("accepted unsafe resource name %q", name)
			}
		} else if !errors.Is(err, ErrInvalidResource) {
			t.Fatalf("non-ErrInvalidResource error for %q: %v", name, err)
		}
	})
}

func FuzzValidateLinkURI(f *testing.F) {
	for _, seed := range []string{"", "https://example.com/a", "http://127.0.0.1", "file:///tmp/a", "file://", "javascript:alert(1)", "docs/spec.md", "../escape", " a ", strings.Repeat("a", 2049)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		err := ValidateLinkURI(raw)
		if err == nil {
			if raw == "" || len(raw) > 2048 || strings.TrimSpace(raw) != raw {
				t.Fatalf("accepted unsafe URI %q", raw)
			}
			if !strings.Contains(raw, "://") && (strings.HasPrefix(raw, "/") || strings.Contains(raw, "\\")) {
				t.Fatalf("accepted unsafe relative URI %q", raw)
			}
		} else if !errors.Is(err, ErrInvalidResource) {
			t.Fatalf("non-ErrInvalidResource error for %q: %v", raw, err)
		}
	})
}
