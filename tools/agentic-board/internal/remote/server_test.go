package remote_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/relux-works/agentic-board/internal/localfs"
	"github.com/relux-works/agentic-board/internal/model"
	"github.com/relux-works/agentic-board/internal/remote"
)

func newTestServer(t *testing.T, token string) (*remote.Server, string) {
	t.Helper()
	root := t.TempDir()
	srv, err := remote.NewServer(remote.ServerOptions{
		Token:  token,
		Commit: "testsha",
		OpenProject: func(ctx context.Context, projectID string, create bool) (model.DataProvider, error) {
			dir := filepath.Join(root, projectID)
			if create {
				return localfs.InitWithContext(ctx, dir, projectID)
			}
			return localfs.OpenWithProject(ctx, dir, projectID)
		},
		ListProjects: func() ([]string, error) {
			entries, err := os.ReadDir(root)
			if err != nil {
				return nil, err
			}
			var out []string
			for _, e := range entries {
				if e.IsDir() {
					out = append(out, e.Name())
				}
			}
			return out, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, root
}

func doRaw(t *testing.T, handler http.Handler, method, target string, body []byte, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, "http://example.test"+target, rdr)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestServerAuthAndPublicHealthVersion(t *testing.T) {
	srv, _ := newTestServer(t, "secret-token-123")

	// Public GET /v1/health & /v1/version succeed without bearer token.
	for _, p := range []string{"/v1/health", "/v1/version"} {
		rec := doRaw(t, srv, http.MethodGet, p, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", p, rec.Code)
		}
	}

	// Non-GET on /v1/health or /v1/version MUST NOT bypass auth.
	for _, m := range []string{http.MethodPost, http.MethodHead, http.MethodDelete} {
		rec := doRaw(t, srv, m, "/v1/health", nil, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s /v1/health without token = %d, want 401", m, rec.Code)
		}
		if rec.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Fatalf("missing WWW-Authenticate Bearer header")
		}
		if m == http.MethodHead && rec.Body.Len() != 0 {
			t.Fatalf("HEAD 401 must have empty body, got %q", rec.Body.String())
		}
	}

	// Missing / wrong token / wrong scheme -> 401.
	for _, auth := range []string{"", "Bearer wrong", "Basic c2VjcmV0", "Bearer secret-token-1234"} {
		hdr := map[string]string{}
		if auth != "" {
			hdr["Authorization"] = auth
		}
		rec := doRaw(t, srv, http.MethodGet, "/v1/projects", nil, hdr)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("auth %q = %d, want 401", auth, rec.Code)
		}
	}

	// Valid bearer token succeeds.
	rec := doRaw(t, srv, http.MethodGet, "/v1/projects", nil, map[string]string{"Authorization": "Bearer secret-token-123"})
	if rec.Code != http.StatusOK {
		t.Fatalf("valid bearer GET /v1/projects = %d, want 200", rec.Code)
	}
}

func TestServerNonLoopbackRequiresTokenAndValidatesTokenChars(t *testing.T) {
	opener := func(context.Context, string, bool) (model.DataProvider, error) { return nil, nil }
	for _, addr := range []string{"0.0.0.0:8080", "192.168.1.5:8080", "[::]:8080"} {
		_, err := remote.NewServer(remote.ServerOptions{OpenProject: opener, ListenAddr: addr})
		if !errors.Is(err, model.ErrInvalidRequest) {
			t.Fatalf("non-loopback %s without token = %v, want ErrInvalidRequest", addr, err)
		}
		if _, err := remote.NewServer(remote.ServerOptions{OpenProject: opener, ListenAddr: addr, Token: "tok"}); err != nil {
			t.Fatalf("non-loopback %s with token failed: %v", addr, err)
		}
	}
	for _, addr := range []string{"127.0.0.1:0", "localhost:8080", "[::1]:8080"} {
		if _, err := remote.NewServer(remote.ServerOptions{OpenProject: opener, ListenAddr: addr}); err != nil {
			t.Fatalf("loopback %s without token failed: %v", addr, err)
		}
	}
	for _, badTok := range []string{" leading", "trailing ", "has space", "has\nnewline", "has\x00nul"} {
		_, err := remote.NewServer(remote.ServerOptions{OpenProject: opener, Token: badTok})
		if !errors.Is(err, model.ErrInvalidRequest) {
			t.Fatalf("bad token %q = %v, want ErrInvalidRequest", badTok, err)
		}
	}
}

func TestServerRedirectFree405AndHead(t *testing.T) {
	srv, _ := newTestServer(t, "")
	// No redirects on trailing slashes, dot segments, or double slashes.
	for _, p := range []string{
		"/v1/projects/",
		"/v1/projects/demo/elements/",
		"/v1/projects/demo/../other/info",
		"/v1/projects//demo/info",
		"/v1/projects/demo/elements/TASK-001/resources/%2e%2e/secret",
	} {
		rec := doRaw(t, srv, http.MethodGet, p, nil, nil)
		if rec.Code >= 300 && rec.Code < 400 {
			t.Fatalf("path %q redirected with %d", p, rec.Code)
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("path %q = %d, want 400 (body=%s)", p, rec.Code, rec.Body.String())
		}
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("path %q Content-Type = %q, want application/json", p, rec.Header().Get("Content-Type"))
		}
	}

	// 405 with Allow header + JSON body; HEAD 405 has empty body.
	rec := doRaw(t, srv, http.MethodDelete, "/v1/projects", nil, nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("DELETE /v1/projects = %d Allow=%q, want 405 GET, POST", rec.Code, rec.Header().Get("Allow"))
	}
	headRec := doRaw(t, srv, http.MethodHead, "/v1/health", nil, nil)
	if headRec.Code != http.StatusMethodNotAllowed || headRec.Header().Get("Allow") != "GET" || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD /v1/health = %d Allow=%q body=%d", headRec.Code, headRec.Header().Get("Allow"), headRec.Body.Len())
	}

	// Unknown route -> JSON 404.
	nf := doRaw(t, srv, http.MethodGet, "/v1/unknown", nil, nil)
	if nf.Code != http.StatusNotFound || !strings.HasPrefix(nf.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("GET /v1/unknown = %d ct=%q", nf.Code, nf.Header().Get("Content-Type"))
	}
}

