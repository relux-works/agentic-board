package localfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/relux-works/agentic-board/internal/model"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, err error, target *model.Error) *model.Error {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("got %v, want %v", err, target)
	}
	e, _ := model.AsError(err)
	return e
}

func initStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Init(dir, "fixture")
	must(t, err)
	t.Cleanup(func() { must(t, s.Close()) })
	return s
}

func openStoreHelper(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	must(t, err)
	t.Cleanup(func() { must(t, s.Close()) })
	return s
}

func task(t *testing.T, s *Store) model.Element {
	t.Helper()
	el, _, err := s.Create(t.Context(), model.CreateInput{Type: "task", Title: "work"}, nil)
	must(t, err)
	return el
}

func TestLifecycleAndPermissions(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "nested", "store")
	_, err := Open(dir)
	wantErr(t, err, model.ErrNotFound)
	_, err = Init(dir, "INVALID")
	wantErr(t, err, model.ErrInvalidRequest)
	s, err := OpenOrCreate(dir, "fixture")
	must(t, err)
	defer s.Close()
	_, err = Init(dir, "fixture")
	wantErr(t, err, model.ErrAlreadyExists)
	// Project identity mismatch on OpenOrCreate / OpenWithProject MUST fail closed.
	_, err = OpenOrCreate(dir, "wrong-project")
	wantErr(t, err, model.ErrInvalidRequest)
	_, err = OpenWithProject(ctx, dir, "wrong-project")
	wantErr(t, err, model.ErrInvalidRequest)

	also, err := OpenOrCreate(dir, "fixture")
	must(t, err)
	defer also.Close()
	el := task(t, s)
	got, rev, err := also.Get(ctx, "task-001")
	must(t, err)
	if got.ID != el.ID || rev != 1 {
		t.Fatal(got, rev)
	}
	info, err := s.Info(ctx)
	must(t, err)
	abs, err := filepath.EvalSymlinks(dir)
	must(t, err)
	if info.Project != "fixture" || info.Mode != "local" || info.Target != abs || info.Revision != rev {
		t.Fatal(info)
	}
	// Verify 0700 dirs, 0600 files, and zero legacy .blob-transaction directory.
	if runtime.GOOS != "windows" {
		for _, p := range []string{dir, filepath.Join(dir, "blobs")} {
			fi, err := os.Stat(p)
			must(t, err)
			if fi.Mode().Perm() != 0700 {
				t.Fatalf("%s perm = %o, want 0700", p, fi.Mode().Perm())
			}
		}
		for _, p := range []string{filepath.Join(dir, "board.json"), filepath.Join(dir, "board.lock")} {
			fi, err := os.Stat(p)
			must(t, err)
			if fi.Mode().Perm() != 0600 {
				t.Fatalf("%s perm = %o, want 0600", p, fi.Mode().Perm())
			}
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, ".blob-transaction")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected legacy journal dir: %v", err)
	}
	r, err := s.Diagnose(ctx)
	must(t, err)
	if !r.Healthy || r.Revision != rev {
		t.Fatal(r)
	}
}

