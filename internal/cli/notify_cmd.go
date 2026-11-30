package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/push"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// notifyStdin is where `notify add` reads a target given on stdin. A seam for
// tests.
var notifyStdin io.Reader = os.Stdin

const notifyUsage = `pairmux notify [status | add [TARGET] | test]`

const notifyHelp = `pairmux notify — where wait --notify reaches you when you are away from the desk

usage:
  pairmux notify              show the targets in effect (credentials redacted)
  pairmux notify add [TARGET] append a target to the config file; with no TARGET it
                              is read from stdin, which keeps it out of shell history
  pairmux notify test         send a test notification to the desktop and every target

targets (one per line in the config file):
  https://ntfy.sh/<topic>                       kind detected from the host
  ntfy+https://ntfy.example.com/<topic>         explicit kind: ntfy slack discord
                                                telegram bark webhook
  https://hooks.slack.com/services/...          slack
  https://discord.com/api/webhooks/...          discord
  https://api.telegram.org/bot<token>/sendMessage?chat_id=<id>
  https://api.day.app/<device key>              bark
  https://example.com/hook                      generic JSON webhook
  cmd <command line>                            run a command; the notification is in
                                                PAIRMUX_NOTIFY_* env vars and on stdin

configuration: PAIRMUX_NOTIFY (space-separated targets) and PAIRMUX_NOTIFY_CMD,
when either is set, replace the config file; PAIRMUX_NOTIFY=off disables
off-desk delivery. A notification names the terminal, its project (the
basename of the directory it was created in), the host and the attach command;
never terminal output, the prompt or a full path. For a different message, use a
cmd target and compose your own from the PAIRMUX_NOTIFY_* variables.

notify add is for the human: it is refused where an agent marker is set
(PAIRMUX_SCOPE, PAIRMUX_NAME, CLAUDECODE, CODEX_SANDBOX, GEMINI_CLI, OPENCODE...).
That is a guardrail for cooperative agents, not a boundary.
`

// cmdNotify is the human's side of wait --notify: inspecting, extending and
// testing where an off-desk summons goes. (note, by contrast, is a message to
// the agent.)
func (c *Ctx) cmdNotify(args []string) int {
	action := "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	var help bool
	pos, err := parseFlags(args, flagSpec{bools: map[string]*bool{"help": &help, "h": &help}})
	if err != nil {
		return c.usage(notifyUsage, err.Error())
	}
	if help {
		_, _ = io.WriteString(c.Stdout, notifyHelp)
		return 0
	}
	switch action {
	case "status":
		if len(pos) > 0 {
			return c.usage(notifyUsage, "unexpected argument "+pos[0])
		}
		return c.notifyStatus()
	case "add":
		if len(pos) > 1 {
			return c.usage(notifyUsage, "give one target; quote a cmd line: pairmux notify add 'cmd ~/bin/page-me'")
		}
		return c.notifyAdd(pos)
	case "test":
		if len(pos) > 0 {
			return c.usage(notifyUsage, "unexpected argument "+pos[0])
		}
		return c.notifyTest()
	case "help":
		_, _ = io.WriteString(c.Stdout, notifyHelp)
		return 0
	}
	// notify and note are one letter apart. Someone who meant to leave a message
	// for an agent is told so, rather than just that the action is unknown.
	if len(pos) > 0 || c.terminalExists(action) {
		return c.usage(notifyUsage, fmt.Sprintf(
			`%q is not a notify action — to leave a message for the agent in terminal %s use: pairmux note %s "<text>"`,
			action, action, action))
	}
	return c.usage(notifyUsage, fmt.Sprintf("unknown notify action %q — status, add or test", action))
}

// isNotifyAction reports the words notify takes as its action.
func isNotifyAction(s string) bool {
	switch s {
	case "status", "add", "test", "help":
		return true
	}
	return false
}

// terminalExists reports, without emitting anything, whether ref names a
// terminal (live or dead) — a plain name in this layer or a path below it.
func (c *Ctx) terminalExists(ref string) bool {
	segs := strings.Split(ref, "/")
	for _, s := range segs {
		if !state.ValidName(s) {
			return false
		}
	}
	m := c.Mux
	if len(segs) > 1 {
		socket := c.Mux.SocketName()
		for _, s := range segs[:len(segs)-1] {
			socket = state.ChildSocket(socket, s)
		}
		m = c.layer(socket)
	}
	_, err := state.ResolveAt(m, c.StateDir, segs[len(segs)-1])
	return err == nil
}

// agentContext names the marker showing this invocation comes from an agent:
// a pairmux terminal's scope or name, or a variable agent CLIs export to their
// tool shells — the same set that keeps a bare ls from opening the TUI there.
// Empty when there is none.
func agentContext() string {
	for _, k := range append([]string{ScopeEnv, NameEnv}, agentShellEnv...) {
		if os.Getenv(k) != "" {
			return k
		}
	}
	return ""
}

