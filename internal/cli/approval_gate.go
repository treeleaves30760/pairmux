package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/approval"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/policy"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// The approval gate.
//
// An opt-in policy file (package policy) lists commands a person wants to see
// before an agent runs them. run and send --text consult it before anything is
// locked or typed. A deny rule refuses the command; an ask rule parks it in the
// terminal's state directory (package approval) and tells the agent to block on
// wait --human. A human then runs approve — which types the command into the
// terminal exactly as run would have — or deny, which leaves the reason as a
// note. Either way the agent's wait wakes on the decision note.
//
// This is a guardrail for cooperating agents, not a sandbox, in the same sense
// as the scope (hierarchy.go): the agent runs as the same user and can run the
// command through its own shell tool, edit the policy, or spell the command so
// no rule matches. What the gate does not see at all: commands a human types
// into an attached pane, commands inside scripts, input sent with --key, and
// whatever a program terminal (new --cmd) runs once started.

// heldInput is what a gated entry point would have sent.
type heldInput struct {
	kind  string // approval.KindRun or approval.KindSend
	text  string // the command, or the --text
	keys  []string
	enter bool
}

// policyUnusable is the fail-closed refusal: a policy that exists but cannot be
// read or parsed stops every gated command until it is fixed.
func (c *Ctx) policyUnusable(err error) int {
	return c.fail(output.CodePolicy,
		"the approval policy cannot be used, so nothing is run until it is fixed: "+err.Error(),
		"a human fixes the file; pairmux policy shows which one")
}

// gate applies the approval policy to one run or send. stop reports that the
// caller must return rc without sending anything: the input was refused, or
// parked for approval, or the terminal already has a request pending.
//
// With no policy file and nothing pending this is a stat of each file and
// nothing else.
func (c *Ctx) gate(name string, term *state.Terminal, in heldInput) (rc int, stop bool) {
	pol, err := policy.Load()
	if err != nil {
		return c.policyUnusable(err), true
	}
	if pol == nil && !approval.Pending(term.Dir) {
		return 0, false
	}
	release, err := approval.Lock(term.Dir)
	if err != nil {
		return c.fail(output.CodeBusy, err.Error(), fmt.Sprintf("retry, or pairmux ls to see %s's pending approval", name)), true
	}
	defer release()

	// While a request is pending nothing else is typed through pairmux: the
	// human approves a command in the context they can see, and a later run
	// that cds elsewhere or exports a variable would change what it does.
	if req, err := approval.Load(term.Dir); err != nil || req != nil {
		msg := fmt.Sprintf("an approval request is already pending on %s", name)
		if req != nil {
			msg += ": " + req.Command
		} else {
			msg += " (its record is unreadable: " + err.Error() + ")"
		}
		return c.fail(output.CodeBusy, msg,
			fmt.Sprintf("pairmux wait %s --human --notify --timeout 600s   # wait for the human's decision; do not retry", name)), true
	}

	rule, matched := pol.Match(in.text)
	if !matched || rule.Action == policy.Allow {
		return 0, false
	}
	info := &output.Approval{
		Kind: in.kind, Command: in.text, Action: string(rule.Action),
		Rule: rule.Pattern, Reason: rule.Reason, Source: pol.Source(rule),
	}
	if rule.Action == policy.Deny {
		return c.failApproval(output.CodePolicy,
			fmt.Sprintf("the approval policy refuses this %s: %s", in.kind, reasonOr(rule.Reason, rule.Pattern)),
			"do NOT run it another way; tell the human what you need instead", info), true
	}

	req := &approval.Request{
		ID: approval.NewID(), Kind: in.kind, Command: in.text, Keys: in.keys, Enter: in.enter,
		Action: string(rule.Action), Rule: rule.Pattern, Reason: rule.Reason, Source: pol.Source(rule),
		PaneID: term.PaneID, RequestedAt: time.Now().UTC(), Requester: requesterDesc(),
	}
	j, err := journal.Open(term.Dir)
	if err != nil {
		return c.fail(output.CodeInternal, err.Error(), ""), true
	}
	// Notes go out with this reply; the approval event below then marks them
	// seen, so the wait the agent is told to run blocks for the decision
	// instead of handing an old note straight back.
	notes := readUnseenNotes(j)
	if err := approval.Save(term.Dir, req); err != nil {
		return c.fail(output.CodeInternal, err.Error(), ""), true
	}
	_ = j.AppendEvent(core.Event{Type: core.EvApproval,
		Text: fmt.Sprintf("requested %s: %s (rule %s)", req.Kind, req.Command, req.Source)})
	return c.emit(output.Envelope{
		Status: "pending-approval", Terminal: name, Mode: string(term.Mode),
		Approval: requestInfo(req), Notes: notes,
		Next: []string{
			"a human must approve this first — do NOT retry it, and do NOT run it another way (your own shell, a script, send)",
			fmt.Sprintf("pairmux wait %s --human --notify --timeout 600s   # wakes when a human decides", name),
		},
	}), true
}

