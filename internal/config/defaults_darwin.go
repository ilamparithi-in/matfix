//go:build darwin

package config

// DefaultSocketPath returns the platform-default admin socket path on macOS.
func DefaultSocketPath() string {
	return "/tmp/matfix/admin.sock"
}
