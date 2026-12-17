package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/relux-works/agentic-board/internal/model"
)

const (
	DefaultReadHeaderTimeout = 10 * time.Second
	DefaultReadTimeout       = 30 * time.Second
	DefaultWriteTimeout      = 30 * time.Second
	DefaultIdleTimeout       = 60 * time.Second
	DefaultRequestBudget     = 20 * time.Second
	DefaultMaxHeaderBytes    = 64 << 10 // 64 KiB
)

type ProjectOpener func(ctx context.Context, projectID string, create bool) (model.DataProvider, error)
type ProjectLister func(ctx context.Context) ([]string, error)

type ServerOptions struct {
	OpenProject       ProjectOpener
	ListProjects      ProjectLister
	Token             string
	Commit            string
	ListenAddr        string
	UnixSocket        string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	RequestBudget     time.Duration
	MaxHeaderBytes    int
}

type Server struct {
	opts      ServerOptions
	tokenHash [32]byte
	hasToken  bool
}

func validateToken(token string) error {
	if strings.TrimSpace(token) != token {
		return invalid("token must not have leading or trailing whitespace")
	}
	for _, r := range token {
		if r == 0 || unicode.IsControl(r) || unicode.IsSpace(r) {
			return invalid("token must not contain whitespace or control characters")
		}
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func NewServer(opts ServerOptions) (*Server, error) {
	if opts.OpenProject == nil {
		return nil, invalid("project opener is required")
	}
	if opts.Token != "" {
		if err := validateToken(opts.Token); err != nil {
			return nil, err
		}
	}
	if opts.ListenAddr != "" {
		host, _, err := net.SplitHostPort(opts.ListenAddr)
		if err != nil {
			return nil, invalid("invalid listen address")
		}
		if opts.Token == "" && !isLoopbackHost(host) {
			return nil, invalid("non-loopback listen address requires --token")
		}
	}
	if opts.ReadHeaderTimeout <= 0 {
		opts.ReadHeaderTimeout = DefaultReadHeaderTimeout
	}
	if opts.ReadTimeout <= 0 {
		opts.ReadTimeout = DefaultReadTimeout
	}
	if opts.WriteTimeout <= 0 {
		opts.WriteTimeout = DefaultWriteTimeout
	}
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = DefaultIdleTimeout
	}
	if opts.RequestBudget <= 0 {
		opts.RequestBudget = DefaultRequestBudget
	}
	if opts.MaxHeaderBytes <= 0 {
		opts.MaxHeaderBytes = DefaultMaxHeaderBytes
	}
	s := &Server{opts: opts}
	if opts.Token != "" {
		s.hasToken = true
		s.tokenHash = sha256.Sum256([]byte(opts.Token))
	}
	return s, nil
}

// HTTPServer constructs the configured *http.Server with bounded timeouts and header caps.
func (s *Server) HTTPServer() *http.Server {
	return &http.Server{
		Handler:           s,
		ReadHeaderTimeout: s.opts.ReadHeaderTimeout,
		ReadTimeout:       s.opts.ReadTimeout,
		WriteTimeout:      s.opts.WriteTimeout,
		IdleTimeout:       s.opts.IdleTimeout,
		MaxHeaderBytes:    s.opts.MaxHeaderBytes,
	}
}

// ParseWirePath validates a raw escaped request path without performing silent
// cleaning or redirects. Returns unescaped segments or a typed model.Error.
func ParseWirePath(escaped string) ([]string, error) {
	if !strings.HasPrefix(escaped, "/") {
		return nil, invalid("request path must start with /")
	}
	if escaped == "/" {
		return nil, model.NewError(model.CodeNotFound, "route not found")
	}
	isResourceRoute := strings.Contains(escaped, "/resources/")
	errCode := model.CodeInvalidRequest
	if isResourceRoute {
		errCode = model.CodeInvalidResource
	}
	if strings.HasSuffix(escaped, "/") {
		return nil, model.NewError(errCode, "trailing slash not allowed")
	}
	rawSegs := strings.Split(escaped[1:], "/")
	segs := make([]string, len(rawSegs))
	for i, raw := range rawSegs {
		if raw == "" || raw == "." || raw == ".." {
			return nil, model.NewError(errCode, "empty or dot path segment not allowed")
		}
		val, err := url.PathUnescape(raw)
		if err != nil {
			return nil, model.NewError(errCode, "invalid percent-encoding in path")
		}
		if val == "" || val == "." || val == ".." {
			return nil, model.NewError(errCode, "empty or dot path segment not allowed")
		}
		segs[i] = val
	}
	return segs, nil
}

func (s *Server) isPublicHealthOrVersion(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	ep := r.URL.EscapedPath()
	return ep == "/v1/health" || ep == "/v1/version"
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 1. Fixed-digest constant-time bearer auth (exempts exact GET /v1/health & /v1/version only).
	if s.hasToken && !s.isPublicHealthOrVersion(r) {
		token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		gotHash := sha256.Sum256([]byte(token))
		if !bearer || subtle.ConstantTimeCompare(gotHash[:], s.tokenHash[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, r, model.NewError(model.CodeUnauthorized, "invalid bearer token"))
			return
		}
	}

	// 2. Derive one shared per-request deadline covering body prep, project open, and lock wait.
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.RequestBudget)
	defer cancel()
	r = r.WithContext(ctx)

	// 3. Redirect-free raw path validation; route and method checks run before query
	// validation so unmatched routes return 404 and wrong methods return 405+Allow.
	segs, err := ParseWirePath(r.URL.EscapedPath())
	if err != nil {
		writeError(w, r, err)
		return
	}
	params, queryErr := parseStrictQuery(r.URL.RawQuery)
	s.dispatch(w, r, segs, params, queryErr)
}

