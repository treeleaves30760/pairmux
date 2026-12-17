//go:build !windows

package muxd

import (
	"path/filepath"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

// A paste goes between the bracketed-paste markers exactly when the pane's
// program has asked for them, and reaches it as typed text otherwise.
func TestSendPaste(t *testing.T) {
	c := startServer(t)
	for _, tc := range []struct {
		name      string
		enable    string
		bracketed bool
	}{
		{"bracketed", `\033[?2004h`, true},
		{"plain", ``, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			journal := filepath.Join(t.TempDir(), "raw.log")
			// cat -v shows the bytes the program read, escapes spelled out.
			script := `stty raw -echo; printf '` + tc.enable + `READY\n'; exec cat -v`
			id, err := c.NewWindow(mux.NewWindowReq{Name: tc.name, Argv: []string{"/bin/sh", "-c", script}, Journal: journal})
			if err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the program to start", func() bool { return fileContains(journal, "READY") })
			var m mux.Mux = c
			got, err := mux.SendPaste(m, id, "first line\nsecond")
			if err != nil || got != tc.bracketed {
				t.Fatalf("SendPaste = %v, %v; want bracketed %v", got, err, tc.bracketed)
			}
			waitFor(t, "the text to arrive", func() bool { return fileContains(journal, "second") })
			if err := c.SendKeys(id, "Enter"); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "Enter to arrive", func() bool { return fileContains(journal, "second^[[201~^M") || fileContains(journal, "second^M") })
			if want := "^[[200~first line"; fileContains(journal, want) != tc.bracketed {
				t.Errorf("paste start marker present = %v, want %v", !tc.bracketed, tc.bracketed)
			}
			if want := "second^[[201~^M"; fileContains(journal, want) != tc.bracketed {
				t.Errorf("paste end marker before Enter present = %v, want %v", !tc.bracketed, tc.bracketed)
			}
		})
	}
	if _, err := c.SendPaste("%999", "x"); err == nil {
		t.Error("a paste into a pane that does not exist succeeded")
	}
}