func TestOrderedPersistenceEventsAndFailureMatrix(t *testing.T) {
	ctx := t.Context()

	// 1. Verify exact Init ordering including parent_dir_sync.
	var initEvents []string
	dir := filepath.Join(t.TempDir(), "fresh-store")
	s, err := openStore(ctx, dir, "fixture", true, false, func(ev string) error {
		initEvents = append(initEvents, ev)
		return nil
	}, nil)
	must(t, err)
	defer s.Close()
	wantInit := []string{"blobs_dir_sync", "manifest_write", "manifest_sync", "manifest_close", "manifest_rename", "root_dir_sync", "parent_dir_sync"}
	if !reflect.DeepEqual(initEvents, wantInit) {
		t.Fatalf("init events = %v, want %v", initEvents, wantInit)
	}

	// 2. Verify exact ordered atomic commit events (manifest bound check -> blob publish -> blobs_dir_sync -> manifest commit -> root_dir_sync -> completeness -> enumerate -> GC).
	el := task(t, s)
	_, _, err = s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "doc"}, strings.NewReader("v1"), nil)
	must(t, err)
	var commitEvents []string
	s.backend.hook = func(ev string) error {
		commitEvents = append(commitEvents, ev)
		return nil
	}
	_, revV2, err := s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "doc"}, strings.NewReader("v2"), nil)
	must(t, err)
	wantCommit := []string{
		"manifest_bound_check",
		"blob_write", "blob_sync", "blob_close", "blob_rename",
		"blobs_dir_sync",
		"manifest_write", "manifest_sync", "manifest_close", "manifest_rename",
		"root_dir_sync",
		"completeness_verify", "blobs_enumerate",
		"gc_unlink", "gc_dir_sync",
	}
	if !reflect.DeepEqual(commitEvents, wantCommit) {
		t.Fatalf("commit events = %v, want %v", commitEvents, wantCommit)
	}
	// Verify reused blob STILL executes blobs_dir_sync!
	commitEvents = nil
	_, _, err = s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "doc-copy"}, strings.NewReader("v2"), nil)
	must(t, err)
	if !slices.Contains(commitEvents, "blobs_dir_sync") {
		t.Fatalf("reused blob skipped blobs_dir_sync: %v", commitEvents)
	}
	// Shared digest survives removing one logical reference!
	_, err = s.RemoveResource(ctx, el.ID, "doc-copy", nil)
	must(t, err)
	_, rc, _, err := s.ReadResource(ctx, el.ID, "doc")
	must(t, err)
	gotV2, _ := io.ReadAll(rc)
	must(t, rc.Close())
	if string(gotV2) != "v2" {
		t.Fatalf("shared digest deleted prematurely: %q", gotV2)
	}
	s.backend.hook = nil
	_ = revV2

	// 3. Oversized manifest >16 MiB produces ZERO blob writes and leaves Rev N intact.
	s.backend.hook = func(ev string) error {
		if strings.HasPrefix(ev, "blob_") {
			t.Fatalf("oversized manifest published blob event %s", ev)
		}
		return nil
	}
	hugeDesc := strings.Repeat("Z", model.MaxJSONBytes)
	_, rOversize, err := s.Update(ctx, el.ID, model.UpdatePatch{Description: &hugeDesc}, nil)
	wantErr(t, err, model.ErrPayloadTooLarge)
	if rOversize != 0 {
		t.Fatalf("expected rev=0 on oversized manifest, got %d", rOversize)
	}
	s.backend.hook = nil

	// 4. Boundary-by-boundary pre-rename failure injection: blob_write..manifest_rename.
	preRenameBoundaries := []string{
		"blob_write", "blob_sync", "blob_close", "blob_rename",
		"blobs_dir_sync",
		"manifest_write", "manifest_sync", "manifest_close", "manifest_rename",
	}
	for _, boundary := range preRenameBoundaries {
		t.Run("pre-rename/"+boundary, func(t *testing.T) {
			d := t.TempDir()
			st := initStore(t, d)
			item := task(t, st)
			_, revBefore, err := st.AttachResource(ctx, item.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("old"), nil)
			must(t, err)
			st.backend.hook = func(ev string) error {
				if ev == boundary {
					return errors.New("injected " + boundary)
				}
				return nil
			}
			_, revGot, err := st.AttachResource(ctx, item.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("new-"+boundary), nil)
			wantErr(t, err, model.ErrStorageError)
			if revGot != 0 {
				t.Fatalf("expected rev=0, got %d", revGot)
			}
			st.backend.hook = nil
			info, err := st.Info(ctx)
			must(t, err)
			if info.Revision != revBefore {
				t.Fatalf("revision changed on pre-rename failure: %d != %d", info.Revision, revBefore)
			}
			_, rc, _, err := st.ReadResource(ctx, item.ID, "f")
			must(t, err)
			data, _ := io.ReadAll(rc)
			must(t, rc.Close())
			if string(data) != "old" {
				t.Fatalf("old blob lost on %s failure: %q", boundary, data)
			}
			// Reopening sweeps any orphan temps/blobs cleanly and is idempotent.
			reopened := openStoreHelper(t, d)
			diag, err := reopened.Diagnose(ctx)
			must(t, err)
			if !diag.Healthy {
				t.Fatalf("unhealthy after recovery: %+v", diag)
			}
		})
	}

	// 5. Post-rename root_dir_sync failure -> commit_uncertain, rev=0, BOTH generations preserved.
	t.Run("renamed-but-unsynced/root_dir_sync", func(t *testing.T) {
		d := t.TempDir()
		st := initStore(t, d)
		item := task(t, st)
		oldRes, revBefore, err := st.AttachResource(ctx, item.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("gen1"), nil)
		must(t, err)
		st.backend.hook = func(ev string) error {
			if ev == "root_dir_sync" {
				return errors.New("injected root_dir_sync")
			}
			return nil
		}
		_, revGot, err := st.AttachResource(ctx, item.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("gen2"), nil)
		me := wantErr(t, err, model.ErrStorageError)
		if revGot != 0 || me.Details["commit_uncertain"] != true || me.Details["revision"] != uint64(revBefore+1) {
			t.Fatalf("unexpected uncertain error: rev=%d err=%+v", revGot, me)
		}
		// BOTH blob generations MUST still exist on disk!
		newSHA := sha256Hex([]byte("gen2"))
		for _, sha := range []string{oldRes.SHA256, newSHA} {
			if _, err := os.Stat(filepath.Join(d, "blobs", sha)); err != nil {
				t.Fatalf("generation blob %s missing after root_dir_sync failure: %v", sha, err)
			}
		}
		// Fresh Open with failing recovery_root_dir_sync MUST fail and preserve BOTH generations!
		_, err = openStore(ctx, d, "", false, true, func(ev string) error {
			if ev == "recovery_root_dir_sync" {
				return errors.New("injected recovery sync fail")
			}
			return nil
		}, nil)
		wantErr(t, err, model.ErrStorageError)
		for _, sha := range []string{oldRes.SHA256, newSHA} {
			if _, err := os.Stat(filepath.Join(d, "blobs", sha)); err != nil {
				t.Fatalf("generation blob %s deleted despite recovery_root_dir_sync failure", sha)
			}
		}
		// Fresh Open with failing real recovery_blobs dirSync MUST also fail and preserve BOTH generations!
		_, err = openStore(ctx, d, "", false, true, nil, func(name string, dir *os.Root) error {
			if name == "recovery_blobs" {
				return errors.New("injected real recovery_blobs sync fail")
			}
			return syncRootDir(dir)
		})
		wantErr(t, err, model.ErrStorageError)
		for _, sha := range []string{oldRes.SHA256, newSHA} {
			if _, err := os.Stat(filepath.Join(d, "blobs", sha)); err != nil {
				t.Fatalf("generation blob %s deleted despite recovery_blobs sync failure", sha)
			}
		}
		// Fresh Open with working sync executes real recovery_blobs + recovery_root dirSync, then retires gen1!
		var recSyncs []string
		reopened, err := openStore(ctx, d, "", false, true, nil, func(name string, dir *os.Root) error {
			recSyncs = append(recSyncs, name)
			return syncRootDir(dir)
		})
		must(t, err)
		defer reopened.Close()
		if !slices.Equal(recSyncs, []string{"recovery_blobs", "recovery_root", "gc_blobs"}) {
			t.Fatalf("missing pre-GC recovery real sync barrier: %v", recSyncs)
		}
		if _, err := os.Stat(filepath.Join(d, "blobs", oldRes.SHA256)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("old gen1 blob was not swept after durable recovery")
		}
		// Repeated Open recovery is a clean no-op.
		reopened2 := openStoreHelper(t, d)
		info, err := reopened2.Info(ctx)
		must(t, err)
		if info.Revision != revBefore+1 {
			t.Fatalf("unexpected revision: %d", info.Revision)
		}
	})

	// 6. Completeness / enumeration failure -> committed:true, incomplete_siblings:true, 0 unlinks.
	for _, boundary := range []string{"completeness_verify", "blobs_enumerate"} {
		t.Run("post-durability/"+boundary, func(t *testing.T) {
			d := t.TempDir()
			st := initStore(t, d)
			item := task(t, st)
			oldRes, revBefore, err := st.AttachResource(ctx, item.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("gen1"), nil)
			must(t, err)
			st.backend.hook = func(ev string) error {
				if ev == boundary {
					return errors.New("injected " + boundary)
				}
				return nil
			}
			_, revGot, err := st.AttachResource(ctx, item.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("gen2"), nil)
			me := wantErr(t, err, model.ErrStorageError)
			if revGot != 0 || me.Details["committed"] != true || me.Details["incomplete_siblings"] != true || me.Details["revision"] != uint64(revBefore+1) {
				t.Fatalf("unexpected completeness failure: rev=%d err=%+v", revGot, me)
			}
			// Old blob preserved (0 unlinks)!
			if _, err := os.Stat(filepath.Join(d, "blobs", oldRes.SHA256)); err != nil {
				t.Fatalf("old blob unlinked despite %s failure", boundary)
			}
		})
	}

	// 7. Post-durability GC unlink/sync failure -> commit SUCCEEDS returning rev=N+1, next Open sweeps orphans!
	for _, boundary := range []string{"gc_unlink", "gc_dir_sync"} {
		t.Run("post-durability/"+boundary, func(t *testing.T) {
			d := t.TempDir()
			st := initStore(t, d)
			item := task(t, st)
			oldRes, revBefore, err := st.AttachResource(ctx, item.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("gen1"), nil)
			must(t, err)
			st.backend.hook = func(ev string) error {
				if ev == boundary {
					return errors.New("injected " + boundary)
				}
				return nil
			}
			_, revGot, err := st.AttachResource(ctx, item.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("gen2"), nil)
			must(t, err)
			if revGot != revBefore+1 {
				t.Fatalf("expected committed rev %d on %s failure, got %d", revBefore+1, boundary, revGot)
			}
			reopened := openStoreHelper(t, d)
			if _, err := os.Stat(filepath.Join(d, "blobs", oldRes.SHA256)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("orphan not swept on reopen after %s", boundary)
			}
			_ = reopened
		})
	}

	// 8. Readable degraded state: externally deleted or corrupted blob -> Open succeeds skipping GC, Diagnose reports problem!
	t.Run("readable-degraded-state", func(t *testing.T) {
		d := t.TempDir()
		st := initStore(t, d)
		item := task(t, st)
		res, _, err := st.AttachResource(ctx, item.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("good"), nil)
		must(t, err)
		orphanSHA := sha256Hex([]byte("orphan-keep"))
		must(t, os.WriteFile(filepath.Join(d, "blobs", orphanSHA), []byte("orphan-keep"), 0600))
		// Corrupt the referenced blob bytes on disk.
		must(t, os.WriteFile(filepath.Join(d, "blobs", res.SHA256), []byte("xxxx"), 0600))
		reopened := openStoreHelper(t, d)
		// Orphan MUST be preserved because completeness failed!
		if _, err := os.Stat(filepath.Join(d, "blobs", orphanSHA)); err != nil {
			t.Fatalf("degraded Open performed unsafe GC: %v", err)
		}
		diag, err := reopened.Diagnose(ctx)
		must(t, err)
		if diag.Healthy || !slices.Contains(diag.Problems, model.Problem{ElementID: item.ID, TargetID: "f", Reason: "corrupt_blob"}) {
			t.Fatalf("expected corrupt_blob in diagnose: %+v", diag)
		}
	})
}

