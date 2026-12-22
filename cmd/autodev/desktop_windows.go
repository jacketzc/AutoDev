package main

import (
	"os"
	"os/exec"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var user32 = windows.NewLazySystemDLL("user32.dll")
var openInputDesktop = user32.NewProc("OpenInputDesktop")
var closeDesktop = user32.NewProc("CloseDesktop")
var objectInfo = user32.NewProc("GetUserObjectInformationW")

// Read the input desktop name without switching desktops or taking focus.
func desktopAvailable() bool {
	var session uint32
	if windows.ProcessIdToSessionId(uint32(os.Getpid()), &session) != nil || session == 0 || session != windows.WTSGetActiveConsoleSessionId() {
		return false
	}
	h, _, _ := openInputDesktop.Call(0, 0, 1) // DESKTOP_READOBJECTS
	if h == 0 {
		return false
	}
	defer closeDesktop.Call(h)
	var name [256]uint16
	var size uint32
	ok, _, _ := objectInfo.Call(h, 2, uintptr(unsafe.Pointer(&name[0])), unsafe.Sizeof(name), uintptr(unsafe.Pointer(&size)))
	return ok != 0 && strings.EqualFold(windows.UTF16ToString(name[:]), "Default")
}

func managedPID(_ *exec.Cmd, m managed) int {
	id, _ := windows.GetProcessId(m.child)
	return int(id)
}
