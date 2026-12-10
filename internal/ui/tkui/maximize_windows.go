//go:build windows

package tkui

import (
	"os"
	"strings"
	"syscall"
	"unsafe"
)

var (
	user32                       = syscall.NewLazyDLL("user32.dll")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procShowWindow               = user32.NewProc("ShowWindow")
)

const swMaximize = 3

var enumMaximize = syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
	var pid uint32
	procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != uint32(os.Getpid()) {
		return 1
	}
	var buf [256]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	title := syscall.UTF16ToString(buf[:n])
	if strings.HasPrefix(title, "TinyAgent") {
		procShowWindow.Call(hwnd, swMaximize)
		return 0
	}
	return 1
})

func maximizeWindow() {
	procEnumWindows.Call(enumMaximize, 0)
}
