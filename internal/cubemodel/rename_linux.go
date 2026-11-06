//go:build linux

package cubemodel

import (
	"os"

	"golang.org/x/sys/unix"
)

// O_NONBLOCK avoids hanging if a concurrent substitution introduces a FIFO;
// O_NOFOLLOW rejects a last-component symlink rather than following it.
const readOpenFlags = os.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK

func renameNoReplace(root *os.Root, from, to string) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	// Unlike os.Rename, this cannot replace even an empty existing directory.
	return unix.Renameat2(int(dir.Fd()), from, int(dir.Fd()), to, unix.RENAME_NOREPLACE)
}
