package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

//go:embed locales/*.json
var localeFS embed.FS

// Lang represents a canonical BCP-47 UI locale supported by NetworkHelper-TUI.
type Lang string

const (
	EN   Lang = "en-US"
	ZH   Lang = "zh-CN"
	ZHTW Lang = "zh-TW"
	JA   Lang = "ja-JP"
)

// LocaleInfo describes a supported locale option.
type LocaleInfo struct {
	Code       Lang
	Name       string
	NativeName string
}

var supported = []LocaleInfo{
	{Code: EN, Name: "English (US)", NativeName: "English"},
	{Code: ZH, Name: "Chinese (Simplified)", NativeName: "简体中文"},
	{Code: ZHTW, Name: "Chinese (Traditional)", NativeName: "繁體中文"},
	{Code: JA, Name: "Japanese", NativeName: "日本語"},
}

var catalogs map[Lang]map[string]string

func init() {
	catalogs = make(map[Lang]map[string]string, len(supported))
	for _, info := range supported {
		raw, err := localeFS.ReadFile("locales/" + string(info.Code) + ".json")
		if err != nil {
			panic(fmt.Sprintf("missing embedded TUI locale %s: %v", info.Code, err))
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			panic(fmt.Sprintf("invalid embedded TUI locale %s: %v", info.Code, err))
		}
		catalogs[info.Code] = m
	}
}

// Supported returns all supported TUI/CLI locales in canonical cycle order.
func Supported() []LocaleInfo {
	cp := make([]LocaleInfo, len(supported))
	copy(cp, supported)
	return cp
}

// Info returns metadata for lang (falling back to EN).
func Info(lang Lang) LocaleInfo {
	for _, s := range supported {
		if s.Code == lang {
			return s
		}
	}
	return supported[0]
}

// Next cycles to the next supported locale (en-US -> zh-CN -> zh-TW -> ja-JP -> en-US).
func Next(cur Lang) Lang {
	for i, s := range supported {
		if s.Code == cur {
			return supported[(i+1)%len(supported)].Code
		}
	}
	return ZH
}

// Detect resolves the active language from explicit flag, env var, or OS locale.
func Detect(explicit string) Lang {
	cand := strings.TrimSpace(explicit)
	if cand == "" || strings.EqualFold(cand, "auto") {
		cand = strings.TrimSpace(os.Getenv("NETWORKHELPER_LANG"))
	}
	if cand == "" || strings.EqualFold(cand, "auto") {
		for _, env := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
			if v := strings.TrimSpace(os.Getenv(env)); v != "" {
				cand = v
				break
			}
		}
	}
	if loc, ok := matchTag(cand); ok {
		return loc
	}
	return EN
}

func matchTag(raw string) (Lang, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	if idx := strings.IndexAny(s, ".@"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.ToLower(strings.ReplaceAll(s, "_", "-"))
	switch {
	case strings.HasPrefix(s, "zh-tw"), strings.HasPrefix(s, "zh-hk"), strings.HasPrefix(s, "zh-mo"), strings.HasPrefix(s, "zh-hant"):
		return ZHTW, true
	case strings.HasPrefix(s, "zh"):
		return ZH, true
	case strings.HasPrefix(s, "ja"):
		return JA, true
	case strings.HasPrefix(s, "en"):
		return EN, true
	default:
		return "", false
	}
}

// T returns the localized phrase for key (with optional fmt.Sprintf args), falling back to EN.
func T(lang Lang, key string, args ...any) string {
	tmpl := ""
	if m, ok := catalogs[lang]; ok {
		tmpl = m[key]
	}
	if tmpl == "" {
		if m, ok := catalogs[EN]; ok {
			tmpl = m[key]
		}
	}
	if tmpl == "" {
		return key
	}
	if len(args) == 0 {
		return tmpl
	}
	return fmt.Sprintf(tmpl, args...)
}
