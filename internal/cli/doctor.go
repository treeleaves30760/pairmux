package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/treeleaves30760/pairmux/internal/agents"
	"github.com/treeleaves30760/pairmux/internal/backend"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/detect"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/muxd"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/policy"
	"github.com/treeleaves30760/pairmux/internal/push"
	"github.com/treeleaves30760/pairmux/internal/rundir"
	"github.com/treeleaves30760/pairmux/internal/shellhooks"
	"github.com/treeleaves30760/pairmux/internal/version"
)

// doctorCheck is one environment probe result. fix carries an actionable hint;
// for a failed check (ok==false) it also feeds the envelope's top-level next.
type doctorCheck struct {
	name   string
	ok     bool
	detail string
	fix    string
}

// cmdDoctor probes the environment and prints an actionable report. It works on
// a fresh machine (missing tmux/state dir are reported, not fatal) and never
// disturbs real terminals: the live tier probe runs on an isolated throwaway
// endpoint of the selected backend and a temp state dir. The command always completes with ok=true;
// individual check failures surface as "issues" in the report.
func (c *Ctx) cmdDoctor(args []string) int {
	if _, err := parseFlags(args, flagSpec{}); err != nil {
		return c.usage(doctorUsage, err.Error())
	}
	if rc, rejected := c.rejectInvalidSocket(); rejected {
		return rc
	}

	backendCheck, backendOK := c.checkBackend()
	checks := []doctorCheck{
		backendCheck,
		c.checkStateDir(),
		c.checkLiveProbe(backendOK),
	}
	checks = append(checks, checkAgents()...)
	checks = append(checks,
		checkPolicy(),
		checkNotifier(),
		checkPush(loadPush()),
	)
	if ck, present := checkSecretPromptEnv(); present {
		checks = append(checks, ck)
	}

	logs := serverLogs(c.Mux.SocketName())
	if logs != nil {
		if logs.Current != "" {
			checks = append(checks, doctorCheck{name: "built-in server log", ok: true, detail: logs.Current})
		}
		if logs.Previous != "" {
			checks = append(checks, doctorCheck{name: "previous server log", ok: true, detail: logs.Previous})
		}
	}
	body, issues, topFix := renderDoctor(checks)
	status := "ok"
	var next []string
	if issues {
		status = "issues"
		if topFix != "" {
			next = []string{topFix}
		}
	}
	outChecks := make([]output.Check, len(checks))
	for i, ck := range checks {
		outChecks[i] = output.Check{
			Name:   ck.name,
			OK:     ck.ok,
			Detail: ck.detail,
			Fix:    ck.fix,
		}
	}
	return c.emit(output.Envelope{Status: status, Output: body, Next: next, ServerLogs: logs, Checks: outChecks})
}

// serverLogs also checks when auto-selection switched to tmux after a
// built-in server crashed. Use the same short name as the spawner.
func serverLogs(socket string) *output.ServerLogs {
	dir, err := rundir.Verify()
	if err != nil {
		return nil
	}
	base, err := rundir.FileBase(socket)
	if err != nil {
		return nil
	}
	existing := func(suffix string) string {
		path := filepath.Join(dir, base+suffix)
		if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() {
			return path
		}
		return ""
	}
	logs := &output.ServerLogs{Current: existing(".log"), Previous: existing(".log.1")}
	if logs.Current == "" && logs.Previous == "" {
		return nil
	}
	return logs
}

