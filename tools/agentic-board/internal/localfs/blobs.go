package localfs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/relux-works/agentic-board/internal/model"
)

const blobsDirName = "blobs"

type diskBlobs struct {
	root            *os.Root
	hook            fsHook
	dirSync         func(name string, dir *os.Root) error
	readBlobEntries func(blobs *os.Root) ([]string, error)
}

func (d diskBlobs) syncDir(name string, dir *os.Root) error {
	if d.dirSync != nil {
		return d.dirSync(name, dir)
	}
	return syncRootDir(dir)
}

func (d diskBlobs) emit(event string) error {
	if d.hook != nil {
		return d.hook(event)
	}
	return nil
}

func openExistingRegular(root *os.Root, name string, flags int, errCode string) (*os.File, fs.FileInfo, error) {
	linfo, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !linfo.Mode().IsRegular() {
		return nil, nil, model.NewError(errCode, "unsafe non-regular path: "+name)
	}
	f, err := root.OpenFile(name, flags|openNoFollowFlags, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, err
		}
		return nil, nil, model.WrapError(errCode, "cannot safely open "+name, err)
	}
	finfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, model.WrapError(errCode, "cannot stat opened "+name, err)
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		_ = f.Close()
		return nil, nil, model.NewError(errCode, "path identity changed or is non-regular: "+name)
	}
	return f, finfo, nil
}

func createExclusiveRegular(root *os.Root, name string, flags int, mode os.FileMode, errCode string) (*os.File, error) {
	f, err := root.OpenFile(name, flags|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return nil, err
	}
	finfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		_ = root.Remove(name)
		return nil, model.WrapError(errCode, "cannot stat created "+name, err)
	}
	if !finfo.Mode().IsRegular() {
		_ = f.Close()
		_ = root.Remove(name)
		return nil, model.NewError(errCode, "created path is not a regular file: "+name)
	}
	return f, nil
}

func openSubdirSafe(root *os.Root, name string, create bool, errCode string) (*os.Root, error) {
	linfo, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) && create {
		if mkErr := root.Mkdir(name, 0700); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
			return nil, model.WrapError(errCode, "create directory "+name, mkErr)
		}
		linfo, err = root.Lstat(name)
	}
	if err != nil {
		return nil, err
	}
	if !linfo.IsDir() {
		return nil, model.NewError(errCode, "unsafe non-directory path: "+name)
	}
	sub, err := root.OpenRoot(name)
	if err != nil {
		return nil, model.WrapError(errCode, "open directory "+name, err)
	}
	sinfo, err := sub.Stat(".")
	if err != nil || !os.SameFile(linfo, sinfo) {
		_ = sub.Close()
		return nil, model.NewError(errCode, "directory identity changed: "+name)
	}
	return sub, nil
}

func syncRootDir(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil && !isIgnorableDirSyncErr(syncErr) {
		return syncErr
	}
	return closeErr
}

func syncDirPath(path string) error {
	f, err := openParentDirForSync(path)
	if err != nil {
		if isIgnorableDirSyncErr(err) {
			return nil
		}
		return err
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil && !isIgnorableDirSyncErr(syncErr) {
		return syncErr
	}
	return closeErr
}

func readBoundedRegular(root *os.Root, name string, limit int64, errCode string) ([]byte, error) {
	f, _, err := openExistingRegular(root, name, os.O_RDONLY, errCode)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	closeErr := f.Close()
	if readErr != nil {
		return nil, model.WrapError(errCode, "read "+name, readErr)
	}
	if closeErr != nil {
		return nil, model.WrapError(errCode, "close "+name, closeErr)
	}
	if int64(len(data)) > limit {
		return nil, model.NewError(errCode, name+" exceeds maximum size")
	}
	return data, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (d diskBlobs) ReadBlob(ctx context.Context, sha string, expectedSize int64) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !model.ValidSHA256(sha) {
		return nil, model.NewError(model.CodeInvalidResource, "invalid blob digest key")
	}
	blobs, err := openSubdirSafe(d.root, blobsDirName, false, model.CodeInvalidResource)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, model.NewError(model.CodeNotFound, "blob missing: "+sha)
	}
	if err != nil {
		return nil, err
	}
	defer blobs.Close()
	f, _, err := openExistingRegular(blobs, sha, os.O_RDONLY, model.CodeInvalidResource)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, model.NewError(model.CodeNotFound, "blob missing: "+sha)
	}
	if err != nil {
		return nil, err
	}
	// Verify bounded size, expected metadata size, and SHA-256 on the opened
	// descriptor, then rewind so callers receive verified bytes with full FD
	// isolation across concurrent GC.
	h := sha256.New()
	n, copyErr := io.Copy(h, io.LimitReader(f, model.MaxResourceBytes+1))
	if copyErr != nil {
		_ = f.Close()
		return nil, model.WrapError(model.CodeStorageError, "verify blob content", copyErr)
	}
	if n > model.MaxResourceBytes {
		_ = f.Close()
		return nil, model.NewError(model.CodeStorageError, "stored blob exceeds size limit: "+sha)
	}
	if expectedSize >= 0 && n != expectedSize {
		_ = f.Close()
		return nil, model.NewError(model.CodeStorageError, "blob size mismatch: "+sha)
	}
	if hex.EncodeToString(h.Sum(nil)) != sha {
		_ = f.Close()
		return nil, model.NewError(model.CodeStorageError, "blob digest mismatch: "+sha)
	}
	if _, seekErr := f.Seek(0, io.SeekStart); seekErr != nil {
		_ = f.Close()
		return nil, model.WrapError(model.CodeStorageError, "rewind verified blob", seekErr)
	}
	return f, nil
}

