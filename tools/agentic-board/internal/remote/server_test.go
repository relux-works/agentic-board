package remote_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	// Route 404 and method 405 MUST take precedence over query-parameter errors!
	for _, target := range []string{"/v1/projects", "/v1/projects?type=task", "/v1/projects?x=%ZZ"} {
		rec := doRaw(t, srv, http.MethodPut, target, nil, nil)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, POST" {
			t.Fatalf("PUT %s = %d Allow=%q, want 405 GET, POST (body=%s)", target, rec.Code, rec.Header().Get("Allow"), rec.Body.String())
		}
	}
	rec := doRaw(t, srv, http.MethodDelete, "/v1/projects", nil, nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("DELETE /v1/projects = %d Allow=%q, want 405 GET, POST", rec.Code, rec.Header().Get("Allow"))
	}
	rec = doRaw(t, srv, http.MethodPost, "/v1/projects/demo/info?bad=1", nil, nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
		t.Fatalf("POST /v1/projects/demo/info?bad=1 = %d Allow=%q, want 405 GET", rec.Code, rec.Header().Get("Allow"))
	}
	headRec := doRaw(t, srv, http.MethodHead, "/v1/health", nil, nil)
	if headRec.Code != http.StatusMethodNotAllowed || headRec.Header().Get("Allow") != "GET" || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD /v1/health = %d Allow=%q body=%d", headRec.Code, headRec.Header().Get("Allow"), headRec.Body.Len())
	}

	// Unknown route -> JSON 404 even with malformed query string.
	for _, target := range []string{"/v1/unknown", "/v1/nonexistent?x=%ZZ"} {
		nf := doRaw(t, srv, http.MethodGet, target, nil, nil)
		if nf.Code != http.StatusNotFound || !strings.HasPrefix(nf.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("GET %s = %d ct=%q", target, nf.Code, nf.Header().Get("Content-Type"))
		}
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
		{http.MethodPut, "/v1/projects/demo/elements/TASK-001/resources/lnk", `{"name":"lnk","kind":"","uri":"docs/a"}`, map[string]string{"Content-Type": "application/json"}},
		{http.MethodPut, "/v1/projects/demo/elements/TASK-001/resources/lnk", `{"kind":"link","uri":"docs/a"}`, map[string]string{"Content-Type": "application/json"}},
		{http.MethodGet, "/v1/projects/demo/elements?blocked=notabool", "", nil},
		{http.MethodGet, "/v1/projects/demo/elements?blocked=true&blocked=bad", "", nil},
		{http.MethodGet, "/v1/projects/demo/elements?type=task&type=bug", "", nil},
		{http.MethodGet, "/v1/projects/demo/elements?type=bogus", "", nil},
		{http.MethodGet, "/v1/projects/demo/elements?status=bogus", "", nil},
		{http.MethodGet, "/v1/projects/demo/elements?blocked=%ZZ", "", nil},
		{http.MethodGet, "/v1/projects/demo/info?x=%ZZ", "", nil},
		{http.MethodGet, "/v1/projects/demo/info?type=task", "", nil},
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
	// Oversized GET bodies MUST return 413 payload_too_large with 0 OpenProject calls!
	oversized := bytes.Repeat([]byte("x"), model.MaxJSONBytes+64)
	for _, path := range []string{"/v1/projects", "/v1/projects/demo/info", "/v1/projects/demo/elements"} {
		rec := doRaw(t, srv, http.MethodGet, path, oversized, nil)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversized GET %s = %d, want 413 (resp=%s)", path, rec.Code, rec.Body.String())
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
		select {
		case err := <-serveDone:
			return err
		case <-time.After(5 * time.Second):
			return errors.New("timed out waiting for Serve shutdown")
		}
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
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("timed out waiting for delayed-body Serve shutdown")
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
	select {
	case <-inHandler:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for active handler")
	}
	drainCancel()
	select {
	case err := <-drainDone:
		t.Fatalf("Serve returned before active request finished: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(releaseHandler)
	select {
	case code := <-reqDone:
		if code != http.StatusOK {
			t.Fatalf("drained active request status = %d, want 200", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for drained request completion")
	}
	select {
	case err := <-drainDone:
		if err != nil {
			t.Fatalf("Serve drain error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Serve drain shutdown")
	}

	// 3. Live Unix socket refusal & stale Unix socket cleanup + rebind!
	sockDir, err := os.MkdirTemp("/tmp", "ab-ucheck-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)
	liveSock := filepath.Join(sockDir, "live.sock")
	activeLn, err := net.Listen("unix", liveSock)
	if err != nil {
		t.Fatal(err)
	}
	liveCheckSrv, err := remote.NewServer(remote.ServerOptions{
		UnixSocket:  liveSock,
		OpenProject: func(context.Context, string, bool) (model.DataProvider, error) { return nil, nil },
	})
	if err != nil {
		_ = activeLn.Close()
		t.Fatal(err)
	}
	if _, err := liveCheckSrv.Listen(); err == nil {
		_ = activeLn.Close()
		t.Fatal("Listen succeeded over an active live Unix socket")
	}
	if _, statErr := os.Lstat(liveSock); statErr != nil {
		_ = activeLn.Close()
		t.Fatalf("live Unix socket was unlinked on refused Listen: %v", statErr)
	}
	_ = activeLn.Close()
	// Create a genuine stale Unix socket (listener closed without unlinking) and verify Listen rebinds cleanly!
	staleSock := filepath.Join(sockDir, "stale.sock")
	staleLn, err := net.Listen("unix", staleSock)
	if err != nil {
		t.Fatal(err)
	}
	staleLn.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = staleLn.Close()
	staleSrv, err := remote.NewServer(remote.ServerOptions{
		UnixSocket:  staleSock,
		OpenProject: func(context.Context, string, bool) (model.DataProvider, error) { return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	reboundLns, err := staleSrv.Listen()
	if err != nil {
		t.Fatalf("stale Unix socket was not cleaned up and rebound: %v", err)
	}
	for _, ln := range reboundLns {
		_ = ln.Close()
	}

	// 4. HTTPS / TLS round-trip via real TLS listener + ClientOptions.HTTPClient.
	tlsSrv, _ := newTestServer(t, "tls-tok")
	tlsTS := httptest.NewTLSServer(tlsSrv)
	defer tlsTS.Close()
	tlsCli, err := remote.NewClient(remote.ClientOptions{
		Endpoint:   tlsTS.URL,
		Project:    "tlsproj",
		Token:      "tls-tok",
		HTTPClient: tlsTS.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tlsCli.Close()
	if err := tlsCli.CreateProject(ctx, "tlsproj"); err != nil {
		t.Fatalf("TLS CreateProject: %v", err)
	}
	if info, err := tlsCli.Info(ctx); err != nil || info.Project != "tlsproj" {
		t.Fatalf("TLS Info: info=%+v err=%v", info, err)
	}

	// 5. Typed []model.Cycle error detail parity + exact 32 MiB snapshot Export/Import round-trip over HTTP (standard request budget)!
	capSrv, _ := newTestServer(t, "")
	capTS := httptest.NewServer(capSrv)
	defer capTS.Close()
	cli, err := remote.NewClient(remote.ClientOptions{Endpoint: capTS.URL, Project: "cyc"})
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
	// Construct exact 32 MiB snapshot with 2 independently padded blobs (mod3==1 -> "==" and mod3==2 -> "=")
	// and verify raw wire Import -> Export (no trailing newline) -> re-Import + 32 MiB+1 refusal on BOTH HTTP and Unix sockets!
	blob1 := bytes.Repeat([]byte("k"), (7<<20)+1)
	blob2 := bytes.Repeat([]byte("m"), (8<<20)+2)
	sum1 := sha256.Sum256(blob1)
	sum2 := sha256.Sum256(blob2)
	hex1 := hex.EncodeToString(sum1[:])
	hex2 := hex.EncodeToString(sum2[:])
	exactSnap := model.Snapshot{
		Project: "cyc", SchemaVersion: model.SchemaVersion, Revision: 3,
		Counters: map[string]uint64{"task": 1},
		Elements: []model.Element{{
			ID: "TASK-001", Type: "task", Title: "exact", Description: "x", Status: "open", Priority: "medium",
			Resources: []model.Resource{
				{Name: "b1.bin", Kind: "file", SHA256: hex1, Size: int64(len(blob1))},
				{Name: "b2.bin", Kind: "file", SHA256: hex2, Size: int64(len(blob2))},
			},
		}},
		Blobs: map[string][]byte{
			"TASK-001/b1.bin": blob1,
			"TASK-001/b2.bin": blob2,
		},
	}
	baseRaw, _ := json.Marshal(exactSnap)
	exactSnap.Elements[0].Description = strings.Repeat("p", model.MaxSnapshotBytes-len(baseRaw)+1)
	rawExact, _ := json.Marshal(exactSnap)
	if len(rawExact) != model.MaxSnapshotBytes {
		t.Fatalf("constructed exact snapshot len=%d, want %d", len(rawExact), model.MaxSnapshotBytes)
	}
	rawOver := append(bytes.Clone(rawExact), ' ')

	checkExactWireRoundTrip := func(t *testing.T, label string, hc *http.Client, baseURL string) {
		t.Helper()
		// 1. Exact 32 MiB Import
		impResp, err := hc.Post(baseURL+"/v1/projects/cyc/import", "application/json", bytes.NewReader(rawExact))
		if err != nil {
			t.Fatalf("%s exact Import: %v", label, err)
		}
		impBody, _ := io.ReadAll(impResp.Body)
		_ = impResp.Body.Close()
		if impResp.StatusCode != http.StatusOK {
			t.Fatalf("%s exact 32 MiB Import = %d body=%s, want 200", label, impResp.StatusCode, impBody)
		}
		// 2. Exact 32 MiB Export (verify exact byte cap + no trailing newline)
		expResp, err := hc.Get(baseURL + "/v1/projects/cyc/export")
		if err != nil {
			t.Fatalf("%s exact Export: %v", label, err)
		}
		rawExp, err := io.ReadAll(expResp.Body)
		_ = expResp.Body.Close()
		if err != nil || expResp.StatusCode != http.StatusOK || len(rawExp) != model.MaxSnapshotBytes || rawExp[len(rawExp)-1] == '\n' {
			t.Fatalf("%s exact 32 MiB /export status=%d len=%d err=%v", label, expResp.StatusCode, len(rawExp), err)
		}
		// 3. Re-Import the EXACT wire bytes emitted by /export
		reResp, err := hc.Post(baseURL+"/v1/projects/cyc/import", "application/json", bytes.NewReader(rawExp))
		if err != nil {
			t.Fatalf("%s exact re-Import: %v", label, err)
		}
		reBody, _ := io.ReadAll(reResp.Body)
		_ = reResp.Body.Close()
		if reResp.StatusCode != http.StatusOK {
			t.Fatalf("%s exact 32 MiB re-Import = %d body=%s, want 200", label, reResp.StatusCode, reBody)
		}
		// 4. 32 MiB + 1 Import -> 413 payload_too_large
		overResp, err := hc.Post(baseURL+"/v1/projects/cyc/import", "application/json", bytes.NewReader(rawOver))
		if err != nil {
			t.Fatalf("%s 32 MiB+1 Import: %v", label, err)
		}
		overBody, _ := io.ReadAll(overResp.Body)
		_ = overResp.Body.Close()
		if overResp.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(string(overBody), `"payload_too_large"`) {
			t.Fatalf("%s 32 MiB+1 Import = %d body=%s, want 413 payload_too_large", label, overResp.StatusCode, overBody)
		}
	}

	// Run HTTP and Unix exact 32 MiB Import -> Export -> re-Import + 32 MiB+1 checks concurrently on isolated backends.
	t.Run("exact_cap_matrix", func(t *testing.T) {
		t.Run("http", func(t *testing.T) {
			t.Parallel()
			checkExactWireRoundTrip(t, "HTTP", capTS.Client(), capTS.URL)
		})
		t.Run("unix", func(t *testing.T) {
			t.Parallel()
			uRoot := t.TempDir()
			uSockDir, err := os.MkdirTemp("/tmp", "ab-ucap-*")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(uSockDir)
			uSock := filepath.Join(uSockDir, "cap.sock")
			uSrv, err := remote.NewServer(remote.ServerOptions{
				UnixSocket: uSock,
				OpenProject: func(ctx context.Context, projectID string, create bool) (model.DataProvider, error) {
					dir := filepath.Join(uRoot, projectID)
					if create {
						return localfs.InitWithContext(ctx, dir, projectID)
					}
					return localfs.OpenWithProject(ctx, dir, projectID)
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			uLns, err := uSrv.Listen()
			if err != nil {
				t.Fatal(err)
			}
			uCtx, uCancel := context.WithCancel(ctx)
			uDone := make(chan error, 1)
			go func() { uDone <- uSrv.Serve(uCtx, uLns) }()
			defer func() {
				uCancel()
				select {
				case err := <-uDone:
					if err != nil {
						t.Errorf("Unix cap Serve: %v", err)
					}
				case <-time.After(5 * time.Second):
					t.Errorf("timed out waiting for Unix cap Serve shutdown")
				}
			}()
			uCli, err := remote.NewClient(remote.ClientOptions{Endpoint: "unix://" + uSock, Project: "cyc"})
			if err != nil {
				t.Fatal(err)
			}
			defer uCli.Close()
			if err := uCli.CreateProject(ctx, "cyc"); err != nil {
				t.Fatal(err)
			}
			unixHC := &http.Client{
				Transport: &http.Transport{
					DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
						return (&net.Dialer{}).DialContext(ctx, "unix", uSock)
					},
				},
			}
			checkExactWireRoundTrip(t, "Unix", unixHC, "http://unix")
		})
	})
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

func TestMutKill_Remote_ClientAttachNilReader(t *testing.T) {
	cli, err := remote.NewClient(remote.ClientOptions{Endpoint: "http://127.0.0.1:1", Project: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if _, _, err := cli.AttachResource(context.Background(), "TASK-001", model.ResourceInput{Kind: model.ResourceKindFile, Name: "a.txt"}, nil, nil); !errors.Is(err, model.ErrInvalidResource) {
		t.Fatalf("MUTATION_KILL:remote-client-attach-nil-reader expected ErrInvalidResource, got %v", err)
	}
}

func TestMutKill_Remote_ClientAttachUnknownKind(t *testing.T) {
	cli, err := remote.NewClient(remote.ClientOptions{Endpoint: "http://127.0.0.1:1", Project: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if _, _, err := cli.AttachResource(context.Background(), "TASK-001", model.ResourceInput{Kind: "bogus", Name: "a.txt"}, nil, nil); !errors.Is(err, model.ErrInvalidResource) {
		t.Fatalf("MUTATION_KILL:remote-client-attach-unknown-kind expected ErrInvalidResource, got %v", err)
	}
}
