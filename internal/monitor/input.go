package monitor

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Key represents a decoded keyboard event.
type Key int

const (
	KeyNone Key = iota
	KeyRune
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyEnter
	KeyEsc
	KeyTab
	KeyBacktab
	KeyBackspace
	KeyCtrlC
	KeyCtrlK
	KeyPgUp
	KeyPgDn
	KeyHome
	KeyEnd
)

// MouseKind represents a decoded SGR mouse event.
type MouseKind int

const (
	MouseNone MouseKind = iota
	MousePress
	MouseRelease
	MouseWheelUp
	MouseWheelDown
)

// InputEvent is either a keyboard or SGR mouse event.
type InputEvent struct {
	Key         Key
	Rune        rune
	Mouse       MouseKind
	MouseButton int // 0=left, 1=middle, 2=right
	MouseCol    int // 0-based column
	MouseRow    int // 0-based row
}

// ParseInput decodes as many complete keyboard and SGR mouse events as possible
// from buf, returning the parsed events and the number of bytes consumed.
// Incomplete trailing escape sequences are left unconsumed for the next read.
func ParseInput(buf []byte) ([]InputEvent, int) {
	var events []InputEvent
	i := 0
	for i < len(buf) {
		b := buf[i]
		switch b {
		case 0x03: // Ctrl+C
			events = append(events, InputEvent{Key: KeyCtrlC})
			i++
		case 0x0b: // Ctrl+K
			events = append(events, InputEvent{Key: KeyCtrlK})
			i++
		case '\r', '\n':
			events = append(events, InputEvent{Key: KeyEnter})
			i++
		case '\t':
			events = append(events, InputEvent{Key: KeyTab})
			i++
		case 0x7f, 0x08:
			events = append(events, InputEvent{Key: KeyBackspace})
			i++
		case 0x1b:
			if i+1 >= len(buf) {
				// Standalone Esc (if caller flushed) vs incomplete sequence:
				// emit Esc when buffer only has 0x1b.
				events = append(events, InputEvent{Key: KeyEsc})
				i++
				continue
			}
			next := buf[i+1]
			if next == '[' {
				ev, consumed, incomplete := parseCSI(buf[i+2:])
				if incomplete {
					return events, i
				}
				if ev.Key != KeyNone || ev.Mouse != MouseNone {
					events = append(events, ev)
				}
				i += 2 + consumed
				continue
			}
			if next == 'O' {
				if i+2 >= len(buf) {
					return events, i
				}
				switch buf[i+2] {
				case 'A':
					events = append(events, InputEvent{Key: KeyUp})
				case 'B':
					events = append(events, InputEvent{Key: KeyDown})
				case 'C':
					events = append(events, InputEvent{Key: KeyRight})
				case 'D':
					events = append(events, InputEvent{Key: KeyLeft})
				case 'H':
					events = append(events, InputEvent{Key: KeyHome})
				case 'F':
					events = append(events, InputEvent{Key: KeyEnd})
				}
				i += 3
				continue
			}
			// Bare ESC followed by non-sequence byte.
			events = append(events, InputEvent{Key: KeyEsc})
			i++
		default:
			if b < 0x20 {
				// Ignore other control characters.
				i++
				continue
			}
			if !utf8.FullRune(buf[i:]) {
				return events, i
			}
			r, size := utf8.DecodeRune(buf[i:])
			if r != utf8.RuneError || size > 1 {
				events = append(events, InputEvent{Key: KeyRune, Rune: r})
			}
			i += size
		}
	}
	return events, i
}

// parseCSI parses the payload after "\x1b[".
func parseCSI(rest []byte) (InputEvent, int, bool) {
	// Find final byte in 0x40..0x7E.
	end := -1
	for j, b := range rest {
		if b >= 0x40 && b <= 0x7e {
			end = j
			break
		}
		if j > 32 {
			// Malformed overly long CSI; drop it.
			return InputEvent{}, j + 1, false
		}
	}
	if end < 0 {
		return InputEvent{}, 0, true
	}
	final := rest[end]
	params := string(rest[:end])
	consumed := end + 1

	// SGR mouse: "\x1b[<Cb;Cx;CyM" or "\x1b[<Cb;Cx;Cym"
	if strings.HasPrefix(params, "<") && (final == 'M' || final == 'm') {
		ev := parseSGRMouse(params[1:], final == 'm')
		return ev, consumed, false
	}

	switch final {
	case 'A':
		return InputEvent{Key: KeyUp}, consumed, false
	case 'B':
		return InputEvent{Key: KeyDown}, consumed, false
	case 'C':
		return InputEvent{Key: KeyRight}, consumed, false
	case 'D':
		return InputEvent{Key: KeyLeft}, consumed, false
	case 'H':
		return InputEvent{Key: KeyHome}, consumed, false
	case 'F':
		return InputEvent{Key: KeyEnd}, consumed, false
	case 'Z':
		return InputEvent{Key: KeyBacktab}, consumed, false
	case '~':
		switch params {
		case "1", "7":
			return InputEvent{Key: KeyHome}, consumed, false
		case "4", "8":
			return InputEvent{Key: KeyEnd}, consumed, false
		case "5":
			return InputEvent{Key: KeyPgUp}, consumed, false
		case "6":
			return InputEvent{Key: KeyPgDn}, consumed, false
		}
	}
	// Silently ignore unrecognized CSI sequences.
	return InputEvent{}, consumed, false
}

func parseSGRMouse(paramStr string, isRelease bool) InputEvent {
	parts := strings.Split(paramStr, ";")
	if len(parts) != 3 {
		return InputEvent{}
	}
	cb, err1 := strconv.Atoi(parts[0])
	cx, err2 := strconv.Atoi(parts[1])
	cy, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || cx < 1 || cy < 1 {
		return InputEvent{}
	}
	col, row := cx-1, cy-1

	// Wheel events have bit 6 (64) set.
	if cb&64 != 0 {
		if cb&1 == 0 {
			return InputEvent{Mouse: MouseWheelUp, MouseCol: col, MouseRow: row}
		}
		return InputEvent{Mouse: MouseWheelDown, MouseCol: col, MouseRow: row}
	}
	// Motion-only events (bit 5 = 32) are ignored.
	if cb&32 != 0 {
		return InputEvent{}
	}
	btn := cb & 3
	if isRelease {
		return InputEvent{Mouse: MouseRelease, MouseButton: btn, MouseCol: col, MouseRow: row}
	}
	return InputEvent{Mouse: MousePress, MouseButton: btn, MouseCol: col, MouseRow: row}
}
