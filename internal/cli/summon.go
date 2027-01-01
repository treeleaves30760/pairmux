package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/approval"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/notify"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/push"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// Seams for tests: the desktop notifier, the push configuration, and the push
// deadline.
var (
	desktopNotify = notify.Notify
	loadPush      = push.Load
	pushTimeout   = push.DefaultTimeout
)

// summons is one wait --notify: the desktop notification, fired synchronously
// as it always was, and the off-desk pushes, sent in the background while the
// wait blocks. Its outcome is read when the wait ends, without waiting for it.
type summons struct {
	desktop output.Delivery
	// fixed are outcomes known up front: configuration problems and
	// rate-limited targets.
	fixed   []output.Delivery
	pending []push.Target
	// offDesk reports that off-desk targets are configured, whether or not
	// this summons pushed to them.
	offDesk bool
	done    chan []push.Result
	result  []push.Result
}

// summonHuman fires --notify for targets. The pushes start first so they run
// concurrently with the desktop helper, and nothing here blocks on the network.
func (c *Ctx) summonHuman(targets []*waitTarget) *summons {
	paths := make([]string, len(targets))
	var approvals []string
	summoned := make([]push.Summoned, len(targets))
	for i, t := range targets {
		var attach string
		paths[i], attach = c.humanAddress(t.name)
		// The project is the directory the terminal was created in, as recorded
		// then; a terminal from before that was recorded names none.
		summoned[i] = push.Summoned{Path: paths[i], Cwd: t.term.Meta.Cwd, Attach: attach}
		// A command held by the approval policy is the usual reason for this
		// summons: say so and give the decision command (never the command).
		if approval.Pending(t.term.Dir) {
			summoned[i].Approve = strings.Replace(attach, " attach ", " approve ", 1)
			approvals = append(approvals, paths[i])
		}
	}
	s := &summons{}

	cfg := loadPush()
	for _, p := range cfg.Problems {
		s.fixed = append(s.fixed, output.Delivery{Target: "config", Status: "failed", Detail: p})
	}
	if len(cfg.Targets) > 0 {
		s.offDesk = true
		now := time.Now()
		if ago, limited := recentlyPushed(targets, now); limited {
			for _, t := range cfg.Targets {
				s.fixed = append(s.fixed, output.Delivery{Target: t.Redacted(), Status: "skipped",
					Detail: fmt.Sprintf("already notified %s ago", ago.Round(time.Second))})
			}
		} else {
			for _, t := range targets {
				push.MarkSent(t.term.Dir, now)
			}
			host, _ := os.Hostname()
			msg := push.NewMessage(host, summoned)
			s.pending = cfg.Targets
			s.done = make(chan []push.Result, 1)
			timeout := pushTimeout
			go func() { s.done <- push.Send(context.Background(), cfg.Targets, msg, timeout) }()
		}
	}

	s.desktop = output.Delivery{Target: "desktop", Status: "sent"}
	text := fmt.Sprintf("terminal %s needs your attention", strings.Join(paths, ", "))
	if len(approvals) == len(paths) {
		text = fmt.Sprintf("terminal %s has a command waiting for your approval", strings.Join(paths, ", "))
	}
	if err := desktopNotify("pairmux", text); err != nil {
		s.desktop = output.Delivery{Target: "desktop", Status: "failed", Detail: err.Error()}
	}
	return s
}

// recentlyPushed reports whether every target's human was pushed within
// push.RateWindow, and how long ago the latest of those was.
func recentlyPushed(targets []*waitTarget, now time.Time) (time.Duration, bool) {
	var newest time.Time
	for _, t := range targets {
		last, ok := push.LastSent(t.term.Dir)
		if !ok || now.Sub(last) >= push.RateWindow || now.Before(last) {
			return 0, false
		}
		if last.After(newest) {
			newest = last
		}
	}
	return now.Sub(newest), len(targets) > 0
}

// deliveries reports every outcome so far. A push still in flight is
// cancelled: the wait is over, so the human is no longer being summoned, and
// the process exits without finishing it.
func (s *summons) deliveries() []output.Delivery {
	out := append([]output.Delivery{s.desktop}, s.fixed...)
	if s.done != nil && s.result == nil {
		select {
		case s.result = <-s.done:
		default:
		}
	}
	if len(s.pending) > 0 && s.result == nil {
		for _, t := range s.pending {
			out = append(out, output.Delivery{Target: t.Redacted(), Status: "cancelled", Detail: "the wait ended first"})
		}
		return out
	}
	for _, r := range s.result {
		d := output.Delivery{Target: r.Target, Status: "sent"}
		if !r.OK {
			d.Status, d.Detail = "failed", r.Err
		}
		out = append(out, d)
	}
	return out
}

// humanAddress names a terminal of this invocation's layer the way the human
// at the top of the tree reaches it: its path from the default endpoint
// ("worker/tests") when the layer descends from there, else its name on an
// explicit --socket. A sub-agent waiting on its own terminal "tests" therefore
// still tells the human `pairmux attach worker/tests`.
func (c *Ctx) humanAddress(leaf string) (path, attach string) {
	layer := c.Mux.SocketName()
	if chain, ok := layerChain(c.StateDir, c.Mux.Backend(), core.DefaultSocket, layer); ok {
		p := strings.Join(append(chain, leaf), "/")
		return p, "pairmux attach " + p
	}
	return leaf, "pairmux --socket " + layer + " attach " + leaf
}

// layerChain finds the terminal names leading from the top endpoint down to
// layer (empty when they are the same), breadth-first over the layers that
// exist on disk, to the same depth bound as the scope check.
func layerChain(root, backend, top, layer string) ([]string, bool) {
	if top == "" {
		top = core.DefaultSocket
	}
	if layer == "" {
		layer = core.DefaultSocket
	}
	if layer == top {
		return nil, true
	}
	type node struct {
		socket string
		chain  []string
	}
	frontier := []node{{socket: top}}
	for depth := 0; depth < 16 && len(frontier) > 0; depth++ {
		var next []node
		for _, n := range frontier {
			for _, name := range state.LayerNames(root, backend, n.socket) {
				child := state.LayerSocket(root, backend, n.socket, name)
				chain := append(append([]string{}, n.chain...), name)
				if child == layer {
					return chain, true
				}
				next = append(next, node{socket: child, chain: chain})
			}
		}
		frontier = next
	}
	return nil, false
}
