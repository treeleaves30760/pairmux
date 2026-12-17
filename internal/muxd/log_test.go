package muxd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The spawner hands the child the same append handle for stdout and stderr.
func TestServerRetainsCrashLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.log")
	crash := append(bytes.Repeat([]byte("x"), 2<<20), "last panic\n"...)
	if err := os.WriteFile(path, crash, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := rotateLog(path, f); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path + ".1")
	if err != nil || len(saved) != 1<<20 || !bytes.HasSuffix(saved, []byte("last panic\n")) {
		t.Fatalf("saved crash log: %d bytes, %v", len(saved), err)
	}
	if err := rotateLog(path, f); err != nil {
		t.Fatal(err)
	}
	if again, err := os.ReadFile(path + ".1"); err != nil || !bytes.Equal(again, saved) {
		t.Fatalf("empty restart overwrote crash log: %v", err)
	}
	if _, err := f.WriteString("new"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "new" {
		t.Fatalf("new log: %d bytes, %v", len(b), err)
	}
}

func TestLogRotationFailurePreservesCurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.log")
	if err := os.Mkdir(path+".1", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("panic"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := rotateLog(path, f); err == nil {
		t.Fatal("rotation over a directory succeeded")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "panic" {
		t.Fatalf("lost current log: %q, %v", b, err)
	}
}

func TestRepeatedLogArchiveFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.log")
	if err := os.Mkdir(path+".1", 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, marker := range []string{"panic one\n", "panic two\n"} {
		data := append(bytes.Repeat([]byte("x"), 4*crashLogSize), marker...)
		tail := data[len(data)-2*crashLogSize:]
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := rotateLog(path, f); err == nil {
			t.Fatal("no archive warning")
		}
		if _, err := f.WriteString("next start\n"); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, append(tail, "next start\n"...)) {
			t.Errorf("lost the latest 2 MiB before %q or failed to limit size: %d bytes", marker, len(got))
		}
	}
}
