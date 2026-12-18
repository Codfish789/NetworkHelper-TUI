//go:build windows

package client

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/Codfish789/NetworkHelper-TUI/internal/safefs"
	"golang.org/x/sys/windows"
)

const (
	descACETypeAccessAllowed               = 0x00
	descACETypeAccessDenied                = 0x01
	descACETypeSystemAudit                 = 0x02
	descACETypeSystemAlarm                 = 0x03
	descACETypeAccessAllowedCompound       = 0x04
	descACETypeAccessAllowedObject         = 0x05
	descACETypeAccessDeniedObject          = 0x06
	descACETypeSystemAuditObject           = 0x07
	descACETypeSystemAlarmObject           = 0x08
	descACETypeAccessAllowedCallback       = 0x09
	descACETypeAccessDeniedCallback        = 0x0A
	descACETypeAccessAllowedCallbackObject = 0x0B
	descACETypeAccessDeniedCallbackObject  = 0x0C
	descACETypeSystemAuditCallback         = 0x0D
	descACETypeSystemAlarmCallback         = 0x0E
	descACETypeSystemAuditCallbackObject   = 0x0F
	descACETypeSystemAlarmCallbackObject   = 0x10
	descACETypeSystemMandatoryLabel        = 0x11
	descACETypeSystemResourceAttribute     = 0x12
	descACETypeSystemScopedPolicyID        = 0x13
	descACETypeSystemProcessTrustLabel     = 0x14
	descACETypeSystemAccessFilter          = 0x15
	descACEFlagInheritOnly                 = 0x08

	descACEObjectTypePresent          = 0x01
	descACEInheritedObjectTypePresent = 0x02

	descFileDeleteChild = 0x00000040

	descriptorWriteMask = windows.FILE_WRITE_DATA |
		windows.FILE_APPEND_DATA |
		windows.FILE_WRITE_EA |
		windows.FILE_WRITE_ATTRIBUTES |
		windows.DELETE |
		descFileDeleteChild |
		windows.WRITE_DAC |
		windows.WRITE_OWNER |
		windows.GENERIC_WRITE |
		windows.GENERIC_ALL
)

func isElevatedWindows() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

func windowsProgramDataDir() string {
	if kf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0); err == nil && strings.TrimSpace(kf) != "" {
		return filepath.Clean(kf)
	}
	if pd := strings.TrimSpace(os.Getenv("ProgramData")); pd != "" {
		return filepath.Clean(pd)
	}
	return `C:\ProgramData`
}

func systemDescriptorCandidates() []string {
	return []string{filepath.Join(windowsProgramDataDir(), "NetworkHelper", "core", "core-endpoint.json")}
}

