package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/version"
)

const setupUsage = "pairmux setup [--agent A[,B]] [--mcp | --no-mcp] [--no-skill] [--yes] [--dry-run]"

const setupHelp = `usage: ` + setupUsage + `

Connect pairmux to the coding agents on this machine: install the pairmux
skill for each detected agent and, with --mcp, register 'pairmux mcp serve'
in the agents pairmux knows how to configure (claude-code, codex, cursor,
opencode). Everything is user-global; nothing is written into a project.

It prints the plan first. At a person's terminal it asks before writing;
anywhere else (an agent, a pipe, --json) it only prints the plan unless --yes
is given. Running it again changes nothing that is already in place.

  --agent A[,B]   only these agents (skill target names; -t/--target too);
                  default: every agent detected in your home directory
  --mcp           also register the MCP server (off by default: the skill
                  alone is enough for agents with a shell tool)
  --no-mcp        do not register the MCP server (the default)
  --no-skill      do not install the skill
  --yes, -y       apply without asking
  --dry-run       print the plan and write nothing

Agent configs are changed through the agent's own CLI when it is on PATH
(claude, codex, opencode). Otherwise a JSON or TOML file is edited only when
the edit is certain to be safe, after a timestamped backup; when it is not,
setup prints the snippet and the file for you to edit.
`

// setupStep is one line of the plan: a skill install or an MCP registration
// for one agent.
type setupStep struct {
	agent  string
	kind   string // "skill" or "mcp"
	action string // short verb shown in the plan
	target string // a path, or the command that will run
	note   string
	// apply performs the step; nil means nothing to do.
	apply func() (string, error)
	// manual, when set, is what a human must do instead (nothing is written).
	manual string
}

func (s setupStep) pending() bool { return s.apply != nil }

// setupOptions are the parsed flags.
type setupOptions struct {
	agents  []string
	mcp     bool
	noSkill bool
	yes     bool
	dryRun  bool
}

// Test hooks.
var (
	setupExecutable = os.Executable
	setupLookPath   = exec.LookPath
	// setupInteractive reports whether a person can answer a prompt.
	setupInteractive = func(c *Ctx) bool { return c.humanAtTerminal() }
	// setupConfirm asks the question on the terminal; EOF or anything but
	// yes/empty is no.
	setupConfirm = func(c *Ctx, question string) bool {
		fmt.Fprint(c.Stdout, question)
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return false
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "", "y", "yes":
			return true
		}
		return false
	}
	// setupTemporaryPath reports an executable that will not outlive this run.
	setupTemporaryPath = isTemporaryExecutable
)

