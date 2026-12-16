package cli

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/muxd"
)

func TestAttachGuidance(t *testing.T) {
	withTTY(t, true, false)
	withBuiltinAttach(t, "", muxd.AttachResult{})
	t.Setenv("PAIRMUX_ATTACH_PARENT", "")
	for _, tc := range []struct {
		env           string
		flags         []string
		hint, manager bool
	}{
		{"", nil, true, true},
		{"0", []string{"--ignore-size"}, false, true},
		{"", []string{"--quiet"}, false, false},
		{"1", []string{"--quiet"}, true, false},
		{"1", []string{"--stream"}, false, false},
	} {
		t.Setenv("PAIRMUX_ATTACH_HINT", tc.env)
		var opt muxd.AttachOptions
		builtinAttach = func(_, _ string, options muxd.AttachOptions) (muxd.AttachResult, error) {
			opt = options
			return muxd.AttachResult{}, nil
		}
		var buf bytes.Buffer
		c := builtinCtx(t, &buf, "build")
		c.aliases = map[string]string{"build": "worker/build"}
		if rc := c.cmdAttach(append([]string{"build"}, tc.flags...)); rc != 0 {
			t.Fatalf("attach: %d %s", rc, buf.String())
		}
		if opt.Hint != tc.hint || opt.Manager != tc.manager || opt.BackToManager {
			t.Fatalf("%+v: options %+v", tc, opt)
		}
		if opt.Stream {
			if opt.Note != nil || opt.Label != "" {
				t.Fatal("stream has interactive options")
			}
			continue
		}
		if opt.Label != "worker/build" || opt.Note == nil {
			t.Fatalf("attach options %+v", opt)
		}
		if err := opt.Note("from attach"); err != nil {
			t.Fatal(err)
		}
		if rc := c.cmdNote([]string{"build", "from", "command"}); rc != 0 {
			t.Fatalf("note: %d %s", rc, buf.String())
		}
		j, err := journal.Open(c.terminalDir("build"))
		if err != nil {
			t.Fatal(err)
		}
		if notes := readUnseenNotes(j); !slices.Equal(notes, []string{"from attach", "from command"}) {
			t.Fatalf("notes: %q", notes)
		}
	}
}

func TestAttachManager(t *testing.T) {
	withTTY(t, true, false)
	withBuiltinAttach(t, "", muxd.AttachResult{})
	old := runAttachManager
	t.Cleanup(func() { runAttachManager = old })
	var sockets []string
	runAttachManager = func(socket string) error { sockets = append(sockets, socket); return nil }
	for _, parent := range []string{"", "tui"} {
		t.Setenv("PAIRMUX_ATTACH_PARENT", parent)
		var buf bytes.Buffer
		c := builtinCtx(t, &buf, "build")
		c.origSocket = "start"
		builtinAttach = func(_, _ string, opt muxd.AttachOptions) (muxd.AttachResult, error) {
			if !opt.Manager || opt.BackToManager != (parent == "tui") {
				t.Errorf("parent %q: %+v", parent, opt)
			}
			return muxd.AttachResult{Detached: true, Manager: true}, nil
		}
		if rc := c.cmdAttach([]string{"build"}); rc != 0 || buf.Len() != 0 {
			t.Fatalf("manager: %d %q", rc, buf.String())
		}
	}
	if !slices.Equal(sockets, []string{"start"}) {
		t.Fatalf("manager launches %v", sockets)
	}
}

func TestNotePrompt(t *testing.T) {
	old := noteInput
	t.Cleanup(func() { noteInput = old })
	var buf bytes.Buffer
	c := builtinCtx(t, &buf, "build")
	c.aliases = map[string]string{"build": "api/build"}
	c.JSON = false
	const prompt = "note for the agent driving api/build: "
	for _, line := range []string{"\r\n", "", "你說 'ok'\r\nsecond line\n"} {
		buf.Reset()
		noteInput = func(*Ctx) (io.Reader, bool) { return strings.NewReader(line), true }
		if rc := c.cmdNote([]string{"build"}); rc != 0 || !strings.HasPrefix(buf.String(), prompt) {
			t.Fatalf("note: %d %q", rc, buf.String())
		}
		if cancelled := strings.Contains(buf.String(), "no note recorded"); cancelled != (!strings.Contains(line, "ok")) {
			t.Errorf("line %q response %q", line, buf.String())
		}
	}
	j, err := journal.Open(c.terminalDir("build"))
	if err != nil {
		t.Fatal(err)
	}
	if notes := readUnseenNotes(j); !slices.Equal(notes, []string{"你說 'ok'"}) {
		t.Fatalf("notes: %q", notes)
	}
	buf.Reset()
	c.JSON = true
	noteInput = func(*Ctx) (io.Reader, bool) { return strings.NewReader("\n"), true }
	if rc := c.cmdNote([]string{"build"}); rc != 0 || decode(t, &buf).Status != "cancelled" {
		t.Fatalf("json: %d %s", rc, buf.String())
	}
	buf.Reset()
	noteInput = func(*Ctx) (io.Reader, bool) { return strings.NewReader("not interactive\n"), false }
	if rc := c.cmdNote([]string{"build"}); rc != 2 {
		t.Fatalf("noninteractive: %d %q", rc, buf.String())
	}
}
