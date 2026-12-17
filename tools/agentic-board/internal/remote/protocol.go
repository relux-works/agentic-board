// Package remote serves and consumes the v1 Agentic Board API over HTTP and Unix sockets.
package remote

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/relux-works/agentic-board/internal/model"
)

const (
	projectsPath        = "/v1/projects"
	resourceKind        = "X-Resource-Kind"
	resourceName        = "X-Resource-Name"
	resourceSHA         = "X-Resource-SHA256"
	resourceURI         = "X-Resource-URI"
	resourceDescription = "X-Resource-Description"
	resourceCreated     = "X-Resource-Created-At"
)

type projectMessage struct {
	Project string `json:"project"`
}

type projectsMessage struct {
	Projects []string `json:"projects"`
}

type revisionMessage struct {
	Revision model.Revision `json:"revision"`
}

type elementMessage struct {
	Element  model.Element  `json:"element"`
	Revision model.Revision `json:"revision"`
}

type elementsMessage struct {
	Elements []model.Element `json:"elements"`
	Revision model.Revision  `json:"revision"`
}

type resourceMessage struct {
	Resource model.Resource `json:"resource"`
	Revision model.Revision `json:"revision"`
}

type resourcesMessage struct {
	Resources []model.Resource `json:"resources"`
	Revision  model.Revision   `json:"revision"`
}

type planMessage struct {
	Plan     model.Plan     `json:"plan"`
	Revision model.Revision `json:"revision"`
}

type frontierMessage struct {
	Items    []model.FrontierItem `json:"items"`
	Revision model.Revision       `json:"revision"`
}

type blockerInput struct {
	BlockerID string `json:"blocker_id"`
}

type noteInput struct {
	Author string `json:"author"`
	Text   string `json:"text"`
}

type errorMessage struct {
	Error *model.Error `json:"error"`
}

func invalid(message string) error { return model.NewError(model.CodeInvalidRequest, message) }

func checkProject(project string) error {
	if !model.ValidProjectID(project) {
		return invalid("invalid project ID")
	}
	return nil
}

func revisionTag(rev model.Revision) string {
	return `"rev-` + strconv.FormatUint(uint64(rev), 10) + `"`
}

func parseRevisionTag(raw string) (model.Revision, bool) {
	if !strings.HasPrefix(raw, `"rev-`) || !strings.HasSuffix(raw, `"`) {
		return 0, false
	}
	number := raw[len(`"rev-`) : len(raw)-1]
	n, err := strconv.ParseUint(number, 10, 64)
	if err != nil {
		return 0, false
	}
	rev := model.Revision(n)
	if raw != revisionTag(rev) {
		return 0, false
	}
	return rev, true
}

// ParseIfMatch validates strict single-header If-Match: "rev-<uint64>" framing.
func ParseIfMatch(h http.Header) (*model.Revision, error) {
	values := h.Values("If-Match")
	if len(values) == 0 {
		return nil, nil
	}
	if len(values) == 1 {
		if rev, ok := parseRevisionTag(values[0]); ok {
			return &rev, nil
		}
	}
	return nil, invalid("invalid If-Match revision tag")
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if r != nil && r.Method == http.MethodHead {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(value)
}

// writeJSONExact writes canonical compact JSON without a trailing newline so
// exact-cap 32 MiB snapshot exports round-trip within MaxSnapshotBytes.
func writeJSONExact(w http.ResponseWriter, r *http.Request, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		writeError(w, r, model.NewError(model.CodeStorageError, "encode response"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(status)
	if r != nil && r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	me, ok := model.AsError(err)
	if !ok {
		// Sanitize internal OS/storage errors so host paths never cross the wire.
		me = model.NewError(model.CodeStorageError, "internal storage error")
	}
	writeJSON(w, r, model.HTTPStatus(me.Code), errorMessage{me})
}

func writeMethodNotAllowed(w http.ResponseWriter, r *http.Request, allow string) {
	w.Header().Set("Allow", allow)
	writeJSON(w, r, http.StatusMethodNotAllowed, errorMessage{model.NewError(model.CodeInvalidRequest, "method not allowed")})
}

func array[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func decodeEscapedHeader(h http.Header, key string) (string, error) {
	raw := h.Get(key)
	if raw == "" {
		return "", nil
	}
	val, err := url.PathUnescape(raw)
	if err != nil {
		return "", model.NewError(model.CodeInvalidResource, "malformed percent-encoding in header "+key)
	}
	return val, nil
}
