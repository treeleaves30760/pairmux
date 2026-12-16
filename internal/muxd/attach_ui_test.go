package muxd

import (
	"bytes"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/treeleaves30760/pairmux/internal/vt"
)

// Replay the client's writes, so the assertions see what would actually
// remain on a terminal, including the cursor and modes after a repaint.
type uiTerminal struct {
	mu       sync.Mutex // order snapshots against subsequent timer writes
	screen   *vt.Screen
	keys     chan string
	writes   []string
	restored bool
}

func (t *uiTerminal) size() (int, int)                  { return t.screen.Size() }
func (t *uiTerminal) read(p []byte) (int, error)        { return copy(p, <-t.keys), nil }
func (t *uiTerminal) watchResize(func(int, int)) func() { return func() {} }

func (t *uiTerminal) write(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.restored {
		panic("write after restore")
	}
	t.writes = append(t.writes, string(p))
	t.screen.Feed(p)
}

func (t *uiTerminal) restore() { t.restored = true }

func testUI(opt AttachOptions) (*attachUI, *uiTerminal) {
	term := &uiTerminal{screen: vt.New(100, 20, 0)}
	u := newAttachUI(term, 100, 20, opt)
	u.enter()
	return u, term
}

func (term *uiTerminal) expect(t *testing.T, want ...string) vt.Modes {
	t.Helper()
	time.Sleep(35 * time.Millisecond) // one frame on the virtual clock
	synctest.Wait()
	term.mu.Lock()
	defer term.mu.Unlock()
	got := term.screen.Capture(0)
	for _, s := range want {
		if !strings.Contains(got, s) {
			t.Fatalf("missing %q in screen:\n%s", s, got)
		}
	}
	return term.screen.Modes()
}

func TestAttachUIHint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u, term := testUI(AttachOptions{Label: "api/build", Hint: true})
		defer u.restore()
		u.output([]byte("program\x1b[20;1Hbottom"))
		const hint = " pairmux: api/build | Ctrl-b ? help | Ctrl-b d detach"
		term.expect(t, "program", hint)
		time.Sleep(3900 * time.Millisecond)
		term.expect(t, hint)
		term.expect(t, "bottom")
		if len(term.writes) != 4 || term.writes[3] != string(u.screen.Render()) {
			t.Fatal("expiry should repaint once")
		}
		u.output([]byte("\aRAW"))
		if term.writes[4] != "\aRAW" {
			t.Error("output after expiry was not passed through")
		}
	})
}

func TestAttachUIKeysAndLiveHelp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u, term := testUI(AttachOptions{Hint: true, Label: "build", Manager: true, Note: func(string) error { return nil }})
		defer u.restore()
		u.output([]byte("program\x1b[9;40Hcovered"))
		if got, _ := u.input([]byte("a")); string(got) != "a" || u.layer != noLayer {
			t.Fatal("hint took the first key")
		}
		u.input([]byte{PrefixKey})
		term.expect(t, "Ctrl-b: d detach | ? help | n note | s manager | r redraw | Ctrl-b send Ctrl-b")
		u.input([]byte("?"))
		term.expect(t, "pairmux - attached to build", "Ctrl-b d", "Ctrl-b n", "Ctrl-b s", "Ctrl-b r", "Ctrl-b Ctrl-b")
		if strings.Contains(term.screen.Capture(0), "covered") {
			t.Fatal("the box did not cover the program")
		}
		before := len(term.writes)
		for range 100 {
			u.output([]byte("\a\x1b[1;1Hchanged"))
		}
		term.expect(t, "changed", "attached to build")
		if len(term.writes) != before+1 {
			t.Fatalf("100 frames caused %d writes", len(term.writes)-before)
		}
		if frame := term.writes[before]; !strings.HasPrefix(frame, "\x1b[?2026h") || !strings.HasSuffix(frame, "\x1b[?2026l") || strings.Contains(frame, "\a") {
			t.Fatalf("unsynchronized or raw write: %q", frame)
		}
		u.output([]byte("\x1b[9;40HLATEST"))
		if out, res := u.input([]byte("\x1b[A")); len(out) > 0 || res.Detached || u.layer != noLayer {
			t.Fatalf("help leaked input %q or failed to close", out)
		}
		if got := term.screen.Capture(0); !strings.Contains(got, "LATEST") || got != u.screen.Capture(0) {
			t.Fatalf("stale screen:\n%s", got)
		}
		if out, _ := u.input([]byte("x\x02\x02y\x02z")); !bytes.Equal(out, []byte("x\x02y")) {
			t.Fatalf("literal prefix and unbound key: %q", out)
		}
		for _, keys := range []string{"\x02r", "\x02?r", "\x02nabc\x02r"} {
			before := len(term.writes)
			out, _ := u.input([]byte(keys))
			if len(out) > 0 || len(term.writes) != before+1 || term.writes[before] != string(u.screen.Render()) {
				t.Fatalf("%q did not redraw", keys)
			}
		}
	})
}

