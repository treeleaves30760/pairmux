package journal

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/core"
)

func TestExitRecordRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if _, ok := ReadExit(dir); ok {
		t.Fatal("no record yet, but ReadExit found one")
	}
	if err := WriteExit(ExitPath(dir), core.Exit{Signal: "KILL"}); err != nil {
		t.Fatal(err)
	}
	if e, ok := ReadExit(dir); !ok || e.Signal != "KILL" || e.Code != nil {
		t.Fatalf("ReadExit = %+v, %v", e, ok)
	}
	// Overwritten atomically, and no temporary file is left behind.
	if err := WriteExit(ExitPath(dir), core.ExitCode(2)); err != nil {
		t.Fatal(err)
	}
	if e, ok := ReadExit(dir); !ok || e.Code == nil || *e.Code != 2 || e.Signal != "" {
		t.Fatalf("ReadExit = %+v, %v", e, ok)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != ExitName {
		t.Fatalf("directory holds %v, want only %s", entries, ExitName)
	}
}

func TestExitRecordRejectsInvalid(t *testing.T) {
	dir := t.TempDir()
	if err := WriteExit(ExitPath(dir), core.Exit{}); err == nil {
		t.Fatal("WriteExit accepted an empty record")
	}
	for _, junk := range []string{"", "{", `{}`, `{"code":1,"signal":"HUP"}`} {
		if err := os.WriteFile(filepath.Join(dir, ExitName), []byte(junk), 0o600); err != nil {
			t.Fatal(err)
		}
		if e, ok := ReadExit(dir); ok {
			t.Errorf("ReadExit(%q) = %+v, want none", junk, e)
		}
	}
}
