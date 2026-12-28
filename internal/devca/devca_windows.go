//go:build windows

package devca

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	wmSettingChange = 0x001A
	hwndBroadcast   = uintptr(0xFFFF)
	smtoAbortIfHung = 0x0002
)

var (
	user32DLL             = windows.NewLazySystemDLL("user32.dll")
	procSendMessageTimout = user32DLL.NewProc("SendMessageTimeoutW")
)

type windowsRegistryEnvStore struct{}

func defaultPlatformEnvStore(_ func() (string, error)) EnvStore {
	return windowsRegistryEnvStore{}
}

func broadcastEnvironmentChange() {
	envPtr, err := syscall.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	var result uintptr
	_, _, _ = procSendMessageTimout.Call(
		hwndBroadcast,
		wmSettingChange,
		0,
		uintptr(unsafe.Pointer(envPtr)),
		smtoAbortIfHung,
		2000,
		uintptr(unsafe.Pointer(&result)),
	)
}

func (windowsRegistryEnvStore) Read(names []string) (map[string]string, error) {
	out := make(map[string]string, len(names))
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return out, nil
		}
		return nil, fmt.Errorf("open HKCU\\Environment: %w", err)
	}
	defer k.Close()

	for _, name := range names {
		val, _, gerr := k.GetStringValue(name)
		if gerr != nil {
			if errors.Is(gerr, registry.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("read HKCU\\Environment\\%s: %w", name, gerr)
		}
		out[name] = strings.TrimSpace(val)
	}
	return out, nil
}

func (windowsRegistryEnvStore) Apply(vars map[string]string) ([]string, error) {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return nil, fmt.Errorf("open HKCU\\Environment for write: %w", err)
	}
	defer k.Close()

	keys := make([]string, 0, len(vars))
	for name := range vars {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		val := strings.TrimSpace(vars[name])
		if val == "" {
			continue
		}
		if strings.ContainsAny(val, "\r\n\x00") {
			return nil, fmt.Errorf("invalid environment value for %s: contains control characters", name)
		}
		cur, _, err := k.GetStringValue(name)
		if err != nil && !errors.Is(err, registry.ErrNotExist) {
			return nil, fmt.Errorf("read HKCU\\Environment\\%s: %w", name, err)
		}
		if err == nil && !strings.EqualFold(strings.TrimSpace(cur), val) {
			return nil, fmt.Errorf("refusing to overwrite existing %s in HKCU\\Environment", name)
		}
	}
	for _, name := range keys {
		val := strings.TrimSpace(vars[name])
		if val == "" {
			continue
		}
		if serr := k.SetStringValue(name, val); serr != nil {
			return nil, fmt.Errorf("write HKCU\\Environment\\%s: %w", name, serr)
		}
	}
	broadcastEnvironmentChange()
	return []string{`HKCU\Environment`}, nil
}

func (windowsRegistryEnvStore) Remove(names []string, expectedPath string, samePath func(a, b string) bool) (removed []string, preserved []string, targets []string, err error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil, nil, nil, nil
		}
		return nil, nil, nil, fmt.Errorf("open HKCU\\Environment: %w", err)
	}
	defer k.Close()

	for _, name := range names {
		cur, _, gerr := k.GetStringValue(name)
		if gerr != nil {
			if errors.Is(gerr, registry.ErrNotExist) {
				continue
			}
			return nil, nil, nil, fmt.Errorf("read HKCU\\Environment\\%s: %w", name, gerr)
		}
		cur = strings.TrimSpace(cur)
		if cur == "" {
			continue
		}
		isManaged := expectedPath == "" || (samePath != nil && samePath(cur, expectedPath)) || strings.EqualFold(cur, expectedPath)
		if !isManaged {
			preserved = append(preserved, name)
			continue
		}
		if derr := k.DeleteValue(name); derr != nil && !errors.Is(derr, registry.ErrNotExist) {
			return nil, nil, nil, fmt.Errorf("delete HKCU\\Environment\\%s: %w", name, derr)
		}
		removed = append(removed, name)
	}
	sort.Strings(removed)
	sort.Strings(preserved)
	if len(removed) > 0 {
		broadcastEnvironmentChange()
		targets = []string{`HKCU\Environment`}
	}
	return removed, preserved, targets, nil
}
