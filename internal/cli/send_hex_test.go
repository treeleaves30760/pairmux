package cli

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/muxd"
	"github.com/treeleaves30760/pairmux/internal/output"
)

func TestSplitHexArgs(t *testing.T) {
	for _, tt := range []struct {
		args, rest, hex []string
		seen            bool
		err             string
	}{
		{args: []string{"t", "--text", "hi"}, rest: []string{"t", "--text", "hi"}},
		{args: []string{"t", "--hex", "02", "3a", "FF"}, rest: []string{"t"}, hex: []string{"02", "3a", "FF"}, seen: true},
		{args: []string{"t", "--hex=0203", "ff", "--json"}, rest: []string{"t", "--json"}, hex: []string{"0203", "ff"}, seen: true},
		{args: []string{"--hex", "aa", "--hex", "bb", "cc"}, rest: nil, hex: []string{"aa", "bb", "cc"}, seen: true},
		{args: []string{"t", "--hex", "aa", "--", "--hex", "bb"}, rest: []string{"t", "--", "--hex", "bb"}, hex: []string{"aa"}, seen: true},
		{args: []string{"t", "--hex"}, seen: true, err: "needs a value"},
		{args: []string{"t", "--hex", "--enter"}, seen: true, err: "needs a value"},
	} {
		rest, hex, seen, err := splitHexArgs(tt.args)
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("%q: err = %v, want %q", tt.args, err, tt.err)
			}
			continue
		}
		if err != nil || seen != tt.seen || !reflect.DeepEqual(rest, tt.rest) || !reflect.DeepEqual(hex, tt.hex) {
			t.Errorf("%q: rest %q hex %q seen %v err %v", tt.args, rest, hex, seen, err)
		}
	}
}

func TestDecodeHexArgs(t *testing.T) {
	b, err := decodeHexArgs([]string{"02", "3a", "FF", "", "1b5b41", "e4b8"})
	if err != nil || !bytes.Equal(b, []byte{0x02, 0x3a, 0xff, 0x1b, '[', 'A', 0xe4, 0xb8}) {
		t.Fatalf("decode = %x, %v", b, err)
	}
	for arg, why := range map[string]string{"abc": "odd number", "zz": "not hex", "0x41": "not hex"} {
		_, err := decodeHexArgs([]string{"41", arg})
		if err == nil || !strings.Contains(err.Error(), `"`+arg+`"`) || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: err = %v", arg, err)
		}
	}
	if _, err := decodeHexArgs([]string{""}); err == nil {
		t.Error("no bytes accepted")
	}
}

func TestSendHexUsageErrors(t *testing.T) {
	for _, tt := range []struct {
		args []string
		rc   int
		want string
	}{
		{[]string{"t", "--hex", "02", "--enter"}, 2, "cannot be combined"},
		{[]string{"t", "--text", "x", "--hex", "02"}, 2, "cannot be combined"},
		{[]string{"t", "--hex"}, 2, "needs a value"},
		{[]string{"t", "--hex", "0g"}, 1, `invalid --hex argument "0g"`},
		{[]string{"t", "--hex", "123"}, 1, `invalid --hex argument "123"`},
	} {
		var buf bytes.Buffer
		c := builtinCtx(t, &buf, "t")
		rc := c.cmdSend(tt.args)
		e := decode(t, &buf)
		if rc != tt.rc || e.Error == nil || e.Error.Code != output.CodeBadArgs ||
			!strings.Contains(e.Error.Message+" "+e.Error.Hint, tt.want) {
			t.Errorf("%q: rc %d, envelope %+v", tt.args, rc, e.Error)
		}
	}
}

func TestAttachQuietAndIgnoreSize(t *testing.T) {
	withTTY(t, true, false)
	var got []muxd.AttachOptions
	oldAttach := builtinAttach
	t.Cleanup(func() { builtinAttach = oldAttach })
	builtinAttach = func(socket, pane string, opt muxd.AttachOptions) (muxd.AttachResult, error) {
		got = append(got, opt)
		return muxd.AttachResult{Detached: true}, nil
	}
	var buf bytes.Buffer
	c := builtinCtx(t, &buf, "build")
	if rc := c.cmdAttach([]string{"build", "--ignore-size", "--quiet"}); rc != 0 || buf.Len() != 0 {
		t.Fatalf("rc %d, printed %q", rc, buf.String())
	}
	if rc := c.cmdAttach([]string{"build"}); rc != 0 || !strings.Contains(buf.String(), "[detached from build]") {
		t.Fatalf("rc %d, printed %q", rc, buf.String())
	}
	if len(got) != 2 || !got[0].IgnoreSize || got[1].IgnoreSize {
		t.Fatalf("attach options %+v", got)
	}

	builtinAttach = func(string, string, muxd.AttachOptions) (muxd.AttachResult, error) {
		return muxd.AttachResult{}, muxd.ErrIgnoreSizeUnsupported
	}
	buf.Reset()
	if rc := c.cmdAttach([]string{"build", "--ignore-size"}); rc != 1 {
		t.Fatalf("rc = %d", rc)
	}
	if e := decode(t, &buf); e.Error == nil || !strings.Contains(e.Error.Message, "older pairmux") || !strings.Contains(e.Error.Hint, "without --ignore-size") {
		t.Fatalf("older server: %+v", e.Error)
	}
}
