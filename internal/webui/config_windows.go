//go:build windows

package webui

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func currentUserPrivateSD() (*windows.SECURITY_DESCRIPTOR, error) {
	tok := windows.GetCurrentProcessToken()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("query current user SID: %w", err)
	}
	sddl := fmt.Sprintf("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;%s)", tu.User.Sid.String())
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, fmt.Errorf("parse SDDL: %w", err)
	}
	return sd, nil
}

func writePrivateConfigAtomic(path string, data []byte) error {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to overwrite non-regular or symlink WebUI config %s", path)
		}
	}
	if toPtrCheck, err := windows.UTF16PtrFromString(path); err == nil {
		if attrs, aerr := windows.GetFileAttributes(toPtrCheck); aerr == nil && attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return fmt.Errorf("refusing to overwrite reparse point WebUI config %s", path)
		}
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create WebUI config dir: %w", err)
	}

	sd, err := currentUserPrivateSD()
	if err != nil {
		return fmt.Errorf("build WebUI config ACL: %w", err)
	}
	sa := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}

	var rnd [12]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Errorf("generate temp config filename: %w", err)
	}
	tmpName := filepath.Join(dir, ".webui-config-"+hex.EncodeToString(rnd[:])+".tmp")
	tmpPtr, err := windows.UTF16PtrFromString(tmpName)
	if err != nil {
		return err
	}

	// Create the temp file atomically with a protected DACL from birth (zero TOCTOU window).
	h, err := windows.CreateFile(
		tmpPtr,
		windows.GENERIC_WRITE,
		0,
		sa,
		windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return fmt.Errorf("create temp WebUI config: %w", err)
	}
	tmp := os.NewFile(uintptr(h), tmpName)
	cleanup := func() { _ = os.Remove(tmpName) }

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

	toPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		cleanup()
		return err
	}
	if err := windows.MoveFileEx(tmpPtr, toPtr, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		cleanup()
		return fmt.Errorf("replace WebUI config: %w", err)
	}
	return nil
}

func tryConfigLock(f *os.File) (bool, error) {
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if err == windows.ERROR_LOCK_VIOLATION {
		return false, nil
	}
	return err == nil, err
}
