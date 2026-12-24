package muxd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/rundir"
)

// Exact bytes need a Unix pty: ConPTY re-renders whatever the program writes.
func exactBytesOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("ConPTY output is conhost's rendering of the console, not the program's bytes")
	}
}

// streamReader collects everything a stream client receives.
type streamReader struct {
	s    *Stream
	mu   sync.Mutex
	buf  bytes.Buffer
	done chan struct{}
	err  error
}

func attachStreamClient(t *testing.T, c *Client, id string, cols, rows int) *Stream {
	t.Helper()
	s, err := c.attachStream(id, cols, rows)
	if err != nil {
		t.Fatalf("attach-stream: %v", err)
	}
	t.Cleanup(func() { s.conn.Close() })
	return s
}

func readAll(s *Stream) *streamReader {
	r := &streamReader{s: s, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		b := make([]byte, 32<<10)
		for {
			n, err := s.Read(b)
			r.mu.Lock()
			r.buf.Write(b[:n])
			if err != nil {
				r.err = err
			}
			r.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return r
}

func (r *streamReader) bytes() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]byte(nil), r.buf.Bytes()...)
}

func (r *streamReader) waitFor(t *testing.T, s string) {
	t.Helper()
	waitFor(t, fmt.Sprintf("stream to contain %q", s), func() bool { return bytes.Contains(r.bytes(), []byte(s)) })
}

func (rc *rawClient) waitFor(t *testing.T, s string) {
	t.Helper()
	waitFor(t, fmt.Sprintf("client to contain %q", s), func() bool { return bytes.Contains(rc.bytes(), []byte(s)) })
}

// stepScript is a program that prints nothing until it is told to, then the
// given chunks one per line of input (echo off, so the input itself prints
// nothing), and waits. ready waits until echo is off: input sent before that
// would be echoed into the output.
func stepScript(t *testing.T, chunks ...string) (argv []string, ready func()) {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "echo-off")
	var b strings.Builder
	fmt.Fprintf(&b, "stty -echo; : >'%s'; ", marker)
	for _, c := range chunks {
		fmt.Fprintf(&b, "read x; printf '%s'; ", c)
	}
	b.WriteString("read x")
	return []string{"/bin/sh", "-c", b.String()}, func() { waitMarker(t, marker) }
}

func next(t *testing.T, c *Client, id string) {
	t.Helper()
	if err := c.SendLiteral(id, "\n"); err != nil {
		t.Fatal(err)
	}
}

// A stream client gets exactly the program's bytes — across resizes (nothing
// injected), alternate screen switches and RIS (passed through as written) —
// while a plain sizing client on the same pane gets the emulated alternate
// screen with its renderings.
func TestStreamIsTheProgramsBytes(t *testing.T) {
	exactBytesOnly(t)
	c := startServer(t)
	argv, ready := stepScript(t,
		`one`, `\033[?1049halt`, `\033[?1049lmain\033cris`, `\033[?47hx\033[?47l\033[?1047hy\033[?1047l`, `end`)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "s", Argv: argv})
	if err != nil {
		t.Fatal(err)
	}
	s := attachStreamClient(t, c, id, 80, 24)
	plain := attachClient(t, c, "attach", id, 80, 24)
	r := readAll(s)
	wantSize(t, c, id, 80, 24, 2)

	ready()
	next(t, c, id)
	r.waitFor(t, "one")
	if err := s.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	wantSize(t, c, id, 100, 30, 2)
	next(t, c, id)
	r.waitFor(t, "alt")
	plain.resize(90, 20)
	wantSize(t, c, id, 90, 20, 2)
	next(t, c, id)
	r.waitFor(t, "ris")
	next(t, c, id)
	r.waitFor(t, "y\x1b[?1047l")
	s.Resize(70, 20)
	wantSize(t, c, id, 70, 20, 2)
	next(t, c, id)
	r.waitFor(t, "end")
	plain.waitFor(t, "end")

	want := "one\x1b[?1049halt\x1b[?1049lmain\x1bcris\x1b[?47hx\x1b[?47l\x1b[?1047hy\x1b[?1047lend"
	if got := string(r.bytes()); got != want {
		t.Fatalf("stream client got %q\nwant %q", got, want)
	}
	pb := plain.bytes()
	if bytes.Contains(pb, []byte("\x1b[?1049h")) || bytes.Contains(pb, []byte("\x1bc")) {
		t.Fatalf("the plain client was sent an alternate screen switch or RIS: %q", pb)
	}
	// Its initial render, one per resize (3), and one per buffer change (2
	// for ?1049, 1 for RIS, 4 for ?47/?1047).
	if n := bytes.Count(pb, []byte("\x1b[H\x1b[2J")); n < 1+3+7 {
		t.Fatalf("the plain client got %d renderings, want at least 11: %q", n, pb)
	}
}

