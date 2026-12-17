package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"

	"github.com/relux-works/agentic-board/internal/localfs"
	"github.com/relux-works/agentic-board/internal/model"
	"github.com/relux-works/agentic-board/internal/remote"
)

var commit = "dev"

type serverConfig struct {
	dataDir     string
	listen      string
	unixSocket  string
	token       string
	showVersion bool
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(run(ctx, os.Args[1:], os.LookupEnv, os.Stdout, os.Stderr))
}

func parseArgs(args []string, lookupEnv func(string) (string, bool), errOut io.Writer) (serverConfig, int) {
	fs := flag.NewFlagSet("agentic-board-server", flag.ContinueOnError)
	fs.SetOutput(errOut)

	// Keep defaults empty so -h/--help usage NEVER displays environment secrets.
	dataDir := fs.String("data-dir", "", "directory holding per-project board stores (required; env AGENTIC_BOARD_DATA_DIR)")
	listen := fs.String("listen", "", "TCP listen address (e.g. 127.0.0.1:8080; env AGENTIC_BOARD_LISTEN)")
	unixSock := fs.String("unix-socket", "", "Unix domain socket path, mode 0600 (env AGENTIC_BOARD_UNIX_SOCKET)")
	token := fs.String("token", "", "optional bearer token, required for non-loopback --listen (env AGENTIC_BOARD_TOKEN)")
	showVersion := fs.Bool("version", false, "print version and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return serverConfig{}, 0
		}
		return serverConfig{}, 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(errOut, "error: unexpected positional arguments: %s\n", strings.Join(fs.Args(), " "))
		return serverConfig{}, 2
	}

	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	if *showVersion {
		return serverConfig{showVersion: true}, -1
	}

	resolveStr := func(name, envKey, flagVal string) (val string, explicitlySet bool, err error) {
		if visited[name] {
			trimmed := strings.TrimSpace(flagVal)
			if name != "token" && trimmed == "" {
				return "", true, fmt.Errorf("--%s must not be empty", name)
			}
			return flagVal, true, nil
		}
		if envVal, ok := lookupEnv(envKey); ok {
			if name == "token" {
				if envVal == "" {
					return "", false, nil
				}
				return envVal, true, nil
			}
			if strings.TrimSpace(envVal) == "" {
				return "", true, fmt.Errorf("%s must not be empty", envKey)
			}
			return envVal, true, nil
		}
		return "", false, nil
	}

	var (
		cfg            serverConfig
		listenExplicit bool
		unixExplicit   bool
		err            error
	)
	cfg.dataDir, _, err = resolveStr("data-dir", "AGENTIC_BOARD_DATA_DIR", *dataDir)
	if err != nil {
		fmt.Fprintf(errOut, "error: %v\n", err)
		return serverConfig{}, 2
	}
	cfg.listen, listenExplicit, err = resolveStr("listen", "AGENTIC_BOARD_LISTEN", *listen)
	if err != nil {
		fmt.Fprintf(errOut, "error: %v\n", err)
		return serverConfig{}, 2
	}
	cfg.unixSocket, unixExplicit, err = resolveStr("unix-socket", "AGENTIC_BOARD_UNIX_SOCKET", *unixSock)
	if err != nil {
		fmt.Fprintf(errOut, "error: %v\n", err)
		return serverConfig{}, 2
	}
	cfg.token, _, err = resolveStr("token", "AGENTIC_BOARD_TOKEN", *token)
	if err != nil {
		fmt.Fprintf(errOut, "error: %v\n", err)
		return serverConfig{}, 2
	}

	if strings.TrimSpace(cfg.dataDir) == "" {
		fmt.Fprintln(errOut, "error: --data-dir (or AGENTIC_BOARD_DATA_DIR) is required")
		return serverConfig{}, 2
	}
	if !listenExplicit && !unixExplicit {
		cfg.listen = "127.0.0.1:8080"
	}
	return cfg, -1
}

type cachedStore struct {
	store   *localfs.Store
	dirInfo fs.FileInfo
	mu      sync.Mutex
	refs    int // 1 while held by storePool + 1 per active leasedProvider
}

func (c *cachedStore) acquire() {
	c.mu.Lock()
	c.refs++
	c.mu.Unlock()
}