type stagedBlobs struct {
	blobs map[string][]byte
}

func (s *stagedBlobs) StageBlob(sha string, data []byte) error {
	if !model.ValidSHA256(sha) {
		return model.NewError(model.CodeInvalidResource, "invalid staged blob digest")
	}
	if int64(len(data)) > model.MaxResourceBytes {
		return model.NewError(model.CodePayloadTooLarge, "blob exceeds size limit")
	}
	if sha256Hex(data) != sha {
		return model.NewError(model.CodeInvalidResource, "staged blob digest mismatch")
	}
	if s.blobs == nil {
		s.blobs = make(map[string][]byte)
	}
	s.blobs[sha] = data
	return nil
}

// collectReferencedDigests extracts the set of SHA-256 digests referenced by
// all file resources in state, rejecting malformed digests or conflicting sizes.
func collectReferencedDigests(s *model.BoardState) (map[string]int64, error) {
	refs := make(map[string]int64)
	for _, el := range s.Elements {
		for _, r := range el.Resources {
			if r.Kind != model.ResourceKindFile {
				continue
			}
			if !model.ValidSHA256(r.SHA256) || r.Size < 0 || r.Size > model.MaxResourceBytes {
				return nil, model.NewError(model.CodeStorageError, "invalid file resource metadata for digest "+r.SHA256)
			}
			if prev, exists := refs[r.SHA256]; exists && prev != r.Size {
				return nil, model.NewError(model.CodeStorageError, "conflicting sizes for blob digest "+r.SHA256)
			}
			refs[r.SHA256] = r.Size
		}
	}
	return refs, nil
}

