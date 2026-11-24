package i18n

import (
	"strings"
	"testing"
)

func TestTUICatalogKeyParity(t *testing.T) {
	base := catalogs[EN]
	if len(base) == 0 {
		t.Fatalf("en-US TUI catalog is empty")
	}
	for _, info := range Supported() {
		cat, ok := catalogs[info.Code]
		if !ok {
			t.Fatalf("missing catalog %s", info.Code)
		}
		if len(cat) != len(base) {
			t.Errorf("catalog %s has %d keys, want %d", info.Code, len(cat), len(base))
		}
		for k := range base {
			v, exists := cat[k]
			if !exists {
				t.Errorf("catalog %s missing key %q", info.Code, k)
			} else if strings.TrimSpace(v) == "" {
				t.Errorf("catalog %s empty value for %q", info.Code, k)
			}
		}
		for k := range cat {
			if _, exists := base[k]; !exists {
				t.Errorf("catalog %s unexpected extra key %q", info.Code, k)
			}
		}
	}
}

func TestDetectAndCycle(t *testing.T) {
	if got := Detect("zh_TW.UTF-8"); got != ZHTW {
		t.Fatalf("expected zh-TW, got %s", got)
	}
	if got := Detect("ja_JP.UTF-8"); got != JA {
		t.Fatalf("expected ja-JP, got %s", got)
	}
	if got := Detect("zh-CN"); got != ZH {
		t.Fatalf("expected zh-CN, got %s", got)
	}
	if Next(EN) != ZH || Next(ZH) != ZHTW || Next(ZHTW) != JA || Next(JA) != EN {
		t.Fatalf("unexpected Next() cycle order")
	}
}