// checkBackend reports which multiplexer this invocation uses and why, and
// whether it can work. The bool result gates the live probe.
func (c *Ctx) checkBackend() (doctorCheck, bool) {
	if c.Choice.Kind == "invalid" {
		return doctorCheck{name: "backend", detail: c.Choice.Reason,
			fix: "unset " + backend.Env + " or set it to tmux or builtin"}, false
	}
	if c.Mux.Backend() == mux.BackendTmux {
		ck, ok := c.checkTmux()
		ck.name = "backend"
		ck.detail = "tmux (" + c.Choice.Reason + "): " + ck.detail
		if !ok {
			ck.fix += "; or run without tmux: " + backend.Env + "=builtin"
		}
		return ck, ok
	}
	ck := doctorCheck{name: "backend"}
	if _, err := rundir.Ensure(); err != nil {
		ck.detail = "built-in multiplexer (" + c.Choice.Reason + "): " + err.Error()
		ck.fix = "set PAIRMUX_TMPDIR to a short writable directory"
		return ck, false
	}
	sock, err := rundir.SocketPath(c.Mux.SocketName())
	if err != nil {
		ck.detail = "built-in multiplexer (" + c.Choice.Reason + "): " + err.Error()
		ck.fix = "set PAIRMUX_TMPDIR to a short writable directory"
		return ck, false
	}
	ck.ok = true
	ck.detail = fmt.Sprintf("built-in multiplexer (%s); socket %s", c.Choice.Reason, sock)
	if c.Mux.HasSession() {
		if v, err := c.Mux.Version(); err == nil {
			ck.detail += serverRunning(v)
		}
	}
	if runtime.GOOS != "windows" {
		if _, err := exec.LookPath("tmux"); err != nil {
			ck.detail += "; tmux not installed (not required)"
		}
	}
	return ck, true
}

// serverRunning describes a built-in server that runs version v. One started
// before an update goes on without the update's fixes, which nothing else says.
func serverRunning(v string) string {
	s := "; server running (pairmux " + v + ")"
	if v != version.Version {
		s += ", not this " + version.Version + ": it is replaced about 30 seconds after its last terminal is closed"
	}
	return s
}

// checkTmux verifies tmux is on PATH and at least version 3.2.
func (c *Ctx) checkTmux() (doctorCheck, bool) {
	path, err := exec.LookPath("tmux")
	if err != nil {
		return doctorCheck{name: "tmux", detail: "not found on PATH", fix: "install tmux >= 3.2"}, false
	}
	ver, err := c.Mux.Version()
	if err != nil {
		return doctorCheck{name: "tmux", detail: "found at " + path + " but version probe failed: " + err.Error(),
			fix: "verify your tmux install"}, false
	}
	if !versionAtLeast(ver, 3, 2) {
		return doctorCheck{name: "tmux", detail: fmt.Sprintf("%s at %s (need >= 3.2)", ver, path),
			fix: "upgrade tmux to >= 3.2"}, false
	}
	return doctorCheck{name: "tmux", ok: true, detail: fmt.Sprintf("%s at %s (>= 3.2)", ver, path)}, true
}

// checkStateDir confirms the state root can be created and written. c.StateDir
// is state.BaseDir() for a normal invocation.
func (c *Ctx) checkStateDir() doctorCheck {
	dir := c.namespaceDir()
	ck := doctorCheck{name: "state dir"}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		ck.detail = "cannot create " + dir + ": " + err.Error()
		ck.fix = "set PAIRMUX_STATE_DIR to a writable path"
		return ck
	}
	probe := filepath.Join(dir, ".doctor-probe")
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		ck.detail = dir + " not writable: " + err.Error()
		ck.fix = "set PAIRMUX_STATE_DIR to a writable path"
		return ck
	}
	_ = os.Remove(probe)
	ck.ok = true
	ck.detail = "writable: " + dir
	if usage, total := stateUsage(dir); usage != "" {
		ck.detail += "; " + usage
		if total > journalSizeGuard {
			ck.fix = "reclaim dead-terminal disk with pairmux prune"
		}
	}
	return ck
}

// stateUsage summarizes the bytes retained under the namespace dir — total
// plus the largest few terminal directories — so a growing state root is
// observable before the filesystem notices. Empty when nothing is stored.
func stateUsage(dir string) (summary string, total int64) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return "", 0
	}
	type dirUse struct {
		name string
		size int64
	}
	var uses []dirUse
	for _, ent := range ents {
		if !ent.IsDir() {
			continue
		}
		size := dirSize(filepath.Join(dir, ent.Name()))
		uses = append(uses, dirUse{ent.Name(), size})
		total += size
	}
	if len(uses) == 0 {
		return "", 0
	}
	sort.Slice(uses, func(i, k int) bool { return uses[i].size > uses[k].size })
	top := uses
	if len(top) > 3 {
		top = top[:3]
	}
	parts := make([]string, 0, len(top))
	for _, u := range top {
		parts = append(parts, u.name+" "+humanBytes(u.size))
	}
	return fmt.Sprintf("journals %s across %d dirs (largest: %s)",
		humanBytes(total), len(uses), strings.Join(parts, ", ")), total
}