func isSystemServiceDescriptorPath(absPath string) bool {
	clean := strings.ToLower(filepath.Clean(absPath))
	roots := []string{`c:\programdata\networkhelper`}
	if kf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0); err == nil && strings.TrimSpace(kf) != "" {
		roots = append(roots, strings.ToLower(filepath.Join(filepath.Clean(kf), "NetworkHelper")))
	}
	if pd := strings.TrimSpace(os.Getenv("ProgramData")); pd != "" {
		roots = append(roots, strings.ToLower(filepath.Join(filepath.Clean(pd), "NetworkHelper")))
	}
	for _, root := range roots {
		if clean == root || strings.HasPrefix(clean, root+`\`) {
			return true
		}
	}
	return false
}

func isAdminOrSystemSID(sid *windows.SID) bool {
	if sid == nil || !sid.IsValid() {
		return false
	}
	switch sid.String() {
	case "S-1-5-18", "S-1-5-32-544": // NT AUTHORITY\SYSTEM, BUILTIN\Administrators
		return true
	default:
		return false
	}
}

func isKnownNonAllowDescriptorACEType(aceType byte) bool {
	switch aceType {
	case descACETypeAccessDenied,
		descACETypeSystemAudit,
		descACETypeSystemAlarm,
		descACETypeAccessDeniedObject,
		descACETypeSystemAuditObject,
		descACETypeSystemAlarmObject,
		descACETypeAccessDeniedCallback,
		descACETypeAccessDeniedCallbackObject,
		descACETypeSystemAuditCallback,
		descACETypeSystemAlarmCallback,
		descACETypeSystemAuditCallbackObject,
		descACETypeSystemAlarmCallbackObject,
		descACETypeSystemMandatoryLabel,
		descACETypeSystemResourceAttribute,
		descACETypeSystemScopedPolicyID,
		descACETypeSystemProcessTrustLabel,
		descACETypeSystemAccessFilter:
		return true
	default:
		return false
	}
}

func parseDescriptorACEBoundedSID(ace []byte, sidOffset int) (*windows.SID, bool) {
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

func inspectWindowsDescriptorDACL(path string, dacl *windows.ACL, systemOnly bool, currentUser *windows.SID) error {
	if dacl == nil {
		return fmt.Errorf("refusing endpoint descriptor path %s with null DACL", path)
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

	checkSID := func(sid *windows.SID, aceType byte) error {
		if systemOnly {
			if !isAdminOrSystemSID(sid) {
				return fmt.Errorf("refusing system service endpoint descriptor %s writable by non-admin principal %s (ACE 0x%02x)", path, sid.String(), aceType)
			}
			return nil
		}
		if !isAllowedPipeOwnerSID(sid, currentUser, false) {
			return fmt.Errorf("refusing endpoint descriptor %s writable by unauthorized principal %s (ACE 0x%02x)", path, sid.String(), aceType)
		}
		return nil
	}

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

		if aceFlags&descACEFlagInheritOnly != 0 {
			continue
		}

		switch aceType {
		case descACETypeAccessAllowed, descACETypeAccessAllowedCallback:
			if len(ace) < 16 {
				return fmt.Errorf("truncated allow ACE %d on %s", i, path)
			}
			mask := binary.LittleEndian.Uint32(ace[4:8])
			if mask&descriptorWriteMask == 0 {
				continue
			}
			sid, ok := parseDescriptorACEBoundedSID(ace, 8)
			if !ok {
				return fmt.Errorf("malformed SID in ACE %d on %s", i, path)
			}
			if err := checkSID(sid, aceType); err != nil {
				return err
			}

		case descACETypeAccessAllowedObject, descACETypeAccessAllowedCallbackObject:
			if len(ace) < 12 {
				return fmt.Errorf("truncated object allow ACE %d on %s", i, path)
			}
			mask := binary.LittleEndian.Uint32(ace[4:8])
			if mask&descriptorWriteMask == 0 {
				continue
			}
			flags := binary.LittleEndian.Uint32(ace[8:12])
			sidOffset := 12
			if flags&descACEObjectTypePresent != 0 {
				sidOffset += 16
			}
			if flags&descACEInheritedObjectTypePresent != 0 {
				sidOffset += 16
			}
			sid, ok := parseDescriptorACEBoundedSID(ace, sidOffset)
			if !ok {
				return fmt.Errorf("malformed object ACE %d SID on %s", i, path)
			}
			if err := checkSID(sid, aceType); err != nil {
				return err
			}

		case descACETypeAccessAllowedCompound:
			if len(ace) < 8 {
				return fmt.Errorf("truncated compound allow ACE %d on %s", i, path)
			}
			mask := binary.LittleEndian.Uint32(ace[4:8])
			if mask&descriptorWriteMask != 0 {
				return fmt.Errorf("refusing endpoint descriptor %s with unsupported compound allow ACE %d", path, i)
			}

		default:
			if !isKnownNonAllowDescriptorACEType(aceType) {
				return fmt.Errorf("refusing endpoint descriptor %s with unsupported ACE %d (type 0x%02x)", path, i, aceType)
			}
		}
	}
	return nil
}

func verifyWindowsDescriptorSecurity(h windows.Handle, path string, systemOnly bool) error {
	sd, err := windows.GetSecurityInfo(
		h,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		return fmt.Errorf("query security descriptor for %s: %w", path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.IsValid() {
		return fmt.Errorf("unable to determine owner of %s", path)
	}
	var curUser *windows.SID
	if systemOnly {
		if !isAdminOrSystemSID(owner) {
			return fmt.Errorf("refusing system service endpoint descriptor %s owned by %s (expected SYSTEM or Administrators)", path, owner.String())
		}
	} else {
		var uerr error
		curUser, uerr = currentProcessUserSID()
		if uerr != nil {
			return fmt.Errorf("query current process user SID: %w", uerr)
		}
		if !isAllowedPipeOwnerSID(owner, curUser, false) {
			return fmt.Errorf("refusing endpoint descriptor %s owned by untrusted principal %s", path, owner.String())
		}
	}

	dacl, defaulted, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read DACL for %s: %w", path, err)
	}
	if dacl == nil || (systemOnly && defaulted) {
		return fmt.Errorf("refusing endpoint descriptor %s with null/default DACL", path)
	}
	return inspectWindowsDescriptorDACL(path, dacl, systemOnly, curUser)
}

func verifyWindowsDescriptorParentDir(dirPath string, systemOnly bool) error {
	ptr, err := windows.UTF16PtrFromString(dirPath)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(
		ptr,
		windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)

	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		return err
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("refusing reparse point parent directory %s for endpoint descriptor", dirPath)
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return fmt.Errorf("endpoint descriptor parent %s is not a directory", dirPath)
	}
	return verifyWindowsDescriptorSecurity(h, dirPath, systemOnly)
}

func readVerifiedDescriptorBytes(path string, maxBytes int64) ([]byte, bool, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, false, err
	}
	absPath = filepath.Clean(absPath)
	systemOnly := isSystemServiceDescriptorPath(absPath)

	parentDir := filepath.Dir(absPath)
	if err := verifyWindowsDescriptorParentDir(parentDir, systemOnly); err != nil {
		return nil, systemOnly, err
	}

	f, err := safefs.OpenRegularFileNoFollow(absPath)
	if err != nil {
		return nil, systemOnly, err
	}
	defer f.Close()

	if err := verifyWindowsDescriptorSecurity(windows.Handle(f.Fd()), absPath, systemOnly); err != nil {
		return nil, systemOnly, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, systemOnly, err
	}
	if !info.Mode().IsRegular() {
		return nil, systemOnly, fmt.Errorf("%s must be a regular file", absPath)
	}
	if info.Size() > maxBytes {
		return nil, systemOnly, fmt.Errorf("%s exceeds maximum size (%d bytes)", absPath, maxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, systemOnly, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, systemOnly, fmt.Errorf("%s exceeds maximum size (%d bytes)", absPath, maxBytes)
	}
	return raw, systemOnly, nil
}