func TestAttachUIActions(t *testing.T) {
	for _, keys := range []string{"\x02d", "\x02D", "\x02s", "\x02?d", "\x02?s"} {
		u, _ := testUI(AttachOptions{Manager: true})
		got, res := u.input([]byte("before" + keys + "after"))
		if string(got) != "before" || !res.Detached || res.Manager != strings.HasSuffix(keys, "s") {
			t.Fatalf("%q: %q %+v", keys, got, res)
		}
		u.restore()
	}
	synctest.Test(t, func(t *testing.T) {
		u, term := testUI(AttachOptions{})
		defer u.restore()
		if len(term.writes) != 1 {
			t.Fatal("unexpected hint")
		}
		u.input([]byte("\x02"))
		term.expect(t, "Ctrl-b: d detach | ? help | r redraw | Ctrl-b send Ctrl-b")
		u.input([]byte("?"))
		term.expect(t, "Ctrl-b r")
		if strings.Contains(term.screen.Capture(0), "Ctrl-b n") || strings.Contains(term.screen.Capture(0), "manager") {
			t.Fatal("unavailable actions advertised")
		}
		for _, keys := range []string{"?", "\x02n", "\x02s", "\x02?\x02", "\x02?D"} {
			if got, res := u.input([]byte(keys)); len(got) > 0 || res.Detached || u.layer != noLayer {
				t.Fatalf("%q: %q %+v", keys, got, res)
			}
		}
	})
}

// Try the complete key, every possible two-read split and a byte at a time.
func keyChunks(seq string) [][]string {
	chunks := [][]string{{seq}}
	var singles []string
	for i := range len(seq) {
		if i != 0 {
			chunks = append(chunks, []string{seq[:i], seq[i:]})
		}
		singles = append(singles, seq[i:i+1])
	}
	return append(chunks, singles)
}

// Check each read independently so buffering the program's input also fails.
func TestAttachUIKeyChunks(t *testing.T) {
	for _, key := range []struct{ name, seq, note string }{
		{"up", "\x1b[A", ""},
		{"modified", "\x1b[1;5C", ""},
		{"ss3", "\x1bOB", ""},
		{"mouse", "\x1b[<0;10;5M", ""},
		{"release", "\x1b[<0;10;5m", ""},
		{"legacy", "\x1b[M !d", ""},
		{"focusIn", "\x1b[I", ""},
		{"focusOut", "\x1b[O", ""},
		{"accent", "é", "é"},
		{"cjk", "中", "中"},
		{"fourBytes", "🙂", "🙂"},
		{"paste", "\x1b[200~hello\r\n中文\x1b[201~", "hello 中文"},
		{"pastePrefix", "\x1b[200~a\x02d\x1b[201~", "ad"},
		{"pasteEscape", "\x1b[200~a\x1b[M\x1b[201~", "a"},
	} {
		for _, tc := range []struct {
			name, open string
			layer      attachLayer
		}{
			{"program", "", noLayer},
			{"prefix", "\x02", prefixLayer},
			{"help", "\x02?", helpLayer},
			{"message", "\x02nok\r", messageLayer},
			{"note", "\x02na", noteLayer},
		} {
			t.Run(tc.name+"/"+key.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					for _, chunks := range keyChunks(key.seq) {
						u, _ := testUI(AttachOptions{Note: func(string) error { return nil }})
						if out, res := u.input([]byte(tc.open)); len(out) != 0 || res != (AttachResult{}) || u.layer != tc.layer {
							t.Fatalf("open %q: %q %+v layer %d", tc.open, out, res, u.layer)
						}
						time.Sleep(keyGap) // past the pause that ends a note's own input
						synctest.Wait()
						for _, chunk := range chunks {
							var want string
							if tc.layer == noLayer {
								want = chunk
							}
							if out, res := u.input([]byte(chunk)); string(out) != want || res != (AttachResult{}) {
								t.Fatalf("reads %q, chunk %q: sent %q %+v, want %q", chunks, chunk, out, res, want)
							}
						}
						wantLayer := noLayer
						if tc.layer == noteLayer {
							wantLayer = noteLayer
						}
						if u.layer != wantLayer || u.key.pending() || u.key.paste {
							t.Fatalf("reads %q: layer %d, key %+v", chunks, u.layer, u.key)
						}
						out, res := u.input([]byte("!"))
						if tc.layer == noteLayer {
							if string(u.note.text) != "a"+key.note+"!" || len(out) != 0 || res != (AttachResult{}) {
								t.Fatalf("reads %q: note %q, sent %q %+v", chunks, string(u.note.text), out, res)
							}
						} else if string(out) != "!" || res != (AttachResult{}) {
							t.Fatalf("reads %q: next key sent %q %+v", chunks, out, res)
						}
						u.restore()
					}
				})
			})
		}
	}
}

func TestAttachUIReadBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, keys, sent, note string
		layer                  attachLayer
		detach                 bool
	}{
		{"plain", "abc\r\n中", "abc\r\n中", "", noLayer, false},
		{"literal", "a\x02\x02b", "a\x02b", "", noLayer, false},
		{"detach", "a\x02dmore", "a", "", noLayer, true},
		{"prefix", "a\x02\x1b[Ab", "ab", "", noLayer, false},
		{"help", "a\x02?\x1b[Ab", "a", "", noLayer, false},
		{"message", "\x02nok\r", "", "ok", messageLayer, false},
		{"newline", "a\x02nline1\nline2", "a", "line1", messageLayer, false},
		{"return", "\x02nline1\r\nline2", "", "line1", messageLayer, false},
		{"empty", "\x02n\rmore", "", "", noLayer, false},
		{"ctrlC", "\x02nline1\x03more", "", "", noLayer, false},
		{"ctrlG", "\x02nline1\x07\x02d", "", "", noLayer, false},
		{"metaChord", "\x02nline1\x1b\x7fmore\r", "", "line1more", messageLayer, false},
		{"legacy", "\x02na\x1b[M\x20\x25\x27b\r", "", "ab", messageLayer, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var note string
			u, _ := testUI(AttachOptions{Note: func(s string) error { note += s; return nil }})
			defer u.restore()
			out, res := u.input([]byte(tc.keys))
			if string(out) != tc.sent || res != (AttachResult{Detached: tc.detach}) || u.layer != tc.layer || note != tc.note {
				t.Fatalf("sent %q %+v, layer %d, note %q", out, res, u.layer, note)
			}
		})
	}
}

func TestAttachUIIncompleteKeyTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, keys := range []string{"\x02\x1b", "\x02?\x1b", "\x02\x1b[", "\x02?\x1b[M!", "\x02\xc3", "\x02n\x1b"} {
			u, _ := testUI(AttachOptions{Note: func(string) error { return nil }})
			if out, _ := u.input([]byte(keys)); len(out) != 0 {
				t.Fatalf("%q leaked %q", keys, out)
			}
			time.Sleep(60 * time.Millisecond)
			synctest.Wait()
			if out, _ := u.input([]byte("[A")); string(out) != "[A" || u.layer != noLayer {
				t.Fatalf("after %q: sent %q, layer %d", keys, out, u.layer)
			}
			u.restore()
		}
	})
}

func TestAttachUIPasteAcrossDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u, _ := testUI(AttachOptions{Note: func(string) error { return nil }})
		defer u.restore()
		for _, chunk := range []string{"\x02nok\r", "\x1b[200~first", "\nsecond\x02d\x1b[20", "1~"} {
			if out, res := u.input([]byte(chunk)); len(out) != 0 || res != (AttachResult{}) {
				t.Fatalf("chunk %q: sent %q %+v", chunk, out, res)
			}
			time.Sleep(100 * time.Millisecond) // longer than the lone Escape timeout
			synctest.Wait()
		}
		if u.layer != noLayer {
			t.Fatalf("layer after paste: %d", u.layer)
		}
		if out, res := u.input([]byte("x\x02d")); string(out) != "x" || !res.Detached {
			t.Fatalf("after paste: sent %q %+v", out, res)
		}
	})
}

func TestAttachUIMouseModes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u, term := testUI(AttachOptions{Hint: true, Note: func(string) error { return nil }})
		defer u.restore()
		u.output([]byte("\x1b[?1000h"))
		for _, keys := range []string{"", "\x02", "?", "n", "ok\r"} {
			u.input([]byte(keys))
			if modes := term.expect(t); modes.MouseTracking != 0 {
				t.Fatalf("mouse tracking %d active on layer %d", modes.MouseTracking, u.layer)
			}
			u.output([]byte("\x1b[?1003;1006h"))
			if modes := term.expect(t); modes.MouseTracking != 0 {
				t.Fatalf("program re-enabled tracking on layer %d", u.layer)
			}
		}
		u.input([]byte("x"))
		if modes := term.expect(t); modes.MouseTracking != 1003 || modes.MouseEncoding != 1006 {
			t.Fatalf("program mouse modes not restored: %+v", modes)
		}
	})
}