func TestConcurrentClaimAndCAS(t *testing.T) {
	const count = 24
	ctx := t.Context()
	dir := t.TempDir()
	s := initStore(t, dir)
	other := openStoreHelper(t, dir)
	el := task(t, s)
	run := func(fn func(*Store, int) error, conflict *model.Error) {
		t.Helper()
		errs := make(chan error, count)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range count {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				stores := [2]*Store{s, other}
				errs <- fn(stores[i%2], i)
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		winners := 0
		for err := range errs {
			if err == nil {
				winners++
			} else {
				e := wantErr(t, err, conflict)
				if conflict == model.ErrAlreadyClaimed && e.Details["current_assignee"] == nil {
					t.Fatal(e)
				}
			}
		}
		if winners != 1 {
			t.Fatalf("winners %d", winners)
		}
	}
	run(func(store *Store, i int) error {
		_, _, err := store.Claim(ctx, "task-001", model.ClaimInput{Assignee: fmt.Sprintf("worker-%d", i)}, nil)
		return err
	}, model.ErrAlreadyClaimed)
	got, rev, err := s.Get(ctx, el.ID)
	must(t, err)
	if got.Assignee == "" || got.Status != "in_progress" || rev != 2 {
		t.Fatal(got, rev)
	}
	run(func(store *Store, i int) error {
		_, _, err := store.AddNote(ctx, el.ID, "worker", fmt.Sprint(i), &rev)
		return err
	}, model.ErrRevisionConflict)
	got, next, err := s.Get(ctx, el.ID)
	must(t, err)
	if next != rev+1 || len(got.Notes) != 1 {
		t.Fatal(got, next)
	}
}

func TestOSLockHelper(t *testing.T) {
	dir := os.Getenv("BOARD_TEST_LOCK_DIR")
	if dir == "" {
		t.Skip("subprocess helper")
	}
	f, err := os.OpenFile(filepath.Join(dir, "board.lock"), os.O_RDWR, 0)
	must(t, err)
	defer f.Close()
	unlock, err := fileLock(t.Context(), f, true)
	must(t, err)
	defer unlock()
	must(t, os.WriteFile(filepath.Join(dir, "ready"), nil, 0600))
	_, err = io.Copy(io.Discard, os.Stdin)
	must(t, err)
}

func TestLockWaitHonorsContextAndDefaultTimeout(t *testing.T) {
	dir := t.TempDir()
	s := initStore(t, dir)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestOSLockHelper$")
	cmd.Env = append(os.Environ(), "BOARD_TEST_LOCK_DIR="+dir)
	in, err := cmd.StdinPipe()
	must(t, err)
	must(t, cmd.Start())
	// Release cleanly in defer only if not already closed/waited below.
	lockReleased := false
	defer func() {
		if !lockReleased {
			_ = in.Close()
			_ = cmd.Wait()
		}
	}()
	ready, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err = retry(ready, func() (bool, error) {
		_, err := os.Stat(filepath.Join(dir, "ready"))
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return err == nil, err
	})
	must(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err = s.Info(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	wctx, wcancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer wcancel()
	_, _, err = s.Create(wctx, model.CreateInput{Type: "task", Title: "blocked-write"}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("write under OS lock = %v, want context.DeadlineExceeded", err)
	}
	// DefaultLockTimeout fires with ErrUnavailable when caller has no deadline (read & write).
	orig := DefaultLockTimeout
	DefaultLockTimeout = 40 * time.Millisecond
	defer func() { DefaultLockTimeout = orig }()
	_, err = s.Info(context.Background())
	wantErr(t, err, model.ErrUnavailable)
	_, _, err = s.Create(context.Background(), model.CreateInput{Type: "task", Title: "default-timeout-write"}, nil)
	wantErr(t, err, model.ErrUnavailable)
	// Verify BOTH OpenWithContext and waiter progression after subprocess releases OS lock!
	openCtx, openCancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer openCancel()
	if _, err := OpenWithContext(openCtx, dir); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("OpenWithContext under OS lock = %v, want context.DeadlineExceeded", err)
	}
	// Release OS lock while a waiter is blocked and verify the waiter progresses cleanly!
	waitStarted := make(chan struct{})
	waitDone := make(chan error, 1)
	go func() {
		close(waitStarted)
		waitCtx, wCancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer wCancel()
		_, err := s.Info(waitCtx)
		waitDone <- err
	}()
	<-waitStarted
	// Confirm the waiter does NOT finish prematurely while the subprocess holds the OS lock.
	select {
	case err := <-waitDone:
		t.Fatalf("waiter returned while OS lock was still held: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	lockReleased = true
	must(t, in.Close())
	cmdDone := make(chan error, 1)
	go func() { cmdDone <- cmd.Wait() }()
	select {
	case err := <-cmdDone:
		must(t, err)
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("timed out waiting for lock-holder subprocess exit")
	}
	select {
	case err := <-waitDone:
		must(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("waiter did not progress after subprocess released OS lock")
	}
}

func TestSymlinksFIFOsAndManifestTampering(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s := initStore(t, dir)
	el := task(t, s)
	res, _, err := s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "nested/proof"}, strings.NewReader("before"), nil)
	must(t, err)

	// In-root and out-of-root symlinks on blobs/<sha256> MUST be refused.
	blobFile := filepath.Join(dir, "blobs", res.SHA256)
	out := filepath.Join(t.TempDir(), "outside")
	must(t, os.WriteFile(out, []byte("untouched"), 0600))
	must(t, os.Remove(blobFile))
	must(t, os.Symlink(out, blobFile))
	_, _, _, err = s.ReadResource(ctx, el.ID, "nested/proof")
	wantErr(t, err, model.ErrInvalidResource)
	must(t, os.Remove(blobFile))
	// In-root symlink (pointing to ../board.json inside os.Root!) MUST ALSO be refused!
	must(t, os.Symlink("../board.json", blobFile))
	_, _, _, err = s.ReadResource(ctx, el.ID, "nested/proof")
	wantErr(t, err, model.ErrInvalidResource)
	must(t, os.Remove(blobFile))

	// FIFO dropped at blob path MUST be refused without hanging!
	if runtime.GOOS != "windows" {
		must(t, syscall.Mkfifo(blobFile, 0600))
		_, _, _, err = s.ReadResource(ctx, el.ID, "nested/proof")
		wantErr(t, err, model.ErrInvalidResource)
		must(t, os.Remove(blobFile))
	}

	// Symlink at board.json, board.lock, and blobs/ MUST all be refused!
	d2 := t.TempDir()
	s2 := initStore(t, d2)
	must(t, os.Remove(filepath.Join(d2, "board.json")))
	must(t, os.Symlink("board.lock", filepath.Join(d2, "board.json")))
	_, err = s2.Info(ctx)
	wantErr(t, err, model.ErrStorageError)

	dLock := t.TempDir()
	sLock := initStore(t, dLock)
	outsideLock := filepath.Join(t.TempDir(), "ext.lock")
	must(t, os.WriteFile(outsideLock, nil, 0600))
	must(t, os.Remove(filepath.Join(dLock, "board.lock")))
	must(t, os.Symlink(outsideLock, filepath.Join(dLock, "board.lock")))
	_, err = sLock.Info(ctx)
	wantErr(t, err, model.ErrStorageError)
	// In-root symlink at board.lock MUST also be refused!
	must(t, os.Remove(filepath.Join(dLock, "board.lock")))
	must(t, os.Symlink("board.json", filepath.Join(dLock, "board.lock")))
	_, err = sLock.Info(ctx)
	wantErr(t, err, model.ErrStorageError)

	dBlobs := t.TempDir()
	sBlobs := initStore(t, dBlobs)
	bTask := task(t, sBlobs)
	outsideBlobs := t.TempDir()
	must(t, os.RemoveAll(filepath.Join(dBlobs, "blobs")))
	must(t, os.Symlink(outsideBlobs, filepath.Join(dBlobs, "blobs")))
	_, _, err = sBlobs.AttachResource(ctx, bTask.ID, model.ResourceInput{Kind: "file", Name: "f.txt"}, strings.NewReader("x"), nil)
	wantErr(t, err, model.ErrInvalidResource)
	// In-root symlink at blobs/ MUST also be refused!
	inRootTarget := filepath.Join(dBlobs, "alt-blobs")
	must(t, os.Mkdir(inRootTarget, 0700))
	must(t, os.Remove(filepath.Join(dBlobs, "blobs")))
	must(t, os.Symlink("alt-blobs", filepath.Join(dBlobs, "blobs")))
	_, _, err = sBlobs.AttachResource(ctx, bTask.ID, model.ResourceInput{Kind: "file", Name: "f.txt"}, strings.NewReader("x"), nil)
	wantErr(t, err, model.ErrInvalidResource)

	// Case-folded duplicate keys / incomplete manifest MUST be refused!
	d3 := t.TempDir()
	_ = initStore(t, d3)
	for _, bad := range []string{
		`{"project":"fixture","schema_version":2,"counters":{},"elements":[],"Elements":[]}`,
		`{"project":"fixture","schema_version":2}`,
		`{"project":"fixture","schema_version":99,"counters":{},"elements":[]}`,
		`{"project":"fixture","schema_version":2,"counters":{},"elements":[{"id":"TASK-001","type":"task","title":"x","status":"open","priority":"medium","resources":[{"name":"a","sha256":"` + strings.Repeat("a", 64) + `"}]}]}`,
	} {
		must(t, os.WriteFile(filepath.Join(d3, "board.json"), []byte(bad), 0600))
		_, err := Open(d3)
		wantErr(t, err, model.ErrStorageError)
	}
}

func TestCaseDistinctNamesAndConcurrentReaderIsolation(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s := initStore(t, dir)
	el := task(t, s)
	_, _, err := s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "docs/file"}, strings.NewReader("lower"), nil)
	must(t, err)
	_, _, err = s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "docs/FILE"}, strings.NewReader("upper"), nil)
	must(t, err)
	_, _, err = s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "DOCS/file"}, strings.NewReader("mixed"), nil)
	must(t, err)

	// Open reader stays valid across atomic overwrite + post-commit GC!
	_, r, rev1, err := s.ReadResource(ctx, el.ID, "docs/file")
	must(t, err)
	_, rev2, err := s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "docs/file"}, strings.NewReader("replaced"), nil)
	must(t, err)
	if rev2 != rev1+1 {
		t.Fatalf("unexpected rev %d -> %d", rev1, rev2)
	}
	data, err := io.ReadAll(r)
	must(t, err)
	must(t, r.Close())
	if string(data) != "lower" {
		t.Fatalf("open reader corrupted across overwrite: %q", data)
	}
	snap, err := s.Export(ctx)
	must(t, err)
	if string(snap.Blobs[el.ID+"/docs/file"]) != "replaced" || string(snap.Blobs[el.ID+"/docs/FILE"]) != "upper" || string(snap.Blobs[el.ID+"/DOCS/file"]) != "mixed" {
		t.Fatalf("case-distinct blobs mismatch: %+v", snap.Blobs)
	}
}

