//go:build !linux

package cubemodel

import (
	"fmt"
	"os"
)

const readOpenFlags = os.O_RDONLY

// Fail closed rather than approximate no-replace publication with os.Rename,
// which can overwrite an empty existing directory on some platforms.
func renameNoReplace(_ *os.Root, _, _ string) error {
	return fmt.Errorf("atomic no-replace artifact publication requires Linux")
}
