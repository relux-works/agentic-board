package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/relux-works/agentic-board/internal/model"
)

type ClientOptions struct {
	Endpoint, Project, Token string
	HTTPClient               *http.Client
}

type Client struct {
	base, endpoint, project, token string
	http                           *http.Client
	owned                          *http.Transport
}

var _ model.DataProvider = (*Client)(nil)

func defaultTransport(dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Transport {
	if dial == nil {
		d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		dial = d.DialContext
	}
	return &http.Transport{
		DialContext:           dial,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       60 * time.Second,
	}
}

func NewClient(opts ClientOptions) (*Client, error) {
	if opts.Project != "" {
		if err := checkProject(opts.Project); err != nil {
			return nil, err
		}
	}
	u, err := url.Parse(opts.Endpoint)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, invalid("invalid endpoint")
	}
	c := &Client{endpoint: strings.TrimRight(opts.Endpoint, "/"), project: opts.Project, token: opts.Token, http: opts.HTTPClient}
	switch u.Scheme {
	case "http", "https":
		if u.Hostname() == "" {
			return nil, invalid("endpoint requires a host")
		}
		if c.http == nil {
			c.owned = defaultTransport(nil)
			c.http = &http.Client{Transport: c.owned}
		}
		c.base = strings.TrimRight(u.String(), "/")
	case "unix":
		if u.Host != "" || !filepath.IsAbs(u.Path) {
			return nil, invalid("unix endpoint requires an absolute socket path")
		}
		socket := u.Path
		dialer := &net.Dialer{Timeout: 10 * time.Second}
		c.owned = defaultTransport(func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		})
		if c.http == nil {
			c.http = &http.Client{Transport: c.owned}
		} else {
			copyClient := *c.http
			copyClient.Transport = c.owned
			c.http = &copyClient
		}
		c.base = "http://unix"
	default:
		return nil, invalid("unsupported endpoint scheme")
	}
	return c, nil
}

func (c *Client) Close() error {
	if c.owned != nil {
		c.owned.CloseIdleConnections()
	}
	return nil
}

func normalizeErrorDetails(me *model.Error) {
	if me == nil || len(me.Details) == 0 {
		return
	}
	for _, field := range []string{"expected", "actual", "revision"} {
		raw, ok := me.Details[field]
		if !ok {
			continue
		}
		if num, ok := raw.(json.Number); ok {
			if v, err := strconv.ParseUint(num.String(), 10, 64); err == nil {
				me.Details[field] = v
			}
		}
	}
	if ids, ok := me.Details["blocking_ids"].([]any); ok {
		strIDs := make([]string, 0, len(ids))
		allStr := true
		for _, item := range ids {
			s, ok := item.(string)
			if !ok {
				allStr = false
				break
			}
			strIDs = append(strIDs, s)
		}
		if allStr {
			me.Details["blocking_ids"] = strIDs
		}
	}
	if rawCycles, ok := me.Details["cycles"]; ok {
		if b, err := json.Marshal(rawCycles); err == nil {
			var cycles []model.Cycle
			if json.Unmarshal(b, &cycles) == nil {
				me.Details["cycles"] = cycles
			}
		}
	}
}

// Absolute routes address the server. Relative routes address the selected project.
func (c *Client) send(ctx context.Context, method, route string, body io.Reader, headers http.Header, expected *model.Revision) (*http.Response, error) {
	if !strings.HasPrefix(route, "/") {
		if c.project == "" {
			return nil, invalid("a project is required")
		}
		route = projectsPath + "/" + c.project + "/" + route
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+route, body)
	if err != nil {
		return nil, invalid(err.Error())
	}
	if headers != nil {
		req.Header = headers
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if expected != nil {
		req.Header.Set("If-Match", revisionTag(*expected))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, model.NewError(model.CodeTransportError, err.Error())
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, model.MaxJSONBytes+1)
	var envelope errorMessage
	decoder := json.NewDecoder(limited)
	decoder.UseNumber() // Details may contain revisions larger than float64 can represent.
	if decoder.Decode(&envelope) == nil && envelope.Error != nil {
		normalizeErrorDetails(envelope.Error)
		return nil, envelope.Error
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, model.NewError(model.CodeTransportError, "unexpected HTTP response: "+resp.Status)
}

func readJSONBounded(ctx context.Context, resp *http.Response, limit int64, out any) error {
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return model.NewError(model.CodeTransportError, err.Error())
	}
	if int64(len(data)) > limit {
		return model.NewError(model.CodePayloadTooLarge, "response exceeds size limit")
	}
	if err := json.Unmarshal(data, out); err != nil {
		return model.NewError(model.CodeTransportError, err.Error())
	}
	return nil
}

func (c *Client) jsonCall(ctx context.Context, method, route string, input any, rev *model.Revision, respLimit int64, out any) error {
	var body io.Reader
	var h http.Header
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return invalid(err.Error())
		}
		body = bytes.NewReader(data)
		h = http.Header{"Content-Type": {"application/json"}}
	}
	resp, err := c.send(ctx, method, route, body, h, rev)
	if err != nil {
		return err
	}
	return readJSONBounded(ctx, resp, respLimit, out)
}

