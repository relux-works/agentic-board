package model

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	AllTypes      = []string{TypeEpic, TypeStory, TypeTask, TypeBug}
	AllStatuses   = []string{StatusOpen, StatusInProgress, StatusReview, StatusBlocked, StatusDone, StatusCancelled}
	AllPriorities = []string{PriorityLow, PriorityMedium, PriorityHigh, PriorityCritical}

	projectIDRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	elementIDRE = regexp.MustCompile(`^(EPIC|STORY|TASK|BUG)-([0-9]{1,8})$`)
	sha256RE    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func ValidProjectID(id string) bool { return projectIDRE.MatchString(id) }
func ValidSHA256(s string) bool     { return sha256RE.MatchString(s) }
func ValidType(t string) bool       { return slices.Contains(AllTypes, t) }
func ValidStatus(s string) bool     { return slices.Contains(AllStatuses, s) }
func ValidPriority(p string) bool   { return slices.Contains(AllPriorities, p) }
func IsTerminal(s string) bool      { return s == StatusDone || s == StatusCancelled }

func ValidElementID(id string) bool {
	m := elementIDRE.FindStringSubmatch(strings.ToUpper(id))
	if m == nil {
		return false
	}
	n, err := strconv.ParseUint(m[2], 10, 64)
	return err == nil && n >= 1 && n <= 99999999
}

// ParseCanonicalElementID validates an element ID is canonical uppercase
// (zero-padded to at least 3 digits, e.g. TASK-001) and returns prefix and ordinal.
func ParseCanonicalElementID(id string) (prefix string, ordinal uint64, ok bool) {
	m := elementIDRE.FindStringSubmatch(id)
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.ParseUint(m[2], 10, 64)
	if err != nil || n < 1 || n > 99999999 {
		return "", 0, false
	}
	if id != fmt.Sprintf("%s-%03d", m[1], n) {
		return "", 0, false
	}
	return m[1], n, true
}

func PriorityRank(p string) int {
	switch p {
	case PriorityCritical:
		return 0
	case PriorityHigh:
		return 1
	case PriorityMedium, "":
		return 2
	case PriorityLow:
		return 3
	default:
		return 4
	}
}

// ValidateSingleLine rejects invalid UTF-8, NUL, raw ESC, CR, or LF in
// single-line metadata fields.
func ValidateSingleLine(field, value string) error {
	if !utf8.ValidString(value) {
		return NewError(CodeInvalidRequest, field+" must be valid UTF-8")
	}
	for _, r := range value {
		if r == 0 || r == 0x1b || r == '\r' || r == '\n' {
			return NewError(CodeInvalidRequest, field+" contains disallowed control characters")
		}
	}
	return nil
}

// ValidateResourceName ensures a clean POSIX relative path with no traversal,
// leading/trailing whitespace, leading/trailing slash, backslash, or control characters.
func ValidateResourceName(name string) error {
	if name == "" || len(name) > 255 || !utf8.ValidString(name) {
		return NewError(CodeInvalidResource, "resource name must be a non-empty UTF-8 relative path")
	}
	if strings.TrimSpace(name) != name {
		return NewError(CodeInvalidResource, "resource name must not have leading or trailing whitespace")
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "\\") {
		return NewError(CodeInvalidResource, "resource name must be a clean relative POSIX path")
	}
	for _, r := range name {
		if r == 0 || unicode.IsControl(r) {
			return NewError(CodeInvalidResource, "resource name contains control characters")
		}
	}
	parts := strings.Split(name, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return NewError(CodeInvalidResource, "resource name must not contain empty or dot path segments")
		}
	}
	if path.Clean(name) != name {
		return NewError(CodeInvalidResource, "resource name is not canonical")
	}
	return nil
}

// ValidateResourceDescription bounds resource descriptions to fit safely inside
// HTTP wire header budgets and forbids NUL/ESC characters.
func ValidateResourceDescription(desc string) error {
	if len(desc) > MaxResourceDescriptionBytes || !utf8.ValidString(desc) {
		return NewError(CodeInvalidResource, "resource description must be valid UTF-8 within size limit")
	}
	for _, r := range desc {
		if r == 0 || r == 0x1b {
			return NewError(CodeInvalidResource, "resource description contains disallowed control characters")
		}
	}
	return nil
}

// ValidateLinkURI validates a link attachment target (http/https/file URI or clean repo-relative path).
func ValidateLinkURI(raw string) error {
	if raw == "" || len(raw) > 2048 || !utf8.ValidString(raw) {
		return NewError(CodeInvalidResource, "link target must be non-empty UTF-8")
	}
	if strings.TrimSpace(raw) != raw {
		return NewError(CodeInvalidResource, "link target must not have leading or trailing whitespace")
	}
	if strings.ContainsFunc(raw, func(r rune) bool { return r == 0 || unicode.IsControl(r) }) {
		return NewError(CodeInvalidResource, "link target contains control characters")
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "file") {
			return NewError(CodeInvalidResource, "link URI scheme must be http, https, or file")
		}
		if (u.Scheme == "http" || u.Scheme == "https") && u.Host == "" {
			return NewError(CodeInvalidResource, "http/https link requires a host")
		}
		if u.Scheme == "file" && u.Path == "" {
			return NewError(CodeInvalidResource, "file link requires a path")
		}
		return nil
	}
	// Repo-relative POSIX path link
	if strings.HasPrefix(raw, "/") || strings.HasSuffix(raw, "/") || strings.Contains(raw, "\\") {
		return NewError(CodeInvalidResource, "relative link must be a clean POSIX relative path")
	}
	parts := strings.Split(raw, "/")
	if strings.Contains(parts[0], ":") {
		return NewError(CodeInvalidResource, "relative link must not contain a scheme or colon in first segment")
	}
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return NewError(CodeInvalidResource, "relative link must not contain empty or dot path segments")
		}
	}
	return nil
}

