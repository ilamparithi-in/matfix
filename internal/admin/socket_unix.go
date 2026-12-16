//go:build !windows

package admin

import "os"

func restrictSocketPermissions(path string) error {
	return os.Chmod(path, 0660)
}