// gateNewCmd applies the policy to a program terminal's command. It cannot be
// parked, so any ask or deny match refuses it.
func (c *Ctx) gateNewCmd(cmd string) (rc int, refused bool) {
	pol, err := policy.Load()
	if err != nil {
		return c.policyUnusable(err), true
	}
	rule, matched := pol.Match(cmd)
	if !matched || rule.Action == policy.Allow {
		return 0, false
	}
	info := &output.Approval{Kind: "new", Command: cmd, Action: string(rule.Action),
		Rule: rule.Pattern, Reason: rule.Reason, Source: pol.Source(rule)}
	hint := "do NOT run it another way; tell the human what you need instead"
	if rule.Action == policy.Ask {
		hint = `open a shell terminal and pairmux run the command there, so a human can approve it`
	}
	return c.failApproval(output.CodePolicy,
		"the approval policy matches this program terminal's command, and new --cmd cannot wait for approval: "+
			reasonOr(rule.Reason, rule.Pattern), hint, info), true
}

// dropApproval discards a terminal's pending request (kill). Best effort.
func dropApproval(dir string) {
	if release, err := approval.Lock(dir); err == nil {
		_ = approval.Clear(dir)
		release()
	}
}

func reasonOr(reason, pattern string) string {
	if reason != "" {
		return reason
	}
	return "matches " + pattern
}

// failApproval is fail with the policy match attached.
func (c *Ctx) failApproval(code, msg, hint string, info *output.Approval) int {
	e := output.Envelope{Status: "error", Error: &output.ErrInfo{Code: code, Message: msg, Hint: hint}, Approval: info}
	c.rewriteAliases(&e)
	if e.Error.Hint != "" {
		e.Next = []string{e.Error.Hint}
	}
	output.Emit(c.Stdout, c.JSON, e)
	return 1
}

// requestInfo renders a stored request for an envelope or a listing row.
func requestInfo(r *approval.Request) *output.Approval {
	return &output.Approval{
		ID: r.ID, Kind: r.Kind, Command: r.Command, Action: r.Action, Rule: r.Rule,
		Reason: r.Reason, Source: r.Source, RequestedAt: r.RequestedAt.UTC().Format(time.RFC3339),
		Requester: r.Requester,
	}
}

// pendingInfo is a terminal directory's pending request for a listing row,
// or nil. An unreadable record still shows, as such: it blocks the terminal.
func pendingInfo(dir string) *output.Approval {
	if !approval.Pending(dir) {
		return nil
	}
	r, err := approval.Load(dir)
	if err != nil {
		return &output.Approval{Command: "(unreadable approval request: pairmux deny clears it)"}
	}
	if r == nil {
		return nil
	}
	return requestInfo(r)
}