func NormalizeLabels(labels []string) []string {
	if len(labels) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(labels))
	out := make([]string, 0, len(labels))
	for _, l := range labels {
		l = strings.TrimSpace(strings.ToLower(l))
		if l != "" && !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil
	}
	return out
}

func UniqueSorted(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	cp := append([]string(nil), in...)
	sort.Strings(cp)
	out := make([]string, 0, len(cp))
	for _, s := range cp {
		if len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}

// AllowedParent checks hierarchy rules:
// epic: no parent; story: optional epic; task/bug: optional story or epic.
func AllowedParent(childType, parentType string) bool {
	if parentType == "" {
		return true
	}
	switch childType {
	case TypeEpic:
		return false
	case TypeStory:
		return parentType == TypeEpic
	case TypeTask, TypeBug:
		return parentType == TypeStory || parentType == TypeEpic
	default:
		return false
	}
}

// ValidateBoardStateStructure validates that a loaded or committed BoardState
// has non-null required collections, supported schema version, valid project
// ID, valid counters, and structurally complete element/resource records.
// It intentionally allows DAG-level issues (cycles, dangling blockers, invalid
// parent references) so Diagnose and Unlink can inspect and repair damaged
// boards, while failing closed on structurally incomplete manifests before
// serving or authorizing garbage collection.
func ValidateBoardStateStructure(s *BoardState) error {
	if s == nil {
		return NewError(CodeStorageError, "nil board state")
	}
	if !ValidProjectID(s.Project) {
		return NewError(CodeStorageError, "invalid project ID in board manifest")
	}
	if s.SchemaVersion != SchemaVersion {
		return NewError(CodeStorageError, "unsupported board schema version")
	}
	if s.Counters == nil || s.Elements == nil {
		return NewError(CodeStorageError, "board manifest missing required counters or elements")
	}
	if len(s.Elements) > MaxElements {
		return NewError(CodeStorageError, "board manifest exceeds element limit")
	}
	for t, n := range s.Counters {
		if !ValidType(t) || n > 99999999 {
			return NewError(CodeStorageError, "invalid counter in board manifest")
		}
	}
	seenIDs := make(map[string]bool, len(s.Elements))
	for _, el := range s.Elements {
		prefix, _, ok := ParseCanonicalElementID(el.ID)
		if !ok || !ValidType(el.Type) || prefix != strings.ToUpper(el.Type) {
			return NewError(CodeStorageError, "invalid element ID or type in board manifest")
		}
		if seenIDs[el.ID] {
			return NewError(CodeStorageError, "duplicate element ID in board manifest")
		}
		seenIDs[el.ID] = true
		if strings.TrimSpace(el.Title) == "" || !ValidStatus(el.Status) || !ValidPriority(el.Priority) {
			return NewError(CodeStorageError, "invalid element metadata in board manifest")
		}
		if el.ParentID != "" {
			if _, _, ok := ParseCanonicalElementID(el.ParentID); !ok {
				return NewError(CodeStorageError, "non-canonical parent_id in board manifest")
			}
		}
		for _, dep := range el.BlockedBy {
			if _, _, ok := ParseCanonicalElementID(dep); !ok {
				return NewError(CodeStorageError, "non-canonical blocked_by ID in board manifest")
			}
		}
		for _, pair := range [][2]string{
			{"title", el.Title}, {"repo", el.Repo}, {"assignee", el.Assignee},
			{"branch", el.Branch}, {"commit_sha", el.CommitSHA},
		} {
			if err := ValidateSingleLine(pair[0], pair[1]); err != nil {
				return NewError(CodeStorageError, "invalid element "+pair[0]+" in board manifest")
			}
		}
		for _, lbl := range el.Labels {
			if err := ValidateSingleLine("label", lbl); err != nil {
				return NewError(CodeStorageError, "invalid element label in board manifest")
			}
		}
		for _, item := range el.Checklist {
			if strings.TrimSpace(item.Text) == "" {
				return NewError(CodeStorageError, "empty checklist item in board manifest")
			}
		}
		for _, n := range el.Notes {
			if strings.TrimSpace(n.Text) == "" {
				return NewError(CodeStorageError, "empty note text in board manifest")
			}
			if err := ValidateSingleLine("note_author", n.Author); err != nil {
				return NewError(CodeStorageError, "invalid note author in board manifest")
			}
		}
		seenRes := make(map[string]bool, len(el.Resources))
		for _, r := range el.Resources {
			if err := ValidateResourceName(r.Name); err != nil {
				return NewError(CodeStorageError, "invalid resource name in board manifest")
			}
			if seenRes[r.Name] {
				return NewError(CodeStorageError, "duplicate resource name in board manifest")
			}
			seenRes[r.Name] = true
			if err := ValidateResourceDescription(r.Description); err != nil {
				return NewError(CodeStorageError, "invalid resource description in board manifest")
			}
			switch r.Kind {
			case ResourceKindFile:
				if !ValidSHA256(r.SHA256) || r.Size < 0 || r.Size > MaxResourceBytes {
					return NewError(CodeStorageError, "incomplete or invalid file resource in board manifest")
				}
			case ResourceKindLink:
				if err := ValidateLinkURI(r.URI); err != nil {
					return NewError(CodeStorageError, "invalid link resource in board manifest")
				}
			default:
				return NewError(CodeStorageError, "unknown or missing resource kind in board manifest")
			}
		}
	}
	return nil
}