// cmdSetup plans and (when allowed) applies the agent integration.
func (c *Ctx) cmdSetup(args []string) int {
	for _, a := range args {
		if a == "--help" || a == "-h" || a == "help" {
			fmt.Fprint(c.Stdout, setupHelp)
			return 0
		}
	}
	var o setupOptions
	var agents []string
	var noMCP bool
	pos, err := parseFlags(args, flagSpec{
		bools: map[string]*bool{"mcp": &o.mcp, "no-mcp": &noMCP, "no-skill": &o.noSkill,
			"yes": &o.yes, "y": &o.yes, "dry-run": &o.dryRun},
		lists: map[string]*[]string{"agent": &agents, "target": &agents, "t": &agents},
	})
	if err != nil {
		return c.usage(setupUsage, err.Error())
	}
	if len(pos) > 0 {
		return c.usage(setupUsage, "unexpected argument "+pos[0])
	}
	if o.mcp && noMCP {
		return c.usage(setupUsage, "--mcp and --no-mcp contradict each other")
	}
	if o.noSkill && !o.mcp {
		return c.usage(setupUsage, "--no-skill leaves nothing to do without --mcp")
	}
	for _, a := range agents {
		for _, name := range strings.Split(a, ",") {
			if name = strings.TrimSpace(name); name == "" {
				continue
			}
			t, ok := lookupSkillTarget(name)
			if !ok {
				return c.fail(output.CodeBadArgs, fmt.Sprintf("unknown agent %q", name),
					"valid agents: "+strings.Join(skillTargetNames, " ")+" (aliases: "+skillAliasList()+")")
			}
			o.agents = append(o.agents, t.name)
		}
	}

	steps, header, err := planSetup(o)
	if err != nil {
		return c.fail(output.CodeInternal, err.Error(), "")
	}
	plan := renderSetupPlan(header, steps)
	pending := 0
	for _, s := range steps {
		if s.pending() {
			pending++
		}
	}
	manual := manualSteps(steps)

	if pending == 0 {
		status := "unchanged"
		if o.dryRun {
			status = "dry-run"
		}
		next := []string{"nothing to change: pairmux is already set up for these agents"}
		if len(manual) > 0 {
			next = []string{"the steps marked manual need you: see the snippets above"}
		}
		return c.emit(output.Envelope{Status: status, Output: plan + manual, Next: next})
	}
	if o.dryRun {
		return c.emit(output.Envelope{Status: "dry-run", Output: plan + manual,
			Next: []string{setupApplyCommand(o) + "   # apply this plan"}})
	}
	if !o.yes {
		if !setupInteractive(c) {
			return c.emit(output.Envelope{Status: "planned", Output: plan + manual, Next: []string{
				setupApplyCommand(o) + "   # apply this plan (nothing was written)",
			}})
		}
		fmt.Fprintln(c.Stdout, plan+manual)
		if !setupConfirm(c, fmt.Sprintf("Apply these %d changes? [Y/n] ", pending)) {
			return c.emit(output.Envelope{Status: "cancelled", Output: "nothing was written"})
		}
		plan = "" // already shown
	}

	var results []string
	failed := 0
	for _, s := range steps {
		if !s.pending() {
			continue
		}
		msg, err := s.apply()
		line := fmt.Sprintf("%-12s %-5s ", s.agent, s.kind)
		if err != nil {
			failed++
			results = append(results, line+"FAILED: "+err.Error())
			continue
		}
		results = append(results, line+msg)
	}
	out := strings.TrimRight(plan+"\nresult:\n  "+strings.Join(results, "\n  ")+"\n"+manual, "\n")
	out = strings.TrimLeft(out, "\n")
	if failed > 0 {
		e := output.Envelope{
			Status: "error", Output: out,
			Error: &output.ErrInfo{Code: output.CodeSetup,
				Message: fmt.Sprintf("%d of %d setup steps failed", failed, pending),
				Hint:    "fix the cause shown and rerun pairmux setup; completed steps are not repeated"},
		}
		e.Next = []string{e.Error.Hint}
		output.Emit(c.Stdout, c.JSON, e)
		return 1
	}
	status := "applied"
	if manual != "" {
		status = "partial"
	}
	return c.emit(output.Envelope{Status: status, Output: out, Next: setupTryNext(steps)})
}

// setupApplyCommand rebuilds the invocation with --yes for the next hint.
func setupApplyCommand(o setupOptions) string {
	cmd := "pairmux setup --yes"
	if len(o.agents) > 0 {
		cmd += " --agent " + strings.Join(o.agents, ",")
	}
	if o.mcp {
		cmd += " --mcp"
	}
	if o.noSkill {
		cmd += " --no-skill"
	}
	return cmd
}

// setupTryNext is the "try this" hint after a successful apply.
func setupTryNext(steps []setupStep) []string {
	seen := map[string]bool{}
	var agents []string
	for _, s := range steps {
		if s.pending() && !seen[s.agent] {
			seen[s.agent] = true
			agents = append(agents, s.agent)
		}
	}
	verb := "it loads"
	if len(agents) > 1 {
		verb = "they load"
	}
	return []string{
		"restart " + strings.Join(agents, ", ") + " so " + verb + " pairmux",
		`then ask it: "Use pairmux to open a Python REPL, compute 2**100 in it, and leave it open for me"`,
		"pairmux ls   # watch the terminal it opened, or attach and take over",
	}
}

// --- planning ---

