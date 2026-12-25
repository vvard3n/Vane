//go:build windows

package sysproxy

import (
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	winInternetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	winProxyEnableName     = "ProxyEnable"
	winProxyServerName     = "ProxyServer"
	winProxyOverrideName   = "ProxyOverride"

	internetOptionRefresh         = 37
	internetOptionSettingsChanged = 39

	extraHasEnable   = "has_enable"
	extraHasServer   = "has_server"
	extraHasOverride = "has_override"
	extraServerRaw   = "server_raw"
	extraOverrideRaw = "override_raw"
)

var (
	modAdvapi32            = syscall.NewLazyDLL("advapi32.dll")
	procRegSetValueExW     = modAdvapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW    = modAdvapi32.NewProc("RegDeleteValueW")
	modWininet             = syscall.NewLazyDLL("wininet.dll")
	procInternetSetOptionW = modWininet.NewProc("InternetSetOptionW")
)

type windowsBackend struct{}

func newPlatformBackend() Backend {
	return &windowsBackend{}
}

func (b *windowsBackend) Apply(target Target) (Snapshot, error) {
	k, err := openInternetSettingsKey()
	if err != nil {
		return Snapshot{}, err
	}
	defer func() { _ = syscall.RegCloseKey(k) }()

	svc := readWindowsSnapshot(k)
	if err := writeWindowsTarget(k, target); err != nil {
		_ = restoreWindowsSnapshot(k, svc)
		notifyWinInet()
		return Snapshot{}, err
	}
	notifyWinInet()
	return Snapshot{Services: []ServiceSnapshot{svc}}, nil
}

func (b *windowsBackend) Update(_ []string, target Target) error {
	k, err := openInternetSettingsKey()
	if err != nil {
		return err
	}
	defer func() { _ = syscall.RegCloseKey(k) }()

	if err := writeWindowsTarget(k, target); err != nil {
		return err
	}
	notifyWinInet()
	return nil
}

func (b *windowsBackend) Restore(snap Snapshot) error {
	if len(snap.Services) == 0 {
		return nil
	}
	k, err := openInternetSettingsKey()
	if err != nil {
		return err
	}
	defer func() { _ = syscall.RegCloseKey(k) }()

	err = restoreWindowsSnapshot(k, snap.Services[0])
	notifyWinInet()
	return err
}

func openInternetSettingsKey() (syscall.Handle, error) {
	pathPtr, err := syscall.UTF16PtrFromString(winInternetSettingsKey)
	if err != nil {
		return 0, err
	}
	var handle syscall.Handle
	access := uint32(syscall.KEY_QUERY_VALUE | syscall.KEY_SET_VALUE)
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, pathPtr, 0, access, &handle); err != nil {
		return 0, fmt.Errorf("open HKCU Internet Settings: %w", err)
	}
	return handle, nil
}

func readWindowsSnapshot(k syscall.Handle) ServiceSnapshot {
	extra := make(map[string]string)
	svc := ServiceSnapshot{
		Service: "wininet",
		Extra:   extra,
	}

	if val, ok := queryRegDWORD(k, winProxyEnableName); ok {
		extra[extraHasEnable] = "1"
		svc.Web.Enabled = val != 0
	} else {
		extra[extraHasEnable] = "0"
	}

	if val, ok := queryRegString(k, winProxyServerName); ok {
		extra[extraHasServer] = "1"
		extra[extraServerRaw] = val
		svc.Web.Server = val
	} else {
		extra[extraHasServer] = "0"
	}

	if val, ok := queryRegString(k, winProxyOverrideName); ok {
		extra[extraHasOverride] = "1"
		extra[extraOverrideRaw] = val
	} else {
		extra[extraHasOverride] = "0"
	}

	return svc
}

func writeWindowsTarget(k syscall.Handle, target Target) error {
	serverVal := formatWindowsProxyServer(target.Host, target.Port)
	overrideVal := formatWindowsBypass(target.Bypass)

	if err := setRegString(k, winProxyServerName, serverVal); err != nil {
		return err
	}
	if err := setRegString(k, winProxyOverrideName, overrideVal); err != nil {
		return err
	}
	return setRegDWORD(k, winProxyEnableName, 1)
}

func restoreWindowsSnapshot(k syscall.Handle, svc ServiceSnapshot) error {
	var firstErr error
	capture := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	if svc.Extra[extraHasEnable] == "1" {
		var en uint32
		if svc.Web.Enabled {
			en = 1
		}
		capture(setRegDWORD(k, winProxyEnableName, en))
	} else {
		capture(deleteRegValue(k, winProxyEnableName))
	}

	if svc.Extra[extraHasServer] == "1" {
		capture(setRegString(k, winProxyServerName, svc.Extra[extraServerRaw]))
	} else {
		capture(deleteRegValue(k, winProxyServerName))
	}

	if svc.Extra[extraHasOverride] == "1" {
		capture(setRegString(k, winProxyOverrideName, svc.Extra[extraOverrideRaw]))
	} else {
		capture(deleteRegValue(k, winProxyOverrideName))
	}

	return firstErr
}

func queryRegDWORD(k syscall.Handle, name string) (uint32, bool) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false
	}
	var typ uint32
	var buf [4]byte
	n := uint32(len(buf))
	if err := syscall.RegQueryValueEx(k, namePtr, nil, &typ, &buf[0], &n); err != nil {
		return 0, false
	}
	if typ != syscall.REG_DWORD || n < 4 {
		return 0, false
	}
	return binary.LittleEndian.Uint32(buf[:]), true
}

func queryRegString(k syscall.Handle, name string) (string, bool) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", false
	}
	var typ uint32
	var n uint32
	if err := syscall.RegQueryValueEx(k, namePtr, nil, &typ, nil, &n); err != nil {
		return "", false
	}
	if typ != syscall.REG_SZ && typ != syscall.REG_EXPAND_SZ {
		return "", false
	}
	if n == 0 {
		return "", true
	}
	buf := make([]uint16, (n+1)/2)
	if err := syscall.RegQueryValueEx(k, namePtr, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n); err != nil {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

func setRegDWORD(k syscall.Handle, name string, val uint32) error {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	r1, _, _ := procRegSetValueExW.Call(
		uintptr(k),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		syscall.REG_DWORD,
		uintptr(unsafe.Pointer(&val)),
		4,
	)
	if r1 != 0 {
		return fmt.Errorf("RegSetValueExW(%s): %w", name, syscall.Errno(r1))
	}
	return nil
}

func setRegString(k syscall.Handle, name, val string) error {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	utf16Val, err := syscall.UTF16FromString(val)
	if err != nil {
		return err
	}
	byteLen := uint32(len(utf16Val) * 2)
	r1, _, _ := procRegSetValueExW.Call(
		uintptr(k),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		syscall.REG_SZ,
		uintptr(unsafe.Pointer(&utf16Val[0])),
		uintptr(byteLen),
	)
	if r1 != 0 {
		return fmt.Errorf("RegSetValueExW(%s): %w", name, syscall.Errno(r1))
	}
	return nil
}

func deleteRegValue(k syscall.Handle, name string) error {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	r1, _, _ := procRegDeleteValueW.Call(uintptr(k), uintptr(unsafe.Pointer(namePtr)))
	if r1 != 0 && !errors.Is(syscall.Errno(r1), syscall.ERROR_FILE_NOT_FOUND) {
		return fmt.Errorf("RegDeleteValueW(%s): %w", name, syscall.Errno(r1))
	}
	return nil
}

func notifyWinInet() {
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionSettingsChanged, 0, 0)
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionRefresh, 0, 0)
}