// checkLiveProbe runs the isolated per-shell tier probe and summarizes the tiers
// achieved. It is ok as long as at least one shell probe ran; degraded hooks are
// reported (with a fix hint) but do not fail the check, since sentinel mode is a
// working fallback.
func (c *Ctx) checkLiveProbe(backendOK bool) doctorCheck {
	ck := doctorCheck{name: "live probe"}
	if !backendOK {
		ck.detail = "skipped (the backend check failed)"
		return ck
	}

	results := liveProbe(c.Mux.Backend())
	var parts, degraded []string
	anyOK := false
	for _, r := range results {
		label := filepath.Base(r.shell)
		if r.err != "" {
			parts = append(parts, label+": error ("+r.err+")")
			continue
		}
		anyOK = true
		parts = append(parts, label+": "+r.tier)
		if strings.HasPrefix(r.tier, "hooks-degraded") {
			degraded = append(degraded, label)
		}
	}
	ck.detail = strings.Join(parts, ";  ")
	ck.ok = anyOK
	switch {
	case !anyOK:
		if c.Mux.Backend() == mux.BackendTmux {
			ck.fix = "tmux could not run a probe terminal — check tmux health and that $TMUX is not nested"
		} else {
			ck.fix = "the built-in multiplexer could not run a probe terminal — see the server log in its runtime dir"
		}
	case len(degraded) > 0:
		ck.fix = "hooks degraded for " + strings.Join(degraded, ", ") +
			"; check your shell rc (oh-my-zsh / powerlevel10k / starship) is not clobbering the prompt hooks"
	}
	return ck
}

// Package-level seams for checkAgents so unit tests can fake PATH, --version
// output and GOOS without running external binaries.
var (
	doctorLookPath     = exec.LookPath
	doctorProbeVersion = func(program string) string { return agents.ProbeVersion(program, "", nil) }
	doctorGOOS         = runtime.GOOS
)

// checkAgents says, for each agent CLI on PATH, what pairmux will hear from it.
// It asks agents.Install, the code `new` uses, so the answer is the one a real
// start would get on this machine with this version. Install only plans: it
// reads what `new` reads (Codex's config.toml, agy's settings.json) and writes
// nothing. The version is probed once here, for the three CLIs at the same
// time, and handed to Install so no program runs twice.
//
// A row is never a failed check. An agent pairmux cannot listen to is a
// missing feature, and doctor's status is about a broken environment.
func checkAgents() []doctorCheck {
	tools := []string{agents.Claude, agents.Codex, agents.Agy}
	type foundAgent struct {
		tool string
		path string
		ver  string
	}
	var found []foundAgent
	for _, tool := range tools {
		if path, err := doctorLookPath(tool); err == nil {
			found = append(found, foundAgent{tool: tool, path: path})
		}
	}
	if len(found) == 0 {
		return []doctorCheck{{
			name:   "agents",
			ok:     true,
			detail: "none of claude, codex, agy on PATH; pairmux drives any terminal program, and reports turns for these three",
		}}
	}

	var wg sync.WaitGroup
	for i := range found {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			found[i].ver = doctorProbeVersion(found[i].path)
		}(i)
	}
	wg.Wait()

	throwawayDir := filepath.Join(os.TempDir(), "pairmux-doctor")
	checks := make([]doctorCheck, 0, len(found))
	for _, fa := range found {
		argv := []string{fa.path}
		launch, _ := agents.Detect(argv)
		rawVer := fa.ver
		plan := agents.Install(argv, launch, agents.Options{
			Exe:     "pairmux",
			Dir:     throwawayDir,
			GOOS:    doctorGOOS,
			Version: func(string) string { return rawVer },
		})
		ver := cleanVersion(rawVer)
		ck := doctorCheck{name: "agent " + fa.tool, ok: true}
		if plan.Hooks {
			if plan.Starts {
				ck.detail = fmt.Sprintf("%s (%s): reports its turns to pairmux", fa.path, ver)
			} else {
				ck.detail = fmt.Sprintf("%s (%s): reports completed turns only", fa.path, ver)
				if fa.tool == agents.Codex && doctorGOOS != "windows" && os.Getenv("PAIRMUX_CODEX_HOOKS") != "notify" {
					ck.fix = fmt.Sprintf("Codex %s or later also reports permission prompts and interrupted turns", agents.CodexHooksMinVersion)
				}
			}
		} else {
			ck.detail = fmt.Sprintf("%s (%s): does not report turns: %s", fa.path, ver, plan.Why)
			ck.fix = "ask and wait --turn fall back to the screen holding still for this agent"
		}
		checks = append(checks, ck)
	}
	return checks
}

