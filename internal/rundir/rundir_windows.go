//go:build windows

package rundir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	modadvapi32 = syscall.NewLazyDLL("advapi32.dll")
	modkernel32 = syscall.NewLazyDLL("kernel32.dll")

	procConvertStringSecurityDescriptorToSecurityDescriptorW = modadvapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procGetNamedSecurityInfoW                                = modadvapi32.NewProc("GetNamedSecurityInfoW")
	procGetAclInformation                                    = modadvapi32.NewProc("GetAclInformation")
	procGetAce                                               = modadvapi32.NewProc("GetAce")
	procLocalFree                                            = modkernel32.NewProc("LocalFree")
)

const (
	sddlRevision1              = 1
	seFileObject               = 1
	ownerSecurityInformation   = 0x00000001
	daclSecurityInformation    = 0x00000004
	tokenOwnerInformationClass = 4 // TokenOwner

	aclSizeInformationClass = 2 // AclSizeInformation
	accessAllowedAceType    = 0 // ACCESS_ALLOWED_ACE_TYPE
	accessDeniedAceType     = 1 // ACCESS_DENIED_ACE_TYPE

	sidSystem         = "S-1-5-18"     // NT AUTHORITY\SYSTEM
	sidAdministrators = "S-1-5-32-544" // BUILTIN\Administrators
)

type aclSizeInformation struct {
	AceCount      uint32
	AclBytesInUse uint32
	AclBytesFree  uint32
}

type aceHeader struct {
	AceType  byte
	AceFlags byte
	AceSize  uint16
}

type accessAllowedAce struct {
	Header   aceHeader
	Mask     uint32
	SidStart uint32
}

func envRoot() string { return os.Getenv("PAIRMUX_TMPDIR") }

// dirUnder is under the per-user local application data folder by default.
func dirUnder(root string) (string, error) {
	if root == "" {
		cache, err := os.UserCacheDir() // %LocalAppData%
		if err != nil {
			return "", fmt.Errorf("locate %%LocalAppData%%: %w (set PAIRMUX_TMPDIR)", err)
		}
		root = filepath.Join(cache, "pairmux")
	}
	return filepath.Join(canonical(root), "run"), nil
}

// Ensure creates the runtime directory if needed and refuses one another user
// owns or can access. It is created with a protected DACL admitting only the
// current user and SYSTEM, so a PAIRMUX_TMPDIR on a shared drive (whose
// inherited ACL may admit every local user) still yields a private socket:
// anyone who can connect to it can type into every terminal.
func Ensure() (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(d), 0o700); err != nil {
		return "", fmt.Errorf("create runtime directory %s: %w (set PAIRMUX_TMPDIR to a writable directory)", d, err)
	}
	if err := createPrivateDir(d); err != nil && !errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("create runtime directory %s: %w (set PAIRMUX_TMPDIR to a writable directory)", d, err)
	}
	return d, check(d)
}

// Verify returns the runtime directory without creating it, after the same
// checks Ensure makes; a missing directory yields an error wrapping
// os.ErrNotExist. Clients call it before every connection.
func Verify() (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	return d, check(d)
}

func check(d string) error {
	fi, err := os.Lstat(d)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("runtime directory %s: %w", d, os.ErrNotExist)
		}
		return fmt.Errorf("runtime directory %s: %w", d, err)
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("runtime directory %s is not a plain directory", d)
	}
	owner, dacl, sd, err := ownerAndDACL(d)
	if err != nil {
		return fmt.Errorf("runtime directory %s: read security info: %w", d, err)
	}
	defer procLocalFree.Call(sd)
	mine, err := currentOwnerSIDs()
	if err != nil {
		return fmt.Errorf("runtime directory %s: identify current user: %w", d, err)
	}
	owned := false
	allowed := map[string]bool{sidSystem: true, sidAdministrators: true}
	for _, sid := range mine {
		allowed[sid] = true
		if sid == owner {
			owned = true
		}
	}
	if !owned {
		return fmt.Errorf("runtime directory %s is owned by %s, not the current user", d, owner)
	}
	return checkDACL(d, dacl, allowed)
}