// A stream client attaching late gets one synchronisation frame: nothing
// when the pane has read no output yet, a Render on the main screen, and
// ESC[?1049h then a Render on the alternate screen.
func TestStreamSynchronisationFrame(t *testing.T) {
	exactBytesOnly(t)
	c := startServer(t)
	argv, ready := stepScript(t, `hello`, `\033[?1049hinalt`, `more`)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "s", Argv: argv})
	if err != nil {
		t.Fatal(err)
	}
	// Nothing read yet: the stream begins with the program's first byte.
	time.Sleep(200 * time.Millisecond)
	first := readAll(attachStreamClient(t, c, id, 80, 24))
	ready()
	next(t, c, id)
	first.waitFor(t, "hello")
	if got := string(first.bytes()); got != "hello" {
		t.Fatalf("first client got %q, want exactly the program's output", got)
	}

	main := readAll(attachStreamClient(t, c, id, 80, 24))
	waitFor(t, "main-screen sync frame", func() bool { return bytes.Contains(main.bytes(), []byte("hello")) })
	mb := main.bytes()
	if !bytes.HasPrefix(mb, []byte("\x1b[?25l")) || bytes.Contains(mb, []byte("\x1b[?1049h")) {
		t.Fatalf("main-screen sync frame %q: want a Render and no screen switch", mb)
	}

	next(t, c, id)
	first.waitFor(t, "inalt")
	alt := readAll(attachStreamClient(t, c, id, 80, 24))
	waitFor(t, "alt-screen sync frame", func() bool { return bytes.Contains(alt.bytes(), []byte("inalt")) })
	ab := alt.bytes()
	if !bytes.HasPrefix(ab, []byte("\x1b[?1049h\x1b[?25l")) {
		t.Fatalf("alt-screen sync frame %q: want ESC[?1049h then a Render", ab)
	}
	if bytes.Contains(ab, []byte("hello")) {
		t.Fatalf("alt-screen sync frame %q renders the main screen", ab)
	}

	next(t, c, id)
	for _, r := range []*streamReader{first, main, alt} {
		r.waitFor(t, "more")
	}
	if got := string(first.bytes()); got != "hello\x1b[?1049hinaltmore" {
		t.Fatalf("first client got %q", got)
	}
	if !bytes.HasSuffix(main.bytes(), []byte("\x1b[?25h\x1b[?1049hinaltmore")) || !bytes.HasSuffix(alt.bytes(), []byte("\x1b[?25hmore")) {
		t.Fatalf("after the sync frame: %q / %q", main.bytes(), alt.bytes())
	}
}

// endAtCleanup kills the pane when the test ends, and returns only once its
// journal is closed (KillWindowOf waits for that). Register it after the
// t.TempDir holding the journal: cleanups run last-registered first, and
// Windows cannot remove a file the server still has open. startServer's
// KillServer would come too late, since it is registered before the TempDir.
func endAtCleanup(t *testing.T, c *Client, id string) {
	t.Helper()
	t.Cleanup(func() { _ = c.KillWindowOf(id) })
}

