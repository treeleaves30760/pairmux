//go:build integration

package conformance

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/rundir"
)

// The few things mux.Mux does not expose — a human attaching, a short fit
// lease, an older server — are driven at the wire level: the built-in
// server's length-prefixed JSON protocol (internal/muxd/proto.go) and a tmux
// control-mode client.

const builtinProto = 1 // internal/muxd/proto.go protoVersion

func writeFrame(w io.Writer, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	buf := make([]byte, 4+len(body))
	binary.BigEndian.PutUint32(buf, uint32(len(body)))
	copy(buf[4:], body)
	_, err = w.Write(buf)
	return err
}

func readFrame(r io.Reader, v any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	body := make([]byte, binary.BigEndian.Uint32(hdr[:]))
	if _, err := io.ReadFull(r, body); err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

type wireResp struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

func dialBuiltin(t *testing.T, socket string) net.Conn {
	t.Helper()
	path, err := rundir.SocketPath(socket)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		t.Fatalf("dial built-in server: %v", err)
	}
	return conn
}

// builtinRequest sends one control request to e's built-in server.
func builtinRequest(t *testing.T, e *endpoint, req map[string]any) error {
	t.Helper()
	conn := dialBuiltin(t, e.socket)
	defer conn.Close()
	req["proto"] = builtinProto
	if err := writeFrame(conn, req); err != nil {
		return err
	}
	var r wireResp
	if err := readFrame(conn, &r); err != nil {
		return err
	}
	if !r.OK {
		return errors.New(r.Error)
	}
	return nil
}

// attachClient attaches a client to the pane (built-in: the attach request a
// human's `pairmux attach` makes; tmux: a control-mode client on the session)
// and returns its detach.
func attachClient(t *testing.T, e *endpoint, paneID string) (detach func()) {
	t.Helper()
	if e.builtin() {
		conn := dialBuiltin(t, e.socket)
		if err := writeFrame(conn, map[string]any{"op": "attach", "proto": builtinProto, "pane": paneID, "cols": 120, "rows": 40}); err != nil {
			t.Fatal(err)
		}
		var r wireResp
		if err := readFrame(conn, &r); err != nil || !r.OK {
			t.Fatalf("attach: %v %+v", err, r)
		}
		go io.Copy(io.Discard, conn)
		var once bool
		detach = func() {
			if !once {
				once = true
				conn.Close()
			}
		}
		t.Cleanup(detach)
		return detach
	}
	cmd := exec.Command("tmux", "-L", e.socket, "-C", "attach", "-t", core.SessionName)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatalf("tmux -C attach: %v", err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	var once bool
	detach = func() {
		if once {
			return
		}
		once = true
		stdin.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	t.Cleanup(detach)
	return detach
}

// fakeOldBuiltin serves a built-in endpoint the way a server from an older
// pairmux does: ping works, operations it predates are refused with
// "unknown operation" (internal/muxd/proto.go errUnknownOp).
func fakeOldBuiltin(t *testing.T, socket string) {
	t.Helper()
	if _, err := rundir.Ensure(); err != nil {
		t.Fatal(err)
	}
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
			go func() {
				defer conn.Close()
				var req struct {
					Op string `json:"op"`
				}
				if readFrame(conn, &req) != nil {
					return
				}
				resp := map[string]any{"ok": true, "proto": builtinProto, "version": "old"}
				switch req.Op {
				case "ping", "list":
				default:
					resp = map[string]any{"ok": false, "proto": builtinProto, "error": fmt.Sprintf("unknown operation %q", req.Op)}
				}
				_ = writeFrame(conn, resp)
			}()
		}
	}()
}
