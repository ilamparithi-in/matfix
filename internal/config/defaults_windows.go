//go:build windows

package config

// DefaultSocketPath returns the platform-default admin named pipe path on Windows.
func DefaultSocketPath() string {
	return `\\.\pipe\matfix-admin`
}
