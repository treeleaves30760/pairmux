package cli

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/muxd"
	"github.com/treeleaves30760/pairmux/internal/output"
)

// attach --stream asks the built-in attach for a stream client, prints
// nothing of its own however the attach ends (it implies --quiet), and maps
// an older server's refusal to E_TMUX.
func TestAttachStream(t *testing.T) {
	withTTY(t, true, false)
	var got []muxd.AttachOptions
	oldAttach := builtinAttach
	t.Cleanup(func() { builtinAttach = oldAttach })
	builtinAttach = func(socket, pane string, opt muxd.AttachOptions) (muxd.AttachResult, error) {
		got = append(got, opt)
		return muxd.AttachResult{Message: "terminal build exited with status 0"}, nil
	}
	var buf bytes.Buffer
	c := builtinCtx(t, &buf, "build")
	if rc := c.cmdAttach([]string{"build", "--stream"}); rc != 0 || buf.Len() != 0 {
		t.Fatalf("rc %d, printed %q", rc, buf.String())
	}
	if len(got) != 1 || !got[0].Stream || got[0].IgnoreSize {
		t.Fatalf("attach options %+v", got)
	}

	builtinAttach = func(string, string, muxd.AttachOptions) (muxd.AttachResult, error) {
		return muxd.AttachResult{}, fmt.Errorf("attach: %w", muxd.ErrStreamUnsupported)
	}
	if rc := c.cmdAttach([]string{"build", "--stream"}); rc != 1 {
		t.Fatalf("rc = %d", rc)
	}
	if e := decode(t, &buf); e.Error == nil || e.Error.Code != output.CodeTmux || !strings.Contains(e.Error.Message, "older pairmux") {
		t.Fatalf("older server: %+v", e.Error)
	}
}

// --stream and --ignore-size cannot be combined (E_BAD_ARGS, nothing
// attached), and --stream is refused on tmux with a pointer to the built-in
// backend, before anything else is checked.
func TestAttachStreamArgumentErrors(t *testing.T) {
	withTTY(t, true, false)
	calls := withBuiltinAttach(t, "", muxd.AttachResult{})
	var buf bytes.Buffer
	c := builtinCtx(t, &buf, "build")
	if rc := c.cmdAttach([]string{"build", "--stream", "--ignore-size"}); rc != 1 {
		t.Fatalf("rc = %d", rc)
	}
	if e := decode(t, &buf); e.Error == nil || e.Error.Code != output.CodeBadArgs || !strings.Contains(e.Error.Message, "mutually exclusive") || len(*calls) != 0 {
		t.Fatalf("envelope %+v, calls %v", e.Error, *calls)
	}

	buf.Reset()
	tc := newTestCtx(&buf, true)
	if rc := tc.cmdAttach([]string{"build", "--stream"}); rc != 1 {
		t.Fatalf("tmux rc = %d", rc)
	}
	e := decode(t, &buf)
	if e.Error == nil || e.Error.Code != output.CodeBadArgs || !strings.Contains(e.Error.Message, "tmux backend") ||
		!strings.Contains(e.Error.Hint, "PAIRMUX_BACKEND=builtin") {
		t.Fatalf("tmux: %+v", e.Error)
	}
}

// new --hold-output needs a program terminal: an interactive shell's new
// waits for its first prompt, which means reading its output. The refusal
// comes before any multiplexer is contacted.
func TestNewHoldOutputNeedsAProgram(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	if rc := c.cmdNew([]string{"--name", "a", "--hold-output"}); rc != 1 {
		t.Fatalf("rc = %d", rc)
	}
	if e := decode(t, &buf); e.Error == nil || e.Error.Code != output.CodeBadArgs || !strings.Contains(e.Error.Message, "--hold-output needs a program terminal") {
		t.Fatalf("envelope %+v", e.Error)
	}
}
