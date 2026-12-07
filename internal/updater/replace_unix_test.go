//go:build !windows

package updater

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReplaceExecutablePreservesMaskedMode(t *testing.T) {
	cases := []struct {
		name     string
		origMode os.FileMode
		wantMode os.FileMode
	}{
		{name: "0700 preserved", origMode: 0o700, wantMode: 0o700},
		{name: "0750 preserved", origMode: 0o750, wantMode: 0o750},
		{name: "0777 masked to 0755", origMode: 0o777, wantMode: 0o755},
		{name: "0600 adds owner exec 0700", origMode: 0o600, wantMode: 0o700},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "nhctl")
			tmp := filepath.Join(dir, ".nhctl-update.tmp")
			if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(target, tc.origMode); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(tmp, []byte("new"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := replaceExecutable(tmp, target); err != nil {
				t.Fatalf("replaceExecutable failed: %v", err)
			}
			info, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != tc.wantMode {
				t.Fatalf("mode after replace = %04o, want %04o", got, tc.wantMode)
			}
		})
	}
}
