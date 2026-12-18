//go:build !windows

package admin

import (
	"context"
	"net"
)

// DialContext connects to the admin server over a UNIX domain socket.
func DialContext(ctx context.Context, addr string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", addr)
}
