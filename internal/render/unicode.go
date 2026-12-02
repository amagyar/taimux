package render

import (
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/width"
)

// UnicodePolicyVersion documents the pinned Unicode segmentation and terminal
// cell-width policy shared by ANSI parsing, style extraction, rasterization,
// and capture pagination.
//
// Policy:
//   - UTF-8 locale with East Asian Ambiguous width = 1 cell (matches default tmux on macOS/Linux).
//   - East Asian Wide / Fullwidth = 2 cells.
//   - Combining marks (Mn, Me), variation selectors, ZWJ/ZWNJ, skin-tone modifiers, and tags = 0 cells.
//   - Emoji presentation / VS16-upgraded emoji / ZWJ emoji sequences / Regional Indicator flag pairs = 2 cells.
//   - VS15 forces text presentation = 1 cell.
const UnicodePolicyVersion = "unicode-cell-v1 (x/text v0.43.0, ambiguous=1)"

// NextGrapheme extracts the next terminal grapheme cluster from s, returning:
//   - cluster: the substring belonging to the grapheme cluster
//   - cellWidth: occupied terminal columns (0, 1, or 2)
//   - byteLen: number of bytes consumed from s
//
// It never splits a UTF-8 sequence or an extended grapheme cluster.
func NextGrapheme(s string) (cluster string, cellWidth int, byteLen int) {
	if len(s) == 0 {
		return "", 0, 0
	}
	// Fast path for printable ASCII followed by ASCII or end-of-string.
	if s[0] < utf8.RuneSelf {
		if len(s) == 1 || s[1] < utf8.RuneSelf {
			if s[0] < 0x20 || s[0] == 0x7f {
				return s[:1], 0, 1
			}
			return s[:1], 1, 1
		}
	}

	r0, size := utf8.DecodeRuneInString(s)
	pos := size

	// Regional Indicator flag pair (two consecutive U+1F1E6..U+1F1FF).
	if isRegionalIndicator(r0) && pos < len(s) {
		r1, sz1 := utf8.DecodeRuneInString(s[pos:])
		if isRegionalIndicator(r1) {
			pos += sz1
			// Consume any trailing zero-width marks/variation selectors.
			pos = consumeClusterExtensions(s, pos)
			return s[:pos], 2, pos
		}
	}

	// Consume combining marks, variation selectors, skin-tone modifiers, tags, and ZWJ chains.
	hasVS15 := false
	hasVS16 := false
	hasZWJ := false
	for pos < len(s) {
		r, sz := utf8.DecodeRuneInString(s[pos:])
		if r == 0x200D { // ZWJ: join with the following rune if present
			hasZWJ = true
			pos += sz
			if pos < len(s) {
				_, nextSz := utf8.DecodeRuneInString(s[pos:])
				pos += nextSz
			}
			continue
		}
		if r == 0xFE0E {
			hasVS15 = true
			pos += sz
			continue
		}
		if r == 0xFE0F {
			hasVS16 = true
			pos += sz
			continue
		}
		if isClusterExtender(r) {
			pos += sz
			continue
		}
		break
	}

	cluster = s[:pos]
	w := runeBaseWidth(r0)
	if hasZWJ {
		w = 2
	} else if hasVS16 && w == 1 && isEmojiCapable(r0) {
		w = 2
	} else if hasVS15 && w == 2 && isEmojiCapable(r0) {
		w = 1
	}
	return cluster, w, pos
}

// NextGraphemeByteLen returns the byte length of the next grapheme cluster in s.
// Guaranteed >= 1 when s is non-empty.
func NextGraphemeByteLen(s string) int {
	_, _, n := NextGrapheme(s)
	return n
}

// GraphemeWidth returns the terminal column width (0, 1, or 2) of a single grapheme cluster.
func GraphemeWidth(cluster string) int {
	_, w, _ := NextGrapheme(cluster)
	return w
}

// IsAttachingRune reports whether r attaches to a preceding terminal cell without
// advancing the column (combining marks, variation selectors, ZWJ, modifiers, tags).
func IsAttachingRune(r rune) bool {
	return r == 0x200D || r == 0xFE0E || r == 0xFE0F || isClusterExtender(r)
}

