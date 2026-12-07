package relay

import "testing"

func TestParseKey(t *testing.T) {
	cases := map[string]string{
		"live_abc":                 "live_abc",
		" live_abc ":               "live_abc",
		"#!::r=live_abc,m=publish": "live_abc",
		"#!::m=request,r=play_x":   "play_x",
		"publish:live_abc":         "live_abc",
		"read:play_abc":            "play_abc",
		"#!::m=publish":            "",
	}
	for in, want := range cases {
		if got := ParseKey(in); got != want {
			t.Errorf("ParseKey(%q) = %q, want %q", in, got, want)
		}
	}
}
