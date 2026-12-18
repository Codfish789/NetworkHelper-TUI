//go:build windows

package coremgr

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

	// On Windows shared system data roots (such as C:\ProgramData), stock Windows ACLs grant
	// BUILTIN\Users create-folder/file rights (WD/AD/WEA/WA), while disallowing delete,
	// delete-child, ACL/owner takeover, or generic write/all.
	dangerousSharedRootMask = windows.DELETE |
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

func isServiceDataDirOwnerSID(sid *windows.SID) bool {
	if sid == nil || !sid.IsValid() {
		return false
	}
	switch sid.String() {
	case "S-1-5-18", "S-1-5-32-544":
		return true
	default:
		return false
	}
}

func isProcessElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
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
	return verifyWindowsPathSecurityWithMask(path, checkReparse, dangerousServiceWriteMask)
}

func verifyWindowsSharedRootAncestor(path string) error {
	return verifyWindowsPathSecurityWithMask(path, true, dangerousSharedRootMask)
}

func verifyWindowsHandleSecurityWithMask(h windows.Handle, path string, checkMask uint32) error {
	sd, err := windows.GetSecurityInfo(
		h,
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

	return inspectWindowsDACLWithMask(path, dacl, checkMask)
}

func verifyWindowsPathSecurityWithMask(path string, checkReparse bool, checkMask uint32) error {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return fmt.Errorf("encode path %s: %w", path, err)
	}
	flags := uint32(windows.FILE_FLAG_BACKUP_SEMANTICS)
	if checkReparse {
		flags |= windows.FILE_FLAG_OPEN_REPARSE_POINT
	}
	h, err := windows.CreateFile(
		ptr,
		windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		flags,
		0,
	)
	if err != nil {
		return fmt.Errorf("open %s for security inspection: %w", path, err)
	}
	defer windows.CloseHandle(h)

	if checkReparse {
		var fi windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
			return fmt.Errorf("inspect attributes of %s: %w", path, err)
		}
		if fi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return fmt.Errorf("refusing reparse point / symlink in privileged service path: %s", path)
		}
	}

	return verifyWindowsHandleSecurityWithMask(h, path, checkMask)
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