func (c *Client) ServerVersion(ctx context.Context) (model.ServerVersion, error) {
	var out model.ServerVersion
	err := c.jsonCall(ctx, "GET", "/v1/version", nil, nil, model.MaxJSONBytes, &out)
	return out, err
}

func (c *Client) ListProjects(ctx context.Context) ([]string, error) {
	var out projectsMessage
	err := c.jsonCall(ctx, "GET", projectsPath, nil, nil, model.MaxJSONBytes, &out)
	return out.Projects, err
}

func (c *Client) CreateProject(ctx context.Context, project string) error {
	if err := checkProject(project); err != nil {
		return err
	}
	var out projectMessage
	return c.jsonCall(ctx, "POST", projectsPath, projectMessage{project}, nil, model.MaxJSONBytes, &out)
}

func (c *Client) Info(ctx context.Context) (model.BoardInfo, error) {
	var out model.BoardInfo
	err := c.jsonCall(ctx, "GET", "info", nil, nil, model.MaxJSONBytes, &out)
	if err == nil {
		out.Mode = "remote"
		out.Target = c.endpoint
		if out.ByType == nil {
			out.ByType = map[string]int{}
		}
		if out.ByStatus == nil {
			out.ByStatus = map[string]int{}
		}
	}
	return out, err
}

func (c *Client) List(ctx context.Context, f model.ListFilter) ([]model.Element, model.Revision, error) {
	params := url.Values{}
	for k, v := range map[string]string{
		"type": f.Type, "status": f.Status, "parent": f.ParentID,
		"repo": f.Repo, "assignee": f.Assignee, "label": f.Label, "search": f.Search,
	} {
		if v != "" {
			params.Set(k, v)
		}
	}
	if f.Blocked != nil {
		params.Set("blocked", strconv.FormatBool(*f.Blocked))
	}
	var out elementsMessage
	if err := c.jsonCall(ctx, "GET", "elements?"+params.Encode(), nil, nil, model.MaxJSONBytes, &out); err != nil {
		return nil, 0, err
	}
	return array(out.Elements), out.Revision, nil
}

func elementPath(id string) (string, error) {
	if strings.TrimSpace(id) == "" {
		return "", invalid("element ID required")
	}
	return "elements/" + url.PathEscape(id), nil
}

func (c *Client) element(ctx context.Context, method, path string, in any, expected *model.Revision) (model.Element, model.Revision, error) {
	var out elementMessage
	if err := c.jsonCall(ctx, method, path, in, expected, model.MaxJSONBytes, &out); err != nil {
		return model.Element{}, 0, err
	}
	return out.Element, out.Revision, nil
}

func (c *Client) revision(ctx context.Context, method, path string, in any, expected *model.Revision) (model.Revision, error) {
	var out revisionMessage
	if err := c.jsonCall(ctx, method, path, in, expected, model.MaxJSONBytes, &out); err != nil {
		return 0, err
	}
	return out.Revision, nil
}

func (c *Client) Get(ctx context.Context, id string) (model.Element, model.Revision, error) {
	p, err := elementPath(id)
	if err != nil {
		return model.Element{}, 0, err
	}
	return c.element(ctx, "GET", p, nil, nil)
}

func (c *Client) Create(ctx context.Context, in model.CreateInput, expected *model.Revision) (model.Element, model.Revision, error) {
	return c.element(ctx, "POST", "elements", in, expected)
}

func (c *Client) Update(ctx context.Context, id string, in model.UpdatePatch, expected *model.Revision) (model.Element, model.Revision, error) {
	p, err := elementPath(id)
	if err != nil {
		return model.Element{}, 0, err
	}
	return c.element(ctx, "PATCH", p, in, expected)
}

func (c *Client) Delete(ctx context.Context, id string, expected *model.Revision) (model.Revision, error) {
	p, err := elementPath(id)
	if err != nil {
		return 0, err
	}
	return c.revision(ctx, "DELETE", p, nil, expected)
}

func (c *Client) Link(ctx context.Context, id, blocker string, expected *model.Revision) (model.Element, model.Revision, error) {
	p, err := elementPath(id)
	if err != nil {
		return model.Element{}, 0, err
	}
	if strings.TrimSpace(blocker) == "" {
		return model.Element{}, 0, invalid("blocker ID required")
	}
	return c.element(ctx, "POST", p+"/links", blockerInput{blocker}, expected)
}