func createPrivateDir(d string) error {
	user, err := userSID()
	if err != nil {
		return err
	}
	sddl, err := syscall.UTF16PtrFromString("D:P(A;OICI;FA;;;" + user + ")(A;OICI;FA;;;SY)")
	if err != nil {
		return err
	}
	var sd uintptr
	if r, _, err := procConvertStringSecurityDescriptorToSecurityDescriptorW.Call(
		uintptr(unsafe.Pointer(sddl)), sddlRevision1, uintptr(unsafe.Pointer(&sd)), 0); r == 0 {
		return fmt.Errorf("build security descriptor: %w", err)
	}
	defer procLocalFree.Call(sd)
	path, err := syscall.UTF16PtrFromString(d)
	if err != nil {
		return err
	}
	sa := syscall.SecurityAttributes{Length: uint32(unsafe.Sizeof(syscall.SecurityAttributes{})), SecurityDescriptor: sd}
	if err := syscall.CreateDirectory(path, &sa); err != nil {
		if errors.Is(err, syscall.ERROR_ALREADY_EXISTS) {
			return os.ErrExist
		}
		return err
	}
	return nil
}

func ownerAndDACL(path string) (owner string, dacl uintptr, sd uintptr, err error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", 0, 0, err
	}
	var ownerPtr *syscall.SID
	if rc, _, _ := procGetNamedSecurityInfoW.Call(uintptr(unsafe.Pointer(p)), seFileObject,
		ownerSecurityInformation|daclSecurityInformation,
		uintptr(unsafe.Pointer(&ownerPtr)), 0, uintptr(unsafe.Pointer(&dacl)), 0, uintptr(unsafe.Pointer(&sd))); rc != 0 {
		return "", 0, 0, syscall.Errno(rc)
	}
	owner, err = ownerPtr.String()
	if err != nil {
		procLocalFree.Call(sd)
		return "", 0, 0, err
	}
	return owner, dacl, sd, nil
}

// checkDACL refuses a directory whose DACL grants access to any principal
// outside allowed (the current user, the token's default owner, SYSTEM, and
// BUILTIN\Administrators), matching the Unix path's refusal of unsafe modes.
func checkDACL(d string, dacl uintptr, allowed map[string]bool) error {
	if dacl == 0 {
		return fmt.Errorf("runtime directory %s has a null DACL (grants access to everyone)", d)
	}
	var info aclSizeInformation
	if r, _, err := procGetAclInformation.Call(dacl, uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info), aclSizeInformationClass); r == 0 {
		return fmt.Errorf("runtime directory %s: read DACL size: %w", d, err)
	}
	for i := uint32(0); i < info.AceCount; i++ {
		var hdr *aceHeader
		if r, _, err := procGetAce.Call(dacl, uintptr(i), uintptr(unsafe.Pointer(&hdr))); r == 0 {
			return fmt.Errorf("runtime directory %s: read ACE %d: %w", d, i, err)
		}
		switch hdr.AceType {
		case accessAllowedAceType:
			if hdr.AceSize < uint16(unsafe.Sizeof(accessAllowedAce{})) {
				return fmt.Errorf("runtime directory %s: malformed ACE %d in DACL", d, i)
			}
			ace := (*accessAllowedAce)(unsafe.Pointer(hdr))
			sid, err := (*syscall.SID)(unsafe.Pointer(&ace.SidStart)).String()
			if err != nil {
				return fmt.Errorf("runtime directory %s: read ACE %d SID: %w", d, i, err)
			}
			if !allowed[sid] {
				return fmt.Errorf("runtime directory %s has unsafe DACL: grants access to %s", d, sid)
			}
		case accessDeniedAceType:
			// Denying access never widens permissions.
		default:
			return fmt.Errorf("runtime directory %s has unsupported ACE type %d in DACL", d, hdr.AceType)
		}
	}
	return nil
}

func userSID() (string, error) {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String()
}

// currentOwnerSIDs is the user and the token's default owner for new objects:
// an elevated administrator's files are owned by BUILTIN\Administrators.
func currentOwnerSIDs() ([]string, error) {
	user, err := userSID()
	if err != nil {
		return nil, err
	}
	sids := []string{user}
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return sids, nil
	}
	defer t.Close()
	var n uint32
	_ = syscall.GetTokenInformation(t, tokenOwnerInformationClass, nil, 0, &n)
	if n == 0 {
		return sids, nil
	}
	buf := make([]byte, n)
	if err := syscall.GetTokenInformation(t, tokenOwnerInformationClass, &buf[0], n, &n); err != nil {
		return sids, nil
	}
	// TOKEN_OWNER is a single PSID.
	owner := *(**syscall.SID)(unsafe.Pointer(&buf[0]))
	if s, err := owner.String(); err == nil && s != user {
		sids = append(sids, s)
	}
	return sids, nil
}
