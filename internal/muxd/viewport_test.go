package muxd

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/rundir"
	"github.com/treeleaves30760/pairmux/internal/vt"
)

// rawClient is an attached test client that keeps what the server sent it.
type rawClient struct {
	conn net.Conn
	mu   sync.Mutex
	out  bytes.Buffer
	exit string
	done chan struct{}
}

func attachClient(t *testing.T, c *Client, op, id string, cols, rows int) *rawClient {
	t.Helper()
	conn, err := c.dial()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeMsg(conn, request{Op: op, Proto: protoVersion, Pane: id, Cols: cols, Rows: rows}); err != nil {
		t.Fatal(err)
	}
	var resp response
	if err := readMsg(conn, &resp); err != nil || !resp.OK {
		t.Fatalf("%s response %+v, %v", op, resp, err)
	}
	rc := &rawClient{conn: conn, done: make(chan struct{})}
	go func() {
		defer close(rc.done)
		for {
			typ, payload, err := readFrame(conn)
			if err != nil {
				return
			}
			rc.mu.Lock()
			switch typ {
			case frameOutput:
				rc.out.Write(payload)
			case frameExit:
				rc.exit = string(payload)
			}
			rc.mu.Unlock()
		}
	}()
	t.Cleanup(func() { conn.Close() })
	return rc
}

func (rc *rawClient) bytes() []byte {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return append([]byte(nil), rc.out.Bytes()...)
}

func (rc *rawClient) resize(cols, rows int) {
	rc.conn.Write(encodeFrame(frameResize, resizePayload(cols, rows)))
}

func (rc *rawClient) detach() {
	rc.conn.Write(encodeFrame(frameDetach, nil))
	<-rc.done
}

// screenAs replays what a client received into an emulator of its size.
func (rc *rawClient) screenAs(cols, rows int) *vt.Screen {
	s := vt.New(cols, rows, 0)
	s.Feed(rc.bytes())
	return s
}

func wantSize(t *testing.T, c *Client, id string, cols, rows, attached int) {
	t.Helper()
	waitFor(t, fmt.Sprintf("pane %dx%d with %d attached", cols, rows, attached), func() bool {
		s, err := c.PaneScreen(id)
		return err == nil && s.Cols == cols && s.Rows == rows && s.Attached == attached
	})
	// And it stays so: nothing resizes it a moment later.
	time.Sleep(50 * time.Millisecond)
	if s := screenOf(t, c, id); s.Cols != cols || s.Rows != rows {
		t.Fatalf("pane became %dx%d, want %dx%d", s.Cols, s.Rows, cols, rows)
	}
}

// An ignore-size client never changes the pane's size — attaching, resizing
// or detaching, alone or beside a sizing client — and the sizing client's
// size still wins.
func TestIgnoreSizeNeverResizes(t *testing.T) {
	c := startServer(t)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "v", Argv: sizeArgv()})
	if err != nil {
		t.Fatal(err)
	}
	viewer := attachClient(t, c, opAttachIgnoreSize, id, 80, 24)
	wantSize(t, c, id, DefaultCols, DefaultRows, 1)
	viewer.resize(40, 10)
	wantSize(t, c, id, DefaultCols, DefaultRows, 1)

	human := attachClient(t, c, "attach", id, 100, 30)
	wantSize(t, c, id, 100, 30, 2)
	viewer.resize(300, 90)
	wantSize(t, c, id, 100, 30, 2)
	human.resize(90, 25)
	wantSize(t, c, id, 90, 25, 2)
	viewer.detach()
	wantSize(t, c, id, 90, 25, 1)

	viewer = attachClient(t, c, opAttachIgnoreSize, id, 20, 5)
	wantSize(t, c, id, 90, 25, 2)
	human.detach() // the last sizing client: back to the size nobody attached has
	wantSize(t, c, id, DefaultCols, DefaultRows, 1)
	viewer.detach()
	wantSize(t, c, id, DefaultCols, DefaultRows, 0)
}

// A fit in effect when an ignore-size client attaches stays, as if the client
// were not there; while it is attached it counts as a human for FitPane.
func TestIgnoreSizeKeepsAFit(t *testing.T) {
	c := startServer(t)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "v", Argv: sizeArgv()})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.FitPane(id, 70, 20); err != nil {
		t.Fatal(err)
	}
	viewer := attachClient(t, c, opAttachIgnoreSize, id, 30, 10)
	if s := screenOf(t, c, id); s.Cols != 70 || s.Rows != 20 || !s.Fitted || s.Attached != 1 {
		t.Fatalf("fit after an ignore-size attach = %+v", s)
	}
	if err := c.FitPane(id, 60, 15); !errors.Is(err, mux.ErrPaneWatched) {
		t.Fatalf("fit while an ignore-size client is attached = %v", err)
	}
	if err := c.UnfitPane(id); err != nil {
		t.Fatal(err)
	}
	wantSize(t, c, id, DefaultCols, DefaultRows, 1)
	viewer.detach()
}

