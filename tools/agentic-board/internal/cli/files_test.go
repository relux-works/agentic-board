package cli

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/relux-works/agentic-board/internal/model"
)

type fakeParentDir struct {
	syncErr  error
	closeErr error
}

func (f fakeParentDir) Sync() error  { return f.syncErr }
func (f fakeParentDir) Close() error { return f.closeErr }

func TestWriteFilePropagatesPostRenameParentDirErrors(t *testing.T) {
	orig := openParentDir
	defer func() { openParentDir = orig }()

	cases := []struct {
		name string
		open func(string) (parentDirHandle, error)
		want bool
	}{
		{"open-fail", func(string) (parentDirHandle, error) { return nil, errors.New("open boom") }, true},
		{"sync-fail", func(string) (parentDirHandle, error) { return fakeParentDir{syncErr: syscall.EIO}, nil }, true},
		{"close-fail", func(string) (parentDirHandle, error) { return fakeParentDir{closeErr: syscall.EIO}, nil }, true},
		{"einval-ignored", func(string) (parentDirHandle, error) { return fakeParentDir{syncErr: syscall.EINVAL}, nil }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			openParentDir = tc.open
			dst := filepath.Join(t.TempDir(), "out.json")
			err := writeFile(dst, func(f *os.File) error {
				_, werr := f.WriteString(`{"ok":true}`)
				return werr
			})
			if !tc.want {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			me, ok := model.AsError(err)
			if !ok || me.Code != model.CodeStorageError || me.Details["published"] != true {
				t.Fatalf("expected published storage_error, got %v", err)
			}
			raw, rerr := os.ReadFile(dst)
			if rerr != nil || string(raw) != `{"ok":true}` {
				t.Fatalf("published destination unreadable: %q %v", raw, rerr)
			}
		})
	}
}
