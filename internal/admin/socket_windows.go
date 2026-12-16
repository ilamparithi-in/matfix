//go:build windows

package admin

// TODO(windows): enforce NTFS ACLs on the socket/pipe when Windows support is implemented.
func restrictSocketPermissions(string) error {
	return nil
}
