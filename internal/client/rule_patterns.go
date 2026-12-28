package client

import "strings"

// SplitRulePatterns accepts newline-separated patterns and the legacy CSV
// syntax. Preserve commas in RE2 repetitions, character classes and literals.
func SplitRulePatterns(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		for len(line) > 0 {
			line = strings.TrimSpace(line)
			re := len(line) >= 3 && strings.EqualFold(line[:3], "re:")
			end := strings.IndexByte(line, ',')
			if re && end >= 0 {
				end = regexDelimiter(line)
			}
			if end < 0 {
				end = len(line)
			}
			if v := strings.TrimSpace(line[:end]); v != "" {
				out = append(out, v)
			}
			if end == len(line) {
				break
			}
			line = line[end+1:]
		}
	}
	return out
}

func regexDelimiter(s string) int {
	var inClass, quoted bool
	depth := 0
	for i := 3; i < len(s); i++ {
		if quoted {
			if s[i] == '\\' && i+1 < len(s) && s[i+1] == 'E' {
				quoted = false
				i++
			}
			continue
		}
		switch s[i] {
		case '\\':
			i++
			if i < len(s) && s[i] == 'Q' {
				quoted = true
			}
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '(':
			if !inClass {
				depth++
			}
		case ')':
			if !inClass && depth > 0 {
				depth--
			}
		case '{':
			// A bounded repetition is {n,m} or {n,}. A literal '{' alone
			// must not consume subsequent CSV items.
			j := i + 1
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			if j > i+1 && j < len(s) && s[j] == ',' {
				j++
				for j < len(s) && s[j] >= '0' && s[j] <= '9' {
					j++
				}
				if j < len(s) && s[j] == '}' {
					i = j
				}
			}
		case ',':
			if !inClass && depth == 0 {
				return i
			}
		}
	}
	return -1
}