func consumeClusterExtensions(s string, pos int) int {
	for pos < len(s) {
		r, sz := utf8.DecodeRuneInString(s[pos:])
		if isClusterExtender(r) || r == 0xFE0E || r == 0xFE0F {
			pos += sz
			continue
		}
		break
	}
	return pos
}

func isClusterExtender(r rune) bool {
	if r < 0x0300 {
		return r == 0x00AD
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) {
		return true
	}
	// Variation selectors (BMP + Supplementary)
	if (r >= 0xFE00 && r <= 0xFE0F) || (r >= 0xE0100 && r <= 0xE01EF) {
		return true
	}
	// Emoji Fitzpatrick skin-tone modifiers
	if r >= 0x1F3FB && r <= 0x1F3FF {
		return true
	}
	// Tag characters (e.g. subdivision flags)
	if r >= 0xE0020 && r <= 0xE007F {
		return true
	}
	// Zero-width format characters
	switch r {
	case 0x200B, 0x200C, 0x2060, 0xFEFF:
		return true
	}
	return false
}

func isRegionalIndicator(r rune) bool {
	return r >= 0x1F1E6 && r <= 0x1F1FF
}

func runeBaseWidth(r rune) int {
	if r == 0 || r < 0x20 || (r >= 0x7F && r < 0xA0) {
		return 0
	}
	if isClusterExtender(r) || r == 0x200D {
		return 0
	}
	if isDefaultWideEmoji(r) {
		return 2
	}
	prop := width.LookupRune(r)
	switch prop.Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	default:
		// Neutral, Narrow, Halfwidth, and Ambiguous all occupy 1 cell under default tmux UTF-8 policy.
		return 1
	}
}

func isDefaultWideEmoji(r rune) bool {
	return (r >= 0x1F300 && r <= 0x1F9FF) ||
		(r >= 0x1FA00 && r <= 0x1FAFF) ||
		(r >= 0x231A && r <= 0x231B) ||
		(r >= 0x23E9 && r <= 0x23EC) ||
		r == 0x23F0 || r == 0x23F3 ||
		(r >= 0x25FD && r <= 0x25FE) ||
		r == 0x2614 || r == 0x2615 ||
		(r >= 0x2648 && r <= 0x2653) ||
		r == 0x267F || r == 0x2693 || r == 0x26A1 ||
		(r >= 0x26AA && r <= 0x26AB) ||
		(r >= 0x26BD && r <= 0x26BE) ||
		(r >= 0x26C4 && r <= 0x26C5) ||
		r == 0x26CE || r == 0x26D4 || r == 0x26EA ||
		(r >= 0x26F2 && r <= 0x26F3) ||
		r == 0x26F5 || r == 0x26FA || r == 0x26FD ||
		r == 0x2705 || (r >= 0x270A && r <= 0x270B) ||
		r == 0x2728 || r == 0x274C || r == 0x274E ||
		(r >= 0x2753 && r <= 0x2755) || r == 0x2757 ||
		(r >= 0x2795 && r <= 0x2797) || r == 0x27B0 || r == 0x27BF ||
		r == 0x2B1B || r == 0x2B1C || r == 0x2B50 || r == 0x2B55 ||
		r == 0x1F004 || r == 0x1F0CF || r == 0x1F18E ||
		(r >= 0x1F191 && r <= 0x1F19A)
}

func isEmojiCapable(r rune) bool {
	return isDefaultWideEmoji(r) ||
		(r >= 0x2600 && r <= 0x27BF) ||
		(r >= 0x2190 && r <= 0x21FF) ||
		(r >= 0x2300 && r <= 0x23FF) ||
		(r >= 0x2B00 && r <= 0x2BFF) ||
		r == 0x00A9 || r == 0x00AE || r == 0x203C || r == 0x2049 || r == 0x2122 || r == 0x2139 ||
		r == 0x3030 || r == 0x303D || r == 0x3297 || r == 0x3299
}