// The ignore-size client sees the pane's screen clipped to its terminal, and
// its typing reaches the program.
func TestIgnoreSizeRendersClipped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	c := startServer(t)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "v", Argv: scriptArgv(
		`printf 'abcdefghijklmnopqrstuvwxyz\n\033[31m0123456789\033[0m\n中文中文\n'; read x; echo "got-$x"; sleep 60`, "")})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "output", func() bool { s, _ := c.CapturePane(id, 0); return strings.Contains(s, "中文中文") })
	viewer := attachClient(t, c, opAttachIgnoreSize, id, 7, 4)
	waitFor(t, "clipped rendering", func() bool {
		return viewer.screenAs(7, 4).Capture(0) == "abcdefg\n0123456\n中文中\n\n"
	})
	viewer.conn.Write(encodeFrame(frameInput, []byte("typed\n")))
	waitFor(t, "typed input echoed", func() bool {
		return strings.HasPrefix(viewer.screenAs(7, 4).Capture(0), "abcdefg\n0123456\n中文中\ntyped\n") ||
			strings.Contains(viewer.screenAs(7, 4).Capture(0), "got-typ")
	})
	if s := screenOf(t, c, id); s.Cols != DefaultCols {
		t.Fatalf("pane resized to %+v", s)
	}
	// A bigger client terminal: a full repaint, the rest blank.
	viewer.resize(40, 6)
	waitFor(t, "repaint at the new size", func() bool {
		b := viewer.bytes()
		i := bytes.LastIndex(b, []byte("\x1b[2J"))
		if i < 0 {
			return false
		}
		s := vt.New(40, 6, 0)
		s.Feed(b[i:])
		return strings.Contains(s.Capture(0), "abcdefghijklmnopqrstuvwxyz\n0123456789\n中文中文\ntyped\ngot-typed\n")
	})
	c.KillWindowOf(id)
	waitFor(t, "exit frame", func() bool {
		viewer.mu.Lock()
		defer viewer.mu.Unlock()
		return strings.Contains(viewer.exit, "exited")
	})
}

// A burst of output is coalesced into few renderings, and the last one shows
// the final screen.
func TestIgnoreSizeCoalesces(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	c := startServer(t)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "v", Argv: scriptArgv(
		`read x; i=0; while [ $i -lt 3000 ]; do echo "line $i"; i=$((i+1)); done; echo finished; sleep 60`, "")})
	if err != nil {
		t.Fatal(err)
	}
	viewer := attachClient(t, c, opAttachIgnoreSize, id, 30, DefaultRows+5) // sees every row
	c.SendLiteral(id, "go\n")
	waitFor(t, "the final screen", func() bool {
		return strings.Contains(viewer.screenAs(30, DefaultRows+5).Capture(0), "line 2999\nfinished\n")
	})
	frames := bytes.Count(viewer.bytes(), []byte("\x1b[?2026h"))
	if frames > 1500 {
		t.Fatalf("%d renderings for 3000 lines: not coalesced", frames)
	}
	t.Logf("%d renderings for 3000 lines", frames)
}

// A sizing client receives exactly the same bytes whether or not an
// ignore-size client is attached beside it.
func TestIgnoreSizeLeavesSizingStreamUnchanged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	c := startServer(t)
	script := `read x; printf 'hello \033[1;32mworld\033[0m\n'; printf '\033[?1049h\033[2J\033[Hfull screen\033[?2004h'; ` +
		`i=0; while [ $i -lt 200 ]; do printf 'row %d 中文 é\r\n' $i; i=$((i+1)); done; printf '\033[?1049ldone\n'; sleep 60`
	run := func(withViewer bool) []byte {
		id, err := c.NewWindow(mux.NewWindowReq{Name: fmt.Sprint("s", withViewer), Argv: scriptArgv(script, "")})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "shell", func() bool { s, err := c.PaneScreen(id); return err == nil && s.Cols > 0 })
		human := attachClient(t, c, "attach", id, 90, 30)
		if withViewer {
			attachClient(t, c, opAttachIgnoreSize, id, 33, 11)
		}
		time.Sleep(100 * time.Millisecond)
		c.SendLiteral(id, "go\n")
		waitFor(t, "done", func() bool { s, _ := c.CapturePane(id, 0); return strings.Contains(s, "done") })
		time.Sleep(100 * time.Millisecond)
		return human.bytes()
	}
	alone, beside := withoutDoubledCR(run(false)), withoutDoubledCR(run(true))
	if !bytes.Equal(alone, beside) {
		t.Fatalf("sizing stream changed by an ignore-size client:\nalone  %q\nbeside %q", alone, beside)
	}
}