func TestServerStrictJSONDuplicateKeysAndPreStorageValidation(t *testing.T) {
	openCalled := 0
	srv, err := remote.NewServer(remote.ServerOptions{
		OpenProject: func(context.Context, string, bool) (model.DataProvider, error) {
			openCalled++
			return nil, model.NewError(model.CodeNotFound, "should not open")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Duplicate keys, case-folded keys, unknown fields, trailing tokens, bad If-Match, bad resource headers -> fail BEFORE OpenProject.
	cases := []struct {
		method, path string
		body         string
		hdr          map[string]string
	}{
		{http.MethodPost, "/v1/projects/demo/elements", `{"type":"task","title":"a","title":"b"}`, nil},
		{http.MethodPost, "/v1/projects/demo/elements", `{"type":"task","Type":"bug","title":"a"}`, nil},
		{http.MethodPost, "/v1/projects/demo/elements", `{"type":"task","title":"a","extra":1}`, nil},
		{http.MethodPost, "/v1/projects/demo/elements", `{"type":"task","title":"a"} {"trailing":1}`, nil},
		{http.MethodPost, "/v1/projects/demo/elements", `{"type":"task","title":"a"}`, map[string]string{"If-Match": "rev-1"}},
		{http.MethodPut, "/v1/projects/demo/elements/TASK-001/resources/a.txt", "hi", map[string]string{"X-Resource-Kind": "file", "X-Resource-Description": "%ZZ"}},
		{http.MethodPut, "/v1/projects/demo/elements/TASK-001/resources/lnk", "https://example.com", map[string]string{"X-Resource-Kind": "link"}},
		{http.MethodGet, "/v1/projects/demo/elements?blocked=notabool", "", nil},
		{http.MethodGet, "/v1/projects/demo/elements?type=bogus", "", nil},
		{http.MethodGet, "/v1/projects/demo/elements?status=bogus", "", nil},
		{http.MethodGet, "/v1/projects/demo/elements?blocked=%ZZ", "", nil},
		{http.MethodGet, "/v1/projects/demo/frontier?type=bogus", "", nil},
		{http.MethodGet, "/v1/projects/demo/plan?scope=TASK-000", "", nil},
		{http.MethodGet, "/v1/projects/demo/elements/TASK-000", "", nil},
	}
	for _, tc := range cases {
		rec := doRaw(t, srv, tc.method, tc.path, []byte(tc.body), tc.hdr)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s %s body=%s = %d, want 400 (resp=%s)", tc.method, tc.path, tc.body, rec.Code, rec.Body.String())
		}
	}
	if openCalled != 0 {
		t.Fatalf("OpenProject called %d times on syntactically invalid requests, want 0", openCalled)
	}
}

func TestServerSanitizesInternalErrorsAndHandlesTimeouts(t *testing.T) {
	srv, err := remote.NewServer(remote.ServerOptions{
		RequestBudget: 50 * time.Millisecond,
		OpenProject: func(ctx context.Context, projectID string, create bool) (model.DataProvider, error) {
			if projectID == "leak" {
				return nil, errors.New("open /secret/host/path/board.json: permission denied")
			}
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Internal OS error MUST be sanitized so host paths never cross wire.
	rec := doRaw(t, srv, http.MethodGet, "/v1/projects/leak/info", nil, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("leak status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "/secret/host/path") {
		t.Fatalf("internal host path leaked in response: %s", rec.Body.String())
	}

	// Context deadline maps to 503 unavailable.
	rec = doRaw(t, srv, http.MethodGet, "/v1/projects/slow/info", nil, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("slow status = %d, want 503 (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestServerHTTPAndUnixLifecycleAndEscapedResourceRoundTrip(t *testing.T) {
	ctx := context.Background()
	srv, _ := newTestServer(t, "tok-xyz")

	// Start real TCP loopback + 0600 Unix socket synchronously via Listen() (ZERO time.Sleep!).
	sockDir, err := os.MkdirTemp("/tmp", "ab-sock-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)
	sockPath := filepath.Join(sockDir, "board.sock")

	// Pre-place stale non-socket refusal test first.
	regularFile := filepath.Join(sockDir, "not-a-sock")
	if err := os.WriteFile(regularFile, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	badSrv, err := remote.NewServer(remote.ServerOptions{
		OpenProject: func(context.Context, string, bool) (model.DataProvider, error) { return nil, nil },
		UnixSocket:  regularFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := badSrv.Listen(); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("non-socket file listen = %v, want ErrInvalidRequest", err)
	}

	root := t.TempDir()
	liveSrv, err := remote.NewServer(remote.ServerOptions{
		Token:      "tok-xyz",
		Commit:     "abc123",
		ListenAddr: "127.0.0.1:0",
		UnixSocket: sockPath,
		OpenProject: func(ctx context.Context, projectID string, create bool) (model.DataProvider, error) {
			dir := filepath.Join(root, projectID)
			if create {
				return localfs.InitWithContext(ctx, dir, projectID)
			}
			return localfs.OpenWithProject(ctx, dir, projectID)
		},
		ListProjects: func() ([]string, error) {
			entries, err := os.ReadDir(root)
			if err != nil {
				return nil, err
			}
			var out []string
			for _, e := range entries {
				if e.IsDir() {
					out = append(out, e.Name())
				}
			}
			return out, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	listeners, err := liveSrv.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	tcpAddr := listeners[0].Addr().String()

	// Verify 0600 permissions on Unix socket.
	fi, err := os.Lstat(sockPath)
	if err != nil {
		t.Fatalf("lstat socket: %v", err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Fatalf("socket perms = %o, want 0600", fi.Mode().Perm())
	}

	serveCtx, cancelServe := context.WithCancel(ctx)
	serveDone := make(chan error, 1)
	go func() { serveDone <- liveSrv.Serve(serveCtx, listeners) }()
	stopped := false
	stopServe := func() error {
		if stopped {
			return nil
		}
		stopped = true
		cancelServe()
		return <-serveDone
	}
	defer func() {
		if err := stopServe(); err != nil {
			t.Errorf("Serve shutdown error: %v", err)
		}
	}()

	_ = srv
	httpClient, err := remote.NewClient(remote.ClientOptions{Endpoint: "http://" + tcpAddr, Project: "alpha", Token: "tok-xyz"})
	if err != nil {
		t.Fatal(err)
	}
	defer httpClient.Close()

	unixClient, err := remote.NewClient(remote.ClientOptions{Endpoint: "unix://" + sockPath, Project: "alpha", Token: "tok-xyz"})
	if err != nil {
		t.Fatal(err)
	}
	defer unixClient.Close()

	if err := httpClient.CreateProject(ctx, "alpha"); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	el, _, err := httpClient.Create(ctx, model.CreateInput{Type: model.TypeTask, Title: "Escaped resource"}, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Zero-byte file + UTF-8/percent/plus in name and description.
	resName := "docs/100%+café.txt"
	resDesc := "50%+50% = café\nline2"
	res, rev, err := httpClient.AttachResource(ctx, el.ID, model.ResourceInput{
		Name: resName, Kind: model.ResourceKindFile, Description: resDesc,
	}, bytes.NewReader(nil), nil)
	if err != nil {
		t.Fatalf("AttachResource 0-byte: %v", err)
	}
	gotRes, rc, gotRev, err := unixClient.ReadResource(ctx, el.ID, resName)
	if err != nil {
		t.Fatalf("ReadResource via Unix: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if len(data) != 0 || gotRes.Size != 0 || gotRes.Name != resName || gotRes.Description != resDesc || gotRev != rev || gotRes.SHA256 != res.SHA256 {
		t.Fatalf("0-byte escaped round-trip mismatch: gotRes=%+v gotRev=%d wantRev=%d data=%d", gotRes, gotRev, rev, len(data))
	}

	// Verify shutdown cleans up Unix socket path.
	if err := stopServe(); err != nil {
		t.Fatalf("Serve error: %v", err)
	}
	if _, err := os.Lstat(sockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket not cleaned up after shutdown: %v", err)
	}
}

func TestDelayedBodyTimeoutActiveDrainTypedCyclesAndExactCapExport(t *testing.T) {
	ctx := context.Background()

	// 1. Real listener: delayed request body interrupted at RequestBudget -> 503 unavailable!
	root := t.TempDir()
	srv, err := remote.NewServer(remote.ServerOptions{
		ListenAddr:    "127.0.0.1:0",
		RequestBudget: 90 * time.Millisecond,
		ReadTimeout:   5 * time.Second,
		WriteTimeout:  5 * time.Second,
		OpenProject: func(ctx context.Context, projectID string, create bool) (model.DataProvider, error) {
			dir := filepath.Join(root, projectID)
			if create {
				return localfs.InitWithContext(ctx, dir, projectID)
			}
			return localfs.OpenWithProject(ctx, dir, projectID)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	lns, err := srv.Listen()
	if err != nil {
		t.Fatal(err)
	}
	addr := lns[0].Addr().String()
	serveCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(serveCtx, lns) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}()

	for _, reqPath := range []string{"/v1/projects/demo/elements", "/v1/projects"} {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.WriteString(conn, "POST "+reqPath+" HTTP/1.1\r\nHost: "+addr+"\r\nContent-Length: 100\r\nContent-Type: application/json\r\n\r\n{\"")
		if err != nil {
			_ = conn.Close()
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		respBytes, _ := io.ReadAll(conn)
		_ = conn.Close()
		if !strings.Contains(string(respBytes), "503 Service Unavailable") || !strings.Contains(string(respBytes), `"unavailable"`) {
			t.Fatalf("delayed body on %s did not return 503 unavailable: %q", reqPath, string(respBytes))
		}
	}

	// 2. Active-request drain on Serve shutdown + typed cycles detail + exact-cap /export without trailing newline.
	inHandler := make(chan struct{})
	releaseHandler := make(chan struct{})
	drainSrv, err := remote.NewServer(remote.ServerOptions{
		ListenAddr: "127.0.0.1:0",
		OpenProject: func(ctx context.Context, projectID string, create bool) (model.DataProvider, error) {
			if projectID == "drain" {
				close(inHandler)
				<-releaseHandler
			}
			dir := filepath.Join(root, projectID)
			if create {
				return localfs.InitWithContext(ctx, dir, projectID)
			}
			return localfs.OpenWithProject(ctx, dir, projectID)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := localfs.Init(filepath.Join(root, "drain"), "drain"); err != nil {
		t.Fatal(err)
	}
	drainLns, err := drainSrv.Listen()
	if err != nil {
		t.Fatal(err)
	}
	drainAddr := drainLns[0].Addr().String()
	drainCtx, drainCancel := context.WithCancel(ctx)
	drainDone := make(chan error, 1)
	go func() { drainDone <- drainSrv.Serve(drainCtx, drainLns) }()

	reqDone := make(chan int, 1)
	go func() {
		resp, err := http.Get("http://" + drainAddr + "/v1/projects/drain/info")
		if err != nil {
			reqDone <- -1
			return
		}
		_ = resp.Body.Close()
		reqDone <- resp.StatusCode
	}()
	<-inHandler
	drainCancel()
	select {
	case err := <-drainDone:
		t.Fatalf("Serve returned before active request finished: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(releaseHandler)
	if code := <-reqDone; code != http.StatusOK {
		t.Fatalf("drained active request status = %d, want 200", code)
	}
	if err := <-drainDone; err != nil {
		t.Fatalf("Serve drain error: %v", err)
	}

	// 3. Typed []model.Cycle error detail parity + /export exact JSON without trailing newline.
	cli, err := remote.NewClient(remote.ClientOptions{Endpoint: "http://" + addr, Project: "cyc"})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if err := cli.CreateProject(ctx, "cyc"); err != nil {
		t.Fatal(err)
	}
	a, _, err := cli.Create(ctx, model.CreateInput{Type: model.TypeTask, Title: "A"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := cli.Create(ctx, model.CreateInput{Type: model.TypeTask, Title: "B", BlockedBy: []string{a.ID}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = cli.Link(ctx, a.ID, b.ID, nil)
	me, ok := model.AsError(err)
	if !ok || me.Code != model.CodeDependencyCycle {
		t.Fatalf("expected dependency_cycle, got %v", err)
	}
	cycles, ok := me.Details["cycles"].([]model.Cycle)
	if !ok || len(cycles) == 0 {
		t.Fatalf("remote cycle details not decoded as []model.Cycle: %#v", me.Details)
	}
	// Raw /export response must NOT append a trailing newline (preserves exact 32 MiB round-trip!).
	resp, err := http.Get("http://" + addr + "/v1/projects/cyc/export")
	if err != nil {
		t.Fatal(err)
	}
	rawExp, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || len(rawExp) == 0 || rawExp[len(rawExp)-1] == '\n' {
		t.Fatalf("/export appended trailing newline or failed: len=%d last=%q err=%v", len(rawExp), rawExp[len(rawExp)-1], err)
	}
}

func TestClientRejectsMalformedEndpoints(t *testing.T) {
	for _, bad := range []string{
		"ftp://127.0.0.1:8080",
		"http://user:pass@127.0.0.1:8080",
		"http://127.0.0.1:8080?x=1",
		"http://127.0.0.1:8080#frag",
		"http://",
		"unix://relative/path.sock",
		"unix://host/abs/path.sock",
	} {
		if _, err := remote.NewClient(remote.ClientOptions{Endpoint: bad}); !errors.Is(err, model.ErrInvalidRequest) {
			t.Fatalf("NewClient(%q) = %v, want ErrInvalidRequest", bad, err)
		}
	}
}

func FuzzIfMatchAndWirePath(f *testing.F) {
	f.Add(`"rev-0"`, "/v1/health")
	f.Add(`"rev-18446744073709551615"`, "/v1/projects/alpha/elements/TASK-001/resources/a%2Fb")
	f.Add(`rev-7`, "/v1/projects/../etc/passwd")
	f.Add(`"rev-01"`, "/v1/projects/alpha/elements/")
	f.Add(``, "/v1/projects/alpha/elements/TASK-001/resources/%ZZ")
	f.Fuzz(func(t *testing.T, ifMatch, path string) {
		h := http.Header{}
		if ifMatch != "" {
			h.Add("If-Match", ifMatch)
		}
		rev, err := remote.ParseIfMatch(h)
		if err == nil && rev != nil {
			if !strings.HasPrefix(ifMatch, `"rev-`) || !strings.HasSuffix(ifMatch, `"`) {
				t.Fatalf("accepted non-canonical If-Match %q", ifMatch)
			}
		}
		segs, err := remote.ParseWirePath(path)
		if err == nil {
			if len(segs) == 0 {
				t.Fatalf("empty segs accepted for %q", path)
			}
			for _, s := range segs {
				if s == "" || s == "." || s == ".." {
					t.Fatalf("invalid segment %q accepted from %q", s, path)
				}
			}
		}
	})
}

// --- Targeted Mutation Gate Tests (CONF-003) ---

func TestMutKill_Remote_AuthConstantTime(t *testing.T) {
	srv, _ := newTestServer(t, "top-secret")
	rec := doRaw(t, srv, http.MethodGet, "/v1/projects", nil, map[string]string{"Authorization": "Bearer wrong"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("MUTATION_KILL:remote-auth-gate wrong bearer token got %d, want 401", rec.Code)
	}
}

func TestMutKill_Remote_AuthHealthMethod(t *testing.T) {
	srv, _ := newTestServer(t, "top-secret")
	rec := doRaw(t, srv, http.MethodPost, "/v1/health", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("MUTATION_KILL:remote-auth-health-method POST /v1/health without token got %d, want 401", rec.Code)
	}
}

func TestMutKill_Remote_InfoTargetSanitize(t *testing.T) {
	srv, root := newTestServer(t, "")
	if _, err := localfs.Init(filepath.Join(root, "demo"), "demo"); err != nil {
		t.Fatal(err)
	}
	rec := doRaw(t, srv, http.MethodGet, "/v1/projects/demo/info", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /info status = %d, want 200", rec.Code)
	}
	var info model.BoardInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Target != "" {
		t.Fatalf("MUTATION_KILL:remote-info-target-sanitize leaked local target %q", info.Target)
	}
}

func TestMutKill_Remote_NonLoopbackToken(t *testing.T) {
	_, err := remote.NewServer(remote.ServerOptions{
		OpenProject: func(context.Context, string, bool) (model.DataProvider, error) { return nil, nil },
		ListenAddr:  "0.0.0.0:8080",
	})
	if !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:remote-nonloopback-token expected ErrInvalidRequest, got %v", err)
	}
}

func TestMutKill_Remote_WirePathNoClean(t *testing.T) {
	if _, err := remote.ParseWirePath("/v1/projects/p/../other/info"); err == nil {
		t.Fatalf("MUTATION_KILL:remote-wire-path-noclean accepted dot-dot segment")
	}
	if _, err := remote.ParseWirePath("/v1/projects/p/elements/"); err == nil {
		t.Fatalf("MUTATION_KILL:remote-wire-path-noclean accepted trailing slash")
	}
}

func TestMutKill_Remote_IfMatchStrict(t *testing.T) {
	hMulti := http.Header{"If-Match": {`"rev-1"`, `"rev-2"`}}
	if _, err := remote.ParseIfMatch(hMulti); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:remote-ifmatch-strict accepted multiple If-Match headers: %v", err)
	}
	hLead := http.Header{"If-Match": {`"rev-01"`}}
	if _, err := remote.ParseIfMatch(hLead); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:remote-ifmatch-strict accepted leading zero If-Match: %v", err)
	}
}

func TestMutKill_Remote_MaxBytesLimit(t *testing.T) {
	srv, _ := newTestServer(t, "")
	big := bytes.Repeat([]byte("a"), model.MaxJSONBytes+128)
	rec := doRaw(t, srv, http.MethodPost, "/v1/projects/demo/elements", big, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("MUTATION_KILL:remote-maxbytes-413 oversized body got %d, want 413", rec.Code)
	}
}

func TestMutKill_Remote_Uint64Details(t *testing.T) {
	const bigExp uint64 = (1 << 53) + 7
	const bigAct uint64 = (1 << 53) + 9
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPreconditionFailed)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"code":    model.CodeRevisionConflict,
				"message": "revision mismatch",
				"details": map[string]any{"expected": bigExp, "actual": bigAct},
			},
		})
	}))
	defer ts.Close()
	cli, err := remote.NewClient(remote.ClientOptions{Endpoint: ts.URL, Project: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	_, rev, err := cli.Create(context.Background(), model.CreateInput{Type: model.TypeTask, Title: "x"}, nil)
	if rev != 0 {
		t.Fatalf("expected zero rev on error, got %d", rev)
	}
	me, ok := model.AsError(err)
	if !ok || me.Code != model.CodeRevisionConflict {
		t.Fatalf("expected revision_conflict, got %v", err)
	}
	gotExp, ok1 := me.Details["expected"].(uint64)
	gotAct, ok2 := me.Details["actual"].(uint64)
	if !ok1 || !ok2 || gotExp != bigExp || gotAct != bigAct {
		t.Fatalf("MUTATION_KILL:remote-uint64-details uint64 details lost precision: %#v", me.Details)
	}
}
