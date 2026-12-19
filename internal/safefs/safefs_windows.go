//go:build windows

package safefs

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	aceTypeAccessAllowed               = 0x00
	aceTypeAccessDenied                = 0x01
	aceTypeSystemAudit                 = 0x02
	aceTypeSystemAlarm                 = 0x03
	aceTypeAccessAllowedCompound       = 0x04
	aceTypeAccessAllowedObject         = 0x05
	aceTypeAccessDeniedObject          = 0x06
	aceTypeSystemAuditObject           = 0x07
	aceTypeSystemAlarmObject           = 0x08
	aceTypeAccessAllowedCallback       = 0x09
	aceTypeAccessDeniedCallback        = 0x0A
	aceTypeAccessAllowedCallbackObject = 0x0B
	aceTypeAccessDeniedCallbackObject  = 0x0C
	aceTypeSystemAuditCallback         = 0x0D
	aceTypeSystemAlarmCallback         = 0x0E
	aceTypeSystemAuditCallbackObject   = 0x0F
	aceTypeSystemAlarmCallbackObject   = 0x10
	aceTypeSystemMandatoryLabel        = 0x11
	aceTypeSystemResourceAttribute     = 0x12
	aceTypeSystemScopedPolicyID        = 0x13
	aceTypeSystemProcessTrustLabel     = 0x14
	aceTypeSystemAccessFilter          = 0x15
	aceFlagInheritOnly                 = 0x08

	aceObjectTypePresent          = 0x01
	aceInheritedObjectTypePresent = 0x02

	privateFileReadWriteMask = windows.FILE_READ_DATA |
		windows.FILE_READ_EA |
		windows.GENERIC_READ |
		windows.FILE_WRITE_DATA |
		windows.FILE_APPEND_DATA |
		windows.FILE_WRITE_EA |
		windows.FILE_WRITE_ATTRIBUTES |
		windows.DELETE |
		windows.WRITE_DAC |
		windows.WRITE_OWNER |
		windows.GENERIC_WRITE |
		windows.GENERIC_ALL
)

func isAllowedPrivateOwnerSID(owner, currentUser *windows.SID) bool {
	if owner == nil || !owner.IsValid() {
		return false
	}
	switch owner.String() {
	case "S-1-5-18", "S-1-5-32-544": // NT AUTHORITY\SYSTEM, BUILTIN\Administrators
		return true
	}
	return currentUser != nil && currentUser.IsValid() && owner.Equals(currentUser)
}

// isAllowedPrivateACESID validates an allow-ACE principal SID inside a DACL whose file owner
// has already been verified via isAllowedPrivateOwnerSID. It additionally permits S-1-3-4
// (OWNER RIGHTS / SDDL "OW"), which Windows grants strictly to the verified file owner
// (used by NetworkHelper-Core's private file SDDL).
func isAllowedPrivateACESID(sid, currentUser *windows.SID) bool {
	if isAllowedPrivateOwnerSID(sid, currentUser) {
		return true
	}
	return sid != nil && sid.IsValid() && sid.String() == "S-1-3-4"
}

func isKnownNonAllowACEType(aceType byte) bool {
	switch aceType {
	case aceTypeAccessDenied,
		aceTypeSystemAudit,
		aceTypeSystemAlarm,
		aceTypeAccessDeniedObject,
		aceTypeSystemAuditObject,
		aceTypeSystemAlarmObject,
		aceTypeAccessDeniedCallback,
		aceTypeAccessDeniedCallbackObject,
		aceTypeSystemAuditCallback,
		aceTypeSystemAlarmCallback,
		aceTypeSystemAuditCallbackObject,
		aceTypeSystemAlarmCallbackObject,
		aceTypeSystemMandatoryLabel,
		aceTypeSystemResourceAttribute,
		aceTypeSystemScopedPolicyID,
		aceTypeSystemProcessTrustLabel,
		aceTypeSystemAccessFilter:
		return true
	default:
		return false
	}
}

func parseBoundedSID(ace []byte, sidOffset int) (*windows.SID, bool) {
	if sidOffset < 0 || sidOffset+8 > len(ace) {
		return nil, false
	}
	subAuthCount := int(ace[sidOffset+1])
	if sidOffset+8+4*subAuthCount > len(ace) {
		return nil, false
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace[sidOffset]))
	if sid == nil || !sid.IsValid() {
		return nil, false
	}
	return sid, true
}

