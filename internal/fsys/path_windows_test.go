package fsys

import "testing"

func TestSplit(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{`C:\`, []string{`C:\`}},
		{`C:\Users\fish`, []string{`C:\`, `C:\Users`, `C:\Users\fish`}},
		{`\\srv\share\a\b`, []string{`\\srv\share\`, `\\srv\share\a`, `\\srv\share\a\b`}},
	} {
		parts := Split(tc.in)
		if len(parts) != len(tc.want) {
			t.Fatalf("%s: %v", tc.in, parts)
		}
		for i, p := range parts {
			if p.Path != tc.want[i] {
				t.Errorf("%s: part %d is %q, want %q", tc.in, i, p.Path, tc.want[i])
			}
		}
	}
	for in, want := range map[string]string{
		`c:/users/fish/`:      `C:\users\fish`,
		`C:`:                  `C:\`,
		`C:\a\..\b\.\c`:       `C:\b\c`,
		`\\?\C:\x`:            `C:\x`,
		`\\srv\share`:         `\\srv\share\`,
		`\\?\UNC\srv\share\d`: `\\srv\share\d`,
		`"relative"`:          ``,
	} {
		got, _ := Clean(in)
		if got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}
