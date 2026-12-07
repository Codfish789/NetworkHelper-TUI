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
	descACETypeAccessAllowedCompound       = 0x04
	descACETypeAccessAllowedObject         = 0x05
	descACETypeAccessAllowedCallback       = 0x09
	descACETypeAccessAllowedCallbackObject = 0x0B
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

func isSystemServiceDescriptorPath(absPath string) bool {
	clean := strings.ToLower(filepath.Clean(absPath))
	roots := []string{`c:\programdata\networkhelper`}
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

func isBroadUntrustedDescriptorSID(sid *windows.SID) bool {
	if sid == nil || !sid.IsValid() {
		return true
	}
	switch sid.String() {
	case "S-1-1-0", // Everyone
		"S-1-5-7",      // Anonymous Logon
		"S-1-5-11",     // Authenticated Users
		"S-1-5-32-545", // BUILTIN\Users
		"S-1-5-32-546", // BUILTIN\Guests
		"S-1-5-32-547": // BUILTIN\Power Users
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

func inspectWindowsDescriptorDACL(path string, dacl *windows.ACL, systemOnly bool) error {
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
		if isBroadUntrustedDescriptorSID(sid) {
			return fmt.Errorf("refusing endpoint descriptor %s writable by untrusted principal %s (ACE 0x%02x)", path, sid.String(), aceType)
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
			if len(ace) >= 8 {
				mask := binary.LittleEndian.Uint32(ace[4:8])
				if mask&descriptorWriteMask != 0 {
					return fmt.Errorf("refusing endpoint descriptor %s with unsupported compound allow ACE %d", path, i)
				}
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
	if systemOnly {
		if !isAdminOrSystemSID(owner) {
			return fmt.Errorf("refusing system service endpoint descriptor %s owned by %s (expected SYSTEM or Administrators)", path, owner.String())
		}
	} else {
		curUser, uerr := currentProcessUserSID()
		if uerr != nil {
			return fmt.Errorf("query current process user SID: %w", uerr)
		}
		if !isAllowedPipeOwnerSID(owner, curUser) {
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
	return inspectWindowsDescriptorDACL(path, dacl, systemOnly)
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

func readVerifiedDescriptorBytes(path string, maxBytes int64) ([]byte, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	absPath = filepath.Clean(absPath)
	systemOnly := isSystemServiceDescriptorPath(absPath)

	parentDir := filepath.Dir(absPath)
	if err := verifyWindowsDescriptorParentDir(parentDir, systemOnly); err != nil {
		return nil, err
	}

	f, err := safefs.OpenRegularFileNoFollow(absPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	if err := verifyWindowsDescriptorSecurity(windows.Handle(f.Fd()), absPath, systemOnly); err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", absPath)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum size (%d bytes)", absPath, maxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum size (%d bytes)", absPath, maxBytes)
	}
	return raw, nil
}
