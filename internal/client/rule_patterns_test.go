package client

import (
	"slices"
	"testing"
)

func TestSplitRulePatterns(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want []string
	}{
		{"", nil},
		{" , , \r\n", nil},
		{"one.test, *.two.test\r\n three.test", []string{"one.test", "*.two.test", "three.test"}},
		{`re:(?i)^a{1,3}\.test$,re:^b{2,}\.test$,two.test`, []string{`re:(?i)^a{1,3}\.test$`, `re:^b{2,}\.test$`, "two.test"}},
		{`re:[a,b]\.test, re:\Qno,split\E, re:a\,b,rest.test`, []string{`re:[a,b]\.test`, `re:\Qno,split\E`, `re:a\,b`, "rest.test"}},
		{`re:^(foo,bar|cdn)\.test$,after.test`, []string{`re:^(foo,bar|cdn)\.test$`, "after.test"}},
		{`re:foo{,bar.test`, []string{`re:foo{`, "bar.test"}},
	} {
		if got := SplitRulePatterns(tc.raw); !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.raw, got, tc.want)
		}
	}
}
