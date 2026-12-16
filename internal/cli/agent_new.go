package cli

import (
	"fmt"
	"os"

	"github.com/treeleaves30760/pairmux/internal/agents"
)

// agentPlan is what new decided about the coding agent in a program
// terminal's argv: which CLI it is, whether this run was given hooks, and
// the argv and files that carry them.
type agentPlan struct {
	tool  string // "" when the program is not an agent CLI pairmux knows
	hooks string // hooksActive or hooksNone; "" with no tool
	why   string // what stood in the way, with hooksNone
	argv  []string
	files map[string][]byte
}

// agentExe is the pairmux binary an agent's hooks run; a variable for tests.
var agentExe = os.Executable

// planAgentHooks recognises an agent CLI in argv and plans its hooks. The
// argv it returns is argv itself whenever no hooks are installed.
func (c *Ctx) planAgentHooks(argv []string, dir, cwd string, baseEnv []string, edits []agents.EnvEdit, bare, off, force bool) agentPlan {
	plan := agentPlan{argv: argv}
	launch, ok := agents.Detect(argv)
	if !ok {
		return plan
	}
	plan.tool, plan.hooks = launch.Tool, hooksNone
	switch {
	case off:
		plan.why = "--no-agent-hooks"
		return plan
	case bare && !force:
		// A bare program is started exactly as its host gave it: the host
		// asks for the hooks' flags, they are not added behind its back.
		plan.why = "--bare starts the program as given; add --agent-hooks"
		return plan
	case os.Getenv(AgentHooksEnv) == "0":
		plan.why = AgentHooksEnv + "=0"
		return plan
	}
	exe, err := agentExe()
	if err != nil || exe == "" {
		plan.why = "pairmux could not find its own executable"
		return plan
	}
	getenv := os.Getenv
	if baseEnv != nil {
		getenv = func(k string) string { v, _ := envLookup(baseEnv, k); return v }
	}
	// A --cmd line can change the environment ahead of its program
	// (CODEX_HOME=… codex): the user's configuration is where the program
	// will look for it.
	p := agents.Install(argv, launch, agents.Options{Exe: exe, Dir: dir, Cwd: cwd, Getenv: agents.ApplyEnv(getenv, edits)})
	if !p.Hooks {
		plan.why = p.Why
		return plan
	}
	plan.hooks, plan.argv, plan.files = hooksActive, p.Argv, p.Files
	return plan
}

// writeFiles writes the plan's files into the terminal's directory, which
// exists by now, for the user alone: a merged settings file can hold what
// the caller's own --settings held.
func (p agentPlan) writeFiles() error {
	for path, body := range p.files {
		if err := os.WriteFile(path, body, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// next is what new says about driving the agent it just started.
func (p agentPlan) next(name string) []string {
	if p.hooks != hooksActive {
		return []string{
			fmt.Sprintf("%s reports no turns on this run (%s): wait --turn and ask judge by the screen holding still", p.tool, p.why),
			fmt.Sprintf(`pairmux ask %s "..."   # send a message and wait for the screen to settle`, name),
		}
	}
	return []string{
		fmt.Sprintf(`pairmux ask %s "..."   # send a message, wait for the turn to end, get the agent's final message`, name),
		fmt.Sprintf("pairmux wait %s --turn   # a turn already under way", name),
	}
}
