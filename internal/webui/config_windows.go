//go:build windows

package webui

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func writePrivateConfigAtomic(path string, data []byte) error {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to overwrite non-regular or symlink WebUI config %s", path)
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create WebUI config dir: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".webui-config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp WebUI config: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }

	// Apply a protected owner/SYSTEM/Administrators DACL before writing secret config bytes.
	if err := restrictWindowsFileACL(tmpName); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("restrict WebUI config ACL: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write temp WebUI config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("sync temp WebUI config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}

	fromPtr, err := windows.UTF16PtrFromString(tmpName)
	if err != nil {
		cleanup()
		return err
	}
	toPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		cleanup()
		return err
	}
	if err := windows.MoveFileEx(fromPtr, toPtr, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		cleanup()
		return fmt.Errorf("replace WebUI config: %w", err)
	}
	return nil
}

func restrictWindowsFileACL(path string) error {
	tok := windows.GetCurrentProcessToken()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return fmt.Errorf("query current user SID: %w", err)
	}
	userSID := tu.User.Sid.String()
	sddl := fmt.Sprintf("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;%s)", userSID)
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("parse SDDL: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("extract DACL: %w", err)
	}
	return windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		dacl,
		nil,
	)
}