// cleanVersion returns the first non-empty line of a --version probe, trimmed,
// or "unknown version" when the probe returned nothing.
func cleanVersion(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			return s
		}
	}
	return "unknown version"
}

// checkPolicy reports whether the approval policy loads. It never prints rule
// text because doctor may be run by an agent.
func checkPolicy() doctorCheck {
	path, explicit, _ := policy.Path()
	pol, err := policy.Load()
	if err != nil {
		target := path
		if target == "" {
			target = "the policy file"
		}
		return doctorCheck{
			name:   "approval policy",
			ok:     false,
			detail: err.Error(),
			fix:    fmt.Sprintf("every gated command is refused with E_POLICY until a human fixes or removes %s", target),
		}
	}
	if pol == nil {
		return doctorCheck{
			name:   "approval policy",
			ok:     true,
			detail: "none: no command is held for approval",
			fix:    "pairmux policy init writes a starter (a human runs it)",
		}
	}
	detail := fmt.Sprintf("%d rule(s) from %s", len(pol.Rules), pol.Path)
	if explicit {
		detail += " (" + policy.Env + ")"
	}
	return doctorCheck{
		name:   "approval policy",
		ok:     true,
		detail: detail,
	}
}

// checkSecretPromptEnv validates the optional PAIRMUX_SECRET_PROMPT_RE
// extension; present is false when the variable is unset. Detection ignores an
// invalid pattern silently (the builtin heuristics stay active as the safety
// floor), so doctor is where a typo becomes visible.
func checkSecretPromptEnv() (ck doctorCheck, present bool) {
	src := os.Getenv(detect.SecretPromptEnv)
	if src == "" {
		return doctorCheck{}, false
	}
	ck = doctorCheck{name: "secret prompts"}
	if _, err := regexp.Compile(src); err != nil {
		ck.detail = detect.SecretPromptEnv + " does not compile: " + err.Error()
		ck.fix = "fix the RE2 pattern; until then only the builtin secret-prompt patterns apply"
		return ck, true
	}
	ck.ok = true
	ck.detail = detect.SecretPromptEnv + " extends builtin secret-prompt recognition"
	return ck, true
}

// checkPush reports where wait --notify reaches a human away from the desk,
// credentials redacted. Nothing configured is not an issue; a skipped entry or
// a config file others can read is.
func checkPush(cfg push.Config) doctorCheck {
	ck := doctorCheck{name: "off-desk notify", ok: true}
	var kinds []string
	for _, t := range cfg.Targets {
		kinds = append(kinds, t.Redacted())
	}
	switch cfg.Source {
	case push.SourceOff:
		ck.detail = push.EnvTargets + "=off (disabled)"
	case push.SourceNone:
		ck.detail = "none configured; wait --notify reaches the desktop only"
		ck.fix = "optional: pairmux notify add, then pairmux notify test"
	default:
		ck.detail = fmt.Sprintf("%d target(s) from %s: %s", len(cfg.Targets), cfg.Source, strings.Join(kinds, ", "))
	}
	if len(cfg.Problems) > 0 {
		ck.ok = false
		ck.detail += "; skipped " + strings.Join(cfg.Problems, "; ")
		ck.fix = "pairmux notify --help"
	}
	if cfg.Source == push.SourceFile && push.LoosePermissions(cfg.Path) {
		ck.ok = false
		ck.fix = "chmod 600 " + cfg.Path
	}
	return ck
}