// requesterDesc says who asked, for the human deciding. It is informational
// only: nothing here is proof of identity.
func requesterDesc() string {
	parts := []string{fmt.Sprintf("pid %d", os.Getppid())}
	if n := os.Getenv(NameEnv); n != "" {
		parts = append(parts, "inside terminal "+n)
	}
	for _, k := range agentShellEnv {
		if os.Getenv(k) != "" {
			parts = append(parts, "agent shell ($"+k+")")
			break
		}
	}
	return strings.Join(parts, ", ")
}

// approverStdinIsPerson reports whether stdin looks like a person's terminal.
// /dev/null is a character device too, so it is ruled out by name. A var so
// tests can stand in for a terminal.
var approverStdinIsPerson = func() bool {
	if !stdinIsTTY() {
		return false
	}
	in, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(in, null) {
		return false
	}
	return true
}

// agentContext reports whether this process looks like an agent rather than a
// person at their own shell: it runs inside a pairmux terminal (ScopeEnv or
// NameEnv set) or in an agent's tool shell (one of agentShellEnv). marker names
// the variable that gave it away. It is the environment half of the
// human-only checks (approve refuses, deny records a withdrawal); the stdin
// check stays with approve. Environment only: a process can unset it.
func agentContext() (marker string, ok bool) {
	for _, k := range append([]string{ScopeEnv, NameEnv}, agentShellEnv...) {
		if os.Getenv(k) != "" {
			return k, true
		}
	}
	return "", false
}

// approverRefusal returns why this process may not approve, or "" when it
// may. Approval is for a person: not a process inside any pairmux terminal
// (enforceScope already confines such a process to its own layer and below,
// which is exactly where the requests it could approve come from), not an
// agent's tool shell, and not anything without an interactive terminal on
// stdin. All of it is environment a determined agent could fake; it stops an
// agent approving its own request in the ordinary course of things.
func approverRefusal() string {
	if k, ok := agentContext(); ok {
		if k == ScopeEnv || k == NameEnv {
			return "approve is for a human, and this process runs inside a pairmux terminal ($" + k + " is set)"
		}
		return "approve is for a human, and this process runs in an agent's tool shell ($" + k + " is set)"
	}
	if !approverStdinIsPerson() {
		return "approve is for a human at an interactive terminal, and stdin is not one"
	}
	return ""
}

// lockedRequest resolves name, takes its approval lock, and returns the
// pending request. It fails when there is none, or when id is given and the
// pending request is a different one — a human who read request A must not
// approve request B that replaced it. A corrupt record is returned as err for
// the caller to decide on (deny clears it; approve refuses).
func (c *Ctx) lockedRequest(name, id string) (term *state.Terminal, req *approval.Request, release func(), loadErr error, rc int, failed bool) {
	term, err := state.ResolveAt(c.Mux, c.StateDir, name)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return nil, nil, nil, nil, c.noTerminal(name), true
		}
		return nil, nil, nil, nil, c.muxErr(err), true
	}
	release, err = approval.Lock(term.Dir)
	if err != nil {
		return nil, nil, nil, nil, c.fail(output.CodeBusy, err.Error(), "retry in a moment"), true
	}
	req, loadErr = approval.Load(term.Dir)
	if loadErr == nil && req == nil {
		release()
		return nil, nil, nil, nil, c.fail(output.CodeBadArgs,
			fmt.Sprintf("no approval request is pending on %s (it may just have been decided)", name), "pairmux ls"), true
	}
	if req != nil && id != "" && req.ID != id {
		release()
		return nil, nil, nil, nil, c.fail(output.CodeBadArgs,
			fmt.Sprintf("request %s is no longer pending on %s; the pending one is %s: %s", id, name, req.ID, req.Command),
			fmt.Sprintf("pairmux ls   # read it, then decide with --id %s", req.ID)), true
	}
	return term, req, release, loadErr, 0, false
}