// planSetup decides every step without writing anything.
func planSetup(o setupOptions) ([]setupStep, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", fmt.Errorf("resolve home dir: %w", err)
	}
	files, err := skillFiles()
	if err != nil {
		return nil, "", err
	}

	agents := o.agents
	explicit := len(agents) > 0
	notDetected := 0
	if !explicit {
		for _, t := range skillTargets {
			if setupAgentPresent(t, home) {
				agents = append(agents, t.name)
			} else {
				notDetected++
			}
		}
	}

	var header []string
	header = append(header, fmt.Sprintf("pairmux setup (user-global; skill bundle from pairmux %s)", version.Version))
	mcpCmd, mcpNote := "", ""
	if o.mcp {
		mcpCmd, mcpNote = resolveMCPCommand()
		if mcpCmd != "" {
			header = append(header, "MCP server command: "+mcpCmd+" "+strings.Join(mcpServeArgs, " ")+
				" (can be registered for claude-code, codex, cursor and opencode)")
		}
		if mcpNote != "" {
			header = append(header, mcpNote)
		}
	} else if !o.noSkill {
		header = append(header, "MCP: not registered (the skill drives pairmux through the agent's shell; add --mcp to also register the MCP server)")
	}
	if len(agents) == 0 {
		header = append(header, "no supported coding agent detected in "+home+"; name one with --agent (see pairmux setup --help)")
	} else if notDetected > 0 {
		header = append(header, fmt.Sprintf("%d other supported agents not detected (add one with --agent NAME)", notDetected))
	}

	var steps []setupStep
	skillDirs := map[string]string{}
	skillPlan := map[string]setupStep{}
	seen := map[string]bool{}
	for _, name := range agents {
		if seen[name] {
			continue
		}
		seen[name] = true
		if !o.noSkill {
			var st setupStep
			if name == "cursor" {
				st = planCursorSkill(files, skillDirs, skillPlan)
			} else {
				st = planSkill(name, files, skillDirs)
			}
			skillPlan[name] = st
			steps = append(steps, st)
		}
		if o.mcp {
			if t, ok := mcpTargetFor(name); ok {
				steps = append(steps, planMCP(t, home, mcpCmd))
			} else if explicit {
				steps = append(steps, setupStep{agent: name, kind: "mcp", action: "n/a",
					note: "pairmux does not register MCP for this agent; add {\"command\": \"pairmux\", \"args\": [\"mcp\", \"serve\"]} in its MCP settings"})
			}
		}
	}
	return steps, strings.Join(header, "\n"), nil
}

// setupAgentPresent is the detection `skill install -t all` uses, except for
// project-relative targets (Cursor), whose user-level presence is ~/.cursor.
func setupAgentPresent(t skillTarget, home string) bool {
	if t.projectRelative {
		if mt, ok := mcpTargetFor(t.name); ok && mt.detect != "" {
			return isDir(filepath.Join(home, filepath.FromSlash(mt.detect)))
		}
		return false
	}
	dir, _, err := skillTargetDir(t.name)
	if err != nil {
		return false
	}
	present, _ := skillTargetPresent(t.name, dir)
	return present
}

// planSkill plans the skill install for one agent, reusing the skill install
// registry and bundle writer.
func planSkill(agent string, files []skillFile, done map[string]string) setupStep {
	s := setupStep{agent: agent, kind: "skill"}
	dir, projRel, err := skillTargetDir(agent)
	if err != nil {
		s.action, s.note = "error", err.Error()
		return s
	}
	if projRel {
		s.action = "skip"
		s.note = "this agent's skill directory is per project; run `pairmux skill install -t " + agent + "` inside a project"
		return s
	}
	return planSkillDir(agent, dir, files, done)
}

