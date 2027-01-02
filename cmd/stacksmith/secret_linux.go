package main

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"unsafe"
)

// syscall omits TCSETSF and, on amd64, TCFLSH. These are the Linux
// ioctl numbers on the supported amd64 and arm64 hosts.
const (
	setAndFlush = syscall.TCSETS + 2
	flushInput  = 0x540b
)

func terminalAttributes(fd, request uintptr, attrs *syscall.Termios) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(unsafe.Pointer(attrs)))
	if errno != 0 {
		return errno
	}
	return nil
}

// TCSETSF clears the line discipline, but a PTY write may still be in
// the driver's input queue. Flush that queue too, in particular while
// echo is still off after a signal interrupts a partial secret.
func freshAttributes(fd uintptr, attrs *syscall.Termios) error {
	for {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, flushInput, syscall.TCIFLUSH)
		if errno == syscall.EINTR {
			continue
		}
		if errno != 0 {
			return errno
		}
		return terminalAttributes(fd, setAndFlush, attrs)
	}
}

func (g *guide) freshDecision() error {
	fd := os.Stdin.Fd()
	var attrs syscall.Termios
	// Flush both layers. A paste can span the Go reader and the tty queue.
	if _, err := g.input.Discard(g.input.Buffered()); err != nil || terminalAttributes(fd, syscall.TCGETS, &attrs) != nil ||
		attrs.Lflag&syscall.ICANON == 0 || freshAttributes(fd, &attrs) != nil {
		return errors.New("cannot confirm a fresh terminal decision")
	}
	return nil
}

// Only prompt after confirming echo is off. Keep canonical line editing,
// discard pending input and restore settings even on cancellation.
func (g *guide) hiddenInput(label string) (answer string, err error) {
	fd := os.Stdin.Fd()
	var before, actual syscall.Termios
	if g.input.Buffered() != 0 || terminalAttributes(fd, syscall.TCGETS, &before) != nil || before.Lflag&syscall.ICANON == 0 {
		return "", errHiddenUnavailable
	}
	reader := *g
	ctx, stop := signal.NotifyContext(g.ctx, syscall.SIGQUIT, syscall.SIGTSTP)
	defer stop()
	reader.ctx = ctx
	hidden := before
	hidden.Lflag &^= syscall.ECHO | syscall.ECHONL
	if freshAttributes(fd, &hidden) != nil {
		return "", errHiddenUnavailable
	}
	defer func() {
		if freshAttributes(fd, &before) != nil {
			if terminalAttributes(fd, setAndFlush, &before) != nil {
				_ = terminalAttributes(fd, syscall.TCSETS, &before)
			}
			answer, err = "", errTerminalRestore
		}
		fmt.Fprintln(g.p.out)
	}()
	if terminalAttributes(fd, syscall.TCGETS, &actual) != nil || actual.Lflag&(syscall.ECHO|syscall.ECHONL) != 0 {
		return "", errHiddenUnavailable
	}
	return reader.exactLine(label+" (hidden)", false)
}