func TestAttachUINote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var notes []string
		u, term := testUI(AttachOptions{Label: "build", Note: func(s string) error {
			notes = append(notes, s)
			if len(notes) > 1 {
				return errors.New("denied\x1b[2J\n")
			}
			return nil
		}})
		defer u.restore()
		u.output([]byte("\x1b[?25l\x1b[3;6r\x1b[?6h"))
		u.input([]byte("\x02?n"))
		term.expect(t, "note for the agent:")
		for _, b := range []byte("wrong\x15hi 世界\b好x\x7f\x1b[A\x1bOB\x1b[1;5C\x1b[200~a\r\nb\nc\x1b[201~") {
			if got, _ := u.input([]byte{b}); len(got) > 0 {
				t.Fatalf("note leaked: %q", got)
			}
		}
		term.expect(t, "note for the agent: hi 世好a b c")
		x, y := term.screen.Cursor()
		if x != len(" note for the agent: hi ")+4+5 || y != 19 || !term.screen.Modes().CursorVisible || !term.screen.Modes().BracketedPaste {
			t.Fatalf("prompt cursor %d,%d modes %+v", x, y, term.screen.Modes())
		}
		u.input([]byte("\r"))
		modes := term.expect(t, "note left for the agent driving build")
		if len(notes) != 1 || notes[0] != "hi 世好a b c" || modes.CursorVisible || modes.BracketedPaste {
			t.Fatalf("notes %q or modes %+v", notes, modes)
		}
		time.Sleep(2 * time.Second)
		term.expect(t)
		if u.layer != noLayer || term.screen.Capture(0) != u.screen.Capture(0) {
			t.Fatal("message did not expire")
		}
		for _, keys := range []string{"\r", "a\x03", "a\x07", "a\x1b"} {
			u.input([]byte("\x02n" + keys))
			time.Sleep(60 * time.Millisecond)
			synctest.Wait()
			if u.layer != noLayer || len(notes) != 1 {
				t.Fatalf("cancel %q failed", keys)
			}
		}
		term.screen.Resize(27, 3)
		u.resize(27, 3)
		u.input([]byte("\x02n" + strings.Repeat("中", 998) + "尾巴x"))
		term.expect(t, "note for the agent: 尾巴")
		u.input([]byte("\n"))
		term.expect(t, "note not saved: denied?[2J")
		if len(notes) != 2 || notes[1] != strings.Repeat("中", 998)+"尾巴" {
			t.Fatalf("rune cap: %q", notes)
		}
		time.Sleep(keyGap)
		synctest.Wait()
		if got, _ := u.input([]byte(" next")); string(got) != "next" || u.layer != noLayer {
			t.Fatal("the space should dismiss the message and only the space should be consumed")
		}
	})
}

func TestAttachUIResizeAndRestore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u, term := testUI(AttachOptions{Hint: true, Manager: true, BackToManager: true})
		u.input([]byte("\x02"))
		term.expect(t, "s back to manager")
		u.input([]byte("?"))
		term.expect(t, "back to the session manager")
		term.screen.Resize(16, 3)
		u.resize(16, 3)
		term.expect(t, "pairmux", "What you typ")
		term.screen.Resize(1, 1)
		u.resize(1, 1)
		term.expect(t)
		u.output([]byte("late"))
		u.restore()
		n := len(term.writes)
		u.restore()
		u.output([]byte("later"))
		u.resize(40, 5)
		u.input([]byte("\x02?"))
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if !term.restored || len(term.writes) != n || term.writes[n-1] != leaveSeq {
			t.Fatal("restore did not close output")
		}
	})
}