// cmdApprove sends a held-back command to its terminal, exactly as run (or
// send) would have, and wakes the agent waiting on the decision.
func (c *Ctx) cmdApprove(args []string) int {
	const usageLine = `pairmux approve <name> [--id ID]`
	var id string
	pos, err := parseFlags(args, flagSpec{vals: map[string]*string{"id": &id}})
	if err != nil {
		return c.usage(usageLine, err.Error())
	}
	if len(pos) != 1 {
		return c.usage(usageLine, "pairmux ls   # terminals with a pending approval show [approval: ...]")
	}
	if rc, rejected := c.rejectInvalidSocket(); rejected {
		return rc
	}
	name := pos[0]
	if rc, rejected := c.resolveTarget(&name); rejected {
		return rc
	}
	if why := approverRefusal(); why != "" {
		return c.fail(output.CodeHumanOnly, why,
			"a person approves from their own shell or the tui; an agent waits with pairmux wait "+name+" --human")
	}
	term, req, release, loadErr, rc, failed := c.lockedRequest(name, id)
	if failed {
		return rc
	}
	defer release()
	if loadErr != nil {
		return c.fail(output.CodeInternal, loadErr.Error(),
			fmt.Sprintf("pairmux deny %s   # clears the unreadable request; the agent asks again", name))
	}
	if !term.Alive || term.PaneID != req.PaneID {
		return c.fail(output.CodeDead,
			fmt.Sprintf("the terminal this request was made in is gone (%s is dead or was replaced)", name),
			fmt.Sprintf("pairmux deny %s \"terminal gone\"   # clears it", name))
	}
	j, err := journal.Open(term.Dir)
	if err != nil {
		return c.fail(output.CodeInternal, err.Error(), "")
	}
	info := requestInfo(req)

	switch req.Kind {
	case approval.KindRun:
		if term.Meta.Shell == "" {
			return c.fail(output.CodeBadArgs, "this terminal runs a program, not a shell", fmt.Sprintf("pairmux deny %s", name))
		}
		releaseWrite, err := j.AcquireWriteLock()
		if err != nil {
			return c.fail(output.CodeBusy, "the terminal is busy, so the request stays pending: "+err.Error(),
				fmt.Sprintf("pairmux approve %s --id %s   # again once it is free", name, req.ID))
		}
		defer releaseWrite()
		if rc, failed := c.settleForDispatch(name, term, j); failed {
			return rc // still running: the request stays pending
		}
		// Cleared before typing, so a crash in between leaves the command not
		// run rather than runnable twice.
		if err := approval.Clear(term.Dir); err != nil {
			return c.fail(output.CodeInternal, err.Error(), "")
		}
		cmdID, _, _, rc, failed := c.dispatchCommand(name, term, j, req.Command)
		if failed {
			_ = approval.Save(term.Dir, req) // not typed: the human may try again
			return rc
		}
		info.CmdID = cmdID
		_ = j.AppendEvent(core.Event{Type: core.EvNote, Decision: "approved", CmdID: cmdID,
			Text: fmt.Sprintf("approved by a human: %s — running as command %d", req.Command, cmdID)})
	case approval.KindSend:
		releaseSend, err := j.AcquireSendLock()
		if err != nil {
			return c.fail(output.CodeBusy, "another send is in flight, so the request stays pending: "+err.Error(),
				fmt.Sprintf("pairmux approve %s --id %s", name, req.ID))
		}
		defer releaseSend()
		if err := approval.Clear(term.Dir); err != nil {
			return c.fail(output.CodeInternal, err.Error(), "")
		}
		if err := c.replaySend(term, req); err != nil {
			_ = approval.Save(term.Dir, req)
			return c.muxErr(err)
		}
		_ = j.AppendEvent(core.Event{Type: core.EvSent, Text: sentParts(true, req.Keys, req.Enter)})
		_ = j.AppendEvent(core.Event{Type: core.EvNote, Decision: "approved",
			Text: "approved by a human: the input was sent: " + req.Command})
	default:
		return c.fail(output.CodeInternal, fmt.Sprintf("unknown request kind %q", req.Kind),
			fmt.Sprintf("pairmux deny %s", name))
	}
	env := output.Envelope{
		Status: "approved", Terminal: name, Mode: string(term.Mode), Approval: info,
		Next: []string{fmt.Sprintf("pairmux attach %s   # watch it", name), fmt.Sprintf("pairmux peek %s", name)},
	}
	// No expiry, but an old request is approved knowingly: the agent that
	// asked may have long moved on.
	if age := time.Since(req.RequestedAt); age >= staleApproval {
		env.Output = fmt.Sprintf("NOTE: this request was made %s ago (%s); approved anyway",
			humanizeAge(age), req.RequestedAt.Local().Format("Jan 02 15:04"))
	}
	return c.emit(env)
}

