package termutil

import "testing"

func TestSanitize(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"plain text", "plain text"},
		{"\x1b[31mRED\x1b[0m\x1b]0;evil-title\x07你好世界\x00\x07日本語", "RED你好世界日本語"},
		{"a\tb\rc\nd", "a bcd"},
		{"prefix\x1bP1$q\x1b\\suffix", "prefixsuffix"},
		{"hello\u009b31mworld", "helloworld"},
		{"keep\x1bcreset", "keepreset"},
	}
	for _, tc := range cases {
		if got := Sanitize(tc.in); got != tc.want {
			t.Errorf("Sanitize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	multi := "line1\x1b[31m!\x1b[0m\r\nline2\x07\nline3"
	if got := SanitizeMultiline(multi); got != "line1!\nline2\nline3" {
		t.Fatalf("SanitizeMultiline(%q) = %q", multi, got)
	}
}

func TestFormatFieldsAndFormatBytes(t *testing.T) {
	if got := FormatFields(nil); got != "" {
		t.Fatalf("expected empty string for nil fields, got %q", got)
	}
	got := FormatFields(map[string]any{
		"z_msg":     "hello \x1b[31mworld\x1b[0m",
		"a_port":    float64(443),
		"b_latency": 12.5,
		"c_ok":      true,
		"d_host":    "example.com",
		"e_null":    nil,
	})
	want := `a_port=443 b_latency=12.5 c_ok=true d_host=example.com e_null=null z_msg="hello world"`
	if got != want {
		t.Fatalf("FormatFields mismatch:\n got: %s\nwant: %s", got, want)
	}

	if FormatBytes(0) != "0 B" || FormatBytes(1536) != "1.5 KB" || FormatBytes(2*1024*1024) != "2.0 MB" {
		t.Fatalf("unexpected FormatBytes outputs: %q %q %q", FormatBytes(0), FormatBytes(1536), FormatBytes(2*1024*1024))
	}
}

func TestHardeningSanitizeC1RawBytesBidiAndCJKPreservation(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"raw-c1-csi", "hi\x9b31mRED\x9b0m", "hiRED"},
		{"raw-c1-osc", "a\x9d0;pwn\x07b", "ab"},
		{"raw-c1-dcs", "a\x90dcs-payload\x9cb", "ab"},
		{"utf8-c1-osc-st", "ok\u009d0;evil-title\u009cdone", "okdone"},
		{"utf8-c1-dcs-esc-st", "ok\u0090payload\x1b\\done", "okdone"},
		{"utf8-c1-apc-st", "ok\u009fapc-secret\u009cdone", "okdone"},
		{"bidi-overrides", "safe\u202eevil\u202c\u2066iso\u2069end", "safeevilisoend"},
		{"cjk-preserved", "你好世界日本語繁體中文", "你好世界日本語繁體中文"},
		{"mixed-cjk-and-c1", "你好\x9b31m世界\u202eテスト\u009d0;title\x07！", "你好世界テスト！"},
	}
	for _, tc := range cases {
		if got := Sanitize(tc.in); got != tc.want {
			t.Errorf("%s: Sanitize(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}