func (c *cachedStore) release() {
	c.mu.Lock()
	c.refs--
	closeNow := c.refs == 0
	c.mu.Unlock()
	if closeNow {
		_ = c.store.Close()
	}
}

type leasedProvider struct {
	model.DataProvider
	entry *cachedStore
	once  sync.Once
}

func (l *leasedProvider) Close() error {
	l.once.Do(func() { l.entry.release() })
	return nil
}

type storePool struct {
	absData       string
	dataRoot      *os.Root
	mu            sync.Mutex
	closed        bool
	activeOps     int
	stores        map[string]*cachedStore
	afterInitHook func(projectID string) // optional test seam for deterministic interleaving
}

func newStorePool(absData string) (*storePool, error) {
	if err := os.MkdirAll(absData, 0700); err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(absData)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, err
	}
	return &storePool{
		absData:  canonical,
		dataRoot: root,
		stores:   make(map[string]*cachedStore),
	}, nil
}

func (p *storePool) beginOp() (*os.Root, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.dataRoot == nil {
		return nil, model.NewError(model.CodeUnavailable, "server shutting down")
	}
	p.activeOps++
	return p.dataRoot, nil
}

func (p *storePool) endOp() {
	var toClose *os.Root
	p.mu.Lock()
	p.activeOps--
	if p.closed && p.activeOps == 0 && p.dataRoot != nil {
		toClose = p.dataRoot
		p.dataRoot = nil
	}
	p.mu.Unlock()
	if toClose != nil {
		_ = toClose.Close()
	}
}

func (p *storePool) close() {
	var toClose *os.Root
	p.mu.Lock()
	p.closed = true
	entries := make([]*cachedStore, 0, len(p.stores))
	for _, e := range p.stores {
		entries = append(entries, e)
	}
	clear(p.stores)
	if p.activeOps == 0 && p.dataRoot != nil {
		toClose = p.dataRoot
		p.dataRoot = nil
	}
	p.mu.Unlock()
	for _, e := range entries {
		e.release()
	}
	if toClose != nil {
		_ = toClose.Close()
	}
}

func (p *storePool) checkProjectDirSafe(projectID string, create bool) error {
	root, err := p.beginOp()
	if err != nil {
		return err
	}
	defer p.endOp()
	return checkProjectDirSafeInRoot(root, projectID, create)
}

func checkProjectDirSafeInRoot(root *os.Root, projectID string, create bool) error {
	linfo, err := root.Lstat(projectID)
	if errors.Is(err, fs.ErrNotExist) {
		if !create {
			return model.NewError(model.CodeNotFound, "project not found")
		}
		return nil
	}
	if err != nil {
		return model.WrapError(model.CodeStorageError, "stat project directory", err)
	}
	if !linfo.IsDir() {
		return model.NewError(model.CodeStorageError, "project path is not a regular directory")
	}
	return nil
}

