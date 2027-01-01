package userfile

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestEndpointProtectedOnCreation(t *testing.T) {
	f, err := CreateEndpointTemp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sd, err := windows.GetNamedSecurityInfo(f.Name(), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	acl := sd.String()
	if !strings.Contains(acl, "D:P") || strings.Contains(acl, ";;;WD)") || strings.Contains(acl, ";;;BU)") || strings.Count(acl, "(A;") != 3 {
		t.Fatal("unexpected endpoint access list")
	}
}

func TestInvalidExplicitWindowsSID(t *testing.T) {
	for _, sid := range []string{"S-1-1-0", "S-1-5-32-545", "S-1-5-11", "S-1-5-4", "S-1---", "S-1-5-", "S-1-5-21--1", "S-1-5-99999999999999999999", "S-1-5-21-01"} {
		if isSafeWindowsSID(sid) {
			t.Fatal("accepted unsafe SID", sid)
		}
	}
	if !isSafeWindowsSID("S-1-5-21-1-2-3-1001") {
		t.Fatal("valid SID")
	}
}

func TestLegacyEndpointResolvesDesktopProfile(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid := user.User.Sid.String()
	home := profileHome(sid)
	if home == "" {
		t.Fatal("no interactive profile")
	}
	got, err := legacyEndpointSID(home + `\AppData\Roaming\HacBox`)
	if err != nil || got != sid {
		t.Fatal("wrong legacy user", err)
	}
}

func TestLegacyAdministratorDirectoryDoesNotGrantUsers(t *testing.T) {
	owner, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := legacyOwnerSID(owner)
	if err != nil || endpointACL(sid) != "D:P(A;;FA;;;SY)(A;;FA;;;BA)" {
		t.Fatal("unexpected legacy ACL", err)
	}
	owner, err = windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacyOwnerSID(owner); err == nil {
		t.Fatal("generic users group accepted")
	}
}