// planCursorSkill is setup's user-level Cursor skill. Cursor documents
// user-level skills in ~/.cursor/skills and also loads ~/.claude/skills, so a
// pairmux skill there (installed or found current by this run) already covers
// Cursor, and a second copy would show up twice. Otherwise the skill goes to
// the registry's userSkillsDir. ~/.agents/skills is deliberately not relied
// on. `skill install -t cursor` stays project-relative.
func planCursorSkill(files []skillFile, done map[string]string, planned map[string]setupStep) setupStep {
	s := setupStep{agent: "cursor", kind: "skill"}
	t, _ := lookupSkillTarget("cursor")
	home, err := os.UserHomeDir()
	if err != nil {
		s.action, s.note = "error", err.Error()
		return s
	}
	own := filepath.Join(home, filepath.FromSlash(t.userSkillsDir), "pairmux")
	claudeDir, _, err := skillTargetDir("claude-code")
	covered := false
	if err == nil {
		if st, ok := planned["claude-code"]; ok && (st.action == "install" || st.action == "update" || st.action == "ok") {
			covered = true
		} else if skillBundleStale(claudeDir, files) == 0 {
			covered = true
		}
	}
	if covered {
		s.action, s.target = "covered", claudeDir
		s.note = "Cursor also reads ~/.claude/skills; no second copy"
		if isDir(own) {
			s.note += "; " + tildePath(own) + " also exists and may show the skill twice — remove it"
		}
		return s
	}
	return planSkillDir("cursor", own, files, done)
}

// planSkillDir plans installing the bundle into dir.
func planSkillDir(agent, dir string, files []skillFile, done map[string]string) setupStep {
	s := setupStep{agent: agent, kind: "skill"}
	s.target = dir
	clean := filepath.Clean(dir)
	if prev, dup := done[clean]; dup {
		s.action, s.note = "shared", "same directory as "+prev
		return s
	}
	done[clean] = agent
	stale := skillBundleStale(dir, files)
	switch {
	case stale == 0:
		s.action = "ok"
		s.note = "up to date"
		return s
	case stale == len(files):
		s.action = "install"
	default:
		s.action = "update"
		s.note = fmt.Sprintf("%d of %d files differ", stale, len(files))
	}
	s.apply = func() (string, error) {
		if err := installSkillBundle(dir, files); err != nil {
			return "", err
		}
		return fmt.Sprintf("installed %s (%d files)", tildePath(dir), len(files)), nil
	}
	return s
}

// mcpTarget describes how pairmux registers its MCP server with one agent.
type mcpTarget struct {
	agent string
	// detect is a directory under $HOME proving the agent is installed when
	// the skill registry cannot (project-relative skill targets).
	detect string
	plan   func(t mcpTarget, home, cmd string) setupStep
}

var mcpTargets = []mcpTarget{
	{agent: "claude-code", plan: planClaudeMCP},
	{agent: "codex", plan: planCodexMCP},
	{agent: "cursor", detect: ".cursor", plan: planCursorMCP},
	{agent: "opencode", plan: planOpenCodeMCP},
}

func mcpTargetFor(agent string) (mcpTarget, bool) {
	for _, t := range mcpTargets {
		if t.agent == agent {
			return t, true
		}
	}
	return mcpTarget{}, false
}

func planMCP(t mcpTarget, home, cmd string) setupStep {
	if cmd == "" {
		return setupStep{agent: t.agent, kind: "mcp", action: "skip",
			note: "no persistent pairmux executable to point the agent at (see above)"}
	}
	return t.plan(t, home, cmd)
}

// presenceStep turns a non-absent presence into its plan line.
func presenceStep(agent, path string, p mcpPresence, detail, snippet, staleFix string) (setupStep, bool) {
	s := setupStep{agent: agent, kind: "mcp", target: path}
	switch p {
	case mcpPresent:
		s.action, s.note = "ok", "already registered: "+detail
	case mcpStale:
		s.action = "stale"
		s.note = "registered, but its command no longer exists (" + detail + "); left unchanged — see manual steps"
		s.manual = staleFix
	case mcpDiffers:
		s.action = "left"
		s.note = "an entry named " + mcpServerName + " runs something else (" + detail + "); left unchanged"
	case mcpUnreadable:
		s.action, s.note = "manual", "cannot read the file ("+detail+"); nothing written"
		s.manual = snippet
	default:
		return s, false
	}
	return s, true
}

func cliStep(agent, path, bin string, args []string) setupStep {
	shown := filepath.Base(bin) + " " + shellLine(args)
	return setupStep{agent: agent, kind: "mcp", action: "run", target: shown, note: "writes " + tildePath(path),
		apply: func() (string, error) {
			if err := runAgentCLI(bin, args); err != nil {
				return "", err
			}
			return "registered: " + shown, nil
		}}
}