func TestLinkedWorktreeAndRemoteConfigDiscovery(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	mainRoot := filepath.Join(root, "main")
	linkedRoot := filepath.Join(root, "linked")
	hooks := filepath.Join(root, "hooks")
	for _, p := range []string{mainRoot, linkedRoot, hooks} {
		must(t, os.Mkdir(p, 0755))
	}
	git := func(dir string, args ...string) {
		t.Helper()
		args = append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture", "-c", "commit.gpgSign=false", "-c", "core.hooksPath=" + hooks}, args...)
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	config := filepath.Join(mainRoot, ConfigFileName)
	must(t, os.WriteFile(config, []byte(`{"store":"shared/store","project":"fixture"}`), 0600))
	for _, repo := range []string{"one", "two"} {
		main := filepath.Join(mainRoot, repo)
		wt := filepath.Join(linkedRoot, repo)
		must(t, os.Mkdir(main, 0755))
		git(main, "init", "-q")
		git(main, "commit", "-q", "--allow-empty", "-m", "fixture")
		git(main, "worktree", "add", "-q", "--detach", wt)
		cwd := filepath.Join(wt, "src", "lib")
		must(t, os.MkdirAll(cwd, 0755))
		want := Discovery{Kind: "config", Store: filepath.Join(mainRoot, "shared", "store"), Project: "fixture", ConfigFile: config, WorktreeRoot: wt}
		got, err := Discover(cwd)
		must(t, err)
		if got != want {
			t.Fatalf("got %+v want %+v", got, want)
		}
		dotGit, err := os.ReadFile(filepath.Join(wt, ".git"))
		must(t, err)
		admin := strings.TrimSpace(strings.TrimPrefix(string(dotGit), "gitdir:"))
		must(t, os.Remove(filepath.Join(admin, "commondir")))
		got, err = Discover(cwd)
		must(t, err)
		if got != want {
			t.Fatal(got)
		}
		local := filepath.Join(wt, StoreDirName)
		initStore(t, local)
		got, err = Discover(cwd)
		must(t, err)
		if got.Kind != "store" || got.Store != local || got.Project != "fixture" {
			t.Fatal(got)
		}
	}
	for _, url := range []string{"http://127.0.0.1:8642", "https://board.example.invalid", "unix:///tmp/board.sock"} {
		dir := t.TempDir()
		sub := filepath.Join(dir, "backend", "pkg")
		must(t, os.MkdirAll(sub, 0o755))
		cfg := filepath.Join(dir, ConfigFileName)
		must(t, os.WriteFile(cfg, []byte(`{"store":"`+url+`","project":"note-hub"}`), 0o600))
		got, err := Discover(sub)
		must(t, err)
		if got.Kind != "remote" || got.Store != url || got.Project != "note-hub" || got.ConfigFile != cfg {
			t.Fatalf("Discover(%q) = %+v", sub, got)
		}
	}
	// Malformed or symlinked config MUST fail with ErrInvalidRequest (exit 2).
	badDir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(badDir, ConfigFileName), []byte(`{"store":"x","unknown":1}`), 0600))
	_, err = Discover(badDir)
	wantErr(t, err, model.ErrInvalidRequest)

	symDir := t.TempDir()
	target := filepath.Join(t.TempDir(), "real.json")
	must(t, os.WriteFile(target, []byte(`{"store":"x"}`), 0600))
	must(t, os.Symlink(target, filepath.Join(symDir, ConfigFileName)))
	_, err = Discover(symDir)
	wantErr(t, err, model.ErrInvalidRequest)
}

