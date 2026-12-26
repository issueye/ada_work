package app

import "testing"

func TestVersionShort(t *testing.T) {
	oldV, oldC := Version, Commit
	defer func() { Version, Commit = oldV, oldC }()
	for _, tc := range []struct{ v, c, want string }{
		{"dev", "", "dev"},
		{"dev", "abc1234", "dev · abc1234"},
		{"0.4.0", "", "v0.4.0"},
		{"0.4.0", "2807dc3", "v0.4.0 · 2807dc3"},
	} {
		Version, Commit = tc.v, tc.c
		if got := VersionShort(); got != tc.want {
			t.Errorf("VersionShort(%q,%q)=%q 期望 %q", tc.v, tc.c, got, tc.want)
		}
	}
}
