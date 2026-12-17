//go:build windows

package rundir

import (
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

var (
	procGetSecurityDescriptorDacl = modadvapi32.NewProc("GetSecurityDescriptorDacl")
	procSetNamedSecurityInfoW     = modadvapi32.NewProc("SetNamedSecurityInfoW")
)

const protectedDaclSecurityInformation = 0x80000000

func setDirSDDL(t *testing.T, dir, sddl string) {
	t.Helper()
	sddlW, err := syscall.UTF16PtrFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	var sd uintptr
	if r, _, err := procConvertStringSecurityDescriptorToSecurityDescriptorW.Call(
		uintptr(unsafe.Pointer(sddlW)), sddlRevision1, uintptr(unsafe.Pointer(&sd)), 0); r == 0 {
		t.Fatalf("ConvertStringSecurityDescriptorToSecurityDescriptorW(%q): %v", sddl, err)
	}
	defer procLocalFree.Call(sd)
	var present, defaulted int32
	var dacl uintptr
	if r, _, err := procGetSecurityDescriptorDacl.Call(sd, uintptr(unsafe.Pointer(&present)),
		uintptr(unsafe.Pointer(&dacl)), uintptr(unsafe.Pointer(&defaulted))); r == 0 || present == 0 {
		t.Fatalf("GetSecurityDescriptorDacl: present=%d err=%v", present, err)
	}
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rc, _, _ := procSetNamedSecurityInfoW.Call(uintptr(unsafe.Pointer(p)), seFileObject,
		daclSecurityInformation|protectedDaclSecurityInformation, 0, 0, dacl, 0); rc != 0 {
		t.Fatalf("SetNamedSecurityInfoW: %v", syscall.Errno(rc))
	}
}

func TestRefusesExistingDirWithUnsafeDACL(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PAIRMUX_TMPDIR", root)
	d, err := Ensure()
	if err != nil {
		t.Fatalf("Ensure fresh dir: %v", err)
	}
	if _, err := Verify(); err != nil {
		t.Fatalf("Verify fresh dir: %v", err)
	}
	user, err := userSID()
	if err != nil {
		t.Fatal(err)
	}
	// Granting Everyone (WD) access must be refused by both Verify and Ensure.
	setDirSDDL(t, d, "D:P(A;OICI;FA;;;"+user+")(A;OICI;FA;;;SY)(A;OICI;FA;;;WD)")
	if _, err := Verify(); err == nil || !strings.Contains(err.Error(), "unsafe DACL") {
		t.Fatalf("Verify accepted dir granting Everyone: %v", err)
	}
	if _, err := Ensure(); err == nil || !strings.Contains(err.Error(), "unsafe DACL") {
		t.Fatalf("Ensure accepted dir granting Everyone: %v", err)
	}
	// Restricting back to user + SYSTEM + Administrators is accepted.
	setDirSDDL(t, d, "D:P(A;OICI;FA;;;"+user+")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if _, err := Verify(); err != nil {
		t.Fatalf("Verify rejected private dir with Administrators: %v", err)
	}
}