func (s *Server) dispatch(w http.ResponseWriter, r *http.Request, segs []string, params url.Values, queryErr error) {
	if len(segs) < 2 || segs[0] != "v1" {
		writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
		return
	}
	switch segs[1] {
	case "health":
		if len(segs) != 2 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, r, "GET")
			return
		}
		if err := requireQueryKeys(params, queryErr); err != nil {
			writeError(w, r, err)
			return
		}
		if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]string{"status": "ok"})
		return
	case "version":
		if len(segs) != 2 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, r, "GET")
			return
		}
		if err := requireQueryKeys(params, queryErr); err != nil {
			writeError(w, r, err)
			return
		}
		if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusOK, model.ServerVersion{Product: "agentic-board", Commit: s.opts.Commit, APIVersion: "v1"})
		return
	case "projects":
		if len(segs) == 2 {
			switch r.Method {
			case http.MethodGet:
				if err := requireQueryKeys(params, queryErr); err != nil {
					writeError(w, r, err)
					return
				}
				if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
					writeError(w, r, err)
					return
				}
				s.handleListProjects(w, r)
			case http.MethodPost:
				if err := requireQueryKeys(params, queryErr); err != nil {
					writeError(w, r, err)
					return
				}
				s.handleCreateProject(w, r)
			default:
				writeMethodNotAllowed(w, r, "GET, POST")
			}
			return
		}
		project := segs[2]
		if err := checkProject(project); err != nil {
			writeError(w, r, err)
			return
		}
		if len(segs) < 4 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		s.dispatchProject(w, r, project, segs[3:], params, queryErr)
		return
	default:
		writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
		return
	}
}