// staleApproval is the age past which approve points out how old the request
// it just ran was.
const staleApproval = time.Hour

// requestedAgo renders a request's age for a person deciding on it:
// "requested 12m ago", or "" when the time is unknown. Pure apart from the
// clock.
func requestedAgo(requestedAt string) string {
	t, err := time.Parse(time.RFC3339, requestedAt)
	if err != nil {
		return ""
	}
	return "requested " + humanizeAge(time.Since(t)) + " ago"
}

// replaySend delivers a held-back send in send's order: text, keys, Enter.
func (c *Ctx) replaySend(term *state.Terminal, req *approval.Request) error {
	if err := c.Mux.SendLiteral(term.PaneID, req.Command); err != nil {
		return err
	}
	if len(req.Keys) > 0 {
		if err := c.Mux.SendKeys(term.PaneID, req.Keys...); err != nil {
			return err
		}
	}
	if req.Enter {
		return c.Mux.SendKeys(term.PaneID, "Enter")
	}
	return nil
}

// cmdDeny drops a held-back command and tells the agent why. Anyone may deny:
// it is the direction that runs nothing, and it is how an agent withdraws a
// request it no longer wants. An agent's deny is never reported as a human's
// decision: it is recorded, and reported to the waiting agent, as "withdrawn".
func (c *Ctx) cmdDeny(args []string) int {
	const usageLine = `pairmux deny <name> [reason...] [--id ID]`
	var id string
	pos, err := parseFlags(args, flagSpec{vals: map[string]*string{"id": &id}})
	if err != nil {
		return c.usage(usageLine, err.Error())
	}
	if len(pos) == 0 {
		return c.usage(usageLine, "pairmux ls   # terminals with a pending approval show [approval: ...]")
	}
	if rc, rejected := c.rejectInvalidSocket(); rejected {
		return rc
	}
	name := pos[0]
	if rc, rejected := c.resolveTarget(&name); rejected {
		return rc
	}
	reason := strings.TrimSpace(strings.Join(pos[1:], " "))
	term, req, release, loadErr, rc, failed := c.lockedRequest(name, id)
	if failed {
		return rc
	}
	defer release()
	if err := approval.Clear(term.Dir); err != nil {
		return c.fail(output.CodeInternal, err.Error(), "")
	}
	what := "the request"
	var info *output.Approval
	if loadErr == nil {
		what = req.Command
		info = requestInfo(req)
	}
	decision, text := "denied", "denied: "+what
	if marker, agent := agentContext(); agent {
		decision, text = "withdrawn", "withdrawn by an agent ($"+marker+"): "+what
	}
	if reason != "" {
		text += " — " + reason
	} else {
		text += " — no reason given"
	}
	if j, err := journal.Open(term.Dir); err == nil {
		_ = j.AppendEvent(core.Event{Type: core.EvNote, Decision: decision, Text: text})
	}
	next := "the agent's wait wakes with this reason as a note"
	if decision == "withdrawn" {
		next = "recorded as withdrawn by an agent, not as a human's denial; the waiting agent is told so"
	}
	return c.emit(output.Envelope{
		Status: decision, Terminal: name, Mode: string(term.Mode), Approval: info, Output: text,
		Next: []string{next, fmt.Sprintf("pairmux peek %s", name)},
	})
}

