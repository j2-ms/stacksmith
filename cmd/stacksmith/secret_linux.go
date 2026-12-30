package main

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"unsafe"
)

// Linux has consecutive TCSETS, TCSETSW and TCSETSF ioctls. Go's syscall
// package exposes only TCSETS. TCSETSF also discards queued terminal input.
const setAndFlush = syscall.TCSETS + 2

func terminalAttributes(fd, request uintptr, attrs *syscall.Termios) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(unsafe.Pointer(attrs)))
	if errno != 0 {
		return errno
	}
	return nil
}

func (g *guide) freshDecision() error {
	fd := os.Stdin.Fd()
	var attrs syscall.Termios
	// Flush both layers. A paste can span the Go reader and the tty queue.
	if _, err := g.input.Discard(g.input.Buffered()); err != nil || terminalAttributes(fd, syscall.TCGETS, &attrs) != nil ||
		attrs.Lflag&syscall.ICANON == 0 || terminalAttributes(fd, setAndFlush, &attrs) != nil {
		return errors.New("cannot confirm a fresh terminal decision")
	}
	return nil
}

// Only prompt after confirming echo is off. Keep canonical line editing,
// discard pending input and restore settings even on cancellation.
func (g *guide) hiddenInput() (answer string, err error) {
	unavailable := errors.New("cannot confirm hidden terminal input. Use a private Cloudflare token file")
	fd := os.Stdin.Fd()
	var before, actual syscall.Termios
	if g.input.Buffered() != 0 || terminalAttributes(fd, syscall.TCGETS, &before) != nil || before.Lflag&syscall.ICANON == 0 {
		return "", unavailable
	}
	reader := *g
	ctx, stop := signal.NotifyContext(g.ctx, syscall.SIGQUIT, syscall.SIGTSTP)
	defer stop()
	reader.ctx = ctx
	hidden := before
	hidden.Lflag &^= syscall.ECHO | syscall.ECHONL
	if terminalAttributes(fd, setAndFlush, &hidden) != nil {
		return "", unavailable
	}
	defer func() {
		if terminalAttributes(fd, setAndFlush, &before) != nil {
			_ = terminalAttributes(fd, syscall.TCSETS, &before)
			answer, err = "", errors.New("could not restore terminal settings. Reconnect before continuing")
		}
		fmt.Fprintln(g.p.out)
	}()
	if terminalAttributes(fd, syscall.TCGETS, &actual) != nil || actual.Lflag&(syscall.ECHO|syscall.ECHONL) != 0 {
		return "", unavailable
	}
	return reader.read("Cloudflare token or protected file path (hidden)")
}
