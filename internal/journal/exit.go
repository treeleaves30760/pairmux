package journal

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/treeleaves30760/pairmux/internal/core"
)

// ExitName is the file in a terminal's directory that records how its program
// ended (core.Exit). The built-in server writes it the moment the program
// exits, so it outlives the server; a reader that finds it knows the program
// is gone.
const ExitName = "exit.json"

// ExitPath is the exit record of the terminal whose directory is dir.
func ExitPath(dir string) string { return filepath.Join(dir, ExitName) }

// WriteExit records e at path atomically: a reader sees the whole record or
// none (a temporary file in the same directory, renamed over path).
func WriteExit(path string, e core.Exit) error {
	if !e.Valid() {
		return fmt.Errorf("journal: invalid exit record %+v", e)
	}
	b, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("journal: marshal exit: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ExitName+".*.tmp")
	if err != nil {
		return fmt.Errorf("journal: create temp exit: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once the rename has consumed it
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return fmt.Errorf("journal: write temp exit: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("journal: close temp exit: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("journal: rename exit: %w", err)
	}
	return nil
}

// ReadExit returns the exit record of the terminal in dir, if one was written
// and is well formed.
func ReadExit(dir string) (core.Exit, bool) {
	b, err := os.ReadFile(ExitPath(dir))
	if err != nil {
		return core.Exit{}, false
	}
	var e core.Exit
	if json.Unmarshal(b, &e) != nil || !e.Valid() {
		return core.Exit{}, false
	}
	return e, true
}
