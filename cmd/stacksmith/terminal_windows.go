package main

import (
	"os"
	"syscall"
	"unsafe"
)

var screenInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleScreenBufferInfo")

func terminalSize(f *os.File) (width int, tty, ansi bool) {
	var mode uint32
	if syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) != nil {
		return 0, false, false
	}
	// The input console has a mode but no screen buffer. Measure output only.
	var info struct {
		size, cursor             [2]int16
		attributes               uint16
		left, top, right, bottom int16
		maximum                  [2]int16
	}
	if ok, _, _ := screenInfo.Call(f.Fd(), uintptr(unsafe.Pointer(&info))); ok != 0 {
		width = int(info.right - info.left + 1)
	}
	const virtualTerminalProcessing = 4
	return width, true, mode&virtualTerminalProcessing != 0
}
