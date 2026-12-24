//go:build windows

package core

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dpapiProtect / dpapiUnprotect use CryptProtectData for the current Windows
// user without extra entropy – the same as .NET's ProtectedData with
// DataProtectionScope.CurrentUser, so proxkube Desktop and the engine read
// each other's files.
func dpapiProtect(plain []byte) ([]byte, error) {
	var in, out windows.DataBlob
	if len(plain) > 0 {
		in = windows.DataBlob{Size: uint32(len(plain)), Data: &plain[0]}
	}
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, fmt.Errorf("DPAPI encrypt: %w", err)
	}
	return takeBlob(&out), nil
}

func dpapiUnprotect(blob []byte) ([]byte, error) {
	if len(blob) == 0 {
		return nil, fmt.Errorf("DPAPI decrypt: empty data")
	}
	in := windows.DataBlob{Size: uint32(len(blob)), Data: &blob[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, fmt.Errorf("DPAPI decrypt (other Windows user or PC?): %w", err)
	}
	return takeBlob(&out), nil
}

func takeBlob(b *windows.DataBlob) []byte {
	if b.Data == nil {
		return nil
	}
	defer func() { _, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(b.Data))) }()
	return append([]byte(nil), unsafe.Slice(b.Data, b.Size)...)
}
