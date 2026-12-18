//go:build windows

package admin

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func testAdminAddr(t *testing.T) string {
	t.Helper()
	return `\\.\pipe\matfix-test-` + uuid.New().String()
}

func TestIsNamedPipePath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{`\\.\pipe\matfix-admin`, true},
		{`\\.\PIPE\matfix-admin`, true},
		{`C:\ProgramData\matfix\admin.sock`, false},
		{`/run/matfix/admin.sock`, false},
	}
	for _, tc := range tests {
		if got := isNamedPipePath(tc.path); got != tc.want {
			t.Errorf("isNamedPipePath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestBuildAdminSDDL(t *testing.T) {
	userSID := "S-1-5-21-1000-2000-3000-1001"
	sddl := buildAdminSDDL(userSID, false)
	for _, want := range []string{"D:P", "(A;;GA;;;SY)", "(A;;GA;;;BA)", "(A;;GA;;;" + userSID + ")"} {
		if !strings.Contains(sddl, want) {
			t.Errorf("buildAdminSDDL(%q, false) = %q, missing %q", userSID, sddl, want)
		}
	}

	dirSDDL := buildAdminSDDL(localSystemSID, true)
	if !strings.Contains(dirSDDL, "(A;OICI;GA;;;SY)") || !strings.Contains(dirSDDL, "(A;OICI;GA;;;BA)") {
		t.Errorf("unexpected dir SDDL: %q", dirSDDL)
	}
	if strings.Count(dirSDDL, ";;;SY)") != 1 {
		t.Errorf("expected SYSTEM SID to appear once, got %q", dirSDDL)
	}
}