func (s *Server) dispatchProject(w http.ResponseWriter, r *http.Request, project string, sub []string, params url.Values, queryErr error) {
	switch sub[0] {
	case "info":
		if len(sub) != 1 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, r, "GET")
			return
		}
		if err := requireQueryKeys(params, queryErr); err != nil {
			writeError(w, r, err)
			return
		}
		if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
			writeError(w, r, err)
			return
		}
		s.withProject(w, r, project, func(p model.DataProvider) error {
			info, err := p.Info(r.Context())
			if err != nil {
				return err
			}
			info.Mode = "remote"
			info.Target = ""
			w.Header().Set("ETag", revisionTag(info.Revision))
			writeJSON(w, r, http.StatusOK, info)
			return nil
		})
	case "elements":
		s.dispatchElements(w, r, project, sub[1:], params, queryErr)
	case "plan":
		if len(sub) != 1 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, r, "GET")
			return
		}
		if err := requireQueryKeys(params, queryErr, "scope", "active"); err != nil {
			writeError(w, r, err)
			return
		}
		if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
			writeError(w, r, err)
			return
		}
		active, err := boolParam(params, "active")
		if err != nil {
			writeError(w, r, err)
			return
		}
		scope := params.Get("scope")
		if scope != "" && !model.ValidElementID(scope) {
			writeError(w, r, invalid("invalid scope element ID"))
			return
		}
		s.withProject(w, r, project, func(p model.DataProvider) error {
			plan, rev, err := p.Plan(r.Context(), model.PlanOptions{ScopeID: scope, Active: active != nil && *active})
			if err != nil {
				return err
			}
			w.Header().Set("ETag", revisionTag(rev))
			writeJSON(w, r, http.StatusOK, planMessage{plan, rev})
			return nil
		})
	case "frontier":
		if len(sub) != 1 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, r, "GET")
			return
		}
		if err := requireQueryKeys(params, queryErr, "include_assigned", "type", "repo"); err != nil {
			writeError(w, r, err)
			return
		}
		if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
			writeError(w, r, err)
			return
		}
		assigned, err := boolParam(params, "include_assigned")
		if err != nil {
			writeError(w, r, err)
			return
		}
		fType := params.Get("type")
		if fType != "" && !model.ValidType(fType) {
			writeError(w, r, invalid("invalid type filter"))
			return
		}
		s.withProject(w, r, project, func(p model.DataProvider) error {
			items, rev, err := p.Frontier(r.Context(), model.FrontierOptions{
				IncludeAssigned: assigned != nil && *assigned,
				Type:            fType,
				Repo:            params.Get("repo"),
			})
			if err != nil {
				return err
			}
			w.Header().Set("ETag", revisionTag(rev))
			writeJSON(w, r, http.StatusOK, frontierMessage{array(items), rev})
			return nil
		})
	case "diagnose":
		if len(sub) != 1 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, r, "GET")
			return
		}
		if err := requireQueryKeys(params, queryErr); err != nil {
			writeError(w, r, err)
			return
		}
		if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
			writeError(w, r, err)
			return
		}
		s.withProject(w, r, project, func(p model.DataProvider) error {
			report, err := p.Diagnose(r.Context())
			if err != nil {
				return err
			}
			w.Header().Set("ETag", revisionTag(report.Revision))
			writeJSON(w, r, http.StatusOK, report)
			return nil
		})
	case "export":
		if len(sub) != 1 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, r, "GET")
			return
		}
		if err := requireQueryKeys(params, queryErr); err != nil {
			writeError(w, r, err)
			return
		}
		if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
			writeError(w, r, err)
			return
		}
		s.withProject(w, r, project, func(p model.DataProvider) error {
			snap, err := p.Export(r.Context())
			if err != nil {
				return err
			}
			w.Header().Set("ETag", revisionTag(snap.Revision))
			writeJSONExact(w, r, http.StatusOK, snap)
			return nil
		})
	case "import":
		if len(sub) != 1 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, r, "POST")
			return
		}
		if err := requireQueryKeys(params, queryErr); err != nil {
			writeError(w, r, err)
			return
		}
		expected, body, err := prepareBody(w, r, model.MaxSnapshotBytes)
		if err != nil {
			writeError(w, r, err)
			return
		}
		var snap model.Snapshot
		if err := model.DecodeStrictJSONObject(body, &snap, map[string]bool{"blobs": true}); err != nil {
			writeError(w, r, err)
			return
		}
		s.withProject(w, r, project, func(p model.DataProvider) error {
			rev, err := p.Import(r.Context(), snap, expected)
			if err != nil {
				return err
			}
			w.Header().Set("ETag", revisionTag(rev))
			writeJSON(w, r, http.StatusOK, revisionMessage{rev})
			return nil
		})
	default:
		writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
	}
}

