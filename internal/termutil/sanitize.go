package termutil

import "strings"

// Sanitize strips ANSI/VT escape sequences (CSI, OSC, DCS/SOS/PM/APC, 2-byte ESC, 8-bit C1 CSI)
// and C0/C1 control characters before printing untrusted remote strings to a terminal.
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
				i++
				for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
					i++
				}
				if i < len(s) {
					i++
				}
			case ']': // OSC: ESC ] ... BEL or ST (ESC \)
				i++
				for i < len(s) {
					if s[i] == 0x07 {
						i++
						break
					}
					if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
						i += 2
						break
					}
					i++
				}
			case 'P', 'X', '^', '_': // DCS / SOS / PM / APC ... ST (ESC \)
				i++
				for i < len(s) {
					if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
						i += 2
						break
					}
					i++
				}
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
		// UTF-8 encoded C1 controls (U+0080..U+009F -> 0xC2 0x80..0x9F).
		if ch == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
			c1 := s[i+1]
			i += 2
			if c1 == 0x9b { // 8-bit CSI (U+009B)
				for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
					i++
				}
				if i < len(s) {
					i++
				}
			}
			continue
		}
		b.WriteByte(ch)
		i++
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
