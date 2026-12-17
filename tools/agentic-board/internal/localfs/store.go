// Package localfs stores a board and its content-addressed blobs in a locked directory.
package localfs

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/relux-works/agentic-board/internal/domain"
	"github.com/relux-works/agentic-board/internal/model"
)

// DefaultLockTimeout bounds lock acquisition when a caller passes a context
// without a deadline, preserving headroom beneath HTTP 30s timeouts.
var DefaultLockTimeout = 10 * time.Second

type Store struct {
	*domain.Engine
	backend *backend
}

// RootStat returns the os.FileInfo of this Store's actual opened directory handle
// so callers caching anchored stores can verify directory identity with os.SameFile.
func (s *Store) RootStat() (fs.FileInfo, error) {
	return s.backend.root.Stat(".")
}

type backend struct {
	diskBlobs
	dir             string
	expectedProject string
	mismatchCode    string
}

func (b *backend) Mode() string   { return "local" }
func (b *backend) Target() string { return b.dir }
func (b *backend) Close() error   { return b.root.Close() }

func Init(dir, project string) (*Store, error) {
	return InitWithContext(context.Background(), dir, project)
}

func Open(dir string) (*Store, error) {
	return OpenWithContext(context.Background(), dir)
}

func OpenOrCreate(dir, project string) (*Store, error) {
	return OpenOrCreateWithContext(context.Background(), dir, project)
}

func InitWithContext(ctx context.Context, dir, project string) (*Store, error) {
	return openStore(ctx, dir, project, true, false, nil, nil)
}

func OpenWithContext(ctx context.Context, dir string) (*Store, error) {
	return openStore(ctx, dir, "", false, true, nil, nil)
}

func OpenWithProject(ctx context.Context, dir, expectedProject string) (*Store, error) {
	if expectedProject != "" && !model.ValidProjectID(expectedProject) {
		return nil, model.NewError(model.CodeInvalidRequest, "invalid project ID")
	}
	return openStore(ctx, dir, expectedProject, false, true, nil, nil)
}

func OpenOrCreateWithContext(ctx context.Context, dir, project string) (*Store, error) {
	if project != "" && !model.ValidProjectID(project) {
		return nil, model.NewError(model.CodeInvalidRequest, "invalid project ID")
	}
	return openStore(ctx, dir, project, true, true, nil, nil)
}

// InitInRoot initializes a new board directly inside an already-anchored parent
// *os.Root without re-resolving pathnames externally.
func InitInRoot(ctx context.Context, parentRoot *os.Root, parentAbs, name, project string) (*Store, error) {
	if !model.ValidProjectID(project) {
		return nil, model.NewError(model.CodeInvalidRequest, "invalid project ID")
	}
	sub, err := openSubdirSafe(parentRoot, name, true, model.CodeStorageError)
	if err != nil {
		return nil, err
	}
	return openAnchoredRoot(ctx, sub, filepath.Join(parentAbs, name), parentRoot, project, model.CodeStorageError, true, false, nil, nil)
}

// OpenInRoot opens an existing board directly inside an anchored parent *os.Root,
// enforcing expectedProject on every subsequent locked load.
func OpenInRoot(ctx context.Context, parentRoot *os.Root, parentAbs, name, expectedProject, mismatchCode string) (*Store, error) {
	if expectedProject != "" && !model.ValidProjectID(expectedProject) {
		return nil, model.NewError(model.CodeInvalidRequest, "invalid project ID")
	}
	sub, err := openSubdirSafe(parentRoot, name, false, model.CodeStorageError)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, model.NewError(model.CodeNotFound, "project not found")
	}
	if err != nil {
		return nil, err
	}
	return openAnchoredRoot(ctx, sub, filepath.Join(parentAbs, name), parentRoot, expectedProject, mismatchCode, false, true, nil, nil)
}

func openStore(ctx context.Context, dir, project string, create, existing bool, hook fsHook, dirSync func(string, *os.Root) error) (*Store, error) {
	if create && !existing && !model.ValidProjectID(project) {
		return nil, model.NewError(model.CodeInvalidRequest, "invalid project ID")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, model.WrapError(model.CodeStorageError, "resolve store path", err)
	}
	if create {
		if err := os.MkdirAll(abs, 0700); err != nil {
			return nil, model.WrapError(model.CodeStorageError, "create store directory", err)
		}
	}
	abs, err = filepath.EvalSymlinks(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, model.NewError(model.CodeNotFound, "store directory missing")
	}
	if err != nil {
		return nil, model.WrapError(model.CodeStorageError, "resolve canonical store directory", err)
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, model.WrapError(model.CodeStorageError, "open store root", err)
	}
	return openAnchoredRoot(ctx, root, abs, nil, project, model.CodeInvalidRequest, create, existing, hook, dirSync)
}

