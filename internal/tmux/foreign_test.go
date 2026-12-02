package tmux

import (
	"reflect"
	"strings"
	"testing"
)

func TestUnmanagedWindows(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want []string
	}{
		{"placeholder and managed only", "@0||1|pairmux:0 (zsh)\n@1|build|1|pairmux:1 (build)\n@2|test|1|pairmux:2 (test)\n", nil},
		{"empty server answer", "", nil},
		{"a window the human opened", "@0||1|pairmux:0 (zsh)\n@1|build|1|pairmux:1 (build)\n@3||1|pairmux:2 (vim)\n",
			[]string{"pairmux:2 (vim)"}},
		{"another session", "@0||1|pairmux:0 (zsh)\n@4||0|work:0 (zsh)\n@5||0|work:1 (htop)\n",
			[]string{"work:0 (zsh)", "work:1 (htop)"}},
		{"placeholder closed: the lowest unmanaged counts", "@1|build|1|pairmux:1 (build)\n@3||1|pairmux:2 (vim)\n",
			[]string{"pairmux:2 (vim)"}},
		{"a split pane in a managed window is not a window", "@0||1|pairmux:0 (zsh)\n@1|build|1|pairmux:1 (build)\n@1||1|pairmux:1 (build)\n", nil},
		{"label with the separator", "@0||1|pairmux:0 (zsh)\n@2||0|a|b:0 (x|y)\n", []string{"a|b:0 (x|y)"}},
		{"garbage lines ignored", "no server\n@x||1|bad\n@0||1|pairmux:0 (zsh)\n", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := unmanagedWindows(tc.out); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("unmanagedWindows = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUnmanagedWindowsArgv(t *testing.T) {
	var got []string
	c := &Client{Socket: "pmx-x", runner: func(argv []string) (string, error) {
		got = argv
		return "@0||1|pairmux:0 (zsh)\n@2||1|pairmux:1 (vim)\n", nil
	}}
	labels, err := c.UnmanagedWindows()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"pairmux:1 (vim)"}; !reflect.DeepEqual(labels, want) {
		t.Fatalf("labels = %q, want %q", labels, want)
	}
	if s := strings.Join(got, " "); !strings.HasPrefix(s, "tmux -L pmx-x list-panes -a -F ") || !strings.Contains(s, "#{==:#{session_name},pairmux}") {
		t.Fatalf("argv = %q", got)
	}
}
