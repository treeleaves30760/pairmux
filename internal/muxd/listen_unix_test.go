//go:build unix

package muxd

import (
	"errors"
	"net"
	"os"
	"syscall"
	"testing"
)

type testListener struct {
	net.Listener
	closed bool
}

func (l *testListener) Close() error {
	l.closed = true
	return nil
}

func TestListenSocketPrivate(t *testing.T) {
	oldListen, oldChmod := listenUnix, chmodSocket
	oldMask := syscall.Umask(0o022)
	defer func() {
		listenUnix, chmodSocket = oldListen, oldChmod
		syscall.Umask(oldMask)
	}()
	for _, fail := range []string{"", "bind", "chmod"} {
		wantErr := errors.New("simulated failure")
		l := &testListener{}
		listenUnix = func(network, path string) (net.Listener, error) {
			mask := syscall.Umask(0o022)
			syscall.Umask(mask)
			if mask&0o077 != 0o077 {
				t.Errorf("socket exposed at bind: mask %03o", mask)
			}
			if fail == "bind" {
				return nil, wantErr
			}
			return l, nil
		}
		chmodSocket = func(_ string, mode os.FileMode) error {
			if mode != 0o600 {
				t.Fatalf("mode = %o", mode)
			}
			if fail == "chmod" {
				return wantErr
			}
			return nil
		}
		got, err := listenSocket("unused")
		if mask := syscall.Umask(0o022); mask != 0o022 {
			t.Errorf("umask not restored: %o", mask)
		}
		if fail == "" {
			if got != l || err != nil || l.closed {
				t.Fatalf("good listener: %v, %v", got, err)
			}
		} else if !errors.Is(err, wantErr) || got != nil || (fail == "chmod" && !l.closed) {
			t.Errorf("%s failure: listener=%v err=%v closed=%v", fail, got, err, l.closed)
		}
	}
}
