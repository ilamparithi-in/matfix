//go:build windows

package admin

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const (
	localSystemSID    = "S-1-5-18"
	administratorsSID = "S-1-5-32-544"
)

func isNamedPipePath(path string) bool {
	return strings.HasPrefix(strings.ToLower(path), `\\.\pipe\`)
}

// buildAdminSDDL constructs a protected DACL granting GENERIC_ALL to
// NT AUTHORITY\SYSTEM (SY), BUILTIN\Administrators (BA), and userSID.
// When inheritable is true, OICI flags are added for directory objects.
func buildAdminSDDL(userSID string, inheritable bool) string {
	flags := ""
	if inheritable {
		flags = "OICI"
	}
	var b strings.Builder
	b.WriteString("D:P")
	b.WriteString("(A;" + flags + ";GA;;;SY)")
	b.WriteString("(A;" + flags + ";GA;;;BA)")
	if userSID != "" && userSID != localSystemSID && userSID != administratorsSID {
		b.WriteString("(A;" + flags + ";GA;;;" + userSID + ")")
	}
	return b.String()
}

func currentProcessUserSID() (string, error) {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("get process token user: %w", err)
	}
	return tu.User.Sid.String(), nil
}

func applySDDL(path, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("parse security descriptor: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("extract DACL: %w", err)
	}
	err = windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		dacl,
		nil,
	)
	if err != nil {
		return fmt.Errorf("set named security info: %w", err)
	}
	return nil
}

func listen(path string) (net.Listener, error) {
	userSID, err := currentProcessUserSID()
	if err != nil {
		return nil, fmt.Errorf("admin: determine current user SID: %w", err)
	}

	if isNamedPipePath(path) {
		sddl := buildAdminSDDL(userSID, false)
		l, err := winio.ListenPipe(path, &winio.PipeConfig{
			SecurityDescriptor: sddl,
			MessageMode:        false,
			InputBufferSize:    65536,
			OutputBufferSize:   65536,
		})
		if err != nil {
			return nil, fmt.Errorf("admin: listen on pipe %s: %w", path, err)
		}
		return l, nil
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return nil, fmt.Errorf("admin: create socket directory: %w", err)
	}
	if err := applySDDL(dir, buildAdminSDDL(userSID, true)); err != nil {
		return nil, fmt.Errorf("admin: set socket directory ACL on %s: %w", dir, err)
	}

	// Remove a stale socket from a previous run so net.Listen does not fail.
	_ = os.Remove(path)

	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("admin: listen on %s: %w", path, err)
	}
	if err := applySDDL(path, buildAdminSDDL(userSID, false)); err != nil {
		_ = l.Close()
		return nil, fmt.Errorf("admin: set socket ACL on %s: %w", path, err)
	}
	return l, nil
}
