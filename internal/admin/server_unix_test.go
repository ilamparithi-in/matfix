//go:build !windows

package admin

import (
	"path/filepath"
	"testing"
)

func testAdminAddr(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "admin.sock")
}