// checkNotifier reports which desktop-notification backend is available. It is
// informational only and never fails.
func checkNotifier() doctorCheck {
	ck := doctorCheck{name: "notifier", ok: true}
	switch runtime.GOOS {
	case "darwin":
		if p, err := exec.LookPath("osascript"); err == nil {
			ck.detail = "osascript at " + p + " (macOS notifications available)"
		} else {
			ck.detail = "osascript not found; --notify will be a no-op"
		}
	case "linux":
		if p, err := exec.LookPath("notify-send"); err == nil {
			ck.detail = "notify-send at " + p + " (desktop notifications available)"
		} else {
			ck.detail = "notify-send not found; install libnotify for --notify (best-effort)"
		}
	case "windows":
		if p, err := exec.LookPath("powershell.exe"); err == nil {
			ck.detail = "powershell.exe at " + p + " (Windows notifications available, best-effort)"
		} else {
			ck.detail = "powershell.exe not found; --notify will be a no-op"
		}
	default:
		ck.detail = "no notifier backend for GOOS=" + runtime.GOOS + " (--notify is best-effort)"
	}
	return ck
}

// shellTierResult is one shell's probe outcome.
type shellTierResult struct {
	shell string
	tier  string
	note  string
	err   string
}

// liveProbe creates a throwaway server of the given backend (isolated socket +
// temp state dir) and, for each candidate shell, spins up a terminal exactly
// the way `new` does and measures the completion-detection tier achieved. It
// always tears the server and temp dir down afterwards.
func liveProbe(kind string) []shellTierResult {
	shells := candidateShells()
	if len(shells) == 0 {
		return []shellTierResult{{shell: "(none)", err: "no candidate shells found"}}
	}
	tmpState, err := os.MkdirTemp("", "pmx-doctor-")
	if err != nil {
		return []shellTierResult{{shell: "(all)", err: "mktemp: " + err.Error()}}
	}
	defer os.RemoveAll(tmpState)

	sock := fmt.Sprintf("pmx-doctor-%d", os.Getpid())
	cl := backend.OpenKind(kind, sock)
	defer func() {
		_ = cl.KillServer()
		if kind == mux.BackendBuiltin {
			removeProbeRuntimeFiles(sock)
		}
	}()

	out := make([]shellTierResult, 0, len(shells))
	for i, sh := range shells {
		out = append(out, probeShell(cl, tmpState, i, sh))
	}
	return out
}

