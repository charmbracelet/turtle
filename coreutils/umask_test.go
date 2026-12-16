package coreutils

import (
	"io/fs"
	"testing"
)

func TestParseUmask(t *testing.T) {
	tests := []struct {
		name   string
		status string
		want   fs.FileMode
		ok     bool
	}{
		{"valid", "Name:\tsh\nUmask:\t0022\nState:\tR (running)\n", 0o022, true},
		{"first line", "Umask:\t0027\nName:\tsh\n", 0o027, true},
		{"no trailing newline", "Name:\tsh\nUmask:\t0077", 0o077, true},
		{"spaces", "Name:\tsh\nUmask:   002  \n", 0o002, true},
		{"missing line", "Name:\tsh\nState:\tR (running)\n", 0, false},
		{"empty", "", 0, false},
		{"empty value", "Name:\tsh\nUmask:\t\n", 0, false},
		{"not at line start", "Name:\tsh XUmask:\t0022\n", 0, false},
		{"above 0777", "Name:\tsh\nUmask:\t01000\n", 0, false},
		{"overflow", "Name:\tsh\nUmask:\t777777777777777777777777\n", 0, false},
		{"not octal", "Name:\tsh\nUmask:\t0089\n", 0, false},
		{"garbage", "Name:\tsh\nUmask:\tabc\n", 0, false},
		{"sign", "Name:\tsh\nUmask:\t-022\n", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseUmask([]byte(tt.status))
			if got != tt.want || ok != tt.ok {
				t.Errorf("parseUmask(%q) = %04o, %v, want %04o, %v", tt.status, got, ok, tt.want, tt.ok)
			}
		})
	}
}
