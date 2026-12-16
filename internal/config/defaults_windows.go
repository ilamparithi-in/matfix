//go:build windows

package config

import (
	"os"
	"path/filepath"
)

// DefaultSocketPath returns the platform-default admin socket path on Windows.
// TODO(windows): revisit when adding Windows named pipe / ACL support.
func DefaultSocketPath() string {
	return filepath.Join(os.TempDir(), "matfix", "admin.sock")
}
