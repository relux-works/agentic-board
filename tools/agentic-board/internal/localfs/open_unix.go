//go:build unix

package localfs

import (
	"errors"
	"os"
	"syscall"
)

const openNoFollowFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

func isIgnorableDirSyncErr(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EROFS)
}

func openParentDirForSync(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