// named gives the pane its @pairmux_name, without which ListManaged (and so
// listedPane) never lists it, and checks that it is listed: an assertion that
// it is gone can then fail.
func named(t *testing.T, c *Client, id string) {
	t.Helper()
	if err := c.SetPaneOption(id, core.PaneOptName, "p"+strings.TrimPrefix(id, "%")); err != nil {
		t.Fatal(err)
	}
	if _, ok := listedPane(t, c, id); !ok {
		t.Fatalf("pane %s is not listed after being named", id)
	}
}

// waitMarker waits until the program has created path: it does so after
// printing, so a check that its output is held means something.
func waitMarker(t *testing.T, path string) {
	t.Helper()
	waitFor(t, "the program to have printed ("+filepath.Base(path)+")", func() bool {
		_, err := os.Stat(path)
		return err == nil
	})
}

// seqOutput is what `seq 1 n` prints. The terminal is in raw mode (no
// output processing): darwin's ONLCR writes the CR of a CR LF twice when the
// terminal's buffer fills between the two, which a stall makes likely.
func seqOutput(n int) []byte {
	var b bytes.Buffer
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "%d\n", i)
	}
	return b.Bytes()
}

func journalSize(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return -1
	}
	return fi.Size()
}

// stalledPane starts `seq 1 n` with a stream client that does not read and
// returns once the pane has stopped reading (its journal no longer grows,
// short of the whole output).
func stalledPane(t *testing.T, n int) (c *Client, id, jpath string, s *Stream, want []byte) {
	t.Helper()
	exactBytesOnly(t)
	old := streamBacklog
	streamBacklog = 64 << 10
	t.Cleanup(func() { streamBacklog = old })
	c = startServer(t)
	jpath = filepath.Join(t.TempDir(), "raw.log")
	want = seqOutput(n)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "bp", Argv: []string{"/bin/sh", "-c", fmt.Sprintf("stty raw -echo; printf R; read x; seq 1 %d; read x", n)},
		Journal: jpath, HoldOutput: true})
	if err != nil {
		t.Fatal(err)
	}
	endAtCleanup(t, c, id)
	named(t, c, id)
	s = attachStreamClient(t, c, id, 80, 24)
	// Echo is off once R arrives: the input that starts seq is not echoed.
	if b := make([]byte, 1); func() bool { n, err := s.Read(b); return n != 1 || err != nil || b[0] != 'R' }() {
		t.Fatal("the program's first byte did not arrive")
	}
	next(t, c, id)
	var last int64 = -1
	stable := 0
	// Stalled: it read most of what the backlog holds, then stopped (not
	// merely a pane that has not started yet). The pane stops at the read that
	// would pass the backlog, so how far short of it that is depends on the
	// size of the reads, and how far past it on the socket's own buffer.
	waitFor(t, "the pane to stall", func() bool {
		size := journalSize(jpath)
		if size == last && size > int64(streamBacklog)/2 {
			stable++
		} else {
			stable = 0
		}
		last = size
		return stable >= 15 // 300ms without growth
	})
	if last >= int64(1+len(want)) {
		t.Fatalf("the pane read all %d bytes with nobody reading the stream", last)
	}
	return c, id, jpath, s, want
}

