package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/relux-works/agentic-board/internal/localfs"
	"github.com/relux-works/agentic-board/internal/model"
)

func mapEnv(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestParseArgsPresenceSecretSafeHelpAndPositionalRefusal(t *testing.T) {
	env := mapEnv(map[string]string{
		"AGENTIC_BOARD_DATA_DIR": "/tmp/data",
		"AGENTIC_BOARD_TOKEN":    "super-secret-token-value",
	})

	// -h MUST NOT leak AGENTIC_BOARD_TOKEN in usage output.
	var errOut bytes.Buffer
	_, code := parseArgs([]string{"-h"}, env, &errOut)
	if code != 0 {
		t.Fatalf("-h exit code = %d, want 0", code)
	}
	if strings.Contains(errOut.String(), "super-secret-token-value") {
		t.Fatalf("-h usage leaked token secret: %s", errOut.String())
	}

	// Extra positional args MUST exit 2.
	errOut.Reset()
	if _, code := parseArgs([]string{"--data-dir", "/tmp/x", "extra-arg"}, mapEnv(nil), &errOut); code != 2 {
		t.Fatalf("extra positional args exit = %d, want 2", code)
	}

	// Explicit empty --data-dir, --listen, --unix-socket MUST exit 2 even if env is set.
	for _, flagArg := range []string{"--data-dir=", "--listen=", "--unix-socket="} {
		errOut.Reset()
		if _, code := parseArgs([]string{flagArg}, env, &errOut); code != 2 {
			t.Fatalf("%s exit = %d, want 2", flagArg, code)
		}
	}

	// Explicit --token="" clears env token (loopback-safe).
	errOut.Reset()
	cfg, code := parseArgs([]string{"--token="}, env, &errOut)
	if code != -1 || cfg.token != "" || cfg.listen != "127.0.0.1:8080" {
		t.Fatalf("explicit --token= got cfg=%+v code=%d", cfg, code)
	}

	// Setting --unix-socket without --listen leaves listen empty (no default 8080 bind).
	errOut.Reset()
	cfg, code = parseArgs([]string{"--data-dir", "/tmp/d", "--unix-socket", "/tmp/s.sock"}, mapEnv(nil), &errOut)
	if code != -1 || cfg.listen != "" || cfg.unixSocket != "/tmp/s.sock" {
		t.Fatalf("unix-only cfg=%+v code=%d", cfg, code)
	}

	// Explicitly empty non-token env vars MUST exit 2 instead of falling back to defaults.
	for _, envCase := range []map[string]string{
		{"AGENTIC_BOARD_DATA_DIR": ""},
		{"AGENTIC_BOARD_DATA_DIR": "/tmp/d", "AGENTIC_BOARD_LISTEN": ""},
		{"AGENTIC_BOARD_DATA_DIR": "/tmp/d", "AGENTIC_BOARD_UNIX_SOCKET": ""},
	} {
		errOut.Reset()
		if _, code := parseArgs(nil, mapEnv(envCase), &errOut); code != 2 {
			t.Fatalf("empty env %v exit = %d, want 2", envCase, code)
		}
	}

	// Whitespace-only AGENTIC_BOARD_TOKEN MUST be preserved through parseArgs so server token validation rejects it!
	errOut.Reset()
	cfg, code = parseArgs([]string{"--data-dir", "/tmp/d"}, mapEnv(map[string]string{"AGENTIC_BOARD_TOKEN": "   "}), &errOut)
	if code != -1 || cfg.token != "   " {
		t.Fatalf("whitespace env token lost: cfg=%+v code=%d", cfg, code)
	}
}

func TestStorePoolContainmentSymlinkAndManifestIdentity(t *testing.T) {
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), "boards")
	pool, err := newStorePool(dataDir)
	if err != nil {
		t.Fatalf("newStorePool: %v", err)
	}
	defer pool.close()

	// Verify data-dir created with 0700 perms.
	fi, err := os.Stat(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0700 {
		t.Fatalf("data-dir perms = %o, want 0700", fi.Mode().Perm())
	}

	// Create valid project and list it.
	p, err := pool.openProject(ctx, "alpha", true)
	if err != nil {
		t.Fatalf("openProject create alpha: %v", err)
	}
	_ = p.Close()
	if _, err := pool.openProject(ctx, "alpha", true); !errors.Is(err, model.ErrAlreadyExists) {
		t.Fatalf("duplicate create alpha = %v, want ErrAlreadyExists", err)
	}

	// Symlink project directory MUST be refused and hidden from listProjects.
	outside := t.TempDir()
	outStore, err := localfs.Init(outside, "escaped")
	if err != nil {
		t.Fatal(err)
	}
	_ = outStore.Close()
	if err := os.Symlink(outside, filepath.Join(dataDir, "escaped")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.openProject(ctx, "escaped", false); !errors.Is(err, model.ErrStorageError) {
		t.Fatalf("symlink project open = %v, want ErrStorageError", err)
	}

	// Manifest project identity mismatch (dir named "beta", board.json says "gamma") MUST be refused with ErrStorageError.
	mismatchDir := filepath.Join(dataDir, "beta")
	mStore, err := localfs.Init(mismatchDir, "gamma")
	if err != nil {
		t.Fatal(err)
	}
	_ = mStore.Close()
	if _, err := pool.openProject(ctx, "beta", false); !errors.Is(err, model.ErrStorageError) {
		t.Fatalf("manifest mismatch open = %v, want ErrStorageError", err)
	}

	projects, err := pool.listProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range projects {
		if name == "escaped" {
			t.Fatalf("symlink project escaped appeared in listProjects: %v", projects)
		}
	}

	// Warmed cached store MUST detect an on-disk manifest project swap on subsequent reads!
	cached, err := pool.openProject(ctx, "alpha", false)
	if err != nil {
		t.Fatalf("open cached alpha: %v", err)
	}
	if _, err := cached.Info(ctx); err != nil {
		t.Fatalf("initial alpha Info: %v", err)
	}
	manifestPath := filepath.Join(dataDir, "alpha", "board.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	swapped := strings.Replace(string(raw), `"project":"alpha"`, `"project":"swapped"`, 1)
	if err := os.WriteFile(manifestPath, []byte(swapped), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := cached.Info(ctx); !errors.Is(err, model.ErrStorageError) {
		t.Fatalf("cached store did not detect manifest project swap: %v", err)
	}

	// Displaced project directory on disk: warm alpha -> rename aside & replace -> next openProject serves NEW board
	// while in-flight lease held from BEFORE displacement continues safely until Close!
	inFlight, err := pool.openProject(ctx, "alpha", false)
	if err != nil {
		t.Fatalf("open alpha before displace: %v", err)
	}
	// Restore valid alpha project manifest before displacement test.
	rawValid := strings.Replace(swapped, `"project":"swapped"`, `"project":"alpha"`, 1)
	if err := os.WriteFile(manifestPath, []byte(rawValid), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := inFlight.Info(ctx); err != nil {
		t.Fatalf("inFlight initial Info: %v", err)
	}
	aside := filepath.Join(t.TempDir(), "alpha-aside")
	if err := os.Rename(filepath.Join(dataDir, "alpha"), aside); err != nil {
		t.Fatal(err)
	}
	// Install brand-new replacement project directory with a distinct task!
	repStore, err := localfs.Init(filepath.Join(dataDir, "alpha"), "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := repStore.Create(ctx, model.CreateInput{Type: model.TypeTask, Title: "ReplacementBoard"}, nil); err != nil {
		t.Fatal(err)
	}
	_ = repStore.Close()
	// New request MUST detect inode displacement and serve the replacement board (TotalElements == 1)!
	fresh, err := pool.openProject(ctx, "alpha", false)
	if err != nil {
		t.Fatalf("open displaced alpha: %v", err)
	}
	freshInfo, err := fresh.Info(ctx)
	if err != nil || freshInfo.TotalElements != 1 {
		t.Fatalf("displaced alpha served stale board: info=%+v err=%v", freshInfo, err)
	}
	_ = fresh.Close()
	// In-flight lease from BEFORE displacement MUST still safely read its own open handle until Close (no use-after-close)!
	oldInfo, err := inFlight.Info(ctx)
	if err != nil || oldInfo.TotalElements != 0 {
		t.Fatalf("in-flight displaced lease broke before Close: info=%+v err=%v", oldInfo, err)
	}
	_ = inFlight.Close()

	// Deterministic concurrent create + reader cache-insertion interleaving:
	// pause creator right after InitInRoot, let a reader populate pool.stores["raceproj"],
	// then resume creator and assert BOTH reader AND creator succeed with valid Info!
	readerDone := make(chan error, 1)
	pool.afterInitHook = func(pid string) {
		if pid != "raceproj" {
			return
		}
		go func() {
			rp, rerr := pool.openProject(ctx, "raceproj", false)
			if rerr != nil {
				readerDone <- rerr
				return
			}
			_, rerr = rp.Info(ctx)
			_ = rp.Close()
			readerDone <- rerr
		}()
		// Wait (bounded!) until reader populates cache before creator reacquires pool.mu!
		select {
		case rerr := <-readerDone:
			if rerr != nil {
				t.Errorf("concurrent reader failed: %v", rerr)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("timed out waiting for concurrent reader")
		}
	}
	cp, err := pool.openProject(ctx, "raceproj", true)
	pool.afterInitHook = nil
	if err != nil {
		t.Fatalf("concurrent create raced with cache-populating reader and failed: %v", err)
	}
	if info, ierr := cp.Info(ctx); ierr != nil || info.Project != "raceproj" {
		t.Fatalf("created raceproj Info failed: info=%+v err=%v", info, ierr)
	}
	_ = cp.Close()

	// Shutdown race: pause creator via afterInitHook, call pool.close() concurrently:
	// pool.close() MUST NOT hang indefinitely while an op is active, late creator MUST
	// exit cleanly with ErrUnavailable (0 leaked cache entries), and dataRoot MUST close
	// once the last active op exits!
	pool2, err := newStorePool(filepath.Join(t.TempDir(), "boards2"))
	if err != nil {
		t.Fatal(err)
	}
	// Verify canceled context aborts listProjects cleanly.
	cancCtx, canc := context.WithCancel(ctx)
	canc()
	if _, err := pool2.listProjects(cancCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("listProjects(canceled) = %v, want context.Canceled", err)
	}
	inHook := make(chan struct{})
	releaseHook := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseHook) }) }
	t.Cleanup(release)
	pool2.afterInitHook = func(pid string) {
		close(inHook)
		<-releaseHook
	}
	createRes := make(chan error, 1)
	go func() {
		p, err := pool2.openProject(ctx, "shutrace", true)
		if p != nil {
			_ = p.Close()
		}
		createRes <- err
	}()
	select {
	case <-inHook:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for afterInitHook")
	}
	// pool2.close() returns immediately without deadlocking on activeOps.
	pool2.close()
	release()
	select {
	case err := <-createRes:
		if !errors.Is(err, model.ErrUnavailable) {
			t.Fatalf("late publication during shutdown = %v, want ErrUnavailable", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for creator during shutdown")
	}
	// Wait deterministically for endOp() to retire dataRoot.
	deadline := time.Now().Add(5 * time.Second)
	for {
		pool2.mu.Lock()
		doneRoot := pool2.activeOps == 0 && pool2.dataRoot == nil && len(pool2.stores) == 0
		pool2.mu.Unlock()
		if doneRoot {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for pool2 dataRoot retirement after last active op")
		}
		runtime.Gosched()
	}
}

// --- Targeted Mutation Gate Tests ---

func TestMutKill_ServerCLI_EmptyFlagRefusal(t *testing.T) {
	var errOut bytes.Buffer
	if _, code := parseArgs([]string{"--data-dir", "/tmp/d", "--unix-socket", "/tmp/s.sock", "--listen="}, mapEnv(map[string]string{"AGENTIC_BOARD_LISTEN": "127.0.0.1:9000"}), &errOut); code != 2 {
		t.Fatalf("MUTATION_KILL:servercli-empty-flag expected exit 2 on explicit --listen=, got %d", code)
	}
}

func TestMutKill_ServerCLI_PositionalRefusal(t *testing.T) {
	var errOut bytes.Buffer
	if _, code := parseArgs([]string{"--data-dir", "/tmp/d", "unexpected-arg"}, mapEnv(nil), &errOut); code != 2 {
		t.Fatalf("MUTATION_KILL:servercli-positional-refusal expected exit 2 on positional arg, got %d", code)
	}
}

func TestMutKill_ServerCLI_SymlinkProjectDir(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "boards")
	pool, err := newStorePool(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.close()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dataDir, "linkproj")); err != nil {
		t.Fatal(err)
	}
	if err := pool.checkProjectDirSafe("linkproj", false); !errors.Is(err, model.ErrStorageError) {
		t.Fatalf("MUTATION_KILL:servercli-symlink-project expected ErrStorageError from checkProjectDirSafe, got %v", err)
	}
	if _, err := pool.openProject(context.Background(), "linkproj", false); !errors.Is(err, model.ErrStorageError) {
		t.Fatalf("MUTATION_KILL:servercli-symlink-project expected ErrStorageError from openProject, got %v", err)
	}
}

func TestMutKill_ServerCLI_ProjectIdentityMismatch(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "boards")
	pool, err := newStorePool(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.close()
	s, err := localfs.Init(filepath.Join(dataDir, "routed"), "different")
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if _, err := pool.openProject(context.Background(), "routed", false); !errors.Is(err, model.ErrStorageError) {
		t.Fatalf("MUTATION_KILL:servercli-project-mismatch expected ErrStorageError, got %v", err)
	}
}