// publishBlobs ensures every staged digest referenced by nextState exists
// durably in blobs/<sha256> and executes a mandatory blobs/ directory sync
// whenever any blob is published or reused. Unstaged missing blobs from an
// already-degraded board are NOT rejected here so degraded-state repair
// (removing/restoring resources one at a time) can proceed to Step 4's
// completeness gate without deadlocking.
func (d diskBlobs) publishBlobs(ctx context.Context, refs map[string]int64, staged map[string][]byte) error {
	if len(refs) == 0 && len(staged) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	blobs, err := openSubdirSafe(d.root, blobsDirName, true, model.CodeInvalidResource)
	if err != nil {
		return err
	}
	defer blobs.Close()

	digests := make([]string, 0, len(refs))
	for sha := range refs {
		digests = append(digests, sha)
	}
	slices.Sort(digests)

	for _, sha := range digests {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !model.ValidSHA256(sha) {
			return model.NewError(model.CodeInvalidResource, "invalid blob digest: "+sha)
		}
		// Restrict Step-2 publication validation strictly to referenced staged
		// payloads: refuse corrupt reuse of an existing digest, and defer
		// unstaged missing/corrupt sibling checks to Step 4 so degraded-state
		// repair (removing broken resources one at a time) never deadlocks.
		data, hasStaged := staged[sha]
		if !hasStaged {
			continue
		}
		wantSize := refs[sha]
		if int64(len(data)) != wantSize || sha256Hex(data) != sha {
			return model.NewError(model.CodeStorageError, "staged blob mismatch: "+sha)
		}
		existing, err := readBoundedRegular(blobs, sha, model.MaxResourceBytes, model.CodeInvalidResource)
		if err == nil {
			if int64(len(existing)) != wantSize || sha256Hex(existing) != sha {
				return model.NewError(model.CodeStorageError, "existing blob corrupt: "+sha)
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := d.writeBlobFile(blobs, sha, data); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.emit("blobs_dir_sync"); err != nil {
		return model.WrapError(model.CodeStorageError, "sync blobs directory", err)
	}
	if err := d.syncDir("blobs", blobs); err != nil {
		return model.WrapError(model.CodeStorageError, "sync blobs directory", err)
	}
	return nil
}

func (d diskBlobs) writeBlobFile(blobs *os.Root, sha string, data []byte) error {
	temp := ".tmp-" + rand.Text()
	f, err := createExclusiveRegular(blobs, temp, os.O_WRONLY, 0600, model.CodeStorageError)
	if err != nil {
		return model.WrapError(model.CodeStorageError, "create temp blob", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = blobs.Remove(temp)
		}
	}()
	if err := d.emit("blob_write"); err != nil {
		_ = f.Close()
		return model.WrapError(model.CodeStorageError, "write temp blob", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return model.WrapError(model.CodeStorageError, "write temp blob", err)
	}
	if err := d.emit("blob_sync"); err != nil {
		_ = f.Close()
		return model.WrapError(model.CodeStorageError, "sync temp blob", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return model.WrapError(model.CodeStorageError, "sync temp blob", err)
	}
	if err := d.emit("blob_close"); err != nil {
		_ = f.Close()
		return model.WrapError(model.CodeStorageError, "close temp blob", err)
	}
	if err := f.Close(); err != nil {
		return model.WrapError(model.CodeStorageError, "close temp blob", err)
	}
	if err := d.emit("blob_rename"); err != nil {
		return model.WrapError(model.CodeStorageError, "rename temp blob", err)
	}
	if err := blobs.Rename(temp, sha); err != nil {
		return model.WrapError(model.CodeStorageError, "rename temp blob", err)
	}
	cleanup = false
	return nil
}

func readDirNamesCtx(ctx context.Context, dir *os.File) ([]string, error) {
	const batchSize = 128
	var out []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		chunk, err := dir.Readdirnames(batchSize)
		out = append(out, chunk...)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// verifyCompleteness validates the full committed BoardState structure,
// verifies every referenced file blob on disk (no-symlink regular file, exact
// size, exact SHA-256), and enumerates blobs/ cleanly before any GC retirement.
func (d diskBlobs) verifyCompleteness(ctx context.Context, s *model.BoardState) (refs map[string]int64, blobEntries []string, err error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := model.ValidateBoardStateStructure(s); err != nil {
		return nil, nil, err
	}
	if err := d.emit("completeness_verify"); err != nil {
		return nil, nil, model.WrapError(model.CodeStorageError, "completeness verification failed", err)
	}
	refs, err = collectReferencedDigests(s)
	if err != nil {
		return nil, nil, err
	}
	blobs, err := openSubdirSafe(d.root, blobsDirName, false, model.CodeStorageError)
	if errors.Is(err, fs.ErrNotExist) {
		if len(refs) > 0 {
			return nil, nil, model.NewError(model.CodeStorageError, "blobs directory missing for referenced resources")
		}
		return refs, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer blobs.Close()

	// Enumerate blobs/ FIRST and require exact canonical case-sensitive directory
	// entry names for every referenced digest so case-insensitive filesystems
	// (e.g. APFS) can NEVER pass verification on an uppercase entry and unlink it in GC.
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := d.emit("blobs_enumerate"); err != nil {
		return nil, nil, model.WrapError(model.CodeStorageError, "enumerate blobs directory", err)
	}
	if d.readBlobEntries != nil {
		blobEntries, err = d.readBlobEntries(blobs)
		if err != nil {
			return nil, nil, model.WrapError(model.CodeStorageError, "enumerate blobs directory", err)
		}
	} else {
		dir, err := blobs.Open(".")
		if err != nil {
			return nil, nil, model.WrapError(model.CodeStorageError, "open blobs directory for enumeration", err)
		}
		var readErr error
		blobEntries, readErr = readDirNamesCtx(ctx, dir)
		closeErr := dir.Close()
		if readErr != nil && (errors.Is(readErr, context.Canceled) || errors.Is(readErr, context.DeadlineExceeded)) {
			return nil, nil, readErr
		}
		if err := errors.Join(readErr, closeErr); err != nil {
			return nil, nil, model.WrapError(model.CodeStorageError, "enumerate blobs directory", err)
		}
	}
	slices.Sort(blobEntries)
	entrySet := make(map[string]bool, len(blobEntries))
	for _, entry := range blobEntries {
		entrySet[entry] = true
	}

	digests := make([]string, 0, len(refs))
	for sha := range refs {
		digests = append(digests, sha)
	}
	slices.Sort(digests)
	for _, sha := range digests {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if !entrySet[sha] {
			return nil, nil, model.NewError(model.CodeStorageError, "missing exact canonical blob entry: "+sha)
		}
		data, err := readBoundedRegular(blobs, sha, model.MaxResourceBytes, model.CodeStorageError)
		if err != nil {
			return nil, nil, model.WrapError(model.CodeStorageError, "missing or unreadable sibling blob: "+sha, err)
		}
		if int64(len(data)) != refs[sha] || sha256Hex(data) != sha {
			return nil, nil, model.NewError(model.CodeStorageError, "corrupt sibling blob: "+sha)
		}
	}
	return refs, blobEntries, nil
}

// retireOrphans removes unreferenced regular files in blobs/ and stray
// .board-* temp files in the store root strictly after durability and
// completeness verification succeeded.
func (d diskBlobs) retireOrphans(ctx context.Context, refs map[string]int64, blobEntries []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var firstErr error
	blobsRemoved := false
	if len(blobEntries) > 0 {
		blobs, err := openSubdirSafe(d.root, blobsDirName, false, model.CodeStorageError)
		if err != nil {
			return err
		}
		defer blobs.Close()
		for _, name := range blobEntries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, keep := refs[name]; keep {
				continue
			}
			linfo, err := blobs.Lstat(name)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if !linfo.Mode().IsRegular() {
				continue
			}
			if err := d.emit("gc_unlink"); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := blobs.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			blobsRemoved = true
		}
		if blobsRemoved {
			if err := d.emit("gc_dir_sync"); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else if err := d.syncDir("gc_blobs", blobs); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	rootDir, err := d.root.Open(".")
	if err != nil {
		if firstErr == nil {
			firstErr = err
		}
		return firstErr
	}
	rootEntries, readErr := readDirNamesCtx(ctx, rootDir)
	closeErr := rootDir.Close()
	if readErr != nil && (errors.Is(readErr, context.Canceled) || errors.Is(readErr, context.DeadlineExceeded)) {
		return readErr
	}
	if err := errors.Join(readErr, closeErr); err != nil {
		if firstErr == nil {
			firstErr = err
		}
		return firstErr
	}
	slices.Sort(rootEntries)
	rootRemoved := false
	for _, name := range rootEntries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !strings.HasPrefix(name, ".board-") {
			continue
		}
		linfo, err := d.root.Lstat(name)
		if err != nil || !linfo.Mode().IsRegular() {
			continue
		}
		if err := d.emit("gc_unlink"); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := d.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		rootRemoved = true
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if rootRemoved {
		if err := d.emit("gc_dir_sync"); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else if err := d.syncDir("gc_root", d.root); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// hasOrphanCandidates reports whether any stray .board-* temp file or any
// unreferenced blob entry exists in the store (independently of .tmp-* presence).
func (d diskBlobs) hasOrphanCandidates(ctx context.Context, s *model.BoardState) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	refs, err := collectReferencedDigests(s)
	if err != nil {
		return false, err
	}
	rootDir, err := d.root.Open(".")
	if err != nil {
		return false, err
	}
	rootEntries, rErr := readDirNamesCtx(ctx, rootDir)
	cErr := rootDir.Close()
	if rErr != nil && (errors.Is(rErr, context.Canceled) || errors.Is(rErr, context.DeadlineExceeded)) {
		return false, rErr
	}
	if err := errors.Join(rErr, cErr); err != nil {
		return false, err
	}
	for _, name := range rootEntries {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if strings.HasPrefix(name, ".board-") {
			return true, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	blobs, err := openSubdirSafe(d.root, blobsDirName, false, model.CodeStorageError)
	if errors.Is(err, fs.ErrNotExist) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer blobs.Close()
	bDir, err := blobs.Open(".")
	if err != nil {
		return false, err
	}
	bEntries, brErr := readDirNamesCtx(ctx, bDir)
	bcErr := bDir.Close()
	if brErr != nil && (errors.Is(brErr, context.Canceled) || errors.Is(brErr, context.DeadlineExceeded)) {
		return false, brErr
	}
	if err := errors.Join(brErr, bcErr); err != nil {
		return false, err
	}
	for _, name := range bEntries {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if _, keep := refs[name]; !keep {
			return true, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return false, nil
}