func manualStep(agent, path, why, snippet string) setupStep {
	return setupStep{agent: agent, kind: "mcp", action: "manual", target: path, note: why, manual: snippet}
}

func claudeConfigPath(home string) string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, ".claude.json")
	}
	return filepath.Join(home, ".claude.json")
}

func planClaudeMCP(t mcpTarget, home, cmd string) setupStep {
	path := claudeConfigPath(home)
	args := append([]string{"mcp", "add", "--scope", "user", mcpServerName, "--", cmd}, mcpServeArgs...)
	snippet := "run:  claude " + shellLine(args) + "\nor add to \"mcpServers\" in " + path + ":\n" +
		jsonEntrySnippet(struct {
			Type    string   `json:"type"`
			Command string   `json:"command"`
			Args    []string `json:"args"`
		}{"stdio", cmd, mcpServeArgs})
	p, detail := jsonServerPresence(path, [][]string{{"mcpServers"}}, commandArgsEntry)
	staleFix := "run:  claude mcp remove --scope user " + mcpServerName + "\nthen: claude " + shellLine(args)
	if s, done := presenceStep(t.agent, path, p, detail, snippet, staleFix); done {
		return s
	}
	bin, err := setupLookPath("claude")
	if err != nil {
		// ~/.claude.json is large, holds session state and is rewritten by
		// every running Claude Code: never hand-edited.
		return manualStep(t.agent, path, "the claude CLI is not on PATH, and setup does not hand-edit "+filepath.Base(path), snippet)
	}
	return cliStep(t.agent, path, bin, args)
}

func codexConfigPath(home string) string {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return filepath.Join(d, "config.toml")
	}
	return filepath.Join(home, ".codex", "config.toml")
}

func planCodexMCP(t mcpTarget, home, cmd string) setupStep {
	path := codexConfigPath(home)
	table := codexTOMLTable(cmd)
	args := append([]string{"mcp", "add", mcpServerName, "--"}, append([]string{cmd}, mcpServeArgs...)...)
	snippet := "append to " + path + ":\n" + indentBlock(table)
	p, detail := tomlServerPresence(path)
	staleFix := "run:  codex mcp remove " + mcpServerName + "\nthen: codex " + shellLine(args) +
		"\nor set command in [mcp_servers." + mcpServerName + "] of " + path + " to " + tomlQuote(cmd)
	if s, done := presenceStep(t.agent, path, p, detail, snippet, staleFix); done {
		return s
	}
	if bin, err := setupLookPath("codex"); err == nil {
		return cliStep(t.agent, path, bin, args)
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return manualStep(t.agent, path, err.Error(), snippet)
	}
	if _, err := appendTOMLTable(data, table); err != nil {
		return manualStep(t.agent, path, err.Error(), snippet)
	}
	action := "append"
	if data == nil {
		action = "create"
	}
	return setupStep{agent: t.agent, kind: "mcp", action: action, target: path,
		note: "adds [mcp_servers." + mcpServerName + "]",
		apply: func() (string, error) {
			// Re-read: the file may have changed since planning.
			cur, err := os.ReadFile(path)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			out, err := appendTOMLTable(cur, table)
			if err != nil {
				return "", err
			}
			return writtenMsg(path)(writeConfigFile(path, out))
		}}
}

func cursorConfigPath(home string) string { return filepath.Join(home, ".cursor", "mcp.json") }

// mcpJSONEntry keeps "command" before "args" in what setup writes.
type mcpJSONEntry struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

