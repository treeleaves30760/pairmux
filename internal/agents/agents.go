// Package agents knows the coding agent CLIs pairmux can listen to: how to
// tell one from a terminal's argv, how to hand that one run a hook
// configuration through the CLI's own per-run door, and how to read what its
// hooks then say about the agent's turns.
//
// Nothing here edits a file the user owns. A hook configuration travels on
// the command line of the one process pairmux starts (a flag naming a file in
// the terminal's own state directory, or a config override), so the user's
// settings, and every agent they start themselves, are untouched.
//
// What each CLI offers, with the versions it was measured on (2026-12-16):
//
//   - Claude Code 2.1.348: --settings <file|json> adds hooks to the user's
//     own. UserPromptSubmit says a turn began, Stop that it ended (with the
//     final message), Notification that the agent waits for a permission.
//   - Codex CLI 0.177.3: -c notify=[argv] replaces the user's notify program,
//     which is therefore chained. It reports a completed turn with the final
//     message, and nothing else. Its native hooks need a trust decision the
//     user has to make, so they are not used.
//   - Antigravity CLI (agy) 1.5.32: hooks live only in files the user owns,
//     but --settings takes a statusLine command that is run with the
//     session's state on every change. The final message is read from the
//     session's transcript.
package agents

import (
	"path/filepath"
	"strings"
)

// The tools, as `pairmux hook <tool>` and a terminal's agent field name them.
const (
	Claude = "claude"
	Codex  = "codex"
	Agy    = "agy"
)

// Launch is an agent CLI found in a terminal's argv.
type Launch struct {
	Tool string
	// ViaAlc: the CLI is started by all-code's launcher (alc <tool> ...).
	ViaAlc bool
	// first and end bound the CLI's own arguments in the argv; needSep means
	// they have to be introduced by a "--" that is not there yet (alc takes
	// the agent's arguments after its own).
	first, end int
	needSep    bool
}

// alcValueFlags are alc's own options that take a value, so the word after
// one is not the subcommand.
var alcValueFlags = map[string]bool{"-p": true, "--provider": true}

// programName is argv[0] as a tool name: its base name, lower-cased, without
// a Windows executable suffix.
func programName(argv0 string) string {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(argv0, `\`, "/")))
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		base = strings.TrimSuffix(base, ext)
	}
	return base
}

// Detect reports the agent CLI argv starts, if it is one pairmux knows.
func Detect(argv []string) (Launch, bool) {
	if len(argv) == 0 {
		return Launch{}, false
	}
	switch name := programName(argv[0]); name {
	case Claude, Codex, Agy:
		return Launch{Tool: name, first: 1, end: len(argv)}, true
	case "alc":
		return detectAlc(argv)
	}
	return Launch{}, false
}

// detectAlc finds `alc [alc options] <tool> [tool options] [-- args]`. Only
// the direct launch is recognised: `alc share` runs the agent in a terminal
// of its own, where this terminal's hooks would not reach it.
func detectAlc(argv []string) (Launch, bool) {
	i := 1
	for i < len(argv) {
		a := argv[i]
		if a == "--" || !strings.HasPrefix(a, "-") {
			break
		}
		if alcValueFlags[a] {
			i++
		}
		i++
	}
	if i >= len(argv) {
		return Launch{}, false
	}
	switch argv[i] {
	case Claude, Codex, Agy:
	default:
		return Launch{}, false
	}
	l := Launch{Tool: argv[i], ViaAlc: true, end: len(argv)}
	for k := i + 1; k < len(argv); k++ {
		if argv[k] == "--" {
			l.first = k + 1
			return l, true
		}
	}
	l.first, l.needSep = len(argv), true
	return l, true
}

// args returns the CLI's own arguments.
func (l Launch) args(argv []string) []string {
	if l.first >= len(argv) {
		return nil
	}
	return argv[l.first:l.end]
}

// withArgs returns argv with the CLI's own arguments replaced by args.
func (l Launch) withArgs(argv, args []string) []string {
	out := make([]string, 0, len(argv)+len(args)+1)
	out = append(out, argv[:min(l.first, len(argv))]...)
	if l.needSep {
		out = append(out, "--")
	}
	return append(out, args...)
}

// flagValue finds the last occurrence of a flag that takes a value among
// args, in either spelling (--flag value, --flag=value). at is the index of
// the flag's word, n how many words it spans.
func flagValue(args []string, names ...string) (value string, at, n int, ok bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		for _, name := range names {
			if a == name && i+1 < len(args) {
				value, at, n, ok = args[i+1], i, 2, true
			} else if strings.HasPrefix(name, "--") && strings.HasPrefix(a, name+"=") {
				value, at, n, ok = a[len(name)+1:], i, 1, true
			}
		}
		if ok && at == i && n == 2 {
			i++
		}
	}
	return value, at, n, ok
}

// shQuote quotes s as one POSIX shell word, leaving the plain ones readable.
func shQuote(s string) string {
	if s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-+:@%", r))
	}) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
