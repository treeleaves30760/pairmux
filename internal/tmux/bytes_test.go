package tmux

import (
	"bytes"
	"reflect"
	"testing"
)

func TestSendBytesShortUsesSendKeysHex(t *testing.T) {
	r := &recRunner{}
	if err := newClient(r).SendBytes("%3", []byte{0x02, 0x3a, 0xff, 0x0a}); err != nil {
		t.Fatal(err)
	}
	want := []string{"tmux", "-L", "pairmux", "send-keys", "-H", "-t", "%3", "02", "3a", "ff", "0a"}
	if len(r.calls) != 1 || !reflect.DeepEqual(r.calls[0], want) {
		t.Fatalf("calls = %q, want %q", r.calls, want)
	}
}

func TestSendBytesLargeUsesOneRawPaste(t *testing.T) {
	r := &recRunner{}
	b := bytes.Repeat([]byte{0xff, 0x00, 0x0a, 0x02}, hexSendKeysMax/4+1)
	if err := newClient(r).SendBytes("%7", b); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 1 || len(r.stdins) != 1 || !bytes.Equal(r.stdins[0], b) {
		t.Fatalf("calls = %d, stdin %d bytes", len(r.calls), len(r.stdins))
	}
	name := pasteName(t, r.calls[0])
	want := []string{"tmux", "-L", "pairmux", "load-buffer", "-b", name, "-", ";",
		"paste-buffer", "-d", "-r", "-S", "-b", name, "-t", "%7"}
	if !reflect.DeepEqual(r.calls[0], want) {
		t.Errorf("argv = %q\nwant  %q", r.calls[0], want)
	}
}

func TestAttachArgvIgnoreSize(t *testing.T) {
	got := New("sock1").AttachArgvIgnoreSize()
	want := []string{"tmux", "-L", "sock1", "attach", "-t", "pairmux", "-f", "ignore-size"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("AttachArgvIgnoreSize() = %v, want %v", got, want)
	}
}
