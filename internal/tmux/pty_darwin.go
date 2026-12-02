//go:build darwin

package tmux

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	ioctlReadTermios  = unix.TIOCGETA
	ioctlWriteTermios = unix.TIOCSETA
)

func openPTY() (*os.File, *os.File, error) {
	ptm, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, ptm.Fd(), uintptr(unix.TIOCPTYGRANT), 0); errno != 0 {
		_ = ptm.Close()
		return nil, nil, fmt.Errorf("grantpt: %w", errno)
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, ptm.Fd(), uintptr(unix.TIOCPTYUNLK), 0); errno != 0 {
		_ = ptm.Close()
		return nil, nil, fmt.Errorf("unlockpt: %w", errno)
	}
	var nameBuf [128]byte
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, ptm.Fd(), uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&nameBuf[0]))); errno != 0 {
		_ = ptm.Close()
		return nil, nil, fmt.Errorf("ptsname: %w", errno)
	}
	n := 0
	for n < len(nameBuf) && nameBuf[n] != 0 {
		n++
	}
	slavePath := string(nameBuf[:n])
	pts, err := os.OpenFile(slavePath, os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		_ = ptm.Close()
		return nil, nil, fmt.Errorf("open pty slave %s: %w", slavePath, err)
	}
	return ptm, pts, nil
}