// A stream client that does not read stalls the pane instead of being
// redrawn: nothing is dropped, everything arrives in order once it reads,
// also after the program exited meanwhile, and the pane stays usable while
// stalled (peek, send, the audience, another attach).
func TestStreamBackpressure(t *testing.T) {
	c, id, jpath, s, want := stalledPane(t, 300000)

	done := make(chan error, 1)
	go func() {
		_, err := c.CapturePane(id, 0)
		if err == nil {
			_, _, err = c.PaneAudience(id)
		}
		if err == nil {
			err = c.SendLiteral(id, "\n") // ends the program once seq is done
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("peek/send/audience blocked by a stalled pane")
	}
	viewer := attachClient(t, c, opAttachIgnoreSize, id, 40, 10)
	viewer.detach()

	// Longer than the drain a terminal gets after its program's exit (2s):
	// the stall must not count against it.
	time.Sleep(3 * time.Second)
	r := readAll(s)
	select {
	case <-r.done:
	case <-time.After(30 * time.Second):
		t.Fatalf("stream did not end; got %d of %d bytes", len(r.bytes()), len(want))
	}
	if !errors.Is(r.err, io.EOF) {
		t.Fatalf("stream ended with %v", r.err)
	}
	if got := r.bytes(); !bytes.Equal(got, want) {
		k := commonPrefix(got, want)
		t.Fatalf("stream got %d bytes, want %d; they differ at %d: %q vs %q", len(got), len(want), k, got[k:min(k+20, len(got))], want[k:min(k+20, len(want))])
	}
	if j, _ := os.ReadFile(jpath); !bytes.Equal(j, append([]byte("R"), want...)) {
		t.Fatalf("journal has %d bytes, want %d", len(j), len(want))
	}
}

func commonPrefix(a, b []byte) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// Killing a pane stalled by a stream client works, and promptly.
func TestStreamBackpressureKill(t *testing.T) {
	c, id, _, _, _ := stalledPane(t, 300000)
	start := time.Now()
	if err := c.KillWindowOf(id); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("kill took %s", d)
	}
	if _, ok := listedPane(t, c, id); ok {
		t.Fatal("killed pane still listed")
	}
}

// A stalled stream client that goes away lets the pane read on.
func TestStreamBackpressureDisconnect(t *testing.T) {
	c, id, jpath, s, want := stalledPane(t, 300000)
	if n, _, _ := c.PaneAudience(id); n != 1 {
		t.Fatalf("audience %d with the stream client attached", n)
	}
	s.conn.Close()
	waitFor(t, "the journal to receive everything", func() bool { return journalSize(jpath) == int64(1+len(want)) })
	if n, _, _ := c.PaneAudience(id); n != 0 {
		t.Fatalf("audience %d after the stream client left", n)
	}
}

// Server shutdown is not held up by a stalled pane.
func TestStreamBackpressureKillServer(t *testing.T) {
	c, _, _, _, _ := stalledPane(t, 300000)
	start := time.Now()
	if err := c.KillServer(); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("kill-server took %s", d)
	}
}

// A held pane reads nothing until the first sizing attach; an ignore-size
// attach does not release it; a stream client attaching to it gets the
// program's output from the first byte, with no synchronisation frame.
func TestHoldOutput(t *testing.T) {
	exactBytesOnly(t)
	c := startServer(t)
	dir := t.TempDir()
	jpath, marker := filepath.Join(dir, "raw.log"), filepath.Join(dir, "printed")
	id, err := c.NewWindow(mux.NewWindowReq{Name: "h", Journal: jpath, HoldOutput: true,
		Argv: []string{"/bin/sh", "-c", `stty -echo; printf 'early\033[?1049hbird'; : >'` + marker + `'; read x; printf late; read x`}})
	if err != nil {
		t.Fatal(err)
	}
	endAtCleanup(t, c, id)
	waitMarker(t, marker)
	time.Sleep(100 * time.Millisecond)
	viewer := attachClient(t, c, opAttachIgnoreSize, id, 40, 10)
	time.Sleep(300 * time.Millisecond)
	if n := journalSize(jpath); n != 0 {
		t.Fatalf("held pane read %d bytes", n)
	}
	if screen, _ := c.CapturePane(id, 0); strings.TrimSpace(screen) != "" {
		t.Fatalf("held pane's screen %q", screen)
	}
	r := readAll(attachStreamClient(t, c, id, 80, 24))
	r.waitFor(t, "bird")
	next(t, c, id)
	r.waitFor(t, "late")
	if got := string(r.bytes()); got != "early\x1b[?1049hbirdlate" {
		t.Fatalf("stream got %q", got)
	}
	viewer.detach()
}

