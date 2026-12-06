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
