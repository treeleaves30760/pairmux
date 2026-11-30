package screen

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BaselineDir is the directory, inside a terminal's state directory, that
// holds peek --diff baselines.
const BaselineDir = "peek"

// Store limits. A baseline holds screen content, so it is private (0600 in a
// 0700 directory) and bounded: one frame of at most MaxBaselineBytes, at most
// MaxBaselines callers per terminal (the least recently used is evicted), and a
// baseline older than BaselineTTL is treated as absent — the caller that left
// it has most likely lost the screen it describes from its own context.
const (
	MaxBaselineBytes = 256 << 10
	MaxBaselines     = 16
	BaselineTTL      = 30 * time.Minute
)

// Load failures. Every one of them means the same thing to a caller: show
// the full screen and start over.
var (
	ErrNoBaseline = errors.New("no baseline")
	ErrStale      = errors.New("baseline expired")
	ErrCorrupt    = errors.New("baseline unreadable")
	ErrTooLarge   = errors.New("screen too large to keep a baseline")
)

// Baseline is the screen one caller last saw on one terminal.
type Baseline struct {
	V      int       `json:"v"`
	Caller string    `json:"caller"`
	Pane   string    `json:"pane"`
	TS     time.Time `json:"ts"`
	Rows   []string  `json:"rows"`
}

const baselineVersion = 1

// Store keeps baselines for one terminal.
type Store struct {
	// Dir is the terminal's state directory; baselines live in Dir/peek.
	Dir string
	// Now is the clock (time.Now when nil).
	Now func() time.Time
}

func (s Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s Store) dir() string { return filepath.Join(s.Dir, BaselineDir) }

// path names a caller's file by a digest of its identity: identities are free
// text an agent chose, and must not become path components.
func (s Store) path(caller string) string {
	sum := sha256.Sum256([]byte(caller))
	return filepath.Join(s.dir(), hex.EncodeToString(sum[:8])+".json")
}

// Load returns the caller's baseline for pane. A baseline left for another
// pane (the terminal was killed and a new one took its name) is stale.
func (s Store) Load(caller, pane string) (Baseline, error) {
	data, err := os.ReadFile(s.path(caller))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Baseline{}, ErrNoBaseline
		}
		return Baseline{}, ErrCorrupt
	}
	var b Baseline
	if len(data) > MaxBaselineBytes+4096 || json.Unmarshal(data, &b) != nil ||
		b.V != baselineVersion || b.Caller != caller {
		return Baseline{}, ErrCorrupt
	}
	if b.Pane != pane || s.now().Sub(b.TS) > BaselineTTL {
		return b, ErrStale
	}
	return b, nil
}

// Save records f as what the caller now sees on pane. The write is atomic
// (temporary file, then rename), so a concurrent Load sees the old baseline or
// the new one, never a torn mix; of two concurrent Saves the later rename
// wins. A frame too large to keep removes the caller's old baseline instead,
// so the next diff falls back to the full screen rather than diffing against
// something older than what was shown.
func (s Store) Save(caller, pane string, f Frame) error {
	b := Baseline{V: baselineVersion, Caller: caller, Pane: pane, TS: s.now(), Rows: f}
	if b.Rows == nil {
		b.Rows = []string{}
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if len(data) > MaxBaselineBytes {
		_ = os.Remove(s.path(caller))
		return ErrTooLarge
	}
	if err := os.MkdirAll(s.dir(), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir(), ".tmp-*") // created 0600
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp.Name(), 0o600)
	}
	if werr == nil {
		werr = renameRetry(tmp.Name(), s.path(caller))
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		// The old baseline no longer describes what the caller was shown;
		// without it the next diff is a full screen rather than a diff
		// against an older look. Best effort.
		_ = os.Remove(s.path(caller))
		return werr
	}
	s.evict()
	return nil
}

// evict keeps at most MaxBaselines baselines, dropping the least recently
// written, and clears temporary files a crashed writer left behind.
func (s Store) evict() {
	entries, err := os.ReadDir(s.dir())
	if err != nil {
		return
	}
	type file struct {
		path string
		mod  time.Time
	}
	var files []file
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		p := filepath.Join(s.dir(), e.Name())
		if strings.HasPrefix(e.Name(), ".tmp-") {
			if s.now().Sub(info.ModTime()) > time.Minute {
				_ = os.Remove(p)
			}
			continue
		}
		if strings.HasSuffix(e.Name(), ".json") {
			files = append(files, file{p, info.ModTime()})
		}
	}
	if len(files) <= MaxBaselines {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	for _, f := range files[MaxBaselines:] {
		_ = os.Remove(f.path)
	}
}

// RemoveBaselines deletes every baseline kept for the terminal whose state
// directory is dir. kill calls it: a baseline holds screen content, and the
// pane it described is gone.
func RemoveBaselines(dir string) error {
	return os.RemoveAll(filepath.Join(dir, BaselineDir))
}

// renameRetry is os.Rename with a few short retries. On Windows, replacing a
// file another process has open (a concurrent peek reading the baseline)
// fails rather than waiting; the reader is done within milliseconds.
func renameRetry(from, to string) error {
	var err error
	for i := 0; i < 5; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(time.Duration(i+1) * 5 * time.Millisecond)
	}
	return err
}
