package devca

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
		// Legacy Desktop profiles used POSIX double quotes. A single
		// pass matters when a literal backslash precedes a dollar sign.
		var value strings.Builder
		for i := 0; i < len(inner); i++ {
			if inner[i] == '\\' && i+1 < len(inner) && strings.ContainsRune("\\\"$`", rune(inner[i+1])) {
				i++
			}
			value.WriteByte(inner[i])
		}
		return value.String()
	}
	return s
}

func detectLineEnding(s string) string {
	if strings.Contains(s, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// Only rewrite assignments produced by the two clients. If an interrupted
// edit left unknown lines or duplicate markers, preserve the whole profile.
var shellAssignment = regexp.MustCompile(`^export [A-Za-z_][A-Za-z_0-9]*=(?:'(?:[^']|'\\'')*'|"(?:[^"\\]|\\.)*"|[a-zA-Z0-9/._:+-]+)$`)
var shellKey = regexp.MustCompile(`^(?:NODE_EXTRA_CA_CERTS|REQUESTS_CA_BUNDLE|SSL_CERT_FILE|CARGO_HTTP_CAINFO)$`)
var profileAssignment = regexp.MustCompile(`^(?:export[ \t]+)?(NODE_EXTRA_CA_CERTS|REQUESTS_CA_BUNDLE|SSL_CERT_FILE|CARGO_HTTP_CAINFO)=(.*)$`)

// An unescaped expansion in an existing double-quoted assignment is not a
// literal path. Re-quoting it with single quotes would change its meaning.
func literalAssignment(line string) bool {
	if !shellAssignment.MatchString(line) {
		return false
	}
	_, value, _ := strings.Cut(line, "=")
	if !strings.HasPrefix(value, "\"") {
		return true
	}
	for i := 1; i < len(value)-1; i++ {
		switch value[i] {
		case '\\':
			i++
		case '$', 0x60:
			return false
		}
	}
	return true
}

// Include unmanaged declarations when checking for a conflicting value or
// an outstanding bundle reference. Never edit lines outside the marked block.
func externalProfileValues(lines []string, start, end int, names map[string]bool) (map[string]string, error) {
	out := map[string]string{}
	for i, ln := range lines {
		if start >= 0 && i >= start && i <= end {
			continue
		}
		parts := profileAssignment.FindStringSubmatch(strings.TrimSpace(ln))
		if parts == nil || !names[parts[1]] {
			continue
		}
		key := parts[1]
		if !literalAssignment("export " + key + "=" + parts[2]) {
			return nil, fmt.Errorf("cannot verify existing %s outside networkhelper-ca block", key)
		}
		val := unquoteShellValue(parts[2])
		if old, exists := out[key]; exists && old != val {
			return nil, fmt.Errorf("conflicting %s declarations in shell profile", key)
		}
		out[key] = val
	}
	return out, nil
}

func managedBlockBounds(lines []string) (int, int, error) {
	start, end := -1, -1
	seen := map[string]bool{}
	malformed := errors.New("invalid networkhelper-ca block: repair duplicate or unmatched markers and unexpected lines before retrying")
	for i, ln := range lines {
		line := strings.TrimSpace(ln)
		switch line {
		case BlockBegin:
			if start != -1 {
				return -1, -1, malformed
			}
			start = i
		case BlockEnd:
			if start == -1 || end != -1 {
				return -1, -1, malformed
			}
			end = i
		default:
			if start == -1 || end != -1 || line == "" {
				continue
			}
			k, v, ok := parseExportLine(line)
			if !ok || !shellKey.MatchString(k) || !literalAssignment(line) || seen[k] || strings.TrimSpace(v) == "" {
				return -1, -1, malformed
			}
			if _, err := ShellSingleQuote(v); err != nil {
				return -1, -1, malformed
			}
			seen[k] = true
		}
	}
	if start >= 0 && end < 0 {
		return -1, -1, malformed
	}
	return start, end, nil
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
	start, end, err := managedBlockBounds(lines)
	if err != nil || start < 0 {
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
		if !shellKey.MatchString(k) {
			return nil, errors.New("invalid environment variable name")
		}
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

	start, end, err := managedBlockBounds(strings.Split(normalized, "\n"))
	if err != nil {
		return content, err
	}
	keys := map[string]bool{}
	for key := range updates {
		keys[key] = true
	}
	external, err := externalProfileValues(strings.Split(normalized, "\n"), start, end, keys)
	if err != nil {
		return content, err
	}
	for key := range external {
		return content, fmt.Errorf("refusing to shadow existing %s outside networkhelper-ca block", key)
	}
	merged := ParseManagedShellBlock(normalized)
	for k, v := range updates {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			if old, ok := merged[k]; ok && old != v {
				return content, fmt.Errorf("refusing to overwrite existing %s in shell profile", k)
			}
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
	if start >= 0 {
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

	start, end, err := managedBlockBounds(lines)
	if err != nil || start < 0 {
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
// and refuses ambiguous or incomplete state instead of inferring zero references.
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
		lines := strings.Split(string(raw), "\n")
		start, end, err := managedBlockBounds(lines)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		external, err := externalProfileValues(lines, start, end, nameSet)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		parsed := ParseManagedShellBlock(string(raw))
		for key, value := range external {
			if managed, exists := parsed[key]; exists && managed != value {
				return nil, fmt.Errorf("conflicting %s inside and outside the managed block in %s", key, p)
			}
			parsed[key] = value
		}
		for k, v := range parsed {
			if nameSet[k] {
				if old, exists := out[k]; exists && old != v {
					return nil, fmt.Errorf("inconsistent %s in shell profiles", k)
				}
				out[k] = v
			}
		}
	}
	return out, nil
}

type profileEdit struct {
	path, original, next string
	mode                 os.FileMode
	existed              bool
}

// Validate every target before the first write and refuse to clobber an
// intervening manual edit. Each replacement is atomic within its directory.
func writeProfileEdits(edits []profileEdit) ([]string, error) {
	var updated []string
	for _, edit := range edits {
		if len(edit.next) > maxProfileBytes {
			return nil, fmt.Errorf("profile file %s would exceed %d bytes", edit.path, maxProfileBytes)
		}
	}
	for _, edit := range edits {
		info, exists, err := checkRegularNoSymlink(edit.path)
		if err != nil {
			return updated, err
		}
		if exists != edit.existed || (exists && info.Mode().Perm() != edit.mode) {
			return updated, fmt.Errorf("profile %s changed during update", edit.path)
		}
		if exists {
			cur, err := os.ReadFile(edit.path)
			if err != nil {
				return updated, err
			}
			if string(cur) != edit.original {
				return updated, fmt.Errorf("profile %s changed during update", edit.path)
			}
			if edit.next == edit.original {
				continue
			}
		}
		if err := atomicWriteFileNoFollow(edit.path, []byte(edit.next), edit.mode); err != nil {
			return updated, err
		}
		updated = append(updated, edit.path)
	}
	return updated, nil
}

// ApplyShellProfileFiles atomically updates marked blocks in ~/.profile and any existing ~/.zshrc / ~/.bashrc.
func ApplyShellProfileFiles(homeDir string, vars map[string]string) ([]string, error) {
	targets, err := targetShellProfilePaths(homeDir, true)
	if err != nil {
		return nil, err
	}
	edits := make([]profileEdit, 0, len(targets))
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
			mode = info.Mode().Perm()
		}
		next, merr := MergeManagedShellBlock(orig, vars)
		if merr != nil {
			return nil, fmt.Errorf("%s: %w", p, merr)
		}
		edits = append(edits, profileEdit{p, orig, next, mode, exists})
	}
	return writeProfileEdits(edits)
}

// RemoveShellProfileFiles atomically removes matching managed exports from ~/.profile, ~/.zshrc, and ~/.bashrc.
func RemoveShellProfileFiles(homeDir string, names []string, expectedPath string, samePath func(a, b string) bool) (removed []string, preserved []string, targets []string, err error) {
	files, err := targetShellProfilePaths(homeDir, false)
	if err != nil {
		return nil, nil, nil, err
	}
	var edits []profileEdit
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
		if _, _, err := managedBlockBounds(strings.Split(string(raw), "\n")); err != nil {
			return nil, nil, nil, fmt.Errorf("%s: %w", p, err)
		}
		next, rem, pres, changed := RemoveManagedShellVars(string(raw), names, expectedPath, samePath)
		for _, k := range rem {
			remSeen[k] = true
		}
		for _, k := range pres {
			presSeen[k] = true
		}
		if changed {
			edits = append(edits, profileEdit{p, string(raw), next, info.Mode().Perm(), true})
		}
	}
	targets, err = writeProfileEdits(edits)
	if err != nil {
		return nil, nil, targets, err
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