func (s *Server) dispatchElements(w http.ResponseWriter, r *http.Request, project string, rest []string, params url.Values, queryErr error) {
	if len(rest) == 0 {
		switch r.Method {
		case http.MethodGet:
			if err := requireQueryKeys(params, queryErr, "type", "status", "parent", "repo", "assignee", "label", "search", "blocked"); err != nil {
				writeError(w, r, err)
				return
			}
			if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
				writeError(w, r, err)
				return
			}
			blocked, err := boolParam(params, "blocked")
			if err != nil {
				writeError(w, r, err)
				return
			}
			fType := params.Get("type")
			if fType != "" && !model.ValidType(fType) {
				writeError(w, r, invalid("invalid type filter"))
				return
			}
			fStatus := params.Get("status")
			if fStatus != "" && !model.ValidStatus(fStatus) {
				writeError(w, r, invalid("invalid status filter"))
				return
			}
			s.withProject(w, r, project, func(p model.DataProvider) error {
				items, rev, err := p.List(r.Context(), model.ListFilter{
					Type:     fType,
					Status:   fStatus,
					ParentID: params.Get("parent"),
					Repo:     params.Get("repo"),
					Assignee: params.Get("assignee"),
					Label:    params.Get("label"),
					Search:   params.Get("search"),
					Blocked:  blocked,
				})
				if err != nil {
					return err
				}
				w.Header().Set("ETag", revisionTag(rev))
				writeJSON(w, r, http.StatusOK, elementsMessage{array(items), rev})
				return nil
			})
		case http.MethodPost:
			if err := requireQueryKeys(params, queryErr); err != nil {
				writeError(w, r, err)
				return
			}
			expected, body, err := prepareBody(w, r, model.MaxJSONBytes)
			if err != nil {
				writeError(w, r, err)
				return
			}
			var in model.CreateInput
			if err := model.DecodeStrictJSONObject(body, &in, nil); err != nil {
				writeError(w, r, err)
				return
			}
			s.withProject(w, r, project, func(p model.DataProvider) error {
				el, rev, err := p.Create(r.Context(), in, expected)
				if err != nil {
					return err
				}
				w.Header().Set("ETag", revisionTag(rev))
				writeJSON(w, r, http.StatusCreated, elementMessage{el, rev})
				return nil
			})
		default:
			writeMethodNotAllowed(w, r, "GET, POST")
		}
		return
	}

	id := rest[0]
	if !model.ValidElementID(id) {
		writeError(w, r, invalid("invalid element ID"))
		return
	}
	if len(rest) == 1 {
		switch r.Method {
		case http.MethodGet:
			if err := requireQueryKeys(params, queryErr); err != nil {
				writeError(w, r, err)
				return
			}
			if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
				writeError(w, r, err)
				return
			}
			s.withProject(w, r, project, func(p model.DataProvider) error {
				el, rev, err := p.Get(r.Context(), id)
				if err != nil {
					return err
				}
				w.Header().Set("ETag", revisionTag(rev))
				writeJSON(w, r, http.StatusOK, elementMessage{el, rev})
				return nil
			})
		case http.MethodPatch:
			if err := requireQueryKeys(params, queryErr); err != nil {
				writeError(w, r, err)
				return
			}
			expected, body, err := prepareBody(w, r, model.MaxJSONBytes)
			if err != nil {
				writeError(w, r, err)
				return
			}
			var in model.UpdatePatch
			if err := model.DecodeStrictJSONObject(body, &in, nil); err != nil {
				writeError(w, r, err)
				return
			}
			s.withProject(w, r, project, func(p model.DataProvider) error {
				el, rev, err := p.Update(r.Context(), id, in, expected)
				if err != nil {
					return err
				}
				w.Header().Set("ETag", revisionTag(rev))
				writeJSON(w, r, http.StatusOK, elementMessage{el, rev})
				return nil
			})
		case http.MethodDelete:
			if err := requireQueryKeys(params, queryErr); err != nil {
				writeError(w, r, err)
				return
			}
			expected, _, err := prepareBody(w, r, model.MaxJSONBytes)
			if err != nil {
				writeError(w, r, err)
				return
			}
			s.withProject(w, r, project, func(p model.DataProvider) error {
				rev, err := p.Delete(r.Context(), id, expected)
				if err != nil {
					return err
				}
				w.Header().Set("ETag", revisionTag(rev))
				writeJSON(w, r, http.StatusOK, revisionMessage{rev})
				return nil
			})
		default:
			writeMethodNotAllowed(w, r, "GET, PATCH, DELETE")
		}
		return
	}

	switch rest[1] {
	case "links":
		if len(rest) == 2 {
			if r.Method != http.MethodPost {
				writeMethodNotAllowed(w, r, "POST")
				return
			}
			if err := requireQueryKeys(params, queryErr); err != nil {
				writeError(w, r, err)
				return
			}
			expected, body, err := prepareBody(w, r, model.MaxJSONBytes)
			if err != nil {
				writeError(w, r, err)
				return
			}
			var in blockerInput
			if err := model.DecodeStrictJSONObject(body, &in, nil); err != nil {
				writeError(w, r, err)
				return
			}
			s.withProject(w, r, project, func(p model.DataProvider) error {
				el, rev, err := p.Link(r.Context(), id, in.BlockerID, expected)
				if err != nil {
					return err
				}
				w.Header().Set("ETag", revisionTag(rev))
				writeJSON(w, r, http.StatusOK, elementMessage{el, rev})
				return nil
			})
			return
		}
		if len(rest) == 3 {
			if r.Method != http.MethodDelete {
				writeMethodNotAllowed(w, r, "DELETE")
				return
			}
			if err := requireQueryKeys(params, queryErr); err != nil {
				writeError(w, r, err)
				return
			}
			expected, _, err := prepareBody(w, r, model.MaxJSONBytes)
			if err != nil {
				writeError(w, r, err)
				return
			}
			blocker := rest[2]
			s.withProject(w, r, project, func(p model.DataProvider) error {
				el, rev, err := p.Unlink(r.Context(), id, blocker, expected)
				if err != nil {
					return err
				}
				w.Header().Set("ETag", revisionTag(rev))
				writeJSON(w, r, http.StatusOK, elementMessage{el, rev})
				return nil
			})
			return
		}
		writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
	case "claim":
		if len(rest) != 2 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, r, "POST")
			return
		}
		if err := requireQueryKeys(params, queryErr); err != nil {
			writeError(w, r, err)
			return
		}
		expected, body, err := prepareBody(w, r, model.MaxJSONBytes)
		if err != nil {
			writeError(w, r, err)
			return
		}
		var in model.ClaimInput
		if err := model.DecodeStrictJSONObject(body, &in, nil); err != nil {
			writeError(w, r, err)
			return
		}
		s.withProject(w, r, project, func(p model.DataProvider) error {
			el, rev, err := p.Claim(r.Context(), id, in, expected)
			if err != nil {
				return err
			}
			w.Header().Set("ETag", revisionTag(rev))
			writeJSON(w, r, http.StatusOK, elementMessage{el, rev})
			return nil
		})
	case "release":
		if len(rest) != 2 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, r, "POST")
			return
		}
		if err := requireQueryKeys(params, queryErr); err != nil {
			writeError(w, r, err)
			return
		}
		expected, body, err := prepareBody(w, r, model.MaxJSONBytes)
		if err != nil {
			writeError(w, r, err)
			return
		}
		var in model.ReleaseInput
		if err := model.DecodeStrictJSONObject(body, &in, nil); err != nil {
			writeError(w, r, err)
			return
		}
		s.withProject(w, r, project, func(p model.DataProvider) error {
			el, rev, err := p.Release(r.Context(), id, in, expected)
			if err != nil {
				return err
			}
			w.Header().Set("ETag", revisionTag(rev))
			writeJSON(w, r, http.StatusOK, elementMessage{el, rev})
			return nil
		})
	case "notes":
		if len(rest) != 2 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, r, "POST")
			return
		}
		if err := requireQueryKeys(params, queryErr); err != nil {
			writeError(w, r, err)
			return
		}
		expected, body, err := prepareBody(w, r, model.MaxJSONBytes)
		if err != nil {
			writeError(w, r, err)
			return
		}
		var in noteInput
		if err := model.DecodeStrictJSONObject(body, &in, nil); err != nil {
			writeError(w, r, err)
			return
		}
		s.withProject(w, r, project, func(p model.DataProvider) error {
			el, rev, err := p.AddNote(r.Context(), id, in.Author, in.Text, expected)
			if err != nil {
				return err
			}
			w.Header().Set("ETag", revisionTag(rev))
			writeJSON(w, r, http.StatusOK, elementMessage{el, rev})
			return nil
		})
	case "checklist":
		if len(rest) != 2 {
			writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
			return
		}
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, r, "POST")
			return
		}
		if err := requireQueryKeys(params, queryErr); err != nil {
			writeError(w, r, err)
			return
		}
		expected, body, err := prepareBody(w, r, model.MaxJSONBytes)
		if err != nil {
			writeError(w, r, err)
			return
		}
		var in model.ChecklistAction
		if err := model.DecodeStrictJSONObject(body, &in, nil); err != nil {
			writeError(w, r, err)
			return
		}
		s.withProject(w, r, project, func(p model.DataProvider) error {
			el, rev, err := p.ChecklistOp(r.Context(), id, in, expected)
			if err != nil {
				return err
			}
			w.Header().Set("ETag", revisionTag(rev))
			writeJSON(w, r, http.StatusOK, elementMessage{el, rev})
			return nil
		})
	case "resources":
		if len(rest) == 2 {
			if r.Method != http.MethodGet {
				writeMethodNotAllowed(w, r, "GET")
				return
			}
			if err := requireQueryKeys(params, queryErr); err != nil {
				writeError(w, r, err)
				return
			}
			if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
				writeError(w, r, err)
				return
			}
			s.withProject(w, r, project, func(p model.DataProvider) error {
				items, rev, err := p.ListResources(r.Context(), id)
				if err != nil {
					return err
				}
				w.Header().Set("ETag", revisionTag(rev))
				writeJSON(w, r, http.StatusOK, resourcesMessage{array(items), rev})
				return nil
			})
			return
		}
		name := strings.Join(rest[2:], "/")
		if err := model.ValidateResourceName(name); err != nil {
			writeError(w, r, err)
			return
		}
		switch r.Method {
		case http.MethodPut:
			if err := requireQueryKeys(params, queryErr); err != nil {
				writeError(w, r, err)
				return
			}
			s.handlePutResource(w, r, project, id, name)
		case http.MethodGet:
			if err := requireQueryKeys(params, queryErr); err != nil {
				writeError(w, r, err)
				return
			}
			if _, _, err := prepareBody(w, r, model.MaxJSONBytes); err != nil {
				writeError(w, r, err)
				return
			}
			s.handleGetResource(w, r, project, id, name)
		case http.MethodDelete:
			if err := requireQueryKeys(params, queryErr); err != nil {
				writeError(w, r, err)
				return
			}
			expected, _, err := prepareBody(w, r, model.MaxJSONBytes)
			if err != nil {
				writeError(w, r, err)
				return
			}
			s.withProject(w, r, project, func(p model.DataProvider) error {
				rev, err := p.RemoveResource(r.Context(), id, name, expected)
				if err != nil {
					return err
				}
				w.Header().Set("ETag", revisionTag(rev))
				writeJSON(w, r, http.StatusOK, revisionMessage{rev})
				return nil
			})
		default:
			writeMethodNotAllowed(w, r, "GET, PUT, DELETE")
		}
	default:
		writeError(w, r, model.NewError(model.CodeNotFound, "route not found"))
	}
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	if s.opts.ListProjects == nil {
		writeError(w, r, model.NewError(model.CodeUnavailable, "project listing is unavailable"))
		return
	}
	projects, err := s.opts.ListProjects(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, projectsMessage{array(projects)})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	_, body, err := prepareBody(w, r, model.MaxJSONBytes)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var in projectMessage
	if err := model.DecodeStrictJSONObject(body, &in, nil); err != nil {
		writeError(w, r, err)
		return
	}
	if err := checkProject(in.Project); err != nil {
		writeError(w, r, err)
		return
	}
	if err := r.Context().Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, r, model.NewError(model.CodeUnavailable, "request timed out"))
			return
		}
		writeError(w, r, err)
		return
	}
	p, err := s.opts.OpenProject(r.Context(), in.Project, true)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, r, model.NewError(model.CodeUnavailable, "request timed out waiting for board"))
			return
		}
		writeError(w, r, err)
		return
	}
	defer p.Close()
	writeJSON(w, r, http.StatusCreated, in)
}

