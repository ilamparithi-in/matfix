//go:build !windows

package admin

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
)

func listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return nil, fmt.Errorf("admin: create socket directory: %w", err)
	}

	// Remove a stale socket from a previous run so net.Listen does not fail.
	_ = os.Remove(path)

	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("admin: listen on %s: %w", path, err)
	}
	if err := os.Chmod(path, 0660); err != nil {
		_ = l.Close()
		return nil, fmt.Errorf("admin: set socket permissions on %s: %w", path, err)
	}
	return l, nil
}
