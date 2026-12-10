//go:build windows

package app

import (
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	rfUser32               = syscall.NewLazyDLL("user32.dll")
	rfGdi32                = syscall.NewLazyDLL("gdi32.dll")
	rfKernel32             = syscall.NewLazyDLL("kernel32.dll")
	rfProcGetDC            = rfUser32.NewProc("GetDC")
	rfProcReleaseDC        = rfUser32.NewProc("ReleaseDC")
	rfProcEnumFontFamilies = rfGdi32.NewProc("EnumFontFamiliesExW")
	rfProcCopyMemory       = rfKernel32.NewProc("RtlMoveMemory")

	rfEnumMu   sync.Mutex
	rfEnumSeen map[string]string
)

type rfLogFontW struct {
	Height         int32
	Width          int32
	Escapement     int32
	Orientation    int32
	Weight         int32
	Italic         byte
	Underline      byte
	StrikeOut      byte
	CharSet        byte
	OutPrecision   byte
	ClipPrecision  byte
	Quality        byte
	PitchAndFamily byte
	FaceName       [32]uint16
}

var rfEnumFontCallback = syscall.NewCallback(func(lpelfe, _ uintptr, _ uint32, _ uintptr) uintptr {
	if lpelfe == 0 || rfEnumSeen == nil {
		return 1
	}
	var lf rfLogFontW
	_, _, _ = rfProcCopyMemory.Call(uintptr(unsafe.Pointer(&lf)), lpelfe, unsafe.Sizeof(lf))
	name := strings.TrimSpace(syscall.UTF16ToString(lf.FaceName[:]))
	if name == "" || strings.HasPrefix(name, "@") {
		return 1
	}
	key := strings.ToLower(name)
	if _, ok := rfEnumSeen[key]; !ok {
		rfEnumSeen[key] = name
	}
	return 1
})

func listSystemFontFamilies() []string {
	hdc, _, _ := rfProcGetDC.Call(0)
	if hdc == 0 {
		return nil
	}
	defer rfProcReleaseDC.Call(0, hdc)

	var lf rfLogFontW
	lf.CharSet = 1 // DEFAULT_CHARSET

	rfEnumMu.Lock()
	rfEnumSeen = make(map[string]string, 128)
	_, _, _ = rfProcEnumFontFamilies.Call(
		hdc,
		uintptr(unsafe.Pointer(&lf)),
		rfEnumFontCallback,
		0,
		0,
	)
	out := make([]string, 0, len(rfEnumSeen))
	for _, name := range rfEnumSeen {
		out = append(out, name)
	}
	rfEnumSeen = nil
	rfEnumMu.Unlock()
	return out
}