// probeShell mirrors cmdNew's creation primitives on the throwaway server:
// EnsureSession -> shellhooks.Prepare -> pre-create raw.log 0600 -> NewWindow ->
// PipePaneAppend (unless the backend journals atomically) -> WaitReady, then
// sends `true` and waits for its completion.
func probeShell(cl mux.Mux, stateDir string, idx int, shell string) shellTierResult {
	name := fmt.Sprintf("d%d-%s", idx, sanitizeShellName(filepath.Base(shell)))
	res := shellTierResult{shell: shell}

	if err := cl.EnsureSession(); err != nil {
		res.err = "ensure session: " + err.Error()
		return res
	}
	argv, prepEnv, mode, err := shellhooks.Prepare(stateDir, shell, nil)
	if err != nil {
		res.err = "prepare shell: " + err.Error()
		return res
	}
	env := map[string]string{"PAIRMUX": "1", "PAIRMUX_NAME": name}
	for k, v := range prepEnv {
		env[k] = v
	}

	dir := filepath.Join(stateDir, name)
	j, err := journal.Open(dir)
	if err != nil {
		res.err = err.Error()
		return res
	}
	if f, err := os.OpenFile(j.RawPath(), os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_ = f.Close()
	}

	req := mux.NewWindowReq{Name: name, Dir: stateDir, Env: env, Argv: argv}
	if cl.AtomicJournal() {
		req.Journal = j.RawPath()
	} else {
		req.EnvFile = filepath.Join(dir, paneEnvFile) // as cmdNew
	}
	paneID, err := cl.NewWindow(req)
	if err != nil {
		if req.EnvFile != "" {
			_ = os.Remove(req.EnvFile)
		}
		res.err = "new-window: " + err.Error()
		return res
	}
	if !cl.AtomicJournal() {
		if err := cl.PipePaneAppend(paneID, j.RawPath()); err != nil {
			res.err = "pipe-pane: " + err.Error()
			return res
		}
	}
	nudged := mode == core.ModeHooks && !cl.AtomicJournal()
	if nudged {
		_ = cl.SendKeys(paneID, "Enter") // nudge one prompt so an A mark is guaranteed after capture
	}

	gotHooks, err := detect.WaitReady(j, mode, shellhooks.ReadyTimeout(shell))
	if err != nil {
		res.err = "wait ready: " + err.Error()
		return res
	}
	if nudged && gotHooks {
		_, _ = detect.WaitPromptCycle(j, 5*time.Second) // as cmdNew: absorb the nudge's marks
	}

	// Send a trivial command. If a nominal hooks shell emitted no ready mark,
	// exercise the same shell-specific sentinel fallback that `new` records and
	// `run` subsequently uses.
	sent, completionMode := doctorProbeCommand(shell, mode, gotHooks)
	sendOffset := j.Size()
	_ = cl.SendLiteral(paneID, sent)
	_ = cl.SendKeys(paneID, "Enter")
	wr, err := detect.WaitCompletion(j, sendOffset, completionMode, shellhooks.SentinelHasBoundary(shell), 5*time.Second, 0)
	gotDone := err == nil && wr.Outcome == detect.OutcomeDone

	// Hooks tier fidelity: bash 3.2 emits A/D but never C (no PS0), which
	// weakens human-interleave correlation. Scan the probe journal after the
	// send offset for any output-start (C) mark to distinguish that tier.
	gotC := false
	if mode == core.ModeHooks {
		if data, rerr := j.ReadRange(sendOffset, -1); rerr == nil {
			sc := detect.NewScanner(sendOffset)
			for _, m := range sc.Feed(data) {
				if m.Kind == detect.MarkC {
					gotC = true
					break
				}
			}
		}
	}

	res.tier, res.note = deriveTier(mode, gotHooks, gotC, gotDone)
	return res
}

func doctorProbeCommand(shell string, preparedMode core.Mode, gotHooks bool) (string, core.Mode) {
	completionMode := preparedMode
	if preparedMode == core.ModeHooks && !gotHooks {
		completionMode = core.ModeSentinel
	}
	if completionMode == core.ModeSentinel {
		return "true" + shellhooks.SentinelSuffix(shell), completionMode
	}
	return "true", completionMode
}

// deriveTier maps the observed marks to a tier label:
//
//	hooks                    A + C + D — full shell integration
//	hooks-no-C               A + D but no C (expected for bash 3.2): completion
//	                         detection works, human-interleave correlation is weaker
//	hooks-degraded->sentinel hooks were attempted but A and/or D never arrived
//	sentinel                 non-hooks shell using the sentinel marker
func deriveTier(mode core.Mode, gotHooks, gotC, gotDone bool) (tier, note string) {
	if mode == core.ModeSentinel {
		if gotDone {
			return "sentinel", "completion via sentinel marker"
		}
		return "sentinel", "no sentinel completion detected"
	}
	switch {
	case gotHooks && gotDone && gotC:
		return "hooks", "OSC 133 A + C + D detected"
	case gotHooks && gotDone:
		return "hooks-no-C", "A + D but no C (expected for bash 3.2): completion detection works, human-interleave correlation is weaker"
	case !gotHooks && gotDone:
		return "hooks-degraded->sentinel", "no prompt mark (A); sentinel fallback verified"
	case !gotHooks:
		return "hooks-degraded->sentinel", "no prompt mark (A); sentinel fallback did not complete"
	default:
		return "hooks-degraded->sentinel", "prompt mark (A) seen but no completion mark (D)"
	}
}