// A plain attach releases a held pane too.
func TestHoldOutputReleasedByPlainAttach(t *testing.T) {
	c := startServer(t)
	dir := t.TempDir()
	jpath, marker := filepath.Join(dir, "raw.log"), filepath.Join(dir, "printed")
	id, err := c.NewWindow(mux.NewWindowReq{Name: "h", Journal: jpath, HoldOutput: true,
		Argv: scriptArgv(`echo released; : >'`+marker+`'; sleep 30`, `echo released & type nul >"`+marker+`" & ping -n 30 127.0.0.1 >nul`)})
	if err != nil {
		t.Fatal(err)
	}
	endAtCleanup(t, c, id)
	waitMarker(t, marker)
	time.Sleep(100 * time.Millisecond)
	if n := journalSize(jpath); n != 0 {
		t.Fatalf("held pane read %d bytes", n)
	}
	attachClient(t, c, "attach", id, 80, 24)
	waitFor(t, "output after the attach", func() bool { return fileContains(jpath, "released") })
}

// A held program's exit releases its output: it is read and the exit is
// recorded as usual. Input is delivered while held.
func TestHoldOutputReleasedByExit(t *testing.T) {
	c := startServer(t)
	dir := t.TempDir()
	jpath := filepath.Join(dir, "raw.log")
	id, err := c.NewWindow(mux.NewWindowReq{Name: "h", Journal: jpath, HoldOutput: true, ExitFile: journal.ExitPath(dir),
		Argv: scriptArgv(`read x; echo "got $x"; exit 3`, `set /p x=& call echo got %x% & exit /b 3`)})
	if err != nil {
		t.Fatal(err)
	}
	endAtCleanup(t, c, id)
	named(t, c, id) // it waits for input: listed until it is sent
	if err := c.SendLiteral(id, "abc\r"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the held program's output after it exited", func() bool { return fileContains(jpath, "got abc") })
	waitFor(t, "the pane to go", func() bool { _, ok := listedPane(t, c, id); return !ok })
	if ex, ok := journal.ReadExit(dir); !ok || ex.Code == nil || *ex.Code != 3 {
		t.Fatalf("exit record %+v %v", ex, ok)
	}
}

// A held pane can be killed, also one whose program is blocked on a full
// terminal buffer.
func TestHoldOutputKill(t *testing.T) {
	old := holdBuffer
	holdBuffer = 64 << 10 // filled well within the wait below
	t.Cleanup(func() { holdBuffer = old })
	c := startServer(t)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "h", HoldOutput: true,
		Argv: scriptArgv(`while :; do echo xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx; done`, `for /l %i in (1,0,2) do @echo xxxxxxxxxxxxxxxxxxxxxxxx`)})
	if err != nil {
		t.Fatal(err)
	}
	named(t, c, id)
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	if err := c.KillWindowOf(id); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > killWait {
		t.Fatalf("kill took %s", d)
	}
	if _, ok := listedPane(t, c, id); ok {
		t.Fatal("killed pane still listed")
	}
}

// An older server refuses a held new-window and a stream attach instead of
// doing something else: the sentinels say so.
func TestStreamAndHoldAgainstAnOlderServer(t *testing.T) {
	if err := attachRefusal(opAttachStream, `unknown operation "attach-stream"`); !errors.Is(err, ErrStreamUnsupported) || !errors.Is(err, mux.ErrStreamAttachUnsupported) {
		t.Fatalf("stream refusal = %v", err)
	}
	c := oldServer(t)
	if _, err := c.NewWindow(mux.NewWindowReq{Name: "x", Argv: []string{"true"}, HoldOutput: true}); !errors.Is(err, mux.ErrHoldOutputUnsupported) {
		t.Fatalf("held new-window on an older server = %v", err)
	}
	if _, err := c.AttachStream("%0", 80, 24); !errors.Is(err, ErrStreamUnsupported) {
		t.Fatalf("attach-stream on an older server = %v", err)
	}
}

