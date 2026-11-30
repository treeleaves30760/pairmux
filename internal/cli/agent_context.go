package cli

import "os"

// agentContext reports whether this invocation comes from an agent, and the
// marker that shows it: the name of the first set variable among ScopeEnv and
// NameEnv (set in every pairmux terminal) and agentShellEnv (exported by agent
// CLIs to their tool shells), in that order. Commands reserved for a person
// refuse with output.CodeHumanOnly when it is true. Like the scope, this is a
// guardrail for cooperative agents, not a boundary: an agent can unset its
// environment.
func agentContext() (marker string, ok bool) {
	for _, k := range append([]string{ScopeEnv, NameEnv}, agentShellEnv...) {
		if os.Getenv(k) != "" {
			return k, true
		}
	}
	return "", false
}