func inspectWindowsDACL(path string, dacl *windows.ACL) error {
	return inspectWindowsDACLWithMask(path, dacl, dangerousServiceWriteMask)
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

func inspectWindowsDACLWithMask(path string, dacl *windows.ACL, checkMask uint32) error {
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
		case aceTypeAccessAllowed, aceTypeAccessAllowedCallback:
			if len(ace) < 16 {
				return fmt.Errorf("truncated allow/callback ACE %d (type 0x%02x) on %s", i, aceType, path)
			}
			mask := binary.LittleEndian.Uint32(ace[4:8])
			if mask&checkMask == 0 {
				continue
			}
			sid, ok := parseBoundedSID(ace, 8)
			if !ok {
				return fmt.Errorf("malformed SID in ACE %d (type 0x%02x) on %s", i, aceType, path)
			}
			if !isPrivilegedWindowsSID(sid) {
				return fmt.Errorf("refusing privileged service path %s writable by non-privileged principal %s (ACE type 0x%02x)", path, sid.String(), aceType)
			}

		case aceTypeAccessAllowedObject, aceTypeAccessAllowedCallbackObject:
			if len(ace) < 12 {
				return fmt.Errorf("truncated object/callback-object ACE %d (type 0x%02x) on %s", i, aceType, path)
			}
			mask := binary.LittleEndian.Uint32(ace[4:8])
			if mask&checkMask == 0 {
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
				return fmt.Errorf("truncated/malformed object ACE %d (type 0x%02x) SID on %s", i, aceType, path)
			}
			if !isPrivilegedWindowsSID(sid) {
				return fmt.Errorf("refusing privileged service path %s with object write ACE (type 0x%02x) for non-privileged principal %s", path, aceType, sid.String())
			}

		case aceTypeAccessAllowedCompound:
			// Fail closed on truncated or legacy compound allow ACEs granting write/delete access.
			if len(ace) < 8 {
				return fmt.Errorf("truncated compound allow ACE %d on %s", i, path)
			}
			mask := binary.LittleEndian.Uint32(ace[4:8])
			if mask&checkMask != 0 {
				return fmt.Errorf("refusing privileged service path %s with unsupported compound allow ACE %d", path, i)
			}

		default:
			if !isKnownNonAllowACEType(aceType) {
				return fmt.Errorf("refusing privileged service path %s with unsupported ACE %d (type 0x%02x)", path, i, aceType)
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

func windowsTopDownChain(abs string) []string {
	rev := windowsAncestorChain(abs)
	out := make([]string, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	return out
}

func windowsProgramDataDir() string {
	if kf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0); err == nil && strings.TrimSpace(kf) != "" {
		return filepath.Clean(kf)
	}
	if env := strings.TrimSpace(os.Getenv("ProgramData")); env != "" {
		return filepath.Clean(env)
	}
	return `C:\ProgramData`
}

func defaultSystemDataDir() string {
	return filepath.Join(windowsProgramDataDir(), "NetworkHelper", "core")
}

// validateWindowsPathSegments rejects leading/trailing whitespace, path segments ending in '.'
// or ' ' (which Win32 normalization strips, bypassing forbidden-directory guards), and any ':'
// after the leading X: drive prefix (blocking NTFS alternate data streams).
func validateWindowsPathSegments(path string) error {
	if path == "" {
		return fmt.Errorf("privileged service path cannot be empty")
	}
	if strings.HasPrefix(path, " ") || strings.HasPrefix(path, "\t") || strings.HasSuffix(path, " ") || strings.HasSuffix(path, "\t") {
		return fmt.Errorf("refusing Windows service path with leading or trailing whitespace: %q", path)
	}
	rest := path
	if len(path) >= 2 && path[1] == ':' && ((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z')) {
		rest = path[2:]
	}
	if strings.Contains(rest, ":") {
		return fmt.Errorf("refusing Windows service path containing colon / alternate data stream: %q", path)
	}
	norm := strings.ReplaceAll(rest, "/", `\`)
	for _, seg := range strings.Split(norm, `\`) {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return fmt.Errorf("refusing Windows service path segment %q ending with dot or space: %q", seg, path)
		}
	}
	return nil
}

func queryWindowsDriveDeviceTarget(vol string) (string, error) {
	devPtr, err := windows.UTF16PtrFromString(vol)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 260)
	for {
		n, err := windows.QueryDosDevice(devPtr, &buf[0], uint32(len(buf)))
		if err != nil {
			if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) && len(buf) < 32768 {
				buf = make([]uint16, len(buf)*2)
				continue
			}
			return "", err
		}
		if n == 0 {
			return "", fmt.Errorf("QueryDosDevice returned empty mapping for %s", vol)
		}
		return windows.UTF16ToString(buf[:n]), nil
	}
}

func validateWindowsDriveDeviceTarget(vol, target string) error {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return fmt.Errorf("empty DOS device mapping for drive %s", vol)
	}
	if strings.HasPrefix(trimmed, `\??\`) {
		return fmt.Errorf("refusing substituted/virtual drive %s (maps to %s) in privileged service path", vol, trimmed)
	}
	if !strings.HasPrefix(strings.ToLower(trimmed), `\device\`) {
		return fmt.Errorf("refusing drive %s with non-device target %s in privileged service path", vol, trimmed)
	}
	return nil
}

func windowsGetLongPathName(path string) (string, error) {
	src, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 260)
	for {
		n, err := windows.GetLongPathName(src, &buf[0], uint32(len(buf)))
		if err != nil {
			return "", err
		}
		if n == 0 {
			return "", fmt.Errorf("GetLongPathName returned empty path for %s", path)
		}
		if int(n) < len(buf) {
			return windows.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n+1)
	}
}

func pathHasTildeSegment(p string) bool {
	for _, seg := range strings.Split(filepath.Clean(p), `\`) {
		if strings.Contains(seg, "~") {
			return true
		}
	}
	return false
}

// expandAndRejectWindowsShortPath expands the deepest existing prefix of abs via GetLongPathName
// so 8.3 short names (e.g. C:\PROGRA~1, C:\PROGRA~3) cannot bypass forbidden OS directory guards,
// and explicitly rejects any path containing a '~' short-name segment whose resolved long path differs.
func expandAndRejectWindowsShortPath(abs string) (string, error) {
	clean := filepath.Clean(abs)
	vol := filepath.VolumeName(clean)
	root := vol + `\`

	cur := clean
	var missing []string
	for {
		if _, err := os.Lstat(cur); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			// If an existing locked-down directory (e.g. SY/BA-only C:\ProgramData\NetworkHelper\core)
			// returns Access Denied to an unelevated caller, only walk up when the inaccessible segment
			// itself is not an 8.3 '~' short-name candidate; fail closed on any unresolvable '~' segment.
			if (errors.Is(err, os.ErrPermission) || errors.Is(err, windows.ERROR_ACCESS_DENIED)) && !strings.Contains(filepath.Base(cur), "~") {
				if strings.EqualFold(cur, root) || cur == vol {
					break
				}
				parent := filepath.Dir(cur)
				if parent == cur {
					break
				}
				missing = append(missing, filepath.Base(cur))
				cur = parent
				continue
			}
			return "", fmt.Errorf("inspect path prefix %s: %w", cur, err)
		}
		if strings.EqualFold(cur, root) || cur == vol {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		missing = append(missing, filepath.Base(cur))
		cur = parent
	}

	expandedPrefix := cur
	if _, err := os.Lstat(cur); err == nil {
		if lp, lerr := windowsGetLongPathName(cur); lerr == nil && strings.TrimSpace(lp) != "" {
			expandedPrefix = filepath.Clean(lp)
		}
	}

	expanded := expandedPrefix
	for i := len(missing) - 1; i >= 0; i-- {
		expanded = filepath.Join(expanded, missing[i])
	}
	expanded = filepath.Clean(expanded)

	if pathHasTildeSegment(clean) && !strings.EqualFold(expanded, clean) {
		return "", fmt.Errorf("refusing Windows 8.3 short-name service path %s (resolves to %s); specify the canonical long path", clean, expanded)
	}
	return expanded, nil
}

func isSameOrSubpathWin(path, base string) bool {
	p := strings.ToLower(filepath.Clean(path))
	b := strings.ToLower(filepath.Clean(base))
	if p == b {
		return true
	}
	return strings.HasPrefix(p, b+`\`)
}

func enableProcessPrivilege(privName string) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return
	}
	defer token.Close()

	var luid windows.LUID
	namePtr, err := windows.UTF16PtrFromString(privName)
	if err != nil {
		return
	}
	if err := windows.LookupPrivilegeValue(nil, namePtr, &luid); err != nil {
		return
	}
	tp := windows.Tokenprivileges{
		PrivilegeCount: 1,
		Privileges: [1]windows.LUIDAndAttributes{
			{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED},
		},
	}
	_ = windows.AdjustTokenPrivileges(token, false, &tp, 0, nil, nil)
}

func verifyWindowsFixedLocalPath(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", fmt.Errorf("privileged service path cannot be empty")
	}
	// Reject UNC (\\server\share) and Win32 device (\\.\..., \\?\...) paths before filepath.Abs / os.Lstat
	// so no outbound SMB/NTLM auth or device access is ever attempted.
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return "", fmt.Errorf("refusing UNC or device path in privileged service path: %s", path)
	}
	// Reject trailing dots/spaces and NTFS ADS colons on the raw input before path cleaning.
	if err := validateWindowsPathSegments(path); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve privileged service path %s: %w", path, err)
	}
	abs = filepath.Clean(abs)
	if strings.HasPrefix(abs, `\\`) {
		return "", fmt.Errorf("refusing UNC or device path in privileged service path: %s", abs)
	}
	if err := validateWindowsPathSegments(abs); err != nil {
		return "", err
	}
	vol := filepath.VolumeName(abs)
	if len(vol) != 2 || vol[1] != ':' || !((vol[0] >= 'A' && vol[0] <= 'Z') || (vol[0] >= 'a' && vol[0] <= 'z')) {
		return "", fmt.Errorf("privileged service path %s must reside on a local drive letter volume", abs)
	}
	root := vol + `\`
	rootPtr, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return "", fmt.Errorf("encode drive root %s: %w", root, err)
	}
	if driveType := windows.GetDriveType(rootPtr); driveType != windows.DRIVE_FIXED {
		return "", fmt.Errorf("refusing privileged service path %s on non-fixed drive %s (drive type %d; expected DRIVE_FIXED)", abs, root, driveType)
	}
	deviceTarget, err := queryWindowsDriveDeviceTarget(vol)
	if err != nil {
		return "", fmt.Errorf("query DOS device mapping for drive %s: %w", vol, err)
	}
	if err := validateWindowsDriveDeviceTarget(vol, deviceTarget); err != nil {
		return "", err
	}
	return abs, nil
}

var errRefusedWindowsObject = errors.New("refused unsafe windows filesystem object")

func sameNTFSFileID(a, b windows.ByHandleFileInformation) bool {
	return a.VolumeSerialNumber == b.VolumeSerialNumber &&
		a.FileIndexHigh == b.FileIndexHigh &&
		a.FileIndexLow == b.FileIndexLow
}

func openNoReparseDirHandleInfo(path string, access uint32) (windows.Handle, windows.ByHandleFileInformation, error) {
	return openNoReparseDirHandleInfoWithShare(path, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)
}

func openNoReparseDirHandleInfoWithShare(path string, access, shareMode uint32) (windows.Handle, windows.ByHandleFileInformation, error) {
	var zero windows.ByHandleFileInformation
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, zero, err
	}
	h, err := windows.CreateFile(
		ptr,
		access|windows.FILE_READ_ATTRIBUTES,
		shareMode,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return windows.InvalidHandle, zero, err
	}
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, zero, err
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, zero, fmt.Errorf("%w: refusing reparse point / symlink in service dataDir path: %s", errRefusedWindowsObject, path)
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, zero, fmt.Errorf("%w: service dataDir path is not a directory: %s", errRefusedWindowsObject, path)
	}
	return h, fi, nil
}

func openNoReparseFileHandle(path string, access uint32) (windows.Handle, error) {
	h, _, err := openNoReparseFileHandleInfo(path, access)
	return h, err
}

func openNoReparseFileHandleInfo(path string, access uint32) (windows.Handle, windows.ByHandleFileInformation, error) {
	var zero windows.ByHandleFileInformation
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, zero, err
	}
	// Open exclusively (dwShareMode = 0) with FILE_READ_DATA so Windows IoCheckShareAccess
	// immediately fails with ERROR_SHARING_VIOLATION if any external process holds an open
	// read, write, or delete handle to the pre-existing file.
	h, err := windows.CreateFile(
		ptr,
		access|windows.FILE_READ_DATA|windows.FILE_READ_ATTRIBUTES,
		0,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return windows.InvalidHandle, zero, err
	}
	ft, fterr := windows.GetFileType(h)
	if fterr != nil || ft != windows.FILE_TYPE_DISK {
		_ = windows.CloseHandle(h)
		if fterr != nil {
			return windows.InvalidHandle, zero, fmt.Errorf("inspect file type of %s: %w", path, fterr)
		}
		return windows.InvalidHandle, zero, fmt.Errorf("%w: refusing non-disk file inside service dataDir (type=%d): %s", errRefusedWindowsObject, ft, path)
	}
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, zero, fmt.Errorf("inspect file handle info for %s: %w", path, err)
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, zero, fmt.Errorf("%w: refusing reparse point / symlink inside service dataDir: %s", errRefusedWindowsObject, path)
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, zero, fmt.Errorf("%w: unexpected directory while hardening regular file: %s", errRefusedWindowsObject, path)
	}
	if fi.NumberOfLinks > 1 {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, zero, fmt.Errorf("%w: refusing NTFS hardlinked file (links=%d) inside service dataDir: %s", errRefusedWindowsObject, fi.NumberOfLinks, path)
	}
	return h, fi, nil
}

func refusedNonPrivilegedDirErr(path string, owner *windows.SID) error {
	return fmt.Errorf("%w: refusing pre-existing service directory %s owned by non-privileged principal %s (even if empty, retained handles such as WRITE_DAC could revert permissions); remove this user-created directory before installing or running the SYSTEM service", errRefusedWindowsObject, path, owner.String())
}

func hardenAndVerifyWindowsHandle(h windows.Handle, path, label string, adminSID *windows.SID, dacl *windows.ACL) error {
	if serr := windows.SetSecurityInfo(
		h,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		adminSID,
		nil,
		dacl,
		nil,
	); serr != nil {
		return fmt.Errorf("harden %s ACL on %s (Administrator privileges required): %w", label, path, serr)
	}
	return verifyWindowsHandleSecurityWithMask(h, path, dangerousServiceWriteMask)
}

func hardenWindowsObject(
	path string,
	label string,
	openFn func(string, uint32) (windows.Handle, windows.ByHandleFileInformation, error),
	adminSID *windows.SID,
	dacl *windows.ACL,
) error {
	enableProcessPrivilege("SeBackupPrivilege")
	enableProcessPrivilege("SeRestorePrivilege")
	enableProcessPrivilege("SeTakeOwnershipPrivilege")

	h, _, err := openFn(path, windows.READ_CONTROL|windows.WRITE_OWNER|windows.WRITE_DAC|windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		if errors.Is(err, errRefusedWindowsObject) {
			return err
		}
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return fmt.Errorf("%w: refusing to harden %s %s while another process holds an open handle: %v", errRefusedWindowsObject, label, path, err)
		}
		// If write access was denied, check read-only ownership so non-privileged objects still return errRefusedWindowsObject.
		if hr, _, rerr := openFn(path, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES); rerr == nil {
			owner, oerr := inspectHandleOwnerSID(hr, path)
			_ = windows.CloseHandle(hr)
			if oerr == nil && !isServiceDataDirOwnerSID(owner) {
				if label == "service dataDir" {
					return refusedNonPrivilegedDirErr(path, owner)
				}
				return fmt.Errorf("%w: refusing to adopt pre-existing %s %s owned by non-privileged principal %s; inspect and remove it first", errRefusedWindowsObject, label, path, owner.String())
			}
		}
		return fmt.Errorf("open %s %s for ACL hardening (Administrator privileges required): %w", label, path, err)
	}
	defer windows.CloseHandle(h)

	// Re-verify owner on the exact open handle before applying ACLs (zero close/reopen TOCTOU;
	// never reclaim a non-privileged object in place).
	owner, oerr := inspectHandleOwnerSID(h, path)
	if oerr != nil {
		return oerr
	}
	if !isServiceDataDirOwnerSID(owner) {
		if label == "service dataDir" {
			return refusedNonPrivilegedDirErr(path, owner)
		}
		return fmt.Errorf("%w: refusing to adopt pre-existing %s %s owned by non-privileged principal %s; inspect and remove it first", errRefusedWindowsObject, label, path, owner.String())
	}

	return hardenAndVerifyWindowsHandle(h, path, label, adminSID, dacl)
}

func hardenWindowsDir(path string, adminSID *windows.SID, dacl *windows.ACL) error {
	return hardenWindowsObject(path, "service dataDir", openNoReparseDirHandleInfo, adminSID, dacl)
}

func hardenWindowsFile(path string, adminSID *windows.SID, fileDACL *windows.ACL) error {
	return hardenWindowsObject(path, "service data file", openNoReparseFileHandleInfo, adminSID, fileDACL)
}

func inspectHandleOwnerSID(h windows.Handle, path string) (*windows.SID, error) {
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return nil, fmt.Errorf("query owner of %s: %w", path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.IsValid() {
		return nil, fmt.Errorf("unable to determine owner of %s", path)
	}
	return owner, nil
}

// openAndInspectPreExistingWindowsDir opens an existing non-reparse directory with hardening rights,
// verifies it is owned by SYSTEM or Administrators on that handle, and returns the open handle so
// callers can harden and re-verify without a close/reopen TOCTOU window.
func openAndInspectPreExistingWindowsDir(path string) (windows.Handle, error) {
	enableProcessPrivilege("SeBackupPrivilege")
	enableProcessPrivilege("SeRestorePrivilege")
	enableProcessPrivilege("SeTakeOwnershipPrivilege")

	h, _, err := openNoReparseDirHandleInfo(path, windows.READ_CONTROL|windows.WRITE_OWNER|windows.WRITE_DAC)
	if err != nil {
		if errors.Is(err, errRefusedWindowsObject) {
			return windows.InvalidHandle, err
		}
		if derr := inspectPreExistingWindowsDir(path); errors.Is(derr, errRefusedWindowsObject) {
			return windows.InvalidHandle, derr
		}
		return windows.InvalidHandle, fmt.Errorf("open pre-existing service directory %s for hardening (Administrator privileges required): %w", path, err)
	}
	owner, oerr := inspectHandleOwnerSID(h, path)
	if oerr != nil {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, oerr
	}
	if !isServiceDataDirOwnerSID(owner) {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, refusedNonPrivilegedDirErr(path, owner)
	}
	return h, nil
}

func inspectPreExistingWindowsDir(path string) error {
	enableProcessPrivilege("SeBackupPrivilege")
	h, _, err := openNoReparseDirHandleInfo(path, windows.READ_CONTROL)
	if err != nil {
		return fmt.Errorf("inspect pre-existing service directory %s: %w", path, err)
	}
	owner, oerr := inspectHandleOwnerSID(h, path)
	_ = windows.CloseHandle(h)
	if oerr != nil {
		return oerr
	}
	if !isServiceDataDirOwnerSID(owner) {
		return refusedNonPrivilegedDirErr(path, owner)
	}
	return nil
}

func inspectPreExistingWindowsTree(root string, depth int) error {
	if depth > 16 {
		return fmt.Errorf("service dataDir nesting exceeds safe depth limit at %s", root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return fmt.Errorf("enumerate pre-existing service dataDir %s: %w", root, err)
	}
	for _, entry := range entries {
		child := filepath.Join(root, entry.Name())
		reparse, rerr := hasReparsePoint(child)
		if rerr != nil {
			return fmt.Errorf("inspect attributes of %s: %w", child, rerr)
		}
		if reparse {
			return fmt.Errorf("%w: refusing reparse point / symlink inside service dataDir: %s", errRefusedWindowsObject, child)
		}
		if entry.IsDir() {
			if derr := inspectPreExistingWindowsDir(child); derr != nil {
				return derr
			}
			if err := inspectPreExistingWindowsTree(child, depth+1); err != nil {
				return err
			}
		} else {
			enableProcessPrivilege("SeBackupPrivilege")
			h, _, ferr := openNoReparseFileHandleInfo(child, windows.READ_CONTROL)
			if ferr != nil {
				if errors.Is(ferr, windows.ERROR_SHARING_VIOLATION) {
					return fmt.Errorf("%w: refusing pre-existing file %s inside service dataDir while another process holds an open handle: %v", errRefusedWindowsObject, child, ferr)
				}
				return ferr
			}
			owner, oerr := inspectHandleOwnerSID(h, child)
			_ = windows.CloseHandle(h)
			if oerr != nil {
				return oerr
			}
			if !isServiceDataDirOwnerSID(owner) {
				return fmt.Errorf("%w: refusing to adopt pre-existing file %s owned by non-privileged principal %s into SYSTEM service dataDir; inspect and remove or quarantine this directory first", errRefusedWindowsObject, child, owner.String())
			}
		}
	}
	return nil
}

func createProtectedWindowsDirExclusive(path string, sd *windows.SECURITY_DESCRIPTOR) error {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	return windows.CreateDirectory(ptr, sa)
}

func createProtectedWindowsDir(path string, sd *windows.SECURITY_DESCRIPTOR) error {
	if err := createProtectedWindowsDirExclusive(path, sd); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	return nil
}

func hardenWindowsTree(root string, adminSID *windows.SID, dirDACL, fileDACL *windows.ACL, depth int) error {
	if depth > 16 {
		return fmt.Errorf("service dataDir nesting exceeds safe depth limit at %s", root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return fmt.Errorf("enumerate service dataDir %s: %w", root, err)
	}
	for _, entry := range entries {
		child := filepath.Join(root, entry.Name())
		reparse, rerr := hasReparsePoint(child)
		if rerr != nil {
			return fmt.Errorf("inspect attributes of %s: %w", child, rerr)
		}
		if reparse {
			return fmt.Errorf("refusing reparse point / symlink inside service dataDir: %s", child)
		}
		if entry.IsDir() {
			if err := hardenWindowsDir(child, adminSID, dirDACL); err != nil {
				return err
			}
			if err := hardenWindowsTree(child, adminSID, dirDACL, fileDACL, depth+1); err != nil {
				return err
			}
		} else {
			if err := hardenWindowsFile(child, adminSID, fileDACL); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateWindowsServiceDataDirPath(abs string) error {
	if err := validateWindowsPathSegments(abs); err != nil {
		return err
	}
	clean, err := expandAndRejectWindowsShortPath(abs)
	if err != nil {
		return err
	}
	vol := filepath.VolumeName(clean)
	if len(vol) != 2 || vol[1] != ':' {
		return fmt.Errorf("refusing invalid Windows service dataDir: %s", abs)
	}
	root := vol + `\`
	if strings.EqualFold(clean, root) || strings.EqualFold(clean, vol) {
		return fmt.Errorf("refusing filesystem drive root as service dataDir: %s (use a dedicated subdirectory)", clean)
	}

	// Reject SystemRoot / Windows directory and any subpath beneath it.
	sysRoots := []string{`C:\Windows`}
	if kf, err := windows.KnownFolderPath(windows.FOLDERID_Windows, 0); err == nil && strings.TrimSpace(kf) != "" {
		sysRoots = append(sysRoots, filepath.Clean(kf))
	}
	if sd := strings.TrimSpace(os.Getenv("SystemDrive")); len(sd) == 2 && sd[1] == ':' {
		sysRoots = append(sysRoots, sd+`\Windows`)
	}
	for _, envName := range []string{"SystemRoot", "WINDIR"} {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			sysRoots = append(sysRoots, filepath.Clean(v))
		}
	}
	for _, sr := range sysRoots {
		if isSameOrSubpathWin(clean, sr) {
			return fmt.Errorf("refusing Windows system directory as service dataDir: %s", clean)
		}
	}

	// Reject exact critical shared OS / user root directories (must be a dedicated subdirectory).
	sharedRoots := []string{
		`C:\ProgramData`,
		`C:\Program Files`,
		`C:\Program Files (x86)`,
		`C:\Users`,
		`C:\Users\Public`,
		`C:\PerfLogs`,
		`C:\Recovery`,
	}
	for _, folderID := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_ProgramData,
		windows.FOLDERID_ProgramFiles,
		windows.FOLDERID_ProgramFilesX86,
		windows.FOLDERID_UserProfiles,
		windows.FOLDERID_Public,
	} {
		if kf, err := windows.KnownFolderPath(folderID, 0); err == nil && strings.TrimSpace(kf) != "" {
			sharedRoots = append(sharedRoots, filepath.Clean(kf))
		}
	}
	if sd := strings.TrimSpace(os.Getenv("SystemDrive")); len(sd) == 2 && sd[1] == ':' {
		sharedRoots = append(sharedRoots,
			sd+`\ProgramData`,
			sd+`\Program Files`,
			sd+`\Program Files (x86)`,
			sd+`\Users`,
			sd+`\Users\Public`,
			sd+`\PerfLogs`,
			sd+`\Recovery`,
		)
	}
	for _, envName := range []string{
		"ProgramData",
		"ProgramFiles",
		"ProgramFiles(x86)",
		"ProgramW6432",
		"LOCALAPPDATA",
		"APPDATA",
		"TEMP",
		"TMP",
		"USERPROFILE",
		"PUBLIC",
	} {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			sharedRoots = append(sharedRoots, filepath.Clean(v))
		}
	}
	if td := strings.TrimSpace(os.TempDir()); td != "" {
		sharedRoots = append(sharedRoots, filepath.Clean(td))
	}
	for _, sr := range sharedRoots {
		if sr == "" {
			continue
		}
		if strings.EqualFold(clean, filepath.Clean(sr)) {
			return fmt.Errorf("refusing critical shared OS/user root directory as service dataDir: %s (use a dedicated subdirectory)", clean)
		}
	}
	return nil
}

// verifyAndHardenServiceDataDir verifies fixed local drive, canonical long path, ancestor ACLs,
// pre-existing owner trust, and reparse points BEFORE mutating anything, then creates/hardens
// protected SYSTEM/Administrators-only DACLs on the managed NetworkHelper root, intermediate
// directories, dataDir, and existing child objects (with exclusive handles on files and reclaimed
// empty directories).
func verifyAndHardenServiceDataDir(dir string) error {
	abs, err := verifyWindowsFixedLocalPath(dir)
	if err != nil {
		return fmt.Errorf("validate service dataDir %s: %w", dir, err)
	}
	abs, err = expandAndRejectWindowsShortPath(abs)
	if err != nil {
		return fmt.Errorf("validate service dataDir %s: %w", dir, err)
	}
	if err := validateWindowsServiceDataDirPath(abs); err != nil {
		return fmt.Errorf("validate service dataDir %s: %w", dir, err)
	}
	topDown := windowsTopDownChain(abs)
	if len(topDown) == 0 {
		return fmt.Errorf("invalid service dataDir %s", dir)
	}

	// Step 1: Reject any existing reparse points or non-directories along the raw ancestor chain
	// BEFORE creating anything or resolving canonical paths.
	firstMissing := len(topDown)
	for i, p := range topDown {
		info, lerr := os.Lstat(p)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				if firstMissing == len(topDown) {
					firstMissing = i
				}
				continue
			}
			return fmt.Errorf("inspect service dataDir path %s: %w", p, lerr)
		}
		reparse, rerr := hasReparsePoint(p)
		if rerr != nil {
			return fmt.Errorf("check reparse point on %s: %w", p, rerr)
		}
		if reparse || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing reparse point / symlink in service dataDir path: %s", p)
		}
		if !info.IsDir() {
			return fmt.Errorf("service dataDir ancestor %s is not a directory", p)
		}
	}

	// Step 2: Partition into existing ancestors above our managed subtree vs directories we reclaim/harden.
	programData := windowsProgramDataDir()
	managedProgramDataRoot := filepath.Join(programData, "NetworkHelper")

	hardenStart := firstMissing
	if hardenStart >= len(topDown) {
		hardenStart = len(topDown) - 1
	}
	if isSameOrSubpathWin(abs, managedProgramDataRoot) {
		for i, p := range topDown {
			if strings.EqualFold(filepath.Clean(p), filepath.Clean(managedProgramDataRoot)) {
				hardenStart = i
				break
			}
		}
	}

	// Step 3: Verify the fixed volume root and existing ancestors above the hardened root BEFORE
	// creating or mutating anything.
	volRoot := filepath.VolumeName(abs) + `\`
	if err := verifyWindowsSharedRootAncestor(volRoot); err != nil {
		return err
	}
	for i := 0; i < hardenStart; i++ {
		p := topDown[i]
		if strings.EqualFold(filepath.Clean(p), filepath.Clean(programData)) {
			if err := verifyWindowsSharedRootAncestor(p); err != nil {
				return err
			}
		} else {
			if err := verifyWindowsPathSecurity(p, true); err != nil {
				return err
			}
		}
	}

	// Step 3.5: Open and verify ownership of every pre-existing directory from hardenStart down
	// to abs (keeping handles open to eliminate close/reopen TOCTOU before hardening), AND inspect
	// every pre-existing child inside abs BEFORE mutating anything. Never reclaim any non-privileged
	// pre-existing directory in place, even when empty.
	heldHandles := make([]windows.Handle, len(topDown))
	for i := range heldHandles {
		heldHandles[i] = windows.InvalidHandle
	}
	defer func() {
		for _, h := range heldHandles {
			if h != windows.InvalidHandle {
				_ = windows.CloseHandle(h)
			}
		}
	}()
	for i := hardenStart; i < firstMissing && i < len(topDown); i++ {
		p := topDown[i]
		h, perr := openAndInspectPreExistingWindowsDir(p)
		if perr != nil {
			return perr
		}
		heldHandles[i] = h
	}
	if firstMissing == len(topDown) {
		if err := inspectPreExistingWindowsTree(abs, 0); err != nil {
			return err
		}
	}

	dirSD, err := windows.SecurityDescriptorFromString(windowsServiceDirSDDL)
	if err != nil {
		return fmt.Errorf("parse service dir SDDL: %w", err)
	}
	dirDACL, _, err := dirSD.DACL()
	if err != nil {
		return fmt.Errorf("extract service dir DACL: %w", err)
	}
	fileSD, err := windows.SecurityDescriptorFromString(windowsServiceFileSDDL)
	if err != nil {
		return fmt.Errorf("parse service file SDDL: %w", err)
	}
	fileDACL, _, err := fileSD.DACL()
	if err != nil {
		return fmt.Errorf("extract service file DACL: %w", err)
	}
	adminSID, err := windows.StringToSid("S-1-5-32-544")
	if err != nil {
		return fmt.Errorf("parse Administrators SID: %w", err)
	}

	// Step 4: Harden pre-existing directories via their retained handles and create/harden missing
	// directories exclusively top-down with windowsServiceDirSDDL SecurityAttributes.
	for i := hardenStart; i < len(topDown); i++ {
		p := topDown[i]
		if heldHandles[i] != windows.InvalidHandle {
			h := heldHandles[i]
			if err := hardenAndVerifyWindowsHandle(h, p, "service dataDir", adminSID, dirDACL); err != nil {
				return err
			}
			_ = windows.CloseHandle(h)
			heldHandles[i] = windows.InvalidHandle
			continue
		}
		if err := createProtectedWindowsDirExclusive(p, dirSD); err != nil {
			return fmt.Errorf("create service dataDir %s: %w", p, err)
		}
		if err := hardenWindowsDir(p, adminSID, dirDACL); err != nil {
			return err
		}
	}

	// Step 5: Harden all existing child directories and regular files under abs (rejecting reparse points & hardlinks).
	if err := hardenWindowsTree(abs, adminSID, dirDACL, fileDACL, 0); err != nil {
		return err
	}

	// Step 6: Confirm canonical path matches abs (proving no reparse redirection occurred).
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return fmt.Errorf("resolve canonical service dataDir %s: %w", abs, err)
	}
	if !strings.EqualFold(filepath.Clean(realPath), abs) {
		return fmt.Errorf("refusing redirected service dataDir %s -> %s", abs, realPath)
	}
	return nil
}

func validateServiceControlIPC(ipc string) error {
	trimmed := strings.TrimSpace(ipc)
	if trimmed == "" {
		return nil
	}
	if err := ValidateWindowsTaskArg("controlIPC", trimmed); err != nil {
		return err
	}
	if !strings.HasPrefix(strings.ToLower(trimmed), `\\.\pipe\`) {
		return fmt.Errorf("invalid Windows service controlIPC %q (must start with \\\\.\\pipe\\)", ipc)
	}
	name := trimmed[len(`\\.\pipe\`):]
	if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("unsafe Windows service controlIPC pipe name %q", ipc)
	}
	return nil
}

func prepareElevatedDetachedDataDir(dir string) (string, error) {
	abs, err := verifyWindowsFixedLocalPath(dir)
	if err != nil {
		return "", fmt.Errorf("validate elevated dataDir %s: %w", dir, err)
	}
	abs, err = expandAndRejectWindowsShortPath(abs)
	if err != nil {
		return "", fmt.Errorf("validate elevated dataDir %s: %w", dir, err)
	}
	if err := verifyAndHardenServiceDataDir(abs); err != nil {
		return "", err
	}
	return abs, nil
}

func verifyServiceBinarySafe(binPath string) error {
	abs, err := verifyWindowsFixedLocalPath(binPath)
	if err != nil {
		return fmt.Errorf("validate core binary path %s: %w", binPath, err)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return fmt.Errorf("stat core binary %s: %w", abs, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("core binary %s must be a regular non-symlink file", abs)
	}
	volRoot := filepath.VolumeName(abs) + `\`
	if err := verifyWindowsSharedRootAncestor(volRoot); err != nil {
		return err
	}
	for _, p := range windowsAncestorChain(abs) {
		if err := verifyWindowsPathSecurity(p, true); err != nil {
			return err
		}
	}
	return nil
}
