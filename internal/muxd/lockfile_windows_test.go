//go:build windows

package muxd

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const releaseLogChildEnv = "PAIRMUX_TEST_RELEASELOG_CHILD"

// TestReleaseLogLetsTheLogBeRemoved runs a child whose standard output and
// error are one log file, passed the way spawnServer passes it (two handles).
// After releaseLog the child must be able to delete its own log, and writes
// after that — the log package, os.Stderr, the runtime's own print — must
// neither fail the process nor recreate or reach the file.
func TestReleaseLogLetsTheLogBeRemoved(t *testing.T) {
	if path := os.Getenv(releaseLogChildEnv); path != "" {
		releaseLogChild(path)
		return
	}
	path := filepath.Join(t.TempDir(), "srv.log")
	logf, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestReleaseLogLetsTheLogBeRemoved$")
	cmd.Env = append(os.Environ(), releaseLogChildEnv+"="+path)
	cmd.Stdout = logf
	cmd.Stderr = logf
	// Like spawnServer, keep no handle to the log once the child has its own.
	err = cmd.Start()
	logf.Close()
	if err == nil {
		err = cmd.Wait()
	}
	if err != nil {
		data, _ := os.ReadFile(path)
		t.Fatalf("child: %v; log:\n%s", err, data)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		data, _ := os.ReadFile(path)
		t.Fatalf("log still there after releaseLog and remove (%v):\n%s", err, data)
	}
}

func releaseLogChild(path string) {
	log.SetOutput(os.Stderr)
	log.Print("before release")
	// The inherited handles lack FILE_SHARE_DELETE. A predecessor cannot
	// detach the next server's log the way unlink can on Unix.
	if err := os.Remove(path); err == nil {
		os.Exit(2)
	}
	releaseLog()
	if err := os.Remove(path); err != nil {
		os.Exit(3) // stdout and stderr are gone: the exit code is the report
	}
	log.Print("late log line")
	fmt.Fprintln(os.Stderr, "late stderr line")
	fmt.Fprintln(os.Stdout, "late stdout line")
	println("late runtime write")
	if _, err := os.Lstat(path); err == nil {
		os.Exit(4)
	}
	os.Exit(0)
}
