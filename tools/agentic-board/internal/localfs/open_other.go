//go:build !unix

package localfs

import "os"

const openNoFollowFlags = 0

func isIgnorableDirSyncErr(err error) bool {
	return err != nil
}

func openParentDirForSync(path string) (*os.File, error) {
	return os.Open(path)
}
