package cli

import (
	"strings"
	"testing"
)

func TestCollapseBlankRuns(t *testing.T) {
	blank := func(n int) []string { return make([]string, n) }
	join := func(parts ...[]string) string {
		var all []string
		for _, p := range parts {
			all = append(all, p...)
		}
		return strings.Join(all, "\n")
	}
	for _, tt := range []struct {
		name, in, want string
	}{
		{"empty", "", ""},
		{"no blanks", "a\nb", "a\nb"},
		{"short run kept", join([]string{"a"}, blank(5), []string{"b"}), join([]string{"a"}, blank(5), []string{"b"})},
		{"run of six folded", join([]string{"a"}, blank(6), []string{"b"}), "a\n… 6 blank rows …\nb"},
		{"whitespace rows count as blank", join([]string{"a", "  ", "\t"}, blank(102), []string{"> prompt"}), "a\n… 104 blank rows …\n> prompt"},
		{"leading run folded", join(blank(7), []string{"x"}), "… 7 blank rows …\nx"},
		{"short leading run kept", join(blank(2), []string{"x"}), "\n\nx"},
		{"several runs", join([]string{"a"}, blank(6), []string{"b"}, blank(3), []string{"c"}, blank(10), []string{"d"}),
			join([]string{"a", "… 6 blank rows …", "b"}, blank(3), []string{"c", "… 10 blank rows …", "d"})},
		{"trailing run folded too", join([]string{"a"}, blank(6)), "a\n… 6 blank rows …"},
	} {
		if got := collapseBlankRuns(tt.in); got != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, got, tt.want)
		}
	}
}

func TestAltScreenNext(t *testing.T) {
	if got := altScreenNext("w", true); !strings.Contains(got, "pairmux send w --key WheelUp") || !strings.Contains(got, "pairmux peek w --screen") {
		t.Errorf("mouse hint %q", got)
	}
	if got := altScreenNext("w", false); strings.Contains(got, "Wheel") || !strings.Contains(got, "--key PPage") {
		t.Errorf("keyboard hint %q", got)
	}
}
