package native

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"os/exec"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var createRestrictedToken = windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken")

// With WRITE_RESTRICTED Windows checks writes against both the user's normal
// DACL permissions and the token's restricting SIDs. Only this action's
// output directory grants access to the fresh restricting SID.
func runCompiler(ctx context.Context, cmd *exec.Cmd, out string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var id [16]byte
	rand.Read(id[:])
	sid, err := windows.StringToSid(fmt.Sprintf("S-1-5-21-%d-%d-%d-%d",
		binary.LittleEndian.Uint32(id[:4]), binary.LittleEndian.Uint32(id[4:8]),
		binary.LittleEndian.Uint32(id[8:12]), binary.LittleEndian.Uint32(id[12:])))
	if err != nil {
		return err
	}
	if err := grantOutputAccess(out, sid); err != nil {
		return fmt.Errorf("grant compiler output access: %w", err)
	}
	var source windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY, &source); err != nil {
		return fmt.Errorf("open server token: %w", err)
	}
	defer source.Close()
	const disableMaxPrivilege = 0x1
	const writeRestricted = 0x8
	var token windows.Token
	restrict := windows.SIDAndAttributes{Sid: sid}
	ok, _, callErr := createRestrictedToken.Call(uintptr(source), disableMaxPrivilege|writeRestricted,
		0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&restrict)), uintptr(unsafe.Pointer(&token)))
	runtime.KeepAlive(sid)
	if ok == 0 {
		return fmt.Errorf("restrict compiler token: %w", callErr)
	}
	defer token.Close()
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(token)}
	return cmd.Run()
}

func grantOutputAccess(dir string, sid *windows.SID) error {
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	old, _, err := sd.DACL()
	if err != nil {
		return err
	}
	grant := windows.EXPLICIT_ACCESS{
		AccessPermissions: windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE | windows.FILE_GENERIC_EXECUTE | windows.DELETE,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
		Trustee:           windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeValue: windows.TrusteeValueFromSID(sid)},
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{grant}, old)
	runtime.KeepAlive(sid)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}