func (s *Server) handlePutResource(w http.ResponseWriter, r *http.Request, project, id, name string) {
	kind := r.Header.Get(resourceKind)
	limit := int64(model.MaxJSONBytes)
	if kind == model.ResourceKindFile {
		limit = model.MaxResourceBytes
	}
	expected, body, err := prepareBody(w, r, limit)
	if err != nil {
		writeError(w, r, err)
		return
	}
	desc, err := decodeEscapedHeader(r.Header, resourceDescription)
	if err != nil {
		writeError(w, r, err)
		return
	}
	in := model.ResourceInput{Name: name, Kind: kind, Description: desc}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var content io.Reader
	switch {
	case in.Kind == model.ResourceKindFile:
		if err := model.ValidateResourceDescription(in.Description); err != nil {
			writeError(w, r, err)
			return
		}
		content = bytes.NewReader(body)
	case in.Kind == model.ResourceKindLink || (in.Kind == "" && media == "application/json"):
		var decoded model.ResourceInput
		if err := model.DecodeStrictJSONObject(body, &decoded, nil); err != nil {
			writeError(w, r, err)
			return
		}
		if decoded.Name == "" || decoded.Name != name || decoded.Kind != model.ResourceKindLink {
			writeError(w, r, model.NewError(model.CodeInvalidResource, "link resource JSON requires explicit matching name and kind \"link\""))
			return
		}
		in = decoded
		if err := model.ValidateResourceDescription(in.Description); err != nil {
			writeError(w, r, err)
			return
		}
		if err := model.ValidateLinkURI(in.URI); err != nil {
			writeError(w, r, err)
			return
		}
	default:
		writeError(w, r, model.NewError(model.CodeInvalidResource, "expected a file or link resource"))
		return
	}
	s.withProject(w, r, project, func(p model.DataProvider) error {
		res, rev, err := p.AttachResource(r.Context(), id, in, content, expected)
		if err != nil {
			return err
		}
		w.Header().Set("ETag", revisionTag(rev))
		writeJSON(w, r, http.StatusOK, resourceMessage{res, rev})
		return nil
	})
}

