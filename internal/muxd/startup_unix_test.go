//go:build unix

package muxd

import (
	"errors"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/rundir"
)

// Run the server in a child with real inherited descriptors. A clean exit
// between opening the log and acquiring the lock can detach both of them.
func TestRotationDoesNotBlockStartup(t *testing.T) {
	const child = "PAIRMUX_TEST_LOG_SUCCESSOR"
	if os.Getenv(child) == "1" {
		bound := errors.New("reached listen")
		listenUnix = func(string, string) (net.Listener, error) { return nil, bound }
		stdioIsLog = true
		if err := Serve("rotation"); !errors.Is(err, bound) {
			t.Fatalf("startup did not reach listen: %v", err)
		}
		os.Stdout.WriteString("stdout marker\n")
		log.Print("stderr marker")
		println("runtime marker")
		return
	}
	for _, scenario := range []string{"unlinked", "unlinked-empty", "replaced", "archive-is-directory"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
			dir, err := rundir.Ensure()
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "rotation.log")
			f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if scenario != "unlinked-empty" {
				if _, err := f.WriteString("prior log\n"); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "archive-is-directory" {
				if err := os.Mkdir(path+".1", 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(path+".1", []byte("previous crash"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if scenario == "replaced" {
					if err := os.WriteFile(path, []byte("new owner\n"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestRotationDoesNotBlockStartup$")
			cmd.Env = append(os.Environ(), child+"=1")
			cmd.Stdout, cmd.Stderr = f, f
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			s := string(data)
			for _, marker := range []string{"stdout marker", "stderr marker", "runtime marker"} {
				if !strings.Contains(s, marker) {
					t.Errorf("lost %s: %q", marker, s)
				}
			}
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("private log: %v %v", fi, err)
			}
			if scenario == "archive-is-directory" {
				if !strings.HasPrefix(s, "prior log\n") || strings.Count(s, "warning:") != 1 {
					t.Errorf("missing warning or previous log: %q", s)
				}
			} else {
				if strings.Contains(s, "warning:") || (scenario == "replaced" && !strings.HasPrefix(s, "new owner\n")) {
					t.Errorf("changed replacement or warned on clean restart: %q", s)
				}
				if saved, err := os.ReadFile(path + ".1"); err != nil || string(saved) != "previous crash" {
					t.Errorf("previous log: %q %v", saved, err)
				}
			}
		})
	}
}

func TestListenSocketSerializesUmask(t *testing.T) {
	oldListen, oldMask := listenUnix, syscall.Umask(0o022)
	defer func() {
		listenUnix = oldListen
		syscall.Umask(oldMask)
	}()
	entered, release := make(chan string, 2), make(chan struct{})
	done := make(chan struct{}, 2)
	listenUnix = func(_, path string) (net.Listener, error) {
		entered <- path
		<-release
		return nil, os.ErrInvalid
	}
	bind := func(path string) {
		listenSocket(path)
		done <- struct{}{}
	}
	go bind("one")
	<-entered
	go bind("two")
	select {
	case <-entered:
		t.Error("two listeners changed the process umask at once")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	<-done
	<-done
	if got := syscall.Umask(0o022); got != 0o022 {
		t.Fatalf("umask after concurrent binds: %03o", got)
	}
}

type stoppedListener struct{ testListener }

func (*stoppedListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }

func TestUnarchivedLogSurvivesShutdown(t *testing.T) {
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	dir, err := rundir.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "retained.log")
	if err := os.Mkdir(path+".1", 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("previous panic\n"); err != nil {
		t.Fatal(err)
	}
	stdio, stderr, listen, chmod, writer := stdioIsLog, os.Stderr, listenUnix, chmodSocket, log.Writer()
	defer func() {
		stdioIsLog, os.Stderr, listenUnix, chmodSocket = stdio, stderr, listen, chmod
		log.SetOutput(writer)
	}()
	stdioIsLog, os.Stderr = true, f
	log.SetOutput(f)
	listenUnix = func(string, string) (net.Listener, error) { return &stoppedListener{}, nil }
	chmodSocket = func(string, os.FileMode) error { return nil }
	if err := Serve("retained"); err != nil {
		t.Fatal(err)
	}
	if !fileContains(path, "previous panic") {
		t.Error("shutdown discarded the unarchived log")
	}
}
