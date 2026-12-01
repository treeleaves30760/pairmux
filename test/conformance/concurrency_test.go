//go:build integration

package conformance

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/core"
)

// TestConcurrentOnePane — many goroutines on one pane (run it under -race).
//
// Contract: concurrent SendLiteral calls each arrive whole (a call's bytes
// are never interleaved with another's) and none is lost or duplicated,
// while CapturePane, PaneScreen, PaneAudience and ListManaged run alongside
// without error.
func TestConcurrentOnePane(t *testing.T) {
	unixOnly(t, inputOnWindows)
	eachBackend(t, func(t *testing.T, e *endpoint) {
		k := newKeylog(t, e, false)
		const senders, per = 8, 25
		var wg sync.WaitGroup
		errs := make(chan error, senders*per*2)
		total := 0
		var tokens []string
		for g := 0; g < senders; g++ {
			for i := 0; i < per; i++ {
				tok := fmt.Sprintf("<%d.%02d:%s>", g, i, strings.Repeat("ab", g+1))
				tokens = append(tokens, tok)
				total += len(tok)
			}
		}
		for g := 0; g < senders; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < per; i++ {
					if err := e.m.SendLiteral(k.p.id, tokens[g*per+i]); err != nil {
						errs <- fmt.Errorf("SendLiteral: %w", err)
					}
				}
			}()
		}
		for r := 0; r < 4; r++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < per; i++ {
					var err error
					switch (r + i) % 4 {
					case 0:
						_, err = e.m.CapturePane(k.p.id, 100)
					case 1:
						_, err = e.m.PaneScreen(k.p.id)
					case 2:
						_, _, err = e.m.PaneAudience(k.p.id)
					case 3:
						_, err = e.m.ListManaged()
					}
					if err != nil {
						errs <- err
					}
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Errorf("concurrent call: %v", err)
		}
		data := string(waitFile(t, k.file, total))
		same(t, e, "bytes received", len(data), total)
		for _, tok := range tokens {
			if n := strings.Count(data, tok); n != 1 {
				t.Errorf("%s: token %q arrived %d times (want exactly once, contiguous)", e.kind, tok, n)
			}
		}
	})
}

// TestConcurrentLargeLiterals — concurrent SendLiteral calls on one pane,
// each larger than one tmux command can carry.
//
// Contract (the Mux layer's, whatever the size): each SendLiteral call is
// atomic with respect to every other SendLiteral on the pane — its bytes
// arrive contiguous, exactly once, never interleaved with another call's —
// with no lock held by the caller. The CLI's per-terminal send lock
// (journal.AcquireSendLock) is a separate, wider guarantee: it keeps a whole
// `pairmux send` (text, keys, Enter) together across processes, which no
// single Mux call can.
func TestConcurrentLargeLiterals(t *testing.T) {
	unixOnly(t, inputOnWindows)
	eachBackend(t, func(t *testing.T, e *endpoint) {
		k := newKeylog(t, e, false)
		const senders, per, size = 4, 3, 40 << 10
		var tokens []string
		total := 0
		for g := 0; g < senders; g++ {
			for i := 0; i < per; i++ {
				var b strings.Builder
				for n := 0; b.Len() < size; n++ {
					fmt.Fprintf(&b, "<%d.%d:%06d>", g, i, n)
				}
				tokens = append(tokens, b.String())
				total += b.Len()
			}
		}
		var wg sync.WaitGroup
		errs := make(chan error, senders*per)
		for g := 0; g < senders; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < per; i++ {
					if err := e.m.SendLiteral(k.p.id, tokens[g*per+i]); err != nil {
						errs <- fmt.Errorf("SendLiteral: %w", err)
					}
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Errorf("concurrent call: %v", err)
		}
		data := string(waitFile(t, k.file, total))
		same(t, e, "bytes received", len(data), total)
		for i, tok := range tokens {
			if n := strings.Count(data, tok); n != 1 {
				t.Errorf("%s: send %d (%d bytes) arrived whole %d times (want exactly once, contiguous)", e.kind, i, len(tok), n)
			}
		}
	})
}

// TestConcurrentPanes — creating and killing different panes concurrently.
//
// Contract: concurrent NewWindow/SetPaneOption/KillWindowOf on different
// panes all succeed, every pane gets a distinct id, and once all are killed
// none is listed and none of their programs survives.
func TestConcurrentPanes(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		const workers, rounds = 6, 3
		var mu sync.Mutex
		ids := map[string]bool{}
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for r := 0; r < rounds; r++ {
					name := fmt.Sprintf("w%d-%d", w, r)
					p, err := e.tryCreate(t, name, fixture("sleep"))
					if err != nil {
						t.Errorf("create %s: %v", name, err)
						return
					}
					mu.Lock()
					if ids[p.id] {
						t.Errorf("%s: pane id %s handed out twice", e.kind, p.id)
					}
					ids[p.id] = true
					mu.Unlock()
					if err := e.m.SetPaneOption(p.id, core.PaneOptName, name+"x"); err != nil {
						t.Errorf("SetPaneOption %s: %v", p.id, err)
					}
					if err := e.m.KillWindowOf(p.id); err != nil {
						t.Errorf("KillWindowOf %s: %v", p.id, err)
					}
				}
			}()
		}
		wg.Wait()
		same(t, e, "distinct ids", len(ids), workers*rounds)
		panes, err := e.m.ListManaged()
		same(t, e, "ListManaged() error", err, error(nil))
		same(t, e, "panes left", len(panes), 0)
		for pid, role := range fixturePIDs(e.pidDir) {
			waitFor(t, waitLong, fmt.Sprintf("%s pid %d to exit", role, pid), func() (bool, string) { return !alive(pid), "" })
		}
	})
}