// The security property this mode exists for, stated directly: on an
// 80-column pane a program prints a 150-character token, which soft-wraps.
// The pane is then resized, enters and leaves the alternate screen, and is
// resized again. A stream client sees the token exactly once, contiguous,
// and no 8-byte piece of it anywhere else — so a scrubber that matches
// contiguous bytes masks it. The control: a plain sizing client in the same
// scenario is sent renderings that carry pieces of the token outside the
// contiguous copy, which is why the mode matters.
func TestStreamNeverSplitsASecret(t *testing.T) {
	exactBytesOnly(t)
	rng := rand.New(rand.NewSource(42))
	const alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	tok := make([]byte, 150)
	for i := range tok {
		tok[i] = alnum[rng.Intn(len(alnum))]
	}
	token := string(tok)

	c := startServer(t)
	argv, ready := stepScript(t, `$ `, token, `\033[?1049hTUI\033[?1049l`, `$ `)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "secret", Argv: argv})
	if err != nil {
		t.Fatal(err)
	}
	s := attachStreamClient(t, c, id, 80, 24)
	plain := attachClient(t, c, "attach", id, 80, 24)
	r := readAll(s)
	wantSize(t, c, id, 80, 24, 2)
	ready()
	next(t, c, id)
	r.waitFor(t, "$ ")
	next(t, c, id)
	r.waitFor(t, token)
	s.Resize(60, 24)
	wantSize(t, c, id, 60, 24, 2)
	next(t, c, id)
	r.waitFor(t, "TUI\x1b[?1049l")
	plain.resize(100, 30)
	wantSize(t, c, id, 100, 30, 2)
	next(t, c, id)
	r.waitFor(t, "TUI\x1b[?1049l$ ")
	plain.waitFor(t, "TUI")
	time.Sleep(200 * time.Millisecond) // let the plain client's last rendering arrive

	if leaks := secretLeaks(r.bytes(), token); leaks != "" {
		t.Fatalf("stream client: %s\nstream: %q", leaks, r.bytes())
	}
	if leaks := secretLeaks(plain.bytes(), token); leaks == "" {
		t.Fatalf("control: the plain sizing client's stream carries no split token, so this test proves nothing: %q", plain.bytes())
	}
}

// secretLeaks checks that token occurs in b exactly once and that, with that
// occurrence removed, no 8-byte substring of it occurs in what is left; it
// describes the first violation, or returns "".
func secretLeaks(b []byte, token string) string {
	if n := bytes.Count(b, []byte(token)); n != 1 {
		return fmt.Sprintf("token occurs %d times contiguously, want 1", n)
	}
	rest := bytes.Replace(b, []byte(token), []byte("\x00"), 1)
	for i := 0; i+8 <= len(token); i++ {
		if bytes.Contains(rest, []byte(token[i:i+8])) {
			return fmt.Sprintf("the piece %q of the token occurs outside its one contiguous copy", token[i:i+8])
		}
	}
	return ""
}

// oldServer is a server from an older pairmux as far as new operations go:
// it answers every request with errUnknownOp.
func oldServer(t *testing.T) *Client {
	t.Helper()
	return fakeServer(t, func(req request) response {
		return response{Proto: 1, Error: fmt.Sprintf("%s %q", errUnknownOp, req.Op)}
	})
}

// fakeServer answers every request on a socket of its own with answer.
func fakeServer(t *testing.T, answer func(request) response) *Client {
	t.Helper()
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
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			var req request
			if readMsg(conn, &req) == nil {
				_ = writeMsg(conn, answer(req))
			}
			conn.Close()
		}
	}()
	return New(socket)
}