func TestGate2StorageHardeningRegressions(t *testing.T) {
	ctx := t.Context()

	// 1. P0 APFS case-insensitive GC regression: uppercase hex blob filename must FAIL completeness and NEVER be unlinked!
	t.Run("uppercase-blob-preserved-no-gc", func(t *testing.T) {
		dir := t.TempDir()
		s := initStore(t, dir)
		el := task(t, s)
		res, _, err := s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("important"), nil)
		must(t, err)
		lowerPath := filepath.Join(dir, "blobs", res.SHA256)
		upperName := strings.ToUpper(res.SHA256)
		upperPath := filepath.Join(dir, "blobs", upperName)
		tmpPath := filepath.Join(dir, "blobs", "tmp-case-swap")
		must(t, os.Rename(lowerPath, tmpPath))
		must(t, os.Rename(tmpPath, upperPath))
		// Trigger a mutation that enters Step 4 completeness verification.
		_, _, err = s.AddNote(ctx, el.ID, "lead", "note", nil)
		me := wantErr(t, err, model.ErrStorageError)
		if me.Details["committed"] != true || me.Details["incomplete_siblings"] != true {
			t.Fatalf("expected committed+incomplete_siblings on non-canonical blob case, got %+v", me)
		}
		// Verify the live uppercase blob was NOT deleted by GC!
		entries, rerr := os.ReadDir(filepath.Join(dir, "blobs"))
		must(t, rerr)
		found := false
		for _, e := range entries {
			if e.Name() == upperName {
				found = true
			}
		}
		if !found {
			t.Fatalf("P0 REGRESSION: GC deleted live uppercase blob %s", upperName)
		}
	})

	// 2. Conflicting sizes for the same digest MUST fail collectReferencedDigests.
	t.Run("conflicting-sizes-same-digest", func(t *testing.T) {
		sha := sha256Hex([]byte("abc"))
		st := &model.BoardState{
			Project: "fixture", SchemaVersion: model.SchemaVersion, Counters: map[string]uint64{"task": 1},
			Elements: []model.Element{{
				ID: "TASK-001", Type: "task", Title: "t", Status: "open", Priority: "medium",
				Resources: []model.Resource{
					{Name: "a", Kind: "file", SHA256: sha, Size: 999},
					{Name: "b", Kind: "file", SHA256: sha, Size: 3},
				},
			}},
		}
		if _, err := collectReferencedDigests(st); !errors.Is(err, model.ErrStorageError) {
			t.Fatalf("expected ErrStorageError for conflicting sizes on same digest, got %v", err)
		}
	})

	// 3. isIgnorableDirSyncErr permits ONLY syscall.EINVAL (never ENOTSUP/EROFS).
	t.Run("dir-sync-errno-strict", func(t *testing.T) {
		if !isIgnorableDirSyncErr(syscall.EINVAL) {
			t.Fatal("EINVAL should be ignorable")
		}
		for _, fatal := range []error{syscall.ENOTSUP, syscall.EROFS, syscall.EIO} {
			if isIgnorableDirSyncErr(fatal) {
				t.Fatalf("dir sync error %v must NOT be ignored", fatal)
			}
		}
	})

	// 4. Init inside a pre-existing empty directory MUST still execute parent_dir_sync.
	t.Run("init-preexisting-empty-dir-syncs-parent", func(t *testing.T) {
		existingEmpty := t.TempDir()
		var events []string
		s, err := openStore(ctx, existingEmpty, "fixture", true, false, func(ev string) error {
			events = append(events, ev)
			return nil
		}, nil)
		must(t, err)
		defer s.Close()
		if !slices.Contains(events, "parent_dir_sync") {
			t.Fatalf("pre-existing empty dir Init skipped parent_dir_sync: %v", events)
		}
	})

	// 5. Same-size corrupt blob AND manifest size mismatch MUST fail ReadResource with ErrStorageError.
	t.Run("read-resource-verifies-sha256-and-size", func(t *testing.T) {
		dir := t.TempDir()
		s := initStore(t, dir)
		el := task(t, s)
		res, _, err := s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("gooddata"), nil)
		must(t, err)
		// Overwrite blob with same-length corrupt bytes.
		must(t, os.WriteFile(filepath.Join(dir, "blobs", res.SHA256), []byte("baddata!"), 0600))
		if _, _, _, err := s.ReadResource(ctx, el.ID, "f"); !errors.Is(err, model.ErrStorageError) {
			t.Fatalf("corrupt same-size ReadResource = %v, want ErrStorageError", err)
		}
		// Restore valid bytes, then tamper manifest Resource.Size (8 -> 2) with matching SHA-256!
		must(t, os.WriteFile(filepath.Join(dir, "blobs", res.SHA256), []byte("gooddata"), 0600))
		raw, err := os.ReadFile(filepath.Join(dir, "board.json"))
		must(t, err)
		tampered := strings.Replace(string(raw), `"size":8`, `"size":2`, 1)
		must(t, os.WriteFile(filepath.Join(dir, "board.json"), []byte(tampered), 0600))
		if _, _, _, err := s.ReadResource(ctx, el.ID, "f"); !errors.Is(err, model.ErrStorageError) {
			t.Fatalf("size-mismatched ReadResource = %v, want ErrStorageError", err)
		}
	})

	// 6. Degraded-state repair with TWO corrupt blobs, mixed missing+corrupt blobs, AND corrupt-reuse refusal!
	t.Run("degraded-corrupt-mixed-repair-and-corrupt-reuse-refusal", func(t *testing.T) {
		dir := t.TempDir()
		s := initStore(t, dir)
		el := task(t, s)
		r1, _, err := s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "r1"}, strings.NewReader("one"), nil)
		must(t, err)
		r2, _, err := s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "r2"}, strings.NewReader("two"), nil)
		must(t, err)
		// Corrupt BOTH blobs on disk!
		must(t, os.WriteFile(filepath.Join(dir, "blobs", r1.SHA256), []byte("BAD"), 0600))
		must(t, os.WriteFile(filepath.Join(dir, "blobs", r2.SHA256), []byte("WORSE"), 0600))
		// Attempting to re-attach "one" (same digest as corrupt existing blob) MUST refuse corrupt reuse!
		_, _, err = s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "r3"}, strings.NewReader("one"), nil)
		wantErr(t, err, model.ErrStorageError)
		// Removing r1 MUST NOT deadlock despite unstaged r2 being corrupt!
		_, err = s.RemoveResource(ctx, el.ID, "r1", nil)
		me := wantErr(t, err, model.ErrStorageError)
		if me.Details["committed"] != true || me.Details["incomplete_siblings"] != true {
			t.Fatalf("removing 1st corrupt resource returned %+v", me)
		}
		// Now add r3 (healthy), delete r3's blob (mixed: r2 corrupt + r3 missing), remove r2 then r3!
		r3SHA := sha256Hex([]byte("three"))
		_, _, err = s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "r3"}, strings.NewReader("three"), nil)
		me = wantErr(t, err, model.ErrStorageError)
		if me.Details["committed"] != true {
			t.Fatalf("attaching fresh r3 while r2 corrupt returned %+v", me)
		}
		must(t, os.Remove(filepath.Join(dir, "blobs", r3SHA)))
		_, err = s.RemoveResource(ctx, el.ID, "r2", nil)
		me = wantErr(t, err, model.ErrStorageError)
		if me.Details["committed"] != true {
			t.Fatalf("removing r2 in mixed degraded state returned %+v", me)
		}
		_, err = s.RemoveResource(ctx, el.ID, "r3", nil)
		must(t, err)
		diag, err := s.Diagnose(ctx)
		must(t, err)
		if !diag.Healthy {
			t.Fatalf("board not healthy after repairing corrupt/missing blobs: %+v", diag)
		}
	})

	// Oversized stored blob (>16 MiB corruption) MUST classify as ErrStorageError (not ErrPayloadTooLarge)!
	t.Run("oversized-stored-blob-is-storage-error", func(t *testing.T) {
		dir := t.TempDir()
		s := initStore(t, dir)
		el := task(t, s)
		res, _, err := s.AttachResource(ctx, el.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("small"), nil)
		must(t, err)
		must(t, os.Truncate(filepath.Join(dir, "blobs", res.SHA256), model.MaxResourceBytes+16))
		if _, _, _, err := s.ReadResource(ctx, el.ID, "f"); !errors.Is(err, model.ErrStorageError) {
			t.Fatalf("oversized stored blob ReadResource = %v, want ErrStorageError", err)
		}
		if _, err := s.Export(ctx); !errors.Is(err, model.ErrStorageError) {
			t.Fatalf("oversized stored blob Export = %v, want ErrStorageError", err)
		}
	})

	// Recovery cancellation inside root .board-* gc_unlink callback MUST abort remaining unlinks and return context.Canceled!
	t.Run("cancel-during-root-gc-unlink", func(t *testing.T) {
		dir := t.TempDir()
		_ = initStore(t, dir)
		must(t, os.WriteFile(filepath.Join(dir, ".board-orphan1"), []byte("x"), 0600))
		must(t, os.WriteFile(filepath.Join(dir, ".board-orphan2"), []byte("y"), 0600))
		rctx, rcancel := context.WithCancel(ctx)
		_, err := openStore(rctx, dir, "", false, true, func(ev string) error {
			if ev == "gc_unlink" {
				rcancel()
			}
			return nil
		}, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled root gc_unlink Open = %v, want context.Canceled", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir, ".board-orphan2")); statErr != nil {
			t.Fatalf("second .board-* orphan deleted after cancellation: %v", statErr)
		}
	})
	t.Run("cancel-during-blob-publish-and-recovery", func(t *testing.T) {
		dir := t.TempDir()
		s := initStore(t, dir)
		el := task(t, s)
		infoBefore, err := s.Info(ctx)
		must(t, err)
		cctx, cancel := context.WithCancel(ctx)
		s.backend.dirSync = func(name string, root *os.Root) error {
			if name == "blobs" {
				cancel()
			}
			return syncRootDir(root)
		}
		_, _, err = s.AttachResource(cctx, el.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("payload"), nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled before rename, got %v", err)
		}
		s.backend.dirSync = nil
		infoAfter, err := s.Info(ctx)
		must(t, err)
		if infoAfter.Revision != infoBefore.Revision {
			t.Fatalf("cancelled publish committed manifest: rev %d -> %d", infoBefore.Revision, infoAfter.Revision)
		}
		// Seed orphan blob and cancel during recovery_root dirSync -> Open MUST fail with context.Canceled and preserve orphan!
		orphan := sha256Hex([]byte("cancel-orphan"))
		must(t, os.WriteFile(filepath.Join(dir, "blobs", orphan), []byte("cancel-orphan"), 0600))
		rctx, rcancel := context.WithCancel(ctx)
		_, err = openStore(rctx, dir, "", false, true, nil, func(name string, root *os.Root) error {
			if name == "recovery_root" {
				rcancel()
			}
			return syncRootDir(root)
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled recovery Open = %v, want context.Canceled", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "blobs", orphan)); statErr != nil {
			t.Fatalf("cancelled recovery still deleted orphan: %v", statErr)
		}
	})
}

