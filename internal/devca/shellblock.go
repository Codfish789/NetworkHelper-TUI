package devca

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// BlockBegin and BlockEnd delimit the NetworkHelper-managed block in Unix shell profiles.
	BlockBegin = "# BEGIN networkhelper-ca"
	BlockEnd   = "# END networkhelper-ca"

	maxProfileBytes = 256 * 1024
)

// ShellSingleQuote safely single-quotes a POSIX shell export value while rejecting control characters.
func ShellSingleQuote(val string) (string, error) {
	for i := 0; i < len(val); i++ {
		if val[i] < 0x20 || val[i] == 0x7f {
			return "", fmt.Errorf("value %q contains unsafe control characters", val)
		}
	}
	return "'" + strings.ReplaceAll(val, "'", `'\''`) + "'", nil
}

func unquoteShellValue(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		inner := s[1 : len(s)-1]
		return strings.ReplaceAll(inner, `'\''`, "'")
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		inner := s[1 : len(s)-1]
		inner = strings.ReplaceAll(inner, `\"`, `"`)
		inner = strings.ReplaceAll(inner, `\\`, `\`)
		return inner
	}
	return s
}

func detectLineEnding(s string) string {
	if strings.Contains(s, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

func findManagedBlockBounds(lines []string) (startIdx, endIdx int, found bool) {
	startIdx = -1
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if startIdx < 0 && trimmed == BlockBegin {
			startIdx = i
			continue
		}
		if startIdx >= 0 && trimmed == BlockEnd {
			return startIdx, i, true
		}
	}
	return -1, -1, false
}

func parseExportLine(line string) (key, val string, ok bool) {
	s := strings.TrimSpace(line)
	if !strings.HasPrefix(s, "export ") {
		return "", "", false
	}
	rest := strings.TrimSpace(s[len("export "):])
	k, v, found := strings.Cut(rest, "=")
	if !found {
		return "", "", false
	}
	k = strings.TrimSpace(k)
	if k == "" {
		return "", "", false
	}
	return k, unquoteShellValue(v), true
}

// ParseManagedShellBlock extracts export key=value pairs from inside the NetworkHelper marked block.
func ParseManagedShellBlock(content string) map[string]string {
	out := map[string]string{}
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	start, end, found := findManagedBlockBounds(lines)
	if !found {
		return out
	}
	for i := start + 1; i < end; i++ {
		if k, v, ok := parseExportLine(lines[i]); ok {
			out[k] = v
		}
	}
	return out
}

func formatManagedBlockLines(vars map[string]string) ([]string, error) {
	keys := make([]string, 0, len(vars))
	for k, v := range vars {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys)+2)
	lines = append(lines, BlockBegin)
	for _, k := range keys {
		q, err := ShellSingleQuote(vars[k])
		if err != nil {
			return nil, err
		}
		lines = append(lines, fmt.Sprintf("export %s=%s", k, q))
	}
	lines = append(lines, BlockEnd)
	return lines, nil
}

// MergeManagedShellBlock inserts or updates ONLY the # BEGIN networkhelper-ca .. # END networkhelper-ca
// block in content, preserving all surrounding user lines verbatim.
func MergeManagedShellBlock(content string, updates map[string]string) (string, error) {
	eol := detectLineEnding(content)
	normalized := strings.ReplaceAll(content, "\r\n", "\n")

	merged := ParseManagedShellBlock(normalized)
	for k, v := range updates {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			merged[k] = v
		}
	}
	blockLines, err := formatManagedBlockLines(merged)
	if err != nil {
		return "", err
	}

	if strings.TrimSpace(normalized) == "" {
		return strings.Join(blockLines, eol) + eol, nil
	}

	hasTrailingNL := strings.HasSuffix(normalized, "\n")
	body := strings.TrimSuffix(normalized, "\n")
	lines := strings.Split(body, "\n")
	if start, end, found := findManagedBlockBounds(lines); found {
		out := make([]string, 0, len(lines)-(end-start+1)+len(blockLines))
		out = append(out, lines[:start]...)
		out = append(out, blockLines...)
		out = append(out, lines[end+1:]...)
		res := strings.Join(out, eol)
		if hasTrailingNL || len(out) > 0 {
			res += eol
		}
		return res, nil
	}

	// Append new block cleanly with a separating blank line if last line is non-empty.
	out := append([]string(nil), lines...)
	if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
		out = append(out, "")
	}
	out = append(out, blockLines...)
	return strings.Join(out, eol) + eol, nil
}

// RemoveManagedShellVars removes ONLY matching variables from inside the marked block.
// If no managed exports remain in the block, the entire marked block is removed cleanly.
func RemoveManagedShellVars(content string, removeKeys []string, expectedPath string, samePath func(a, b string) bool) (nextContent string, removed []string, preserved []string, changed bool) {
	eol := detectLineEnding(content)
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	hasTrailingNL := strings.HasSuffix(normalized, "\n")
	body := strings.TrimSuffix(normalized, "\n")
	lines := strings.Split(body, "\n")

	start, end, found := findManagedBlockBounds(lines)
	if !found {
		return content, nil, nil, false
	}

	removeSet := make(map[string]bool, len(removeKeys))
	for _, k := range removeKeys {
		removeSet[k] = true
	}

	remaining := map[string]string{}
	for i := start + 1; i < end; i++ {
		k, v, ok := parseExportLine(lines[i])
		if !ok {
			continue
		}
		if removeSet[k] {
			matchesExpected := expectedPath == "" || (samePath != nil && samePath(v, expectedPath)) || v == expectedPath
			if matchesExpected {
				removed = append(removed, k)
				changed = true
				continue
			}
			preserved = append(preserved, k)
		}
		remaining[k] = v
	}
	if !changed {
		return content, nil, preserved, false
	}

	var out []string
	if len(remaining) == 0 {
		before := lines[:start]
		after := lines[end+1:]
		// Remove a single blank separator line that preceded the block when removing it completely.
		if len(before) > 0 && strings.TrimSpace(before[len(before)-1]) == "" {
			before = before[:len(before)-1]
		}
		out = append(out, before...)
		out = append(out, after...)
	} else {
		blockLines, err := formatManagedBlockLines(remaining)
		if err != nil {
			return content, nil, preserved, false
		}
		out = append(out, lines[:start]...)
		out = append(out, blockLines...)
		out = append(out, lines[end+1:]...)
	}

	if len(out) == 0 {
		return "", removed, preserved, true
	}
	res := strings.Join(out, eol)
	if hasTrailingNL {
		res += eol
	}
	return res, removed, preserved, true
}

func checkRegularNoSymlink(path string) (os.FileInfo, bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, true, fmt.Errorf("refusing symlink profile file %s", path)
	}
	if !info.Mode().IsRegular() {
		return nil, true, fmt.Errorf("profile path %s is not a regular file", path)
	}
	if info.Size() > maxProfileBytes {
		return nil, true, fmt.Errorf("profile file %s exceeds %d byte limit", path, maxProfileBytes)
	}
	return info, true, nil
}

func targetShellProfilePaths(homeDir string, forApply bool) ([]string, error) {
	if strings.TrimSpace(homeDir) == "" {
		return nil, errors.New("home directory is empty")
	}
	cleanHome := filepath.Clean(homeDir)
	if hInfo, err := os.Lstat(cleanHome); err != nil {
		return nil, err
	} else if hInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing symlink home directory %s", cleanHome)
	} else if !hInfo.IsDir() {
		return nil, fmt.Errorf("home path %s is not a directory", cleanHome)
	}

	profilePath := filepath.Join(cleanHome, ".profile")
	_, exists, err := checkRegularNoSymlink(profilePath)
	if err != nil {
		return nil, err
	}
	var targets []string
	if forApply || exists {
		targets = append(targets, profilePath)
	}
	for _, rc := range []string{".zshrc", ".bashrc"} {
		p := filepath.Join(cleanHome, rc)
		_, rcExists, rcErr := checkRegularNoSymlink(p)
		if rcErr != nil {
			return nil, rcErr
		}
		if rcExists {
			targets = append(targets, p)
		}
	}
	return targets, nil
}

// ReadShellProfileFiles reads managed variables from ~/.profile (and existing ~/.zshrc / ~/.bashrc)
// with fallback to process environment for visibility.
func ReadShellProfileFiles(homeDir string, names []string) (map[string]string, error) {
	out := make(map[string]string, len(names))
	targets, err := targetShellProfilePaths(homeDir, false)
	if err != nil {
		return nil, err
	}
	nameSet := make(map[string]bool, len(names))
	for _, n := range names {
		nameSet[n] = true
	}
	for _, p := range targets {
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil, rerr
		}
		parsed := ParseManagedShellBlock(string(raw))
		for k, v := range parsed {
			if nameSet[k] && out[k] == "" {
				out[k] = v
			}
		}
	}
	return out, nil
}

// ApplyShellProfileFiles atomically updates marked blocks in ~/.profile and any existing ~/.zshrc / ~/.bashrc.
func ApplyShellProfileFiles(homeDir string, vars map[string]string) ([]string, error) {
	targets, err := targetShellProfilePaths(homeDir, true)
	if err != nil {
		return nil, err
	}
	updated := make([]string, 0, len(targets))
	for _, p := range targets {
		info, exists, cerr := checkRegularNoSymlink(p)
		if cerr != nil {
			return nil, cerr
		}
		orig := ""
		mode := os.FileMode(0o644)
		if exists {
			raw, rerr := os.ReadFile(p)
			if rerr != nil {
				return nil, rerr
			}
			orig = string(raw)
			if perm := info.Mode().Perm(); perm != 0 {
				mode = perm
			}
		}
		next, merr := MergeManagedShellBlock(orig, vars)
		if merr != nil {
			return nil, merr
		}
		if werr := atomicWriteFileNoFollow(p, []byte(next), mode); werr != nil {
			return nil, werr
		}
		updated = append(updated, p)
	}
	return updated, nil
}

// RemoveShellProfileFiles atomically removes matching managed exports from ~/.profile, ~/.zshrc, and ~/.bashrc.
func RemoveShellProfileFiles(homeDir string, names []string, expectedPath string, samePath func(a, b string) bool) (removed []string, preserved []string, targets []string, err error) {
	files, err := targetShellProfilePaths(homeDir, false)
	if err != nil {
		return nil, nil, nil, err
	}
	remSeen := map[string]bool{}
	presSeen := map[string]bool{}
	for _, p := range files {
		info, exists, cerr := checkRegularNoSymlink(p)
		if cerr != nil {
			return nil, nil, nil, cerr
		}
		if !exists {
			continue
		}
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil, nil, nil, rerr
		}
		next, rem, pres, changed := RemoveManagedShellVars(string(raw), names, expectedPath, samePath)
		for _, k := range rem {
			remSeen[k] = true
		}
		for _, k := range pres {
			presSeen[k] = true
		}
		if changed {
			mode := os.FileMode(0o644)
			if perm := info.Mode().Perm(); perm != 0 {
				mode = perm
			}
			if werr := atomicWriteFileNoFollow(p, []byte(next), mode); werr != nil {
				return nil, nil, nil, werr
			}
			targets = append(targets, p)
		}
	}
	for k := range remSeen {
		removed = append(removed, k)
	}
	for k := range presSeen {
		if !remSeen[k] {
			preserved = append(preserved, k)
		}
	}
	sort.Strings(removed)
	sort.Strings(preserved)
	return removed, preserved, targets, nil
}