// candidateShells returns the distinct, executable shells to probe: the shell
// `new` would use, plus /bin/bash and /bin/dash on Unix, or Windows
// PowerShell and cmd.exe on Windows (each only when present). Deduplication is
// by cleaned path so the default that equals a fixed one is probed once.
func candidateShells() []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" {
			return
		}
		cp := filepath.Clean(p)
		key := cp
		if runtime.GOOS == "windows" {
			key = strings.ToLower(cp)
		}
		if seen[key] || !isExecutable(cp) {
			return
		}
		seen[key] = true
		out = append(out, cp)
	}
	if runtime.GOOS == "windows" {
		add(shellName())
		for _, name := range []string{"pwsh.exe", "powershell.exe", "cmd.exe"} {
			if p, err := exec.LookPath(name); err == nil {
				add(p)
			}
		}
		return out
	}
	add(os.Getenv("SHELL"))
	add("/bin/bash")
	add("/bin/dash")
	return out
}

func isExecutable(p string) bool {
	fi, err := os.Stat(p)
	if err != nil || fi.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || fi.Mode()&0o111 != 0
}

// sanitizeShellName reduces a shell basename to a safe window/journal name.
func sanitizeShellName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + 32)
		default:
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "sh"
	}
	return b.String()
}

// parseVersion extracts leading major.minor integers from a tmux version token,
// tolerating a leading label ("next-3.4") and a trailing suffix ("3.7b" -> 3,7).
// A missing minor is 0. ok is false when no leading numeric version is present.
func parseVersion(s string) (major, minor int, ok bool) {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && (s[i] < '0' || s[i] > '9') {
		i++
	}
	if i == len(s) {
		return 0, 0, false
	}
	j := i
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	maj, err := strconv.Atoi(s[i:j])
	if err != nil {
		return 0, 0, false
	}
	if j < len(s) && s[j] == '.' {
		k := j + 1
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j+1 {
			minor, _ = strconv.Atoi(s[j+1 : k])
		}
	}
	return maj, minor, true
}

// versionAtLeast reports whether the parsed tmux version s is >= major.minor.
func versionAtLeast(s string, major, minor int) bool {
	maj, min, ok := parseVersion(s)
	if !ok {
		return false
	}
	if maj != major {
		return maj > major
	}
	return min >= minor
}

// renderDoctor formats the checks as a ✓/✗ table with per-check detail and fix
// lines, reporting whether any check failed and the first failed check's fix.
func renderDoctor(checks []doctorCheck) (body string, issues bool, topFix string) {
	nameW := 0
	for _, ck := range checks {
		nameW = max(nameW, len(ck.name))
	}
	var b strings.Builder
	b.WriteString("pairmux doctor\n\n")
	for _, ck := range checks {
		mark := "✓"
		if !ck.ok {
			mark = "✗"
			issues = true
			if topFix == "" && ck.fix != "" {
				topFix = ck.fix
			}
		}
		fmt.Fprintf(&b, "%s  %-*s  %s\n", mark, nameW, ck.name, ck.detail)
		if ck.fix != "" {
			fmt.Fprintf(&b, "   %-*s  → %s\n", nameW, "", ck.fix)
		}
	}
	return b.String(), issues, topFix
}

// removeProbeRuntimeFiles deletes what the throwaway built-in server leaves in
// the runtime directory (its lock and log; the socket goes with it) once it
// has exited, so repeated doctor runs do not accumulate them. Best effort.
func removeProbeRuntimeFiles(sock string) {
	deadline := time.Now().Add(5 * time.Second)
	for muxd.Running(sock) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	dir, err := rundir.Verify()
	if err != nil {
		return
	}
	base, err := rundir.FileBase(sock)
	if err != nil {
		return
	}
	for _, ext := range []string{".lock", ".log", ".log.1", ".sock"} {
		_ = os.Remove(filepath.Join(dir, base+ext))
	}
}
