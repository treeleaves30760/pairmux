// Package approval stores the one request a terminal may have waiting for a
// human's decision: a command (or input) an approval policy rule held back
// instead of sending it to the terminal.
//
// The request lives in the terminal's own state directory as approval.json, so
// it shares the terminal's lifetime: kill drops it, prune deletes it with the
// journal, and reusing the name archives it with the old journal. Every
// transition — park, approve, deny, drop — happens under approval.lock, an
// advisory lock (package flock) that vanishes with a crashed holder.
package approval

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/treeleaves30760/pairmux/internal/flock"
)

const (
	fileName = "approval.json"
	lockName = "approval.lock"
)

// Kinds of request: which entry point was held back.
const (
	KindRun  = "run"
	KindSend = "send"
)

// ErrLocked reports that another process kept approval.lock for longer than
// LockWait.
var ErrLocked = errors.New("approval: approval.lock is held by another process")

// Request is a held-back command and everything a human needs to decide on it.
type Request struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // KindRun or KindSend
	// Command is the text held back, or a readable rendering of a byte send.
	Command string `json:"command"`
	// Bytes holds an entire --hex send, including any submits. When present
	// it is the only input replayed, even for non-UTF-8 or control bytes.
	Bytes []byte `json:"bytes,omitempty"`
	// Keys and Enter complete a held-back text send, replayed after Command.
	Keys  []string `json:"keys,omitempty"`
	Enter bool     `json:"enter,omitempty"`
	// Tell is set when the held input came from tell or ask, so approve
	// replays it with tell's busy check, first-message brief, bracketed
	// paste and paste-visibility check instead of an ordinary send.
	Tell *TellOptions `json:"tell,omitempty"`

	Action string `json:"action"` // the rule's action (ask)
	Rule   string `json:"rule"`   // the rule's regexp as written
	Reason string `json:"reason,omitempty"`
	Source string `json:"source"` // policy file:line

	// PaneID pins the request to the pane it was made for, so a request can
	// never run in a different terminal that later took the same name.
	PaneID      string    `json:"pane_id"`
	RequestedAt time.Time `json:"requested_at"`
	Requester   string    `json:"requester,omitempty"`
}

// TellOptions records the delivery options of a held tell or ask message.
type TellOptions struct {
	Steer   bool   `json:"steer,omitempty"`
	NoBrief bool   `json:"no_brief,omitempty"`
	Name    string `json:"name,omitempty"` // terminal name for the first-message brief
}

// NewID returns a short random request id.
func NewID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// Load returns the pending request in dir, or (nil, nil) when there is none.
// A file that exists but cannot be read or decoded is an error: callers treat
// it as pending (refuse to run) rather than as absent.
func Load(dir string) (*Request, error) {
	b, err := os.ReadFile(filepath.Join(dir, fileName))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("approval: read %s: %w", fileName, err)
	}
	var r Request
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("approval: corrupt %s: %w", fileName, err)
	}
	if r.ID == "" || r.Command == "" {
		return nil, fmt.Errorf("approval: corrupt %s: missing id or command", fileName)
	}
	return &r, nil
}

// Pending reports whether dir holds a request file at all, readable or not.
// It is one stat, cheap enough for every row of a listing.
func Pending(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, fileName))
	return err == nil
}

// Save writes r atomically (temp file + rename in the same directory).
func Save(dir string, r *Request) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("approval: marshal: %w", err)
	}
	tmp, err := os.CreateTemp(dir, fileName+".*.tmp")
	if err != nil {
		return fmt.Errorf("approval: create temp: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op once the rename has consumed it
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return fmt.Errorf("approval: write temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("approval: close temp: %w", err)
	}
	if err := os.Rename(name, filepath.Join(dir, fileName)); err != nil {
		return fmt.Errorf("approval: rename: %w", err)
	}
	return nil
}

// Clear removes the pending request, if any.
func Clear(dir string) error {
	err := os.Remove(filepath.Join(dir, fileName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("approval: remove %s: %w", fileName, err)
	}
	return nil
}

// LockWait bounds how long Lock keeps trying. Every holder does a few file
// operations and at most one command dispatch, so a lock held longer than this
// is wedged, not busy. A var so tests need not spend it.
var LockWait = 3 * time.Second

// Lock takes approval.lock in dir exclusively, waiting up to LockWait.
func Lock(dir string) (release func(), err error) {
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("approval: open %s: %w", lockName, err)
	}
	deadline := time.Now().Add(LockWait)
	for {
		err := flock.TryLock(f, true)
		if err == nil {
			break
		}
		if !errors.Is(err, flock.ErrWouldBlock) {
			f.Close()
			return nil, fmt.Errorf("approval: lock %s: %w", lockName, err)
		}
		if !time.Now().Before(deadline) {
			f.Close()
			return nil, ErrLocked
		}
		time.Sleep(10 * time.Millisecond)
	}
	once := false
	return func() {
		if once {
			return
		}
		once = true
		_ = flock.Unlock(f)
		_ = f.Close()
	}, nil
}
