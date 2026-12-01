//go:build unix

package muxd

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/treeleaves30760/pairmux/internal/rundir"
)

// spawnServer starts `pairmux __muxd` in a session of its own, so the
// terminal or agent harness that ran this command can hang up, or kill its
// process group, without taking the server and its terminals along.
func spawnServer(socket string) (*spawned, error) {
	exe, err := serverExecutable()
	if err != nil {
		return nil, err
	}
	dir, err := rundir.Ensure()
	if err != nil {
		return nil, err
	}
	base, err := rundir.FileBase(socket)
	if err != nil {
		return nil, err
	}
	logf, err := os.OpenFile(filepath.Join(dir, base+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	cmd := exec.Command(exe, ServeCommand, "--socket", socket)
	cmd.Dir = dir
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() { _ = cmd.Wait() }() // reap it if this process outlives it
	return &spawned{proc: cmd.Process}, nil
}

// spawned is a server process spawnServer started.
type spawned struct{ proc *os.Process }

// release lets the server go its own way once it serves; the goroutine
// spawnServer started reaps it if this process outlives it.
func (s *spawned) release() {}

// abandon kills a server that did not come up in time, so it cannot take
// the endpoint over after the start that wanted it has given up.
func (s *spawned) abandon() { _ = s.proc.Kill() }