func (s *Server) handleGetResource(w http.ResponseWriter, r *http.Request, project, id, name string) {
	s.withProject(w, r, project, func(p model.DataProvider) error {
		res, body, rev, err := p.ReadResource(r.Context(), id, name)
		if err != nil {
			return err
		}
		if body != nil {
			defer body.Close()
		}
		h := w.Header()
		h.Set("ETag", revisionTag(rev))
		h.Set(resourceKind, res.Kind)
		h.Set(resourceName, url.PathEscape(res.Name))
		h.Set(resourceSHA, res.SHA256)
		h.Set(resourceURI, url.PathEscape(res.URI))
		h.Set(resourceDescription, url.PathEscape(res.Description))
		if !res.CreatedAt.IsZero() {
			h.Set(resourceCreated, res.CreatedAt.UTC().Format(time.RFC3339Nano))
		}
		if res.Kind == model.ResourceKindLink {
			h.Set("Content-Type", "text/plain; charset=utf-8")
			h.Set("Content-Length", strconv.Itoa(len(res.URI)))
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, res.URI)
			return nil
		}
		if body == nil {
			return model.NewError(model.CodeStorageError, "missing resource content")
		}
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Length", strconv.FormatInt(res.Size, 10))
		w.WriteHeader(http.StatusOK)
		if _, err := io.Copy(w, body); err != nil {
			panic(http.ErrAbortHandler)
		}
		return nil
	})
}