func (c *Client) Unlink(ctx context.Context, id, blocker string, expected *model.Revision) (model.Element, model.Revision, error) {
	p, err := elementPath(id)
	if err != nil {
		return model.Element{}, 0, err
	}
	if strings.TrimSpace(blocker) == "" {
		return model.Element{}, 0, invalid("blocker ID required")
	}
	return c.element(ctx, "DELETE", p+"/links/"+url.PathEscape(blocker), nil, expected)
}

func (c *Client) Claim(ctx context.Context, id string, in model.ClaimInput, expected *model.Revision) (model.Element, model.Revision, error) {
	p, err := elementPath(id)
	if err != nil {
		return model.Element{}, 0, err
	}
	return c.element(ctx, "POST", p+"/claim", in, expected)
}

func (c *Client) Release(ctx context.Context, id string, in model.ReleaseInput, expected *model.Revision) (model.Element, model.Revision, error) {
	p, err := elementPath(id)
	if err != nil {
		return model.Element{}, 0, err
	}
	return c.element(ctx, "POST", p+"/release", in, expected)
}

func (c *Client) AddNote(ctx context.Context, id, author, text string, expected *model.Revision) (model.Element, model.Revision, error) {
	p, err := elementPath(id)
	if err != nil {
		return model.Element{}, 0, err
	}
	return c.element(ctx, "POST", p+"/notes", noteInput{author, text}, expected)
}

func (c *Client) ChecklistOp(ctx context.Context, id string, in model.ChecklistAction, expected *model.Revision) (model.Element, model.Revision, error) {
	p, err := elementPath(id)
	if err != nil {
		return model.Element{}, 0, err
	}
	return c.element(ctx, "POST", p+"/checklist", in, expected)
}

func resourcePath(id, name string) (string, error) {
	ep, err := elementPath(id)
	if err != nil {
		return "", err
	}
	if err := model.ValidateResourceName(name); err != nil {
		return "", err
	}
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return ep + "/resources/" + strings.Join(parts, "/"), nil
}

func (c *Client) AttachResource(ctx context.Context, id string, in model.ResourceInput, content io.Reader, expected *model.Revision) (model.Resource, model.Revision, error) {
	if c.project == "" {
		return model.Resource{}, 0, invalid("a project is required")
	}
	path, err := resourcePath(id, in.Name)
	if err != nil {
		return model.Resource{}, 0, err
	}
	if err := model.ValidateResourceDescription(in.Description); err != nil {
		return model.Resource{}, 0, err
	}
	var out resourceMessage
	switch in.Kind {
	case model.ResourceKindLink:
		if err := model.ValidateLinkURI(in.URI); err != nil {
			return model.Resource{}, 0, err
		}
		if err := c.jsonCall(ctx, "PUT", path, in, expected, model.MaxJSONBytes, &out); err != nil {
			return model.Resource{}, 0, err
		}
	case model.ResourceKindFile:
		if content == nil {
			return model.Resource{}, 0, model.NewError(model.CodeInvalidResource, "file content required")
		}
		data, err := io.ReadAll(io.LimitReader(content, model.MaxResourceBytes+1))
		if err != nil {
			return model.Resource{}, 0, model.NewError(model.CodeTransportError, err.Error())
		}
		if len(data) > model.MaxResourceBytes {
			return model.Resource{}, 0, model.NewError(model.CodePayloadTooLarge, "resource exceeds size limit")
		}
		h := make(http.Header)
		h.Set("Content-Type", "application/octet-stream")
		h.Set(resourceKind, in.Kind)
		h.Set(resourceDescription, url.PathEscape(in.Description))
		resp, sendErr := c.send(ctx, "PUT", path, bytes.NewReader(data), h, expected)
		if sendErr != nil {
			return model.Resource{}, 0, sendErr
		}
		if err := readJSONBounded(ctx, resp, model.MaxJSONBytes, &out); err != nil {
			return model.Resource{}, 0, err
		}
	default:
		return model.Resource{}, 0, model.NewError(model.CodeInvalidResource, "invalid resource kind")
	}
	return out.Resource, out.Revision, nil
}

func (c *Client) ListResources(ctx context.Context, id string) ([]model.Resource, model.Revision, error) {
	p, err := elementPath(id)
	if err != nil {
		return nil, 0, err
	}
	var out resourcesMessage
	if err := c.jsonCall(ctx, "GET", p+"/resources", nil, nil, model.MaxJSONBytes, &out); err != nil {
		return nil, 0, err
	}
	return array(out.Resources), out.Revision, nil
}