func planCursorMCP(t mcpTarget, home, cmd string) setupStep {
	path := cursorConfigPath(home)
	entry := mcpJSONEntry{Command: cmd, Args: mcpServeArgs}
	snippet := "add to \"mcpServers\" in " + path + ":\n" + jsonEntrySnippet(entry)
	p, detail := jsonServerPresence(path, [][]string{{"mcpServers"}}, commandArgsEntry)
	staleFix := "replace mcpServers." + mcpServerName + " in " + path + " with:\n" + jsonEntrySnippet(entry)
	if s, done := presenceStep(t.agent, path, p, detail, snippet, staleFix); done {
		return s
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return manualStep(t.agent, path, err.Error(), snippet)
	}
	if _, err := insertJSONMember(data, "mcpServers", mcpServerName, entry); err != nil {
		return manualStep(t.agent, path, err.Error(), snippet)
	}
	action := "merge"
	if data == nil {
		action = "create"
	}
	return setupStep{agent: t.agent, kind: "mcp", action: action, target: path,
		note: "adds mcpServers." + mcpServerName,
		apply: func() (string, error) {
			cur, err := os.ReadFile(path)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			out, err := insertJSONMember(cur, "mcpServers", mcpServerName, entry)
			if err != nil {
				return "", err
			}
			return writtenMsg(path)(writeConfigFile(path, out))
		}}
}

func openCodeConfigDir(home string) string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "opencode")
	}
	return filepath.Join(home, ".config", "opencode")
}

func planOpenCodeMCP(t mcpTarget, home, cmd string) setupStep {
	dir := openCodeConfigDir(home)
	path := filepath.Join(dir, "opencode.json")
	args := append([]string{"mcp", "add", "--global", mcpServerName, "--", cmd}, mcpServeArgs...)
	snippet := "run:  opencode " + shellLine(args) + "\nor add under \"mcp\" in " + path + " (format of your OpenCode version):\n" +
		jsonEntrySnippet(struct {
			Type    string   `json:"type"`
			Command []string `json:"command"`
		}{"local", append([]string{cmd}, mcpServeArgs...)})
	// OpenCode reads opencode.json, opencode.jsonc and the older config.json;
	// recent versions nest servers under mcp.servers, older ones under mcp.
	for _, name := range []string{"opencode.json", "opencode.jsonc", "config.json"} {
		f := filepath.Join(dir, name)
		p, detail := jsonServerPresence(f, [][]string{{"mcp", "servers"}, {"mcp"}}, commandListEntry)
		// opencode mcp add replaces an entry of the same name.
		staleFix := "run:  opencode " + shellLine(args) + "   (replaces the entry)\nor fix the command in " + f
		if s, done := presenceStep(t.agent, f, p, detail, snippet, staleFix); done {
			return s
		}
	}
	bin, err := setupLookPath("opencode")
	if err != nil {
		// The config shape differs between OpenCode versions; only its own CLI
		// knows which one it reads.
		return manualStep(t.agent, path, "the opencode CLI is not on PATH, and its config format depends on the OpenCode version", snippet)
	}
	return cliStep(t.agent, path, bin, args)
}

// writtenMsg formats the result of writeConfigFile.
func writtenMsg(path string) func(string, error) (string, error) {
	return func(backup string, err error) (string, error) {
		if err != nil {
			return "", err
		}
		if backup == "" {
			return "registered: created " + tildePath(path), nil
		}
		return "registered: " + tildePath(path) + " (backup: " + tildePath(backup) + ")", nil
	}
}

// runAgentCLI runs an agent's own `mcp add` with no stdin and a deadline, so
// a CLI that unexpectedly prompts cannot hang setup.
var runAgentCLI = func(bin string, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(out.String())
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		return fmt.Errorf("%s %s: %v: %s", filepath.Base(bin), shellLine(args), err, msg)
	}
	return nil
}

// resolveMCPCommand picks the executable an MCP client should launch later:
// an absolute path, because GUI clients do not inherit the shell's PATH. The
// pairmux on PATH comes first (it is what the user installed), then this
// executable; either is skipped when it lives somewhere temporary (a uvx run,
// go run), and with neither, MCP registration is skipped with a note.
func resolveMCPCommand() (cmd, note string) {
	self, selfErr := setupExecutable()
	if p, err := setupLookPath("pairmux"); err == nil {
		if abs, err := filepath.Abs(p); err == nil && !setupTemporaryPath(abs) {
			if selfErr == nil && !sameFile(abs, self) {
				note = "note: MCP will run the pairmux on PATH (" + abs + "), not this executable (" + self + ")"
			}
			return abs, note
		}
	}
	if selfErr == nil && !setupTemporaryPath(self) {
		if why := unstableExecutable(self); why != "" {
			return self, "warning: pairmux is not on PATH, so MCP entries will point at " + self + ", which " + why +
				"; they will break when pairmux is upgraded or moved — put pairmux on PATH and rerun pairmux setup --mcp"
		}
		return self, ""
	}
	return "", "MCP: skipped — this pairmux is a temporary run (" + self + ") and none is on PATH; " +
		"install it persistently (uv tool install pairmux) and rerun pairmux setup --mcp"
}