func heldOf(t *testing.T, c *Client, id string) bool {
	t.Helper()
	p, ok := listedPane(t, c, id)
	if !ok {
		t.Fatalf("pane %s not listed", id)
	}
	return p.Held
}

// The list says whether a pane's output is still held: from its creation
// with HoldOutput, through an ignore-size attach, until a sizing attach —
// and once it no longer says so, the stream client that released it is
// registered: its first bytes are the program's first bytes. A pane created
// without HoldOutput is never held.
func TestHeldIsListed(t *testing.T) {
	exactBytesOnly(t)
	c := startServer(t)
	dir := t.TempDir()
	marker := filepath.Join(dir, "printed")
	id, err := c.NewWindow(mux.NewWindowReq{Name: "h", HoldOutput: true,
		Argv: []string{"/bin/sh", "-c", `stty -echo; printf 'FIRST-BYTES'; : >'` + marker + `'; read x`}})
	if err != nil {
		t.Fatal(err)
	}
	endAtCleanup(t, c, id)
	named(t, c, id)
	if !heldOf(t, c, id) {
		t.Fatal("a pane created with HoldOutput is not listed as held")
	}
	waitMarker(t, marker)
	viewer := attachClient(t, c, opAttachIgnoreSize, id, 40, 10)
	wantSize(t, c, id, DefaultCols, DefaultRows, 1)
	if !heldOf(t, c, id) {
		t.Fatal("an ignore-size attach released the hold")
	}
	viewer.detach()

	s := attachStreamClient(t, c, id, 80, 24)
	if heldOf(t, c, id) {
		t.Fatal("still held once the stream attach was answered")
	}
	r := readAll(s)
	r.waitFor(t, "FIRST-BYTES")
	if got := string(r.bytes()); got != "FIRST-BYTES" {
		t.Fatalf("the releasing stream client got %q, want the program's output from its first byte", got)
	}

	plainID, err := c.NewWindow(mux.NewWindowReq{Name: "p", HoldOutput: true, Argv: scriptArgv(`sleep 30`, `ping -n 30 127.0.0.1 >nul`)})
	if err != nil {
		t.Fatal(err)
	}
	endAtCleanup(t, c, plainID)
	named(t, c, plainID)
	if !heldOf(t, c, plainID) {
		t.Fatal("second held pane not listed as held")
	}
	attachClient(t, c, "attach", plainID, 80, 24)
	if heldOf(t, c, plainID) {
		t.Fatal("still held once a plain attach was answered")
	}

	freeID, err := c.NewWindow(mux.NewWindowReq{Name: "f", Argv: scriptArgv(`sleep 30`, `ping -n 30 127.0.0.1 >nul`)})
	if err != nil {
		t.Fatal(err)
	}
	endAtCleanup(t, c, freeID)
	named(t, c, freeID)
	if heldOf(t, c, freeID) {
		t.Fatal("a pane created without HoldOutput is listed as held")
	}
}

// A held program's exit releases the hold: while its exit is still being
// handled (held open here) the pane is listed, alive, and no longer held.
func TestHeldIsReleasedByExit(t *testing.T) {
	slowExitRecords(t, 2*time.Second)
	c := startServer(t)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "h", HoldOutput: true,
		Argv: scriptArgv(`read x; exit 0`, `set /p x=& exit /b 0`)})
	if err != nil {
		t.Fatal(err)
	}
	endAtCleanup(t, c, id)
	named(t, c, id)
	if !heldOf(t, c, id) {
		t.Fatal("not held before the program exits")
	}
	if err := c.SendLiteral(id, "x\r"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the exit to release the hold", func() bool { return !heldOf(t, c, id) })
	if p, ok := listedPane(t, c, id); !ok || p.Dead {
		t.Fatalf("released before the exit was handled: want it listed and alive, got %+v %v", p, ok)
	}
}