func inspectPrivateWindowsDACL(path string, dacl *windows.ACL, currentUser *windows.SID) error {
	if dacl == nil {
		return fmt.Errorf("refusing private file %s with null DACL", path)
	}
	hdrSize := int(unsafe.Sizeof(windows.ACL{}))
	if hdrSize < 8 {
		return fmt.Errorf("unexpected ACL header size %d on %s", hdrSize, path)
	}
	hdrBytes := unsafe.Slice((*byte)(unsafe.Pointer(dacl)), hdrSize)
	aclSize := int(binary.LittleEndian.Uint16(hdrBytes[2:4]))
	aceCount := int(binary.LittleEndian.Uint16(hdrBytes[4:6]))
	if aclSize < hdrSize {
		return fmt.Errorf("malformed ACL size %d on %s", aclSize, path)
	}
	aclBytes := unsafe.Slice((*byte)(unsafe.Pointer(dacl)), aclSize)

	offset := hdrSize
	for i := 0; i < aceCount; i++ {
		if offset+4 > len(aclBytes) {
			return fmt.Errorf("truncated ACE header %d on %s", i, path)
		}
		aceType := aclBytes[offset]
		aceFlags := aclBytes[offset+1]
		aceSize := int(binary.LittleEndian.Uint16(aclBytes[offset+2 : offset+4]))
		if aceSize < 4 || offset+aceSize > len(aclBytes) {
			return fmt.Errorf("malformed ACE %d size (%d) on %s", i, aceSize, path)
		}
		ace := aclBytes[offset : offset+aceSize]
		offset += aceSize

		if aceFlags&aceFlagInheritOnly != 0 {
			continue
		}

		switch aceType {
		case aceTypeAccessAllowed, aceTypeAccessAllowedCallback:
			if len(ace) < 16 {
				return fmt.Errorf("truncated allow ACE %d (type 0x%02x) on %s", i, aceType, path)
			}
			mask := binary.LittleEndian.Uint32(ace[4:8])
			if mask&privateFileReadWriteMask == 0 {
				continue
			}
			sid, ok := parseBoundedSID(ace, 8)
			if !ok {
				return fmt.Errorf("malformed SID in ACE %d on %s", i, path)
			}
			if !isAllowedPrivateACESID(sid, currentUser) {
				return fmt.Errorf("refusing private file %s accessible to unauthorized principal %s (restrict ACL to owner/SYSTEM/Administrators)", path, sid.String())
			}

		case aceTypeAccessAllowedObject, aceTypeAccessAllowedCallbackObject:
			if len(ace) < 12 {
				return fmt.Errorf("truncated object allow ACE %d (type 0x%02x) on %s", i, aceType, path)
			}
			mask := binary.LittleEndian.Uint32(ace[4:8])
			if mask&privateFileReadWriteMask == 0 {
				continue
			}
			flags := binary.LittleEndian.Uint32(ace[8:12])
			sidOffset := 12
			if flags&aceObjectTypePresent != 0 {
				sidOffset += 16
			}
			if flags&aceInheritedObjectTypePresent != 0 {
				sidOffset += 16
			}
			sid, ok := parseBoundedSID(ace, sidOffset)
			if !ok {
				return fmt.Errorf("malformed object ACE %d SID on %s", i, path)
			}
			if !isAllowedPrivateACESID(sid, currentUser) {
				return fmt.Errorf("refusing private file %s with object ACE accessible to unauthorized principal %s", path, sid.String())
			}

		case aceTypeAccessAllowedCompound:
			if len(ace) < 8 {
				return fmt.Errorf("truncated compound allow ACE %d on %s", i, path)
			}
			mask := binary.LittleEndian.Uint32(ace[4:8])
			if mask&privateFileReadWriteMask != 0 {
				return fmt.Errorf("refusing private file %s with unsupported compound allow ACE %d", path, i)
			}

		default:
			if !isKnownNonAllowACEType(aceType) {
				return fmt.Errorf("refusing private file %s with unsupported ACE %d (type 0x%02x)", path, i, aceType)
			}
		}
	}
	return nil
}

func checkOpenPrivateFile(f *os.File, path string) error {
	h := windows.Handle(f.Fd())
	sd, err := windows.GetSecurityInfo(
		h,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		return fmt.Errorf("query security descriptor for private file %s: %w", path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.IsValid() {
		return fmt.Errorf("unable to determine owner of private file %s", path)
	}
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("query current process user SID: %w", err)
	}
	if !isAllowedPrivateOwnerSID(owner, tu.User.Sid) {
		return fmt.Errorf("refusing private file %s owned by untrusted principal %s (expected SYSTEM, Administrators, or current user)", path, owner.String())
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read DACL for private file %s: %w", path, err)
	}
	return inspectPrivateWindowsDACL(path, dacl, tu.User.Sid)
}

func currentUserPrivateSD() (*windows.SECURITY_DESCRIPTOR, error) {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("query current process user SID: %w", err)
	}
	sddl := fmt.Sprintf("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;%s)", tu.User.Sid.String())
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, fmt.Errorf("parse private file SDDL: %w", err)
	}
	return sd, nil
}

