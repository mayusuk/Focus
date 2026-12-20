package host

import "testing"

func TestExit(t *testing.T) {
	for _, tc := range []struct {
		exit  Exit
		clean bool
		str   string
	}{
		{Exit{}, true, "exit status 0"},
		{Exit{Status: 3}, false, "exit status 3"},
		{Exit{Signal: 9}, false, "killed by signal 9 (killed)"},
		{Exit{Lost: true}, true, "lost"},
	} {
		if got := tc.exit.Clean(); got != tc.clean {
			t.Errorf("%+v.Clean() = %v, want %v", tc.exit, got, tc.clean)
		}
		if got := tc.exit.String(); got != tc.str {
			t.Errorf("%+v.String() = %q, want %q", tc.exit, got, tc.str)
		}
	}
}