// Dedicated single-purpose mutation kill tests with unique MUTATION_KILL markers.

func TestMutKill_LocalFS_CASConflict(t *testing.T) {
	s := initStore(t, t.TempDir())
	el := task(t, s)
	stale := model.Revision(0)
	if _, _, err := s.AddNote(t.Context(), el.ID, "w", "hi", &stale); !errors.Is(err, model.ErrRevisionConflict) {
		t.Fatalf("MUTATION_KILL:localfs-cas-conflict expected ErrRevisionConflict, got %v", err)
	}
}

func TestMutKill_LocalFS_OpenMissingRefusal(t *testing.T) {
	emptyDir := t.TempDir()
	if _, err := Open(emptyDir); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("MUTATION_KILL:localfs-open-missing-refusal expected ErrNotFound on missing board.json, got %v", err)
	}
}

func TestMutKill_LocalFS_InitExistsRefusal(t *testing.T) {
	dir := t.TempDir()
	_ = initStore(t, dir)
	if _, err := Init(dir, "fixture"); !errors.Is(err, model.ErrAlreadyExists) {
		t.Fatalf("MUTATION_KILL:localfs-init-exists-refusal expected ErrAlreadyExists on duplicate Init, got %v", err)
	}
}

func TestMutKill_LocalFS_ManifestSizeCap(t *testing.T) {
	s := initStore(t, t.TempDir())
	el := task(t, s)
	huge := strings.Repeat("A", model.MaxJSONBytes)
	if _, _, err := s.Update(t.Context(), el.ID, model.UpdatePatch{Description: &huge}, nil); !errors.Is(err, model.ErrPayloadTooLarge) {
		t.Fatalf("MUTATION_KILL:localfs-manifest-size-cap expected ErrPayloadTooLarge, got %v", err)
	}
}

