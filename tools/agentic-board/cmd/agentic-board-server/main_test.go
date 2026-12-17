package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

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

	projects, err := pool.listProjects()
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

	// Concurrent create + readers on the same project MUST preserve creation success (no spurious already_exists).
	var wg sync.WaitGroup
	start := make(chan struct{})
	createErr := make(chan error, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		_, err := pool.openProject(ctx, "raceproj", true)
		createErr <- err
	}()
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _ = pool.openProject(ctx, "raceproj", false)
		}()
	}
	close(start)
	wg.Wait()
	if err := <-createErr; err != nil {
		t.Fatalf("concurrent create raced with readers and failed: %v", err)
	}
}

// --- Targeted Mutation Gate Tests ---

func TestMutKill_ServerCLI_EmptyFlagRefusal(t *testing.T) {
	var errOut bytes.Buffer
	if _, code := parseArgs([]string{"--data-dir", "/tmp/d", "--unix-socket", "/tmp/s.sock", "--listen="}, mapEnv(map[string]string{"AGENTIC_BOARD_LISTEN": "127.0.0.1:9000"}), &errOut); code != 2 {
		t.Fatalf("MUTATION_KILL:servercli-empty-flag expected exit 2 on explicit --listen=, got %d", code)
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
