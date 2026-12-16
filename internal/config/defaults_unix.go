//go:build !darwin && !windows

package config

// DefaultSocketPath returns the platform-default admin socket path on Linux and other Unix systems.
func DefaultSocketPath() string {
	return "/run/matfix/admin.sock"
}