// versionSegmentRe matches a path segment that is a version number (1.7.0,
// v1.7.0, 1.7.0_1), as package managers use for per-version directories.
var versionSegmentRe = regexp.MustCompile(`^v?[0-9]+\.[0-9]+(\.[0-9]+)?([._+-][0-9A-Za-z.]+)?$`)

// unstableExecutable explains why a path will likely change on upgrade: a
// package manager's versioned or internal directory (Homebrew Cellar or
// Caskroom, uv's or pipx's tool environments, a Python site-packages) or any
// version-number path segment. "" means it looks stable. Used only for the
// running executable; the PATH entry (a shim or link) is stable by design.
func unstableExecutable(p string) string {
	s := filepath.ToSlash(p)
	for _, marker := range []string{"/Cellar/", "/Caskroom/", "/uv/tools/", "/pipx/venvs/", "/site-packages/"} {
		if strings.Contains(s, marker) {
			return "is inside a package manager's directory (" + strings.Trim(marker, "/") + ")"
		}
	}
	for _, seg := range strings.Split(s, "/") {
		if versionSegmentRe.MatchString(seg) {
			return "has a version-specific directory (" + seg + ")"
		}
	}
	return ""
}

func sameFile(a, b string) bool {
	ia, err1 := os.Stat(a)
	ib, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ia, ib)
}

// isTemporaryExecutable recognises executables that will not exist later: a
// uvx run (uv's archive cache), a `go run` build, or anything in the temp dir.
func isTemporaryExecutable(p string) bool {
	s := filepath.ToSlash(p)
	if strings.Contains(s, "/archive-v0/") || strings.Contains(s, "/go-build") {
		return true
	}
	for _, tmp := range []string{os.TempDir(), evalOrSelf(os.TempDir())} {
		tmp = filepath.ToSlash(filepath.Clean(tmp))
		if tmp != "" && tmp != "/" && (strings.HasPrefix(s, tmp+"/") || strings.HasPrefix(filepath.ToSlash(evalOrSelf(p)), tmp+"/")) {
			return true
		}
	}
	return false
}

func evalOrSelf(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// --- rendering ---

func renderSetupPlan(header string, steps []setupStep) string {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("\n")
	if len(steps) > 0 {
		b.WriteString("\nplan:\n")
	}
	for _, s := range steps {
		line := fmt.Sprintf("  %-12s %-5s %-7s %s", s.agent, s.kind, s.action, tildePath(s.target))
		if s.note != "" {
			if s.target != "" {
				line += "  "
			}
			line += "(" + s.note + ")"
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	return b.String()
}

// manualSteps renders the snippets for the steps a human must do.
func manualSteps(steps []setupStep) string {
	var b strings.Builder
	for _, s := range steps {
		if s.manual == "" {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("\nmanual steps (setup did not write these):\n")
		}
		fmt.Fprintf(&b, "%s:\n%s\n", s.agent, indentBlock(s.manual))
	}
	return b.String()
}

// tildePath shortens a path under the home directory for display.
func tildePath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || p == "" {
		return p
	}
	if rel, err := filepath.Rel(home, p); err == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
		return filepath.Join("~", rel)
	}
	return p
}

func indentBlock(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = "    " + l
	}
	return strings.Join(lines, "\n")
}

func jsonEntrySnippet(v any) string {
	m, err := jsonMember(mcpServerName, v, "  ", 0)
	if err != nil {
		return ""
	}
	return m
}

// shellLine renders argv for display, quoting what a shell would split.
func shellLine(args []string) string { return strings.Join(quoteArgs(args), " ") }