func verifyRegularDiskHandle(h windows.Handle, path string) error {
	ft, err := windows.GetFileType(h)
	if err != nil {
		return err
	}
	if ft != windows.FILE_TYPE_DISK {
		return fmt.Errorf("%s must be a regular disk file", path)
	}
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		return err
	}
	if fi.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return fmt.Errorf("%s must be a regular non-symlink file", path)
	}
	return nil
}

// OpenRegularFileNoFollow opens an existing regular file read-only without following symlinks or reparse points.
func OpenRegularFileNoFollow(path string) (*os.File, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		ptr,
		windows.GENERIC_READ|windows.READ_CONTROL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
			return nil, os.ErrNotExist
		}
		return nil, err
	}
	if err := verifyRegularDiskHandle(h, path); err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func privilegedPrivateSD() (*windows.SECURITY_DESCRIPTOR, error) {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;BA)")
	if err != nil {
		return nil, fmt.Errorf("parse privileged file SDDL: %w", err)
	}
	return sd, nil
}

func checkOpenPrivilegedHandle(h windows.Handle, path string) error {
	sd, err := windows.GetSecurityInfo(
		h,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		return fmt.Errorf("query security descriptor for elevated file %s: %w", path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.IsValid() {
		return fmt.Errorf("unable to determine owner of elevated file %s", path)
	}
	if !isAllowedPrivateOwnerSID(owner, nil) {
		return fmt.Errorf("refusing elevated file %s owned by non-privileged principal %s (expected SYSTEM or Administrators)", path, owner.String())
	}
	dacl, defaulted, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read DACL for elevated file %s: %w", path, err)
	}
	if dacl == nil || defaulted {
		return fmt.Errorf("refusing elevated file %s with null/default DACL", path)
	}
	return inspectPrivateWindowsDACL(path, dacl, nil)
}

func verifyAppendDiskHandle(h windows.Handle, path string) error {
	ft, err := windows.GetFileType(h)
	if err != nil {
		return err
	}
	if ft != windows.FILE_TYPE_DISK {
		return fmt.Errorf("%s must be a regular disk file", path)
	}
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		return err
	}
	if fi.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return fmt.Errorf("%s must be a regular non-symlink file", path)
	}
	if fi.NumberOfLinks > 1 {
		return fmt.Errorf("refusing hardlinked file %s (links=%d)", path, fi.NumberOfLinks)
	}
	return nil
}

// OpenAppendRegularNoFollow creates or opens a regular file for appending without following symlinks,
// reparse points, hardlinks (NumberOfLinks > 1), or non-disk files.
// When perm grants no group/other bits (perm&0o077 == 0), newly created files receive a protected
// SYSTEM/Administrators/current-user-only Windows security descriptor.
func OpenAppendRegularNoFollow(path string, perm os.FileMode) (*os.File, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	var sa *windows.SecurityAttributes
	if perm&0o077 == 0 {
		sd, serr := currentUserPrivateSD()
		if serr != nil {
			return nil, fmt.Errorf("build private append ACL for %s: %w", path, serr)
		}
		sa = &windows.SecurityAttributes{
			Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
			SecurityDescriptor: sd,
		}
	}
	h, err := windows.CreateFile(
		ptr,
		windows.FILE_APPEND_DATA|windows.SYNCHRONIZE|windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		sa,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return nil, err
	}
	if err := verifyAppendDiskHandle(h, path); err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// OpenAppendElevatedRegularNoFollow behaves like OpenAppendRegularNoFollow, applies a protected
// SYSTEM/Administrators-only descriptor on creation, and verifies SYSTEM/Administrators-only
// owner and DACL on the opened handle.
func OpenAppendElevatedRegularNoFollow(path string, _ os.FileMode) (*os.File, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	sd, serr := privilegedPrivateSD()
	if serr != nil {
		return nil, fmt.Errorf("build elevated append ACL for %s: %w", path, serr)
	}
	sa := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	h, err := windows.CreateFile(
		ptr,
		windows.FILE_APPEND_DATA|windows.SYNCHRONIZE|windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		sa,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return nil, err
	}
	if err := verifyAppendDiskHandle(h, path); err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	if err := checkOpenPrivilegedHandle(h, path); err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}
