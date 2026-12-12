package termutil

import (
	"strings"
	"unicode/utf8"
)

func isBidiOverrideRune(r rune) bool {
	return (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069)
}

func skipCSI(s string, i int) int {
	for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
		i++
	}
	if i < len(s) {
		i++
	}
	return i
}

// skipStringTerminated skips an OSC/DCS/SOS/PM/APC payload until ST (ESC \, UTF-8 U+009C,
// or raw 0x9C) — and also BEL (0x07) when allowBEL is true (OSC).
func skipStringTerminated(s string, i int, allowBEL bool) int {
	for i < len(s) {
		if allowBEL && s[i] == 0x07 {
			return i + 1
		}
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
			return i + 2
		}
		if s[i] == 0xc2 && i+1 < len(s) && s[i+1] == 0x9c {
			return i + 2
		}
		if s[i] == 0x9c {
			return i + 1
		}
		i++
	}
	return i
}

func skipC1Sequence(s string, c1 byte, i int) int {
	switch c1 {
	case 0x9b: // 8-bit CSI
		return skipCSI(s, i)
	case 0x9d: // 8-bit OSC
		return skipStringTerminated(s, i, true)
	case 0x90, 0x98, 0x9e, 0x9f: // 8-bit DCS / SOS / PM / APC
		return skipStringTerminated(s, i, false)
	default:
		return i
	}
}

// Sanitize strips ANSI/VT escape sequences (7-bit and 8-bit CSI, OSC, DCS/SOS/PM/APC, 2-byte ESC),
// C0/C1 control characters (both UTF-8 U+0080..U+009F and raw invalid 0x80..0x9F bytes), and
// Unicode Bidi override/isolate runes before printing untrusted remote strings to a terminal.
func Sanitize(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		ch := s[i]
		if ch == 0x1b { // ESC
			i++
			if i >= len(s) {
				break
			}
			switch s[i] {
			case '[': // CSI: ESC [ ... final byte 0x40..0x7E
				i = skipCSI(s, i+1)
			case ']': // OSC: ESC ] ... BEL or ST
				i = skipStringTerminated(s, i+1, true)
			case 'P', 'X', '^', '_': // DCS / SOS / PM / APC ... ST
				i = skipStringTerminated(s, i+1, false)
			default:
				// 2-byte ESC sequence (e.g. ESC c reset, ESC 7/8 cursor save).
				if s[i] >= 0x20 && s[i] <= 0x7e {
					i++
				}
			}
			continue
		}
		if ch < 0x20 || ch == 0x7f {
			if ch == '\t' {
				b.WriteByte(' ')
			}
			i++
			continue
		}
		if ch < 0x80 {
			b.WriteByte(ch)
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			// Invalid raw byte >= 0x80: strip raw 8-bit C1 bytes (0x80..0x9F) and their sequence bodies.
			i++
			if ch >= 0x80 && ch <= 0x9f {
				i = skipC1Sequence(s, ch, i)
			} else {
				b.WriteByte(ch)
			}
			continue
		}
		i += size
		// UTF-8 encoded C1 controls (U+0080..U+009F).
		if r >= 0x80 && r <= 0x9f {
			i = skipC1Sequence(s, byte(r), i)
			continue
		}
		// Unicode Bidi overrides / isolates (Trojan Source / visual spoofing).
		if isBidiOverrideRune(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// SanitizeMultiline sanitizes each line independently while preserving '\n' line breaks
// (suitable for multi-line exports like YAML while stripping all ANSI/control sequences).
func SanitizeMultiline(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = Sanitize(line)
	}
	return strings.Join(lines, "\n")
}
