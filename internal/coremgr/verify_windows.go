//go:build windows

package coremgr

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	aceTypeAccessAllowed       = 0x00
	aceTypeAccessAllowedObject = 0x05
	aceFlagInheritOnly         = 0x08

	aceObjectTypePresent          = 0x01
	aceInheritedObjectTypePresent = 0x02

	fileDeleteChild = 0x00000040

	// Any write, append, delete, attribute/EA write, or ACL/owner takeover bit.
	dangerousServiceWriteMask = windows.FILE_WRITE_DATA |
		windows.FILE_APPEND_DATA |
		windows.FILE_WRITE_EA |
		windows.FILE_WRITE_ATTRIBUTES |
		windows.DELETE |
		fileDeleteChild |
		windows.WRITE_DAC |
		windows.WRITE_OWNER |
		windows.GENERIC_WRITE |
		windows.GENERIC_ALL

	trustedInstallerSID = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
)

func resolveSystemBinaryCandidates(name string) []string {
	sys32, err := windows.GetSystemDirectory()
	if err != nil || strings.TrimSpace(sys32) == "" {
		sys32 = `C:\Windows\System32`
	}
	return []string{
		filepath.Join(sys32, name),
		filepath.Join(sys32, name+".exe"),
		filepath.Join(sys32, "WindowsPowerShell", "v1.0", name+".exe"),
	}
}

func isPrivilegedWindowsSID(sid *windows.SID) bool {
	if sid == nil || !sid.IsValid() {
		return false
	}
	switch sid.String() {
	case "S-1-5-18", "S-1-5-32-544", trustedInstallerSID:
		return true
	default:
		return false
	}
}

func hasReparsePoint(path string) (bool, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return false, err
	}
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0, nil
}

func verifyWindowsPathSecurity(path string, checkReparse bool) error {
	if checkReparse {
		reparse, err := hasReparsePoint(path)
		if err != nil {
			return fmt.Errorf("inspect attributes of %s: %w", path, err)
		}
		if reparse {
			return fmt.Errorf("refusing reparse point / symlink in privileged service path: %s", path)
		}
	}

	sd, err := windows.GetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		return fmt.Errorf("query security descriptor for %s: %w", path, err)
	}

	owner, _, err := sd.Owner()
	if err != nil || !isPrivilegedWindowsSID(owner) {
		ownerStr := "<unknown>"
		if owner != nil && owner.IsValid() {
			ownerStr = owner.String()
		}
		return fmt.Errorf("refusing privileged service path %s owned by non-privileged principal %s (expected SYSTEM, Administrators, or TrustedInstaller)", path, ownerStr)
	}

	dacl, defaulted, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read DACL for %s: %w", path, err)
	}
	if dacl == nil || defaulted {
		return fmt.Errorf("refusing privileged service path %s with null/default DACL", path)
	}

	return inspectWindowsDACL(path, dacl)
}

func inspectWindowsDACL(path string, dacl *windows.ACL) error {
	if dacl == nil {
		return fmt.Errorf("nil DACL on %s", path)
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

		// Inherit-only ACEs apply only to newly created children, not to the object itself.
		if aceFlags&aceFlagInheritOnly != 0 {
			continue
		}

		switch aceType {
		case aceTypeAccessAllowed:
			if len(ace) < 16 {
				return fmt.Errorf("truncated ACCESS_ALLOWED_ACE %d on %s", i, path)
			}
			mask := binary.LittleEndian.Uint32(ace[4:8])
			if mask&dangerousServiceWriteMask == 0 {
				continue
			}
			sid := (*windows.SID)(unsafe.Pointer(&ace[8]))
			if !isPrivilegedWindowsSID(sid) {
				sidStr := "<invalid>"
				if sid != nil && sid.IsValid() {
					sidStr = sid.String()
				}
				return fmt.Errorf("refusing privileged service path %s writable by non-privileged principal %s", path, sidStr)
			}

		case aceTypeAccessAllowedObject:
			if len(ace) < 12 {
				return fmt.Errorf("truncated ACCESS_ALLOWED_OBJECT_ACE %d on %s", i, path)
			}
			mask := binary.LittleEndian.Uint32(ace[4:8])
			if mask&dangerousServiceWriteMask == 0 {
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
			if sidOffset+8 > len(ace) {
				return fmt.Errorf("truncated object ACE %d SID on %s", i, path)
			}
			sid := (*windows.SID)(unsafe.Pointer(&ace[sidOffset]))
			if !isPrivilegedWindowsSID(sid) {
				sidStr := "<invalid>"
				if sid != nil && sid.IsValid() {
					sidStr = sid.String()
				}
				return fmt.Errorf("refusing privileged service path %s with object write ACE for non-privileged principal %s", path, sidStr)
			}
		}
	}
	return nil
}

func windowsAncestorChain(path string) []string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return []string{path}
	}
	vol := filepath.VolumeName(abs)
	root := vol + `\`
	var chain []string
	cur := abs
	for {
		chain = append(chain, cur)
		if strings.EqualFold(cur, root) {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur || strings.EqualFold(parent, root) {
			break
		}
		cur = parent
	}
	return chain
}

func verifyServiceBinarySafe(binPath string) error {
	abs, err := filepath.Abs(binPath)
	if err != nil {
		return fmt.Errorf("resolve core binary path %s: %w", binPath, err)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return fmt.Errorf("stat core binary %s: %w", abs, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("core binary %s must be a regular non-symlink file", abs)
	}
	for _, p := range windowsAncestorChain(abs) {
		if err := verifyWindowsPathSecurity(p, true); err != nil {
			return err
		}
	}
	return nil
}
