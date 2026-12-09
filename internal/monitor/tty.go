package monitor

import (
	"fmt"
	"io"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

const (
	seqAltScreenEnter = "\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H"
	seqAltScreenLeave = "\x1b[?25h\x1b[?1049l"
	seqMouseEnable    = "\x1b[?1000h\x1b[?1006h"
	seqMouseDisable   = "\x1b[?1006l\x1b[?1000l"
)

// IsTTY reports whether f refers to an interactive terminal device.
func IsTTY(f *os.File) bool {
	if f == nil {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), ioctlReadTermios)
	return err == nil
}

// TTY manages raw-mode terminal state, alternate screen, SGR mouse mode,
// and guaranteed restoration on suspend, exit, signal, or panic.
type TTY struct {
	in  *os.File
	out *os.File

	mu      sync.Mutex
	orig    *unix.Termios
	raw     bool
	alt     bool
	mouseOn bool
}

// NewTTY constructs a TTY controller bound to in and out.
func NewTTY(in, out *os.File) (*TTY, error) {
	if !IsTTY(in) || !IsTTY(out) {
		return nil, fmt.Errorf("taimux top requires an interactive terminal (TTY)")
	}
	return &TTY{in: in, out: out}, nil
}

// Size returns the current terminal width and height in cells.
func (t *TTY) Size() (int, int, error) {
	ws, err := unix.IoctlGetWinsize(int(t.out.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, err
	}
	cols, rows := int(ws.Col), int(ws.Row)
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	return cols, rows, nil
}

// Enter enables raw mode, alternate screen, hidden cursor, and SGR mouse tracking.
func (t *TTY) Enter() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.raw {
		orig, err := unix.IoctlGetTermios(int(t.in.Fd()), ioctlReadTermios)
		if err != nil {
			return fmt.Errorf("read termios: %w", err)
		}
		raw := *orig
		raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
		raw.Oflag &^= unix.OPOST
		raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
		raw.Cflag &^= unix.CSIZE | unix.PARENB
		raw.Cflag |= unix.CS8
		raw.Cc[unix.VMIN] = 1
		raw.Cc[unix.VTIME] = 0
		if err := unix.IoctlSetTermios(int(t.in.Fd()), ioctlWriteTermios, &raw); err != nil {
			return fmt.Errorf("set raw termios: %w", err)
		}
		t.orig = orig
		t.raw = true
	}
	if !t.alt {
		_, _ = io.WriteString(t.out, seqAltScreenEnter)
		t.alt = true
	}
	if !t.mouseOn {
		_, _ = io.WriteString(t.out, seqMouseEnable)
		t.mouseOn = true
	}
	return nil
}

// Restore disables mouse tracking, exits alternate screen, shows cursor, and
// restores the saved termios state. Safe to call multiple times.
func (t *TTY) Restore() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.mouseOn {
		_, _ = io.WriteString(t.out, seqMouseDisable)
		t.mouseOn = false
	}
	if t.alt {
		_, _ = io.WriteString(t.out, seqAltScreenLeave)
		t.alt = false
	}
	var firstErr error
	if t.raw && t.orig != nil {
		if err := unix.IoctlSetTermios(int(t.in.Fd()), ioctlWriteTermios, t.orig); err != nil {
			firstErr = err
		}
		t.raw = false
	}
	return firstErr
}

// Write writes rendered bytes directly to the terminal output.
func (t *TTY) Write(p []byte) (int, error) {
	return t.out.Write(p)
}