func (s *Server) withProject(w http.ResponseWriter, r *http.Request, project string, fn func(model.DataProvider) error) {
	if err := r.Context().Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, r, model.NewError(model.CodeUnavailable, "request timed out"))
			return
		}
		writeError(w, r, err)
		return
	}
	p, err := s.opts.OpenProject(r.Context(), project, false)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, r, model.NewError(model.CodeUnavailable, "request timed out waiting for board"))
			return
		}
		writeError(w, r, err)
		return
	}
	defer p.Close()
	if err := fn(p); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, r, model.NewError(model.CodeUnavailable, "request timed out waiting for board"))
			return
		}
		writeError(w, r, err)
	}
}

func parseStrictQuery(raw string) (url.Values, error) {
	if raw == "" {
		return url.Values{}, nil
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, invalid("malformed query string")
	}
	for k, vals := range values {
		if len(vals) > 1 {
			return nil, invalid("duplicate query parameter " + k)
		}
	}
	return values, nil
}

func requireQueryKeys(params url.Values, queryErr error, allowed ...string) error {
	if queryErr != nil {
		return queryErr
	}
	if len(params) == 0 {
		return nil
	}
	okSet := make(map[string]bool, len(allowed))
	for _, k := range allowed {
		okSet[k] = true
	}
	for k := range params {
		if !okSet[k] {
			return invalid("unexpected query parameter " + k)
		}
	}
	return nil
}