func (p *storePool) openProject(ctx context.Context, projectID string, create bool) (model.DataProvider, error) {
	if !model.ValidProjectID(projectID) {
		return nil, model.NewError(model.CodeInvalidRequest, "invalid project id")
	}
	root, err := p.beginOp()
	if err != nil {
		return nil, err
	}
	defer p.endOp()

	var displaced *cachedStore
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, model.NewError(model.CodeUnavailable, "server shutting down")
	}
	if existing, ok := p.stores[projectID]; ok {
		curInfo, statErr := root.Lstat(projectID)
		if statErr == nil && curInfo.IsDir() && os.SameFile(existing.dirInfo, curInfo) {
			if create {
				p.mu.Unlock()
				return nil, model.NewError(model.CodeAlreadyExists, "project already exists")
			}
			existing.acquire()
			p.mu.Unlock()
			return &leasedProvider{DataProvider: existing.store, entry: existing}, nil
		}
		// Directory was removed, replaced with a new inode, or turned into a non-directory:
		// evict the stale handle safely (in-flight callers keep their lease until Close).
		delete(p.stores, projectID)
		displaced = existing
	}
	p.mu.Unlock()
	if displaced != nil {
		displaced.release()
	}

	if err := checkProjectDirSafeInRoot(root, projectID, create); err != nil {
		return nil, err
	}
	var s *localfs.Store
	if create {
		s, err = localfs.InitInRoot(ctx, root, p.absData, projectID, projectID)
	} else {
		s, err = localfs.OpenInRoot(ctx, root, p.absData, projectID, projectID, model.CodeStorageError)
	}
	if err != nil {
		return nil, err
	}
	// Capture directory identity from the ACTUAL opened store root itself and verify
	// it matches the current anchored entry before caching.
	openedInfo, statErr := s.RootStat()
	if statErr != nil || !openedInfo.IsDir() {
		_ = s.Close()
		return nil, model.NewError(model.CodeStorageError, "stat opened project root")
	}
	curInfo, curErr := root.Lstat(projectID)
	if curErr != nil || !curInfo.IsDir() || !os.SameFile(openedInfo, curInfo) {
		_ = s.Close()
		return nil, model.NewError(model.CodeStorageError, "project directory displaced during open")
	}
	if create && p.afterInitHook != nil {
		p.afterInitHook(projectID)
	}

	var replaced *cachedStore
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		_ = s.Close()
		return nil, model.NewError(model.CodeUnavailable, "server shutting down")
	}
	curInfo, curErr = root.Lstat(projectID)
	if curErr != nil || !curInfo.IsDir() || !os.SameFile(openedInfo, curInfo) {
		p.mu.Unlock()
		_ = s.Close()
		return nil, model.NewError(model.CodeStorageError, "project directory displaced during open")
	}
	if existing, ok := p.stores[projectID]; ok {
		if os.SameFile(existing.dirInfo, openedInfo) {
			existing.acquire()
			p.mu.Unlock()
			_ = s.Close()
			// If create succeeded at InitInRoot and a concurrent reader populated the
			// cache before this lock, preserve the successful creation result.
			return &leasedProvider{DataProvider: existing.store, entry: existing}, nil
		}
		replaced = existing
	}
	entry := &cachedStore{store: s, dirInfo: openedInfo, refs: 2} // 1 for pool + 1 for caller lease
	p.stores[projectID] = entry
	p.mu.Unlock()
	if replaced != nil {
		replaced.release()
	}
	return &leasedProvider{DataProvider: entry.store, entry: entry}, nil
}

func (p *storePool) listProjects(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := p.beginOp()
	if err != nil {
		return nil, err
	}
	defer p.endOp()
	dir, err := root.Open(".")
	if err != nil {
		return nil, model.NewError(model.CodeStorageError, "cannot open data directory")
	}
	defer dir.Close()
	const batchSize = 128
	var out []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, readErr := dir.ReadDir(batchSize)
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if e.Type()&fs.ModeSymlink != 0 || !e.IsDir() || !model.ValidProjectID(e.Name()) {
				continue
			}
			sub, err := root.OpenRoot(e.Name())
			if err != nil {
				continue
			}
			fi, statErr := sub.Lstat("board.json")
			_ = sub.Close()
			if statErr == nil && fi.Mode().IsRegular() {
				out = append(out, e.Name())
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, model.NewError(model.CodeStorageError, "cannot read data directory")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func run(ctx context.Context, args []string, lookupEnv func(string) (string, bool), out, errOut io.Writer) int {
	cfg, code := parseArgs(args, lookupEnv, errOut)
	if code >= 0 {
		return code
	}
	if cfg.showVersion {
		fmt.Fprintf(out, "agentic-board-server %s\n", commit)
		return 0
	}
	absData, err := filepath.Abs(cfg.dataDir)
	if err != nil {
		fmt.Fprintf(errOut, "error: invalid --data-dir: %v\n", err)
		return 2
	}
	pool, err := newStorePool(absData)
	if err != nil {
		fmt.Fprintf(errOut, "error: initialize data-dir: %v\n", err)
		return 1
	}
	defer pool.close()

	srv, err := remote.NewServer(remote.ServerOptions{
		OpenProject:  pool.openProject,
		ListProjects: pool.listProjects,
		Token:        cfg.token,
		Commit:       commit,
		ListenAddr:   strings.TrimSpace(cfg.listen),
		UnixSocket:   strings.TrimSpace(cfg.unixSocket),
	})
	if err != nil {
		fmt.Fprintf(errOut, "error: %v\n", err)
		return model.ExitCode(err)
	}
	if err := srv.ListenAndServe(ctx); err != nil {
		fmt.Fprintf(errOut, "error: %v\n", err)
		return 1
	}
	return 0
}