func openAnchoredRoot(ctx context.Context, root *os.Root, abs string, parentRoot *os.Root, project, mismatchCode string, create, existing bool, hook fsHook, dirSync func(string, *os.Root) error) (*Store, error) {
	if mismatchCode == "" {
		mismatchCode = model.CodeInvalidRequest
	}
	b := &backend{
		dir:             abs,
		expectedProject: project,
		mismatchCode:    mismatchCode,
		diskBlobs:       diskBlobs{root: root, hook: hook, dirSync: dirSync},
	}
	err := b.locked(ctx, true, func() error {
		_, statErr := root.Lstat("board.json")
		if statErr == nil {
			if !existing {
				return model.NewError(model.CodeAlreadyExists, "board already exists")
			}
			s, err := b.load()
			if err != nil {
				return err
			}
			return b.recoverOnOpen(ctx, &s)
		}
		if !errors.Is(statErr, fs.ErrNotExist) {
			return model.WrapError(model.CodeStorageError, "stat board.json", statErr)
		}
		if !create {
			return model.NewError(model.CodeNotFound, "board.json missing")
		}
		if !model.ValidProjectID(project) {
			return model.NewError(model.CodeInvalidRequest, "invalid project ID")
		}
		blobs, err := openSubdirSafe(root, blobsDirName, true, model.CodeStorageError)
		if err != nil {
			return err
		}
		if err := b.emit("blobs_dir_sync"); err != nil {
			_ = blobs.Close()
			return model.WrapError(model.CodeStorageError, "sync blobs directory on init", err)
		}
		syncBlobsErr := b.syncDir("init_blobs", blobs)
		closeBlobsErr := blobs.Close()
		if err := errors.Join(syncBlobsErr, closeBlobsErr); err != nil {
			return model.WrapError(model.CodeStorageError, "sync blobs directory on init", err)
		}
		now := time.Now().UTC().Round(0)
		initial := &model.BoardState{
			Project:       project,
			SchemaVersion: model.SchemaVersion,
			Revision:      0,
			Counters:      map[string]uint64{},
			Elements:      []model.Element{},
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		data, err := json.Marshal(initial)
		if err != nil {
			return model.WrapError(model.CodeStorageError, "marshal initial board", err)
		}
		if err := b.writeManifestFile(ctx, append(data, '\n')); err != nil {
			return err
		}
		if err := b.emit("root_dir_sync"); err != nil {
			return model.WrapError(model.CodeStorageError, "sync root directory on init", err)
		}
		if err := b.syncDir("init_root", b.root); err != nil {
			return model.WrapError(model.CodeStorageError, "sync root directory on init", err)
		}
		// Always sync the parent directory after initial manifest publication,
		// including when initializing inside a pre-existing empty directory.
		if err := b.emit("parent_dir_sync"); err != nil {
			return model.WrapError(model.CodeStorageError, "sync parent directory on init", err)
		}
		if parentRoot != nil {
			if err := b.syncDir("init_parent", parentRoot); err != nil {
				return model.WrapError(model.CodeStorageError, "sync parent directory on init", err)
			}
		} else if err := syncDirPath(filepath.Dir(abs)); err != nil {
			return model.WrapError(model.CodeStorageError, "sync parent directory on init", err)
		}
		return nil
	})
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return &Store{Engine: domain.NewEngine(b, time.Now), backend: b}, nil
}

// recoverOnOpen sweeps stray temps and unreferenced blobs under exclusive lock
// ONLY after establishing a blobs/+root dir-sync durability barrier and
// verifying full-digest sibling completeness. If a referenced blob is missing
// or corrupt externally, recovery skips GC and allows Open to succeed into a
// readable degraded state so Diagnose and repair operations remain available.
func (b *backend) recoverOnOpen(ctx context.Context, s *model.BoardState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	hasCandidates, err := b.hasOrphanCandidates(ctx, s)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return model.WrapError(model.CodeStorageError, "inspect orphan candidates", err)
	}
	if !hasCandidates {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Mandatory pre-GC durability barrier: ensure both blobs/ and root dir are
	// durably synced before retiring any previous-generation blob.
	blobs, err := openSubdirSafe(b.root, blobsDirName, false, model.CodeStorageError)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if blobs != nil {
		if err := b.emit("recovery_blobs_dir_sync"); err != nil {
			_ = blobs.Close()
			return model.WrapError(model.CodeStorageError, "recovery blobs dir sync failed", err)
		}
		syncErr := b.syncDir("recovery_blobs", blobs)
		closeErr := blobs.Close()
		if err := errors.Join(syncErr, closeErr); err != nil {
			return model.WrapError(model.CodeStorageError, "recovery blobs dir sync failed", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := b.emit("recovery_root_dir_sync"); err != nil {
		return model.WrapError(model.CodeStorageError, "recovery root dir sync failed", err)
	}
	if err := b.syncDir("recovery_root", b.root); err != nil {
		return model.WrapError(model.CodeStorageError, "recovery root dir sync failed", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	refs, entries, err := b.verifyCompleteness(ctx, s)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Readable degraded state: preserve all candidate blobs and let Open succeed.
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := b.retireOrphans(ctx, refs, entries); err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

// Keep one process lock per canonical path while any operation uses it.
type pathLock struct {
	sync.RWMutex
	users int
}

var registry = struct {
	sync.Mutex
	paths map[string]*pathLock
}{paths: map[string]*pathLock{}}

func retain(path string) (*pathLock, func()) {
	registry.Lock()
	l := registry.paths[path]
	if l == nil {
		l = &pathLock{}
		registry.paths[path] = l
	}
	l.users++
	registry.Unlock()
	return l, func() {
		registry.Lock()
		defer registry.Unlock()
		l.users--
		if l.users == 0 {
			delete(registry.paths, path)
		}
	}
}

func retry(ctx context.Context, try func() (bool, error)) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, err := try()
		if ok || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func openLockFile(root *os.Root) (*os.File, error) {
	for range 4 {
		f, _, err := openExistingRegular(root, "board.lock", os.O_RDWR, model.CodeStorageError)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		f, err = createExclusiveRegular(root, "board.lock", os.O_RDWR, 0600, model.CodeStorageError)
		if err == nil {
			return f, nil
		}
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return nil, model.WrapError(model.CodeStorageError, "create board.lock", err)
	}
	return nil, model.NewError(model.CodeStorageError, "contended board.lock creation")
}

func (b *backend) locked(ctx context.Context, exclusive bool, fn func() error) error {
	lockCtx := ctx
	var cancel context.CancelFunc
	usedDefaultTimeout := false
	if _, hasDeadline := ctx.Deadline(); !hasDeadline && DefaultLockTimeout > 0 {
		lockCtx, cancel = context.WithTimeout(ctx, DefaultLockTimeout)
		usedDefaultTimeout = true
		defer cancel()
	}
	mapLockErr := func(err error) error {
		if err == nil {
			return nil
		}
		if usedDefaultTimeout && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return model.NewError(model.CodeUnavailable, "timed out waiting for board lock")
		}
		return err
	}

	l, drop := retain(b.dir)
	defer drop()
	try, unlock := l.TryRLock, l.RUnlock
	if exclusive || processScopedLock {
		try, unlock = l.TryLock, l.Unlock
	}
	if err := retry(lockCtx, func() (bool, error) { return try(), nil }); err != nil {
		return mapLockErr(err)
	}
	defer unlock()
	f, err := openLockFile(b.root)
	if err != nil {
		return err
	}
	defer f.Close()
	release, err := fileLock(lockCtx, f, exclusive)
	if err != nil {
		return mapLockErr(err)
	}
	defer release()
	return fn()
}

func (b *backend) load() (model.BoardState, error) {
	data, err := readBoundedRegular(b.root, "board.json", model.MaxJSONBytes, model.CodeStorageError)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return model.BoardState{}, model.NewError(model.CodeNotFound, "board.json missing")
		}
		return model.BoardState{}, err
	}
	var s model.BoardState
	if err := model.DecodeStrictJSONObject(data, &s, nil); err != nil {
		return model.BoardState{}, model.WrapError(model.CodeStorageError, "invalid board.json", err)
	}
	if err := model.ValidateBoardStateStructure(&s); err != nil {
		return model.BoardState{}, err
	}
	if b.expectedProject != "" && s.Project != b.expectedProject {
		code := b.mismatchCode
		if code == "" {
			code = model.CodeInvalidRequest
		}
		return model.BoardState{}, model.NewError(code, "board project "+s.Project+" does not match requested project "+b.expectedProject)
	}
	return s, nil
}

func (b *backend) writeManifestFile(ctx context.Context, data []byte) error {
	temp := ".board-" + rand.Text()
	f, err := createExclusiveRegular(b.root, temp, os.O_WRONLY, 0600, model.CodeStorageError)
	if err != nil {
		return model.WrapError(model.CodeStorageError, "create temp board manifest", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = b.root.Remove(temp)
		}
	}()
	if err := b.emit("manifest_write"); err != nil {
		_ = f.Close()
		return model.WrapError(model.CodeStorageError, "write temp board manifest", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return model.WrapError(model.CodeStorageError, "write temp board manifest", err)
	}
	if err := b.emit("manifest_sync"); err != nil {
		_ = f.Close()
		return model.WrapError(model.CodeStorageError, "sync temp board manifest", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return model.WrapError(model.CodeStorageError, "sync temp board manifest", err)
	}
	if err := b.emit("manifest_close"); err != nil {
		_ = f.Close()
		return model.WrapError(model.CodeStorageError, "close temp board manifest", err)
	}
	if err := f.Close(); err != nil {
		return model.WrapError(model.CodeStorageError, "close temp board manifest", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := b.emit("manifest_rename"); err != nil {
		return model.WrapError(model.CodeStorageError, "rename temp board manifest", err)
	}
	if err := b.root.Rename(temp, "board.json"); err != nil {
		return model.WrapError(model.CodeStorageError, "rename temp board manifest", err)
	}
	cleanup = false
	return nil
}

func (b *backend) View(ctx context.Context, fn func(*model.BoardState, domain.BlobReader) error) error {
	return b.locked(ctx, false, func() error {
		s, err := b.load()
		if err != nil {
			return err
		}
		return fn(&s, b.diskBlobs)
	})
}

func (b *backend) Update(ctx context.Context, expected *model.Revision, fn func(*model.BoardState, domain.BlobStager) error) (model.Revision, error) {
	var committedRev model.Revision
	err := b.locked(ctx, true, func() error {
		s, err := b.load()
		if err != nil {
			return err
		}
		base := s.Revision
		if expected != nil && *expected != base {
			return model.ErrorWithDetails(model.CodeRevisionConflict, "board revision changed", map[string]any{
				"expected": uint64(*expected),
				"actual":   uint64(base),
			})
		}
		if base == ^model.Revision(0) {
			return model.NewError(model.CodeStorageError, "revision exhausted")
		}
		stager := &stagedBlobs{}
		if err := fn(&s, stager); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		s.Revision = base + 1
		if err := model.ValidateBoardStateStructure(&s); err != nil {
			return err
		}

		// Step 1: Serialize and bound manifest strictly BEFORE any blob publication.
		manifestBytes, err := json.Marshal(&s)
		if err != nil {
			return model.WrapError(model.CodeStorageError, "marshal board.json", err)
		}
		manifestBytes = append(manifestBytes, '\n')
		if err := b.emit("manifest_bound_check"); err != nil {
			return model.WrapError(model.CodeStorageError, "manifest bound check", err)
		}
		if len(manifestBytes) > model.MaxJSONBytes {
			return model.NewError(model.CodePayloadTooLarge, "serialized board.json exceeds size limit")
		}

		// Step 2: Publish & verify staged blobs + mandatory blobs/ dir sync.
		refs, err := collectReferencedDigests(&s)
		if err != nil {
			return err
		}
		if err := b.publishBlobs(ctx, refs, stager.blobs); err != nil {
			return err
		}

		// Step 3: Commit manifest atomically + root dir sync.
		if err := b.writeManifestFile(ctx, manifestBytes); err != nil {
			return err
		}
		if err := b.emit("root_dir_sync"); err != nil {
			return model.ErrorWithDetails(model.CodeStorageError, "manifest rename succeeded but root directory sync failed", map[string]any{
				"commit_uncertain": true,
				"revision":         uint64(s.Revision),
			})
		}
		if err := b.syncDir("commit_root", b.root); err != nil {
			return model.ErrorWithDetails(model.CodeStorageError, "manifest rename succeeded but root directory sync failed", map[string]any{
				"commit_uncertain": true,
				"revision":         uint64(s.Revision),
			})
		}

		// Step 4: Fail-closed full-digest & structural completeness gate before GC.
		// Use background context so post-publication outcome semantics are never
		// disrupted by caller cancellation after manifest rename succeeded.
		verifiedRefs, blobEntries, err := b.verifyCompleteness(context.Background(), &s)
		if err != nil {
			return model.ErrorWithDetails(model.CodeStorageError, "post-commit sibling verification failed", map[string]any{
				"committed":           true,
				"revision":            uint64(s.Revision),
				"incomplete_siblings": true,
			})
		}

		// Step 5: Post-durability retirement. Commit at s.Revision is durable even
		// if non-critical orphan removal fails (deferred to next sweep).
		_ = b.retireOrphans(context.Background(), verifiedRefs, blobEntries)
		committedRev = s.Revision
		return nil
	})
	if err != nil {
		return 0, err
	}
	return committedRev, nil
}