func TestMutKill_LocalFS_InRootSymlinkRefused(t *testing.T) {
	dir := t.TempDir()
	s := initStore(t, dir)
	el := task(t, s)
	res, _, err := s.AttachResource(t.Context(), el.ID, model.ResourceInput{Kind: "file", Name: "a"}, strings.NewReader("data"), nil)
	must(t, err)
	blob := filepath.Join(dir, "blobs", res.SHA256)
	target := filepath.Join(dir, "blobs", "inroot-target")
	must(t, os.WriteFile(target, []byte("data"), 0600))
	must(t, os.Remove(blob))
	must(t, os.Symlink("inroot-target", blob))
	if _, _, _, err := s.ReadResource(t.Context(), el.ID, "a"); !errors.Is(err, model.ErrInvalidResource) {
		t.Fatalf("MUTATION_KILL:localfs-inroot-symlink expected ErrInvalidResource, got %v", err)
	}
}

func TestMutKill_LocalFS_ReusedBlobDirSync(t *testing.T) {
	dir := t.TempDir()
	s := initStore(t, dir)
	el := task(t, s)
	_, _, err := s.AttachResource(t.Context(), el.ID, model.ResourceInput{Kind: "file", Name: "a"}, strings.NewReader("same"), nil)
	must(t, err)
	synced := false
	s.backend.dirSync = func(name string, root *os.Root) error {
		if name == "blobs" {
			synced = true
		}
		return syncRootDir(root)
	}
	// Mutating metadata while keeping existing blob exercises real reused-blob dirSync with empty staged map.
	_, _, err = s.AddNote(t.Context(), el.ID, "lead", "keep blob", nil)
	must(t, err)
	if !synced {
		t.Fatalf("MUTATION_KILL:localfs-reused-blob-dir-sync real blobs dirSync did not run for reused blob")
	}
}