// cmdPolicy shows, tests and creates the approval policy file.
func (c *Ctx) cmdPolicy(args []string) int {
	const usageLine = `pairmux policy [show | check "<cmd>" | init]`
	pos, err := parseFlags(args, flagSpec{})
	if err != nil {
		return c.usage(usageLine, err.Error())
	}
	sub := "show"
	if len(pos) > 0 {
		sub, pos = pos[0], pos[1:]
	}
	path, explicit := policy.Path()
	switch sub {
	case "show", "path":
		if len(pos) > 0 {
			return c.usage(usageLine, "show takes no arguments")
		}
		pol, err := policy.Load()
		if err != nil {
			return c.policyUnusable(err)
		}
		if pol == nil {
			return c.emit(output.Envelope{Status: "no-policy", Output: path,
				Next: []string{"pairmux policy init   # write starter rules to " + path}})
		}
		var b strings.Builder
		b.WriteString(path)
		if explicit {
			b.WriteString("   (from $" + policy.Env + ")")
		}
		fmt.Fprintf(&b, "\n%d rule(s)", len(pol.Rules))
		for _, r := range pol.Rules {
			fmt.Fprintf(&b, "\n%4d  %-5s %s", r.Line, r.Action, r.Pattern)
			if r.Reason != "" {
				b.WriteString("   #" + r.Reason)
			}
		}
		return c.emit(output.Envelope{Status: "ok", Output: b.String(),
			Next: []string{`pairmux policy check "<cmd>"   # test a command against these rules`}})
	case "check":
		if len(pos) == 0 || strings.TrimSpace(pos[0]) == "" {
			return c.usage(usageLine, `pairmux policy check "git push --force"`)
		}
		if len(pos) > 1 {
			return c.fail(output.CodeBadArgs, "check takes the command as one argument",
				"quote the whole command: pairmux policy check "+quotedCommandHint(pos))
		}
		pol, err := policy.Load()
		if err != nil {
			return c.policyUnusable(err)
		}
		if pol == nil {
			return c.emit(output.Envelope{Status: "no-policy", Output: path,
				Next: []string{"pairmux policy init"}})
		}
		rule, ok := pol.Match(pos[0])
		if !ok {
			return c.emit(output.Envelope{Status: "no-match", Approval: &output.Approval{Command: pos[0]},
				Next: []string{"run and send --text would send it straight to the terminal"}})
		}
		next := map[policy.Action]string{
			policy.Ask:   "run would hold it until a human runs pairmux approve",
			policy.Deny:  "run would refuse it",
			policy.Allow: "run would send it: an allow rule matched it in full",
		}[rule.Action]
		return c.emit(output.Envelope{Status: string(rule.Action), Approval: &output.Approval{
			Command: pos[0], Action: string(rule.Action), Rule: rule.Pattern, Reason: rule.Reason, Source: pol.Source(rule),
		}, Next: []string{next}})
	case "init":
		if len(pos) > 0 {
			return c.usage(usageLine, "init takes no arguments")
		}
		if _, err := os.Lstat(path); err == nil {
			return c.fail(output.CodeExists, "a policy already exists at "+path,
				"edit it, or move it aside and run pairmux policy init again")
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return c.fail(output.CodeInternal, err.Error(), "")
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return c.fail(output.CodeInternal, err.Error(), "")
		}
		_, werr := f.WriteString(policy.Starter)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return c.fail(output.CodeInternal, werr.Error(), "")
		}
		return c.emit(output.Envelope{Status: "created", Output: path, Next: []string{
			"review the rules: pairmux policy",
			`pairmux policy check "git push --force"`,
		}})
	default:
		return c.usage(usageLine, "unknown policy subcommand "+sub)
	}
}