func prepareBody(w http.ResponseWriter, r *http.Request, limit int64) (*model.Revision, []byte, error) {
	var (
		expected *model.Revision
		err      error
	)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		expected, err = ParseIfMatch(r.Header)
		if err != nil {
			return nil, nil, err
		}
	}
	if r.Body == nil || r.Body == http.NoBody {
		return expected, nil, nil
	}
	// Apply the shared per-request budget deadline directly to actual body reads
	// so slow body delivery cannot consume WriteTimeout headroom.
	if deadline, ok := r.Context().Deadline(); ok {
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(deadline)
	}
	reader := http.MaxBytesReader(w, r.Body, limit)
	defer reader.Close()
	body, err := io.ReadAll(reader)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, nil, model.NewError(model.CodePayloadTooLarge, "request body exceeds size limit")
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(r.Context().Err(), context.DeadlineExceeded) {
			return nil, nil, model.NewError(model.CodeUnavailable, "timed out reading request body")
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return nil, nil, model.NewError(model.CodeUnavailable, "timed out reading request body")
		}
		return nil, nil, invalid("could not read request body")
	}
	return expected, body, nil
}

func boolParam(params url.Values, key string) (*bool, error) {
	if !params.Has(key) {
		return nil, nil
	}
	value, err := strconv.ParseBool(params.Get(key))
	if err != nil {
		return nil, invalid("invalid boolean for " + key)
	}
	return &value, nil
}

func listenUnix(path string) (net.Listener, error) {
	fi, err := os.Lstat(path)
	switch {
	case err == nil:
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, invalid("socket path exists and is not a socket")
		}
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			conn.Close()
			return nil, invalid("socket is already in use")
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, err
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// Go's UnixListener unlinks the bound socket on Close.
	if err := os.Chmod(path, 0600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

// Listen binds the configured TCP and/or Unix listeners synchronously.
func (s *Server) Listen() ([]net.Listener, error) {
	var listeners []net.Listener
	closeAll := func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}
	if s.opts.ListenAddr != "" {
		ln, err := net.Listen("tcp", s.opts.ListenAddr)
		if err != nil {
			closeAll()
			return nil, err
		}
		listeners = append(listeners, ln)
	}
	if s.opts.UnixSocket != "" {
		ln, err := listenUnix(s.opts.UnixSocket)
		if err != nil {
			closeAll()
			return nil, err
		}
		listeners = append(listeners, ln)
	}
	if len(listeners) == 0 {
		return nil, invalid("a listen address or socket is required")
	}
	return listeners, nil
}

// Serve runs the HTTP server across already-bound listeners until ctx is
// cancelled or a listener fails, draining active requests and joining all
// Serve goroutines before returning.
func (s *Server) Serve(ctx context.Context, listeners []net.Listener) error {
	defer func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}()
	srv := s.HTTPServer()
	done := make(chan error, len(listeners))
	var wg sync.WaitGroup
	for _, ln := range listeners {
		wg.Add(1)
		go func(l net.Listener) {
			defer wg.Done()
			done <- srv.Serve(l)
		}(ln)
	}
	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-done:
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shutdownErr := srv.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		_ = srv.Close()
	}
	wg.Wait()
	if shutdownErr != nil {
		return shutdownErr
	}
	return serveErr
}

func (s *Server) ListenAndServe(ctx context.Context) error {
	listeners, err := s.Listen()
	if err != nil {
		return err
	}
	return s.Serve(ctx, listeners)
}