func TestMutKill_LocalFS_CommitRootSyncBarrier(t *testing.T) {
	dir := t.TempDir()
	s := initStore(t, dir)
	el := task(t, s)
	oldRes, _, err := s.AttachResource(t.Context(), el.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("v1"), nil)
	must(t, err)
	s.backend.dirSync = func(name string, root *os.Root) error {
		if name == "commit_root" {
			return errors.New("real commit_root sync fail")
		}
		return syncRootDir(root)
	}
	_, _, err = s.AttachResource(t.Context(), el.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("v2"), nil)
	me, ok := model.AsError(err)
	if !ok || me.Code != model.CodeStorageError || me.Details["commit_uncertain"] != true {
		t.Fatalf("MUTATION_KILL:localfs-commit-root-sync-barrier expected commit_uncertain storage_error, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "blobs", oldRes.SHA256)); statErr != nil {
		t.Fatalf("MUTATION_KILL:localfs-commit-root-sync-barrier old generation blob deleted after sync failure")
	}
}

func TestMutKill_LocalFS_CompletenessGateSkipsGC(t *testing.T) {
	dir := t.TempDir()
	s := initStore(t, dir)
	el := task(t, s)
	oldRes, _, err := s.AttachResource(t.Context(), el.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("v1"), nil)
	must(t, err)
	s.backend.hook = func(ev string) error {
		if ev == "completeness_verify" {
			return errors.New("fail completeness")
		}
		return nil
	}
	_, _, attachErr := s.AttachResource(t.Context(), el.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("v2"), nil)
	if !errors.Is(attachErr, model.ErrStorageError) {
		t.Fatalf("MUTATION_KILL:localfs-completeness-skips-gc expected ErrStorageError on completeness failure, got %v", attachErr)
	}
	if _, err := os.Stat(filepath.Join(dir, "blobs", oldRes.SHA256)); err != nil {
		t.Fatalf("MUTATION_KILL:localfs-completeness-skips-gc old blob was deleted despite completeness failure")
	}
}

func TestMutKill_LocalFS_GCCanonicalCase(t *testing.T) {
	dir := t.TempDir()
	s := initStore(t, dir)
	el := task(t, s)
	res, _, err := s.AttachResource(t.Context(), el.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("important"), nil)
	must(t, err)
	// Model case-insensitive enumeration-vs-lookup discrepancy deterministically on
	// BOTH case-sensitive (Linux/ext4) AND case-insensitive (macOS/APFS) filesystems:
	// keep the valid lowercase blob readable while enumeration returns uppercase hex.
	s.backend.readBlobEntries = func(*os.Root) ([]string, error) {
		return []string{strings.ToUpper(res.SHA256)}, nil
	}
	_, _, err = s.AddNote(t.Context(), el.ID, "lead", "trigger verify", nil)
	if !errors.Is(err, model.ErrStorageError) {
		t.Fatalf("MUTATION_KILL:localfs-gc-canonical-case non-canonical blob enumeration passed completeness check: %v", err)
	}
}

func TestMutKill_LocalFS_RecoveryBlobsSyncBarrier(t *testing.T) {
	dir := t.TempDir()
	s := initStore(t, dir)
	el := task(t, s)
	_, _, err := s.AttachResource(t.Context(), el.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("v1"), nil)
	must(t, err)
	orphan := sha256Hex([]byte("orphan"))
	must(t, os.WriteFile(filepath.Join(dir, "blobs", orphan), []byte("orphan"), 0600))
	_, err = openStore(t.Context(), dir, "", false, true, nil, func(name string, root *os.Root) error {
		if name == "recovery_blobs" {
			return errors.New("real recovery_blobs sync failed")
		}
		return syncRootDir(root)
	})
	if err == nil {
		t.Fatalf("MUTATION_KILL:localfs-recovery-blobs-sync-barrier expected error when real recovery_blobs sync fails")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "blobs", orphan)); statErr != nil {
		t.Fatalf("MUTATION_KILL:localfs-recovery-blobs-sync-barrier orphan deleted before recovery blobs sync succeeded")
	}
}

func TestMutKill_LocalFS_RecoveryDirSyncBarrier(t *testing.T) {
	dir := t.TempDir()
	s := initStore(t, dir)
	el := task(t, s)
	_, _, err := s.AttachResource(t.Context(), el.ID, model.ResourceInput{Kind: "file", Name: "f"}, strings.NewReader("v1"), nil)
	must(t, err)
	orphan := sha256Hex([]byte("orphan"))
	must(t, os.WriteFile(filepath.Join(dir, "blobs", orphan), []byte("orphan"), 0600))
	_, err = openStore(t.Context(), dir, "", false, true, nil, func(name string, root *os.Root) error {
		if name == "recovery_root" {
			return errors.New("real recovery_root sync failed")
		}
		return syncRootDir(root)
	})
	if err == nil {
		t.Fatalf("MUTATION_KILL:localfs-recovery-sync-barrier expected error when real recovery_root sync fails")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "blobs", orphan)); statErr != nil {
		t.Fatalf("MUTATION_KILL:localfs-recovery-sync-barrier orphan deleted before recovery root sync succeeded")
	}
}

func TestMutKill_LocalFS_ExpectedProjectLoad(t *testing.T) {
	dir := t.TempDir()
	s := initStore(t, dir)
	s.backend.expectedProject = "fixture"
	s.backend.mismatchCode = model.CodeStorageError
	// Swap board.json project on disk behind an already-open store!
	raw, err := os.ReadFile(filepath.Join(dir, "board.json"))
	must(t, err)
	swapped := strings.Replace(string(raw), `"project":"fixture"`, `"project":"other"`, 1)
	must(t, os.WriteFile(filepath.Join(dir, "board.json"), []byte(swapped), 0600))
	if _, err := s.Info(t.Context()); !errors.Is(err, model.ErrStorageError) {
		t.Fatalf("MUTATION_KILL:localfs-expected-project-load cached store served swapped project: %v", err)
	}
}

func TestMutKill_LocalFS_DiscoverRemotePreserved(t *testing.T) {
	d, err := ParseConfig("/tmp/work", []byte(`{"store":"unix:///tmp/board.sock","project":"demo"}`))
	must(t, err)
	if d.Kind != "remote" || d.Store != "unix:///tmp/board.sock" {
		t.Fatalf("MUTATION_KILL:localfs-discover-remote remote URL corrupted: %+v", d)
	}
}

func TestMutKill_LocalFS_DiscoverMalformedConfig(t *testing.T) {
	if _, err := ParseConfig("/tmp/work", []byte(`{"store":"./b","unknown_field":1}`)); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:localfs-discover-malformed-config accepted unknown config field: %v", err)
	}
}

func TestMutKill_LocalFS_DiscoverInvalidProject(t *testing.T) {
	if _, err := ParseConfig("/tmp/work", []byte(`{"store":"./b","project":"INVALID!"}`)); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("MUTATION_KILL:localfs-discover-invalid-project accepted invalid project ID: %v", err)
	}
}

func FuzzDiscoverConfig(f *testing.F) {
	f.Add([]byte(`{"store":"./.agentic-board","project":"demo"}`))
	f.Add([]byte(`{"store":"http://127.0.0.1:8080","project":"demo"}`))
	f.Add([]byte(`{"store":"unix:///tmp/b.sock"}`))
	f.Add([]byte(`{"store":"","project":"BAD"}`))
	f.Add([]byte(`{"store":"x","Store":"y"}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := ParseConfig("/tmp/work", data)
		if err == nil {
			if d.Store == "" || (d.Project != "" && !model.ValidProjectID(d.Project)) {
				t.Fatalf("invalid config accepted: %+v", d)
			}
		} else if !errors.Is(err, model.ErrInvalidRequest) {
			t.Fatalf("non-ErrInvalidRequest config error: %v", err)
		}
	})
}
