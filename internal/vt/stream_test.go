package vt

import (
	"bytes"
	"math/rand"
	"testing"
)

// FeedStream's stream output is the forward output except that alternate
// screen switches and RIS pass through as written instead of becoming a
// Render; queries and the modes that would break a terminal are still
// removed, and the screen is updated exactly as Feed would.
func TestFeedStream(t *testing.T) {
	cases := []struct {
		name, setup, in string
		stream          string
		render          bool // forward has a Render where stream does not
	}{
		{"plain text", "", "hello\r\nworld", "hello\r\nworld", false},
		{"queries removed", "", "a\x1b[6nb\x1b[c", "ab", false},
		{"DECCOLM and win32 removed", "", "\x1b[?3h\x1b[?9001h", "", false},
		{"kitty keyboard removed", "", "\x1b[>1u", "", false},
		{"1049 enter", "", "x\x1b[?1049hy", "x\x1b[?1049hy", true},
		{"1049 leave", "\x1b[?1049h", "\x1b[?1049l", "\x1b[?1049l", true},
		{"47 and 1047", "", "\x1b[?47h\x1b[?47l\x1b[?1047h\x1b[?1047l", "\x1b[?47h\x1b[?47l\x1b[?1047h\x1b[?1047l", true},
		{"no-op switch still passed", "\x1b[?1049h", "\x1b[?1049h", "\x1b[?1049h", false},
		{"mixed with other modes", "", "\x1b[?25;1049;2004h", "\x1b[?25;1049;2004h", true},
		{"mixed with DECCOLM", "", "\x1b[?3;1049;9001h", "\x1b[?1049h", true},
		{"RIS", "abc", "\x1bcdef", "\x1bcdef", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := New(80, 24, 100)
			s.Feed([]byte(c.setup))
			ref := New(80, 24, 100)
			ref.Feed([]byte(c.setup))

			fwd, stream, reply := s.FeedStream([]byte(c.in))
			rfwd, rreply := ref.Feed([]byte(c.in))
			if string(stream) != c.stream {
				t.Errorf("stream = %q, want %q", stream, c.stream)
			}
			if !bytes.Equal(fwd, rfwd) || !bytes.Equal(reply, rreply) {
				t.Errorf("forward/reply differ from Feed's: %q %q vs %q %q", fwd, reply, rfwd, rreply)
			}
			if got := bytes.Contains(fwd, []byte("\x1b[H\x1b[2J")); got != c.render {
				t.Errorf("forward has a render: %v, want %v (%q)", got, c.render, fwd)
			}
			if s.Capture(100) != ref.Capture(100) || s.Modes() != ref.Modes() {
				t.Errorf("screen differs from Feed's")
			}
		})
	}
}

// A switch split across two calls is passed through whole by the call that
// completes it.
func TestFeedStreamSplitSequence(t *testing.T) {
	s := New(80, 24, 0)
	var got []byte
	for _, part := range []string{"a\x1b[?10", "49hb\x1b", "cd"} {
		_, st, _ := s.FeedStream([]byte(part))
		got = append(got, st...)
	}
	if want := "a\x1b[?1049hb\x1bcd"; string(got) != want {
		t.Fatalf("stream = %q, want %q", got, want)
	}
}

// With forwarding off FeedStream still builds the stream, and returns no
// forward output.
func TestFeedStreamWithForwardingOff(t *testing.T) {
	s := New(80, 24, 0)
	s.SetForwarding(false)
	fwd, st, _ := s.FeedStream([]byte("x\x1b[?1049hy"))
	if fwd != nil || string(st) != "x\x1b[?1049hy" {
		t.Fatalf("forward %q, stream %q", fwd, st)
	}
	if fwd, _ := s.Feed([]byte("z")); fwd != nil {
		t.Fatalf("forwarding was turned back on: %q", fwd)
	}
}

// Without alternate screen switches or RIS the stream is the forward output
// for any input (random bytes biased towards escape sequences).
func TestFeedStreamMatchesForwardWithoutSwitches(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	// No 'c': ESC c is RIS, also when a C0 control executed inside the
	// escape sequence separates the two.
	alphabet := []byte("ab\x1b[]?;0123456789hlmHJKn\x07\r\n\x9b\xe4\xb8\xad")
	for i := 0; i < 200; i++ {
		s := New(40, 10, 10)
		for j := 0; j < 20; j++ {
			b := make([]byte, r.Intn(64))
			for k := range b {
				b[k] = alphabet[r.Intn(len(alphabet))]
			}
			// No switches: no ?47/?1047/?1049.
			for _, m := range []string{"47", "1047", "1049"} {
				b = bytes.ReplaceAll(b, []byte(m), []byte("5"))
			}
			fwd, st, _ := s.FeedStream(b)
			if !bytes.Equal(fwd, st) {
				t.Fatalf("stream %q differs from forward %q for %q", st, fwd, b)
			}
		}
	}
}