// Exercise the interactive loop, including both wire formats, with no
// external processes. Only the literal keystroke and detach should reach
// the server. The help, note and manager actions belong to this client.
func TestAttachInteractive(t *testing.T) {
	for _, op := range []string{"attach", opAttachIgnoreSize} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, server := net.Pipe()
				defer server.Close()
				defer client.Close()
				term := &uiTerminal{screen: vt.New(100, 20, 0), keys: make(chan string)}
				var note string
				opt := AttachOptions{Label: "build", Hint: true, Manager: true, IgnoreSize: op == opAttachIgnoreSize,
					Note: func(s string) error { note = s; return nil }}
				done := make(chan AttachResult, 1)
				go func() {
					res, err := attachInteractive(client, term, "%1", opt)
					if err != nil {
						t.Error(err)
					}
					done <- res
				}()
				var req request
				if err := readMsg(server, &req); err != nil || req.Op != op || req.Proto != 1 || req.Pane != "%1" || req.Cols != 100 || req.Rows != 20 {
					t.Fatalf("attach request %+v: %v", req, err)
				}
				if err := writeMsg(server, response{OK: true, Proto: 1}); err != nil {
					t.Fatal(err)
				}
				pane := vt.New(120, 24, 0)
				view := vt.NewView(100, 20)
				output := func(s string) {
					data, _ := pane.Feed([]byte(s))
					if opt.IgnoreSize {
						data = view.Update(pane)
					}
					if _, err := server.Write(encodeFrame(frameOutput, data)); err != nil {
						t.Fatal(err)
					}
				}
				output("\x1b[9;32Hprogram")
				term.expect(t, "program", "pairmux: build | Ctrl-b ? help | Ctrl-b d detach")
				term.keys <- "\x02?"
				term.expect(t, "pairmux - attached to build", "Ctrl-b n")
				output("\x1b[9;32Hchanged")
				term.keys <- "\x1b[A"
				term.expect(t, "changed")
				term.keys <- "\x02n完成\r"
				term.expect(t, "note left for the agent driving build")
				time.Sleep(keyGap)
				term.keys <- " x\x02s" // space dismisses the message, x goes to the program
				if typ, data, err := readFrame(server); err != nil || typ != frameInput || string(data) != "x" {
					t.Fatalf("input %q %q: %v", typ, data, err)
				}
				if typ, _, err := readFrame(server); err != nil || typ != frameDetach {
					t.Fatalf("detach %q: %v", typ, err)
				}
				server.Close()
				if res := <-done; !res.Detached || !res.Manager || !term.restored || note != "完成" {
					t.Fatalf("result %+v, restored %v, note %q", res, term.restored, note)
				}
			})
		})
	}
}

// The lines after the first of a multi-line paste that a terminal delivered
// as typing arrive right behind the Enter that ended the note. They are not
// keys for the program; a key typed after a human's pause is.
func TestAttachUINotePasteTail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var notes []string
		u, _ := testUI(AttachOptions{Note: func(s string) error { notes = append(notes, s); return nil }})
		defer u.restore()
		for _, chunk := range []string{"\x02nline1\r", "rm -rf build\r", "line3\r"} {
			if out, res := u.input([]byte(chunk)); len(out) != 0 || res != (AttachResult{}) {
				t.Fatalf("chunk %q reached the program: %q %+v", chunk, out, res)
			}
			time.Sleep(keyGap / 5)
			synctest.Wait()
		}
		if len(notes) != 1 || notes[0] != "line1" {
			t.Fatalf("notes = %q", notes)
		}
		time.Sleep(keyGap)
		synctest.Wait()
		if out, _ := u.input([]byte(" y")); string(out) != "y" {
			t.Fatalf("after the pause: sent %q", out)
		}
		// Ctrl-b is no part of a paste: a command right behind the Enter,
		// as a script driving the client gives it, is obeyed.
		if out, res := u.input([]byte("\x02nagain\r")); len(out) != 0 || res != (AttachResult{}) {
			t.Fatalf("second note: %q %+v", out, res)
		}
		if out, res := u.input([]byte("tail\x02d")); len(out) != 0 || !res.Detached {
			t.Fatalf("Ctrl-b d behind a note: sent %q %+v", out, res)
		}
	})
}

// A paste whose end marker never comes must not leave Ctrl-b dead.
func TestAttachUILostPasteEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u, _ := testUI(AttachOptions{})
		defer u.restore()
		if out, _ := u.input([]byte("\x1b[200~pasted\x02d")); string(out) != "\x1b[200~pasted\x02d" {
			t.Fatalf("a paste with no layer open was not forwarded whole: %q", out)
		}
		time.Sleep(pasteGap / 2)
		synctest.Wait()
		if out, res := u.input([]byte("\x02d")); string(out) != "\x02d" || res.Detached {
			t.Fatalf("mid-paste: sent %q %+v", out, res)
		}
		time.Sleep(pasteGap + time.Second)
		synctest.Wait()
		if out, res := u.input([]byte("\x02d")); len(out) != 0 || !res.Detached {
			t.Fatalf("after the paste stalled: sent %q %+v", out, res)
		}
	})
}
