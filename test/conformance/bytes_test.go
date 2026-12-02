//go:build integration

package conformance

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

// TestSendBytes — mux.ByteSender.SendBytes (pairmux send --hex).
//
// Contract: both backends implement it, and the bytes reach the program's
// input exactly as given, whatever they are: control bytes (0x02, ESC, NUL),
// a lone 0xff, a UTF-8 character split across two calls, CR and LF (no
// translation), and binary payloads at and past the size where the tmux
// backend switches from send-keys -H to a paste (512 bytes) and past tmux's
// 16 KiB command limit, up to 1 MiB.
// An empty slice sends nothing and is not an error.
func TestSendBytes(t *testing.T) {
	unixOnly(t, inputOnWindows)
	eachBackend(t, func(t *testing.T, e *endpoint) {
		bs, ok := e.m.(mux.ByteSender)
		if !ok {
			t.Fatalf("%s does not implement mux.ByteSender", e.kind)
		}
		k := newKeylog(t, e, false)
		binary := func(n int) []byte {
			b := make([]byte, n)
			for i := range b {
				b[i] = byte(i*7 + i/251)
			}
			return b
		}
		cases := []struct {
			name string
			b    []byte
		}{
			{"prefix key then colon", []byte{0x02, 0x3a}},
			{"lone 0xff", []byte{0xff}},
			{"first half of a UTF-8 character", []byte{0xe4, 0xb8}},
			{"second half", []byte{0xad}},
			{"escape and NUL", []byte{0x1b, '[', 'A', 0x00, 0x1b}},
			{"cr and lf", []byte("a\nb\r\nc\r")},
			{"512 bytes", binary(512)},
			{"513 bytes", binary(513)},
			{"16 KiB", binary(16 << 10)},
			{"64 KiB", binary(64 << 10)},
			{"1 MiB", binary(1 << 20)},
		}
		for _, c := range cases {
			var err error
			got := k.received(t, 0, func() error { err = bs.SendBytes(k.p.id, c.b); return nil })
			if err == nil && len(got) < len(c.b) {
				got = append(got, k.received(t, len(c.b)-len(got), func() error { return nil })...)
			}
			same(t, e, "SendBytes "+c.name+": error class / bytes delivered",
				fmt.Sprint(errClass(err), " ", len(got)), fmt.Sprint("nil ", len(c.b)))
			if !bytes.Equal(got, c.b) {
				t.Errorf("SendBytes %s (%s): delivered bytes differ from the bytes sent", c.name, e.kind)
			}
		}
		got := k.received(t, 0, func() error { return bs.SendBytes(k.p.id, nil) })
		same(t, e, "SendBytes empty", string(got), "")
	})
}
