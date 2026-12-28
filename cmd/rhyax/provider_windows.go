package main

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

const canSaveProvider = true

// DPAPI uses the signed-in Windows user's key, with no machine-wide scope.
func sealProvider(b []byte, open bool) ([]byte, error) {
	if len(b) == 0 {
		return nil, errors.New("empty profile")
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	var err error
	if open {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	raw := unsafe.Slice(out.Data, out.Size)
	defer clear(raw)
	return append([]byte(nil), raw...), nil
}
