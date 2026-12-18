//go:build windows

package admin

import (
	"context"
	"net"

	"github.com/Microsoft/go-winio"
)

// DialContext connects to the admin server over a Windows named pipe
// (\\.\pipe\...) or an explicit AF_UNIX socket path.
func DialContext(ctx context.Context, addr string) (net.Conn, error) {
	if isNamedPipePath(addr) {
		return winio.DialPipeContext(ctx, addr)
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", addr)
}
