package approval

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveLoadClear(t *testing.T) {
	dir := t.TempDir()
	if r, err := Load(dir); r != nil || err != nil {
		t.Fatalf("empty dir: %v, %v", r, err)
	}
	if Pending(dir) {
		t.Fatal("Pending on empty dir")
	}
	want := &Request{ID: NewID(), Kind: KindSend, Command: "DROP TABLE x;", Keys: []string{"C-m"}, Enter: true,
		Action: "ask", Rule: `(?i)drop`, Reason: "drops", Source: "p:3", PaneID: "%1",
		RequestedAt: time.Now().UTC().Truncate(time.Second), Requester: "pid 1"}
	if err := Save(dir, want); err != nil {
		t.Fatal(err)
	}
	if !Pending(dir) {
		t.Fatal("not pending after Save")
	}
	got, err := Load(dir)
	if err != nil || got == nil {
		t.Fatalf("Load: %v, %v", got, err)
	}
	if got.ID != want.ID || got.Command != want.Command || !got.Enter || len(got.Keys) != 1 ||
		got.PaneID != "%1" || !got.RequestedAt.Equal(want.RequestedAt) {
		t.Fatalf("round trip = %+v", got)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if len(matches) != 0 {
		t.Fatalf("temp files left behind: %v", matches)
	}
	if err := Clear(dir); err != nil {
		t.Fatal(err)
	}
	if err := Clear(dir); err != nil {
		t.Fatalf("second Clear: %v", err)
	}
	if r, err := Load(dir); r != nil || err != nil {
		t.Fatalf("after Clear: %v, %v", r, err)
	}
}

func TestCorruptRequestIsAnError(t *testing.T) {
	for _, body := range []string{"{", `{"kind":"run"}`, ""} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, fileName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if r, err := Load(dir); err == nil {
			t.Errorf("Load(%q) = %+v, nil; want an error", body, r)
		}
		if !Pending(dir) {
			t.Errorf("a corrupt request must still count as pending")
		}
	}
}

func TestLockIsExclusiveAndBounded(t *testing.T) {
	old := LockWait
	LockWait = 50 * time.Millisecond
	t.Cleanup(func() { LockWait = old })
	dir := t.TempDir()
	release, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir); !errors.Is(err, ErrLocked) {
		t.Fatalf("second Lock err = %v, want ErrLocked", err)
	}
	release()
	release() // idempotent
	again, err := Lock(dir)
	if err != nil {
		t.Fatalf("Lock after release: %v", err)
	}
	again()
}

func TestNewIDIsUnique(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		id := NewID()
		if len(id) != 12 || seen[id] {
			t.Fatalf("id %q (len %d) repeated or malformed", id, len(id))
		}
		seen[id] = true
	}
}
