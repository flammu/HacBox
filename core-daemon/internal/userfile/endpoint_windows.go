package userfile

import (
	"crypto/rand"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"unsafe"
)

// Set the descriptor at creation. Tightening it after writing leaves an
// inherited read handle usable for the lifetime of the published token.
func CreateEndpointTemp(dir string) (*os.File, error) {
	targetSIDMu.RLock()
	sid := targetSID
	targetSIDMu.RUnlock()
	if sid == "" {
		user, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			return nil, err
		}
		sid = user.User.Sid.String()
		if user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
			sid, err = legacyEndpointSID(dir)
			if err != nil {
				return nil, err
			}
		}
	}
	sd, err := windows.SecurityDescriptorFromString(endpointACL(sid))
	if err != nil {
		return nil, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	path := filepath.Join(dir, ".endpoint-"+rand.Text())
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func endpointACL(sid string) string {
	acl := "D:P(A;;FA;;;SY)(A;;FA;;;BA)"
	if sid != "" {
		acl += "(A;;FA;;;" + sid + ")"
	}
	return acl
}