// A row normally ends in \r\r\n: the script's own \r\n, with the \n turned
// into \r\n by the kernel's line discipline. Under a flood one row can end
// in \r\r\r\n instead. It was seen once, on a macOS runner, in the run
// without the viewer (2026-12-17). The server passes a pane's bytes through
// as they come, so the extra \r is the pty's, most likely a \r written again
// after the output queue filled between it and its \n. A terminal shows the
// same thing either way, and it says nothing about who is attached.
var crRun = regexp.MustCompile(`\r+\n`)

func withoutDoubledCR(stream []byte) []byte {
	return crRun.ReplaceAll(stream, []byte("\r\n"))
}

// A server from an older pairmux answers the ignore-size attach as an
// unknown operation: that is refused with ErrIgnoreSizeUnsupported, never
// turned into a sizing attach.
func TestIgnoreSizeAgainstAnOlderServer(t *testing.T) {
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	if _, err := rundir.Ensure(); err != nil {
		t.Fatal(err)
	}
	socket := fmt.Sprintf("old%d", time.Now().UnixNano()%100000)
	path, err := rundir.SocketPath(socket)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			var req request
			if readMsg(conn, &req) == nil {
				_ = writeMsg(conn, response{Proto: 1, Error: fmt.Sprintf("unknown operation %q", req.Op)})
			}
			conn.Close()
		}
	}()
	conn, err := New(socket).dial()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	writeMsg(conn, request{Op: opAttachIgnoreSize, Proto: protoVersion, Pane: "%0", Cols: 80, Rows: 24})
	var resp response
	if err := readMsg(conn, &resp); err != nil {
		t.Fatal(err)
	}
	if err := attachRefusal(opAttachIgnoreSize, resp.Error); !errors.Is(err, ErrIgnoreSizeUnsupported) {
		t.Fatalf("refusal = %v", err)
	}
	if err := attachRefusal("attach", "can't find pane: %9"); errors.Is(err, ErrIgnoreSizeUnsupported) || !strings.Contains(err.Error(), "can't find pane") {
		t.Fatalf("plain refusal = %v", err)
	}
}

// On a terminal with a home size of its own (new --size), "the size it has
// with nobody sizing it" is that home size, not the default: an ignore-size
// client alone never moves it off it, and when the last sizing client leaves
// while a viewer stays, the pane returns to it and the viewer is redrawn.
func TestIgnoreSizeKeepsTheHomeSize(t *testing.T) {
	c := startServer(t)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "home", Argv: scriptArgv(
		`trap 'echo "size $(stty size)"' WINCH; echo "size $(stty size)"; while :; do sleep 0.1; done`,
		`ping -n 60 127.0.0.1 >NUL`), Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	wantSize(t, c, id, 100, 30, 0)

	// Alone: attach, resize, detach — the home size throughout.
	viewer := attachClient(t, c, opAttachIgnoreSize, id, 40, 10)
	wantSize(t, c, id, 100, 30, 1)
	viewer.resize(150, 45)
	wantSize(t, c, id, 100, 30, 1)
	viewer.detach()
	wantSize(t, c, id, 100, 30, 0)

	// A sizing client at another size, a viewer beside it; the sizing
	// client leaves: back to the home size, not DefaultCols x DefaultRows.
	human := attachClient(t, c, "attach", id, 80, 20)
	wantSize(t, c, id, 80, 20, 1)
	viewer = attachClient(t, c, opAttachIgnoreSize, id, 120, 40)
	wantSize(t, c, id, 80, 20, 2)
	human.detach()
	wantSize(t, c, id, 100, 30, 1)
	if runtime.GOOS != "windows" {
		// The viewer shows exactly the 100x30 pane (the program has printed
		// its new size), padded with blank rows to its own 40.
		waitFor(t, "the viewer redrawn at the home size", func() bool {
			pane, err := c.CapturePane(id, 0)
			if err != nil || !strings.Contains(pane, "size 30 100") {
				return false
			}
			return viewer.screenAs(120, 40).Capture(0) == pane+strings.Repeat("\n", 10)
		})
	}
	viewer.detach()
	wantSize(t, c, id, 100, 30, 0)
}