func (c *Client) ReadResource(ctx context.Context, id, name string) (model.Resource, io.ReadCloser, model.Revision, error) {
	if c.project == "" {
		return model.Resource{}, nil, 0, invalid("a project is required")
	}
	path, err := resourcePath(id, name)
	if err != nil {
		return model.Resource{}, nil, 0, err
	}
	resp, err := c.send(ctx, "GET", path, nil, nil, nil)
	if err != nil {
		return model.Resource{}, nil, 0, err
	}
	h := resp.Header
	resName, err := decodeEscapedHeader(h, resourceName)
	if err != nil {
		_ = resp.Body.Close()
		return model.Resource{}, nil, 0, err
	}
	resURI, err := decodeEscapedHeader(h, resourceURI)
	if err != nil {
		_ = resp.Body.Close()
		return model.Resource{}, nil, 0, err
	}
	resDesc, err := decodeEscapedHeader(h, resourceDescription)
	if err != nil {
		_ = resp.Body.Close()
		return model.Resource{}, nil, 0, err
	}
	res := model.Resource{
		Name:        resName,
		Kind:        h.Get(resourceKind),
		URI:         resURI,
		SHA256:      h.Get(resourceSHA),
		Description: resDesc,
	}
	if res.Kind == model.ResourceKindFile && resp.ContentLength >= 0 {
		res.Size = resp.ContentLength
	}
	if rawCreated := h.Get(resourceCreated); rawCreated != "" {
		if ts, err := time.Parse(time.RFC3339Nano, rawCreated); err == nil {
			res.CreatedAt = ts.UTC().Round(0)
		}
	}
	var rev model.Revision
	if etag := h.Get("ETag"); etag != "" {
		if parsed, ok := parseRevisionTag(etag); ok {
			rev = parsed
		}
	}
	return res, resp.Body, rev, nil
}

func (c *Client) RemoveResource(ctx context.Context, id, name string, expected *model.Revision) (model.Revision, error) {
	if c.project == "" {
		return 0, invalid("a project is required")
	}
	path, err := resourcePath(id, name)
	if err != nil {
		return 0, err
	}
	return c.revision(ctx, "DELETE", path, nil, expected)
}

func (c *Client) Plan(ctx context.Context, opts model.PlanOptions) (model.Plan, model.Revision, error) {
	params := url.Values{"scope": {opts.ScopeID}, "active": {strconv.FormatBool(opts.Active)}}
	var out planMessage
	if err := c.jsonCall(ctx, "GET", "plan?"+params.Encode(), nil, nil, model.MaxJSONBytes, &out); err != nil {
		return model.Plan{}, 0, err
	}
	out.Plan.Phases = array(out.Plan.Phases)
	out.Plan.CriticalPath = array(out.Plan.CriticalPath)
	out.Plan.Cycles = array(out.Plan.Cycles)
	out.Plan.Problems = array(out.Plan.Problems)
	return out.Plan, out.Revision, nil
}

func (c *Client) Frontier(ctx context.Context, opts model.FrontierOptions) ([]model.FrontierItem, model.Revision, error) {
	params := url.Values{"type": {opts.Type}, "repo": {opts.Repo}, "include_assigned": {strconv.FormatBool(opts.IncludeAssigned)}}
	var out frontierMessage
	if err := c.jsonCall(ctx, "GET", "frontier?"+params.Encode(), nil, nil, model.MaxJSONBytes, &out); err != nil {
		return nil, 0, err
	}
	return array(out.Items), out.Revision, nil
}

func (c *Client) Diagnose(ctx context.Context) (model.DiagnoseReport, error) {
	var out model.DiagnoseReport
	if err := c.jsonCall(ctx, "GET", "diagnose", nil, nil, model.MaxJSONBytes, &out); err != nil {
		return model.DiagnoseReport{}, err
	}
	out.Cycles = array(out.Cycles)
	out.Problems = array(out.Problems)
	out.Warnings = array(out.Warnings)
	return out, nil
}

func (c *Client) Export(ctx context.Context) (model.Snapshot, error) {
	var out model.Snapshot
	if err := c.jsonCall(ctx, "GET", "export", nil, nil, model.MaxSnapshotBytes, &out); err != nil {
		return model.Snapshot{}, err
	}
	if out.Counters == nil {
		out.Counters = map[string]uint64{}
	}
	out.Elements = array(out.Elements)
	if out.Blobs == nil {
		out.Blobs = map[string][]byte{}
	}
	return out, nil
}

func (c *Client) Import(ctx context.Context, in model.Snapshot, expected *model.Revision) (model.Revision, error) {
	return c.revision(ctx, "POST", "import", in, expected)
}
