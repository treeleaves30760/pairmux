package tmux

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/state"
)

func TestCheckDisplayed(t *testing.T) {
	tests := []struct {
		pane, out, rest string
		ok              bool
	}{
		{"%3", "%3|/dev/ttys004\n", "/dev/ttys004", true},
		{"%3", "%3|\n", "", true},                 // a field that is legitimately empty
		{"%3", "%3|0 \n", "0 ", true},             // trailing empty field kept
		{"%3", "%3|a|b\n", "a|b", true},           // only the first separator splits
		{"%9999", "|\n", "", false},               // tmux 3.4/3.7b on a missing pane
		{"%9999", "|       \n", "", false},        // PaneScreen's format on a missing pane
		{"%9999", "\n", "", false},                // no separator at all
		{"%9999", "", "", false},                  // no output
		{"%9999", "%0|/dev/ttys001\n", "", false}, // another pane answered
		{"pairmux:w", "%5|x\n", "x", true},        // a non-id target needs some pane
		{"pairmux:w", "|x\n", "", false},
	}
	for _, tt := range tests {
		rest, err := checkDisplayed(tt.pane, tt.out)
		if (err == nil) != tt.ok || rest != tt.rest {
			t.Errorf("checkDisplayed(%q, %q) = %q, %v; want %q ok=%v", tt.pane, tt.out, rest, err, tt.rest, tt.ok)
		}
		if err != nil {
			if !strings.Contains(err.Error(), "can't find pane") || !strings.Contains(err.Error(), tt.pane) {
				t.Errorf("error %q does not name the missing pane", err)
			}
			if state.IsNoServer(err) || errors.Is(err, mux.ErrFitUnsupported) || errors.Is(err, mux.ErrPaneWatched) {
				t.Errorf("error %q must be a plain error", err)
			}
		}
	}
}

// Every method built on display fails for a pane tmux does not know, which it
// answers with success and empty fields.
func TestDisplayMethodsMissingPane(t *testing.T) {
	calls := map[string]func(c *Client) error{
		"PaneTTY":      func(c *Client) error { _, err := c.PaneTTY("%9999"); return err },
		"PaneAudience": func(c *Client) error { _, _, err := c.PaneAudience("%9999"); return err },
		"PaneScreen":   func(c *Client) error { _, err := c.PaneScreen("%9999"); return err },
		"FitPane":      func(c *Client) error { return c.FitPane("%9999", 80, 24) },
		"UnfitPane":    func(c *Client) error { return c.UnfitPane("%9999") },
	}
	for name, call := range calls {
		r := &recRunner{outs: []string{"|\n"}}
		err := call(newClient(r))
		if err == nil || !strings.Contains(err.Error(), "can't find pane: %9999") {
			t.Errorf("%s(missing pane) = %v, want can't find pane", name, err)
		}
		if len(r.calls) != 1 {
			t.Errorf("%s: %d tmux calls after the pane was found missing, want 1", name, len(r.calls))
		}
		if got := r.calls[0][3:7]; !reflect.DeepEqual(got, []string{"display", "-p", "-t", "%9999"}) {
			t.Errorf("%s argv %q", name, r.calls[0])
		}
		if f := r.calls[0][len(r.calls[0])-1]; !strings.HasPrefix(f, "#{pane_id}|") {
			t.Errorf("%s format %q does not lead with #{pane_id}|", name, f)
		}
	}
}

func TestPaneTTYAndAudience(t *testing.T) {
	r := &recRunner{outs: []string{"%2|/dev/pts/7\n", "%2|1 1\n"}}
	c := newClient(r)
	if tty, err := c.PaneTTY("%2"); err != nil || tty != "/dev/pts/7" {
		t.Fatalf("PaneTTY = %q, %v", tty, err)
	}
	if n, active, err := c.PaneAudience("%2"); err != nil || n != 1 || !active {
		t.Fatalf("PaneAudience = %d, %v, %v", n, active, err)
	}
}

// A pane killed between list-panes and its unfit does not fail ReleaseFits.
func TestReleaseFitsSkipsVanishedPane(t *testing.T) {
	r := &recRunner{outs: []string{"%1 100 220x50\n", "|\n"}}
	if err := newClient(r).ReleaseFits(nil); err != nil {
		t.Fatalf("ReleaseFits = %v, want nil for a pane that went away", err)
	}
}