// describePush renders the configuration in effect, credentials redacted.
// Shared by notify status and doctor.
func describePush(cfg push.Config) string {
	var b strings.Builder
	switch cfg.Source {
	case push.SourceEnv:
		fmt.Fprintf(&b, "source: environment (%s / %s); the config file is not read\n", push.EnvTargets, push.EnvCmd)
	case push.SourceFile:
		fmt.Fprintf(&b, "source: %s\n", cfg.Path)
	case push.SourceOff:
		fmt.Fprintf(&b, "source: %s=off — off-desk delivery is disabled\n", push.EnvTargets)
	default:
		fmt.Fprintf(&b, "source: none configured (config file: %s)\n", cfg.Path)
	}
	if len(cfg.Targets) > 0 {
		b.WriteString("targets:\n")
		for _, t := range cfg.Targets {
			b.WriteString("  " + t.Redacted() + "\n")
		}
	}
	for _, p := range cfg.Problems {
		b.WriteString("skipped: " + p + "\n")
	}
	if cfg.Source == push.SourceFile && push.LoosePermissions(cfg.Path) {
		b.WriteString("warning: the config file is readable by other users; chmod 600 " + cfg.Path + "\n")
	}
	return b.String()
}

func (c *Ctx) notifyStatus() int {
	cfg := loadPush()
	env := output.Envelope{Status: "ok", Output: describePush(cfg)}
	switch {
	case cfg.Source == push.SourceOff:
		env.Next = []string{"unset " + push.EnvTargets + " to use the configured targets"}
	case len(cfg.Targets) == 0:
		env.Status = "none"
		env.Next = []string{"pairmux notify add   # then paste a target, e.g. https://ntfy.sh/<your-topic>"}
	default:
		env.Next = []string{"pairmux notify test"}
	}
	if len(cfg.Problems) > 0 {
		env.Status = "issues"
	}
	return c.emit(env)
}

// notifyAdd is for the human only. A target is a place pairmux later sends to,
// and a cmd target is a command later run in other sessions: an agent able to
// add one could plant persistence or an attacker's webhook, which is the usual
// escalation of a prompt injection. Refusing it here is a guardrail for
// cooperative agents, not a boundary — the file is the user's, and a process
// with the same uid can edit it. stdin is deliberately not required to be a
// terminal: the target is meant to arrive on it.
func (c *Ctx) notifyAdd(pos []string) int {
	if marker := agentContext(); marker != "" {
		return c.fail(output.CodeScope,
			"notify add is for the human: "+marker+" is set, so this looks like an agent — agents may not choose where pairmux sends notifications or which commands it runs",
			"ask the human to run pairmux notify add in their own terminal; pairmux notify and pairmux notify test stay available to you")
	}
	path, err := push.ConfigPath()
	if err != nil {
		return c.fail(output.CodeInternal, err.Error(), "set XDG_CONFIG_HOME to a writable directory")
	}
	spec := ""
	if len(pos) == 1 {
		spec = pos[0]
	} else {
		if f, ok := notifyStdin.(*os.File); ok && isTerminal(f) {
			fmt.Fprint(os.Stderr, "paste the target (URL, <kind>+URL or cmd <command>), then Enter:\n")
		}
		line, err := bufio.NewReader(notifyStdin).ReadString('\n')
		if err != nil && line == "" {
			return c.usage(notifyUsage, "no target on stdin")
		}
		spec = strings.TrimSpace(line)
	}
	t, err := push.AppendTarget(path, spec)
	if err != nil {
		return c.fail(output.CodeBadArgs, err.Error(), "pairmux notify --help")
	}
	body := "added " + t.Redacted() + " to " + path + "\n"
	if src := loadPush().Source; src == push.SourceEnv || src == push.SourceOff {
		body += "note: " + push.EnvTargets + " or " + push.EnvCmd + " is set here and replaces the file for this shell\n"
	}
	return c.emit(output.Envelope{Status: "added", Output: body, Next: []string{"pairmux notify test"}})
}

func (c *Ctx) notifyTest() int {
	cfg := loadPush()
	host, _ := os.Hostname()
	msg := push.TestMessage(host)
	deliveries := []output.Delivery{{Target: "desktop", Status: "sent"}}
	if err := desktopNotify("pairmux", "test notification: pairmux can reach you here"); err != nil {
		deliveries[0] = output.Delivery{Target: "desktop", Status: "failed", Detail: err.Error()}
	}
	for _, p := range cfg.Problems {
		deliveries = append(deliveries, output.Delivery{Target: "config", Status: "failed", Detail: p})
	}
	failed := deliveries[0].Status != "sent" || len(cfg.Problems) > 0
	for _, r := range push.Send(context.Background(), cfg.Targets, msg, pushTimeout) {
		d := output.Delivery{Target: r.Target, Status: "sent"}
		if !r.OK {
			d.Status, d.Detail = "failed", r.Err
			failed = true
		}
		deliveries = append(deliveries, d)
	}
	env := output.Envelope{Status: "sent", Output: describePush(cfg), Notified: deliveries}
	if failed {
		env.Status = "issues"
	}
	if len(cfg.Targets) == 0 && cfg.Source != push.SourceOff {
		env.Next = []string{"pairmux notify add   # then paste a target, e.g. https://ntfy.sh/<your-topic>"}
	}
	return c.emit(env)
}
