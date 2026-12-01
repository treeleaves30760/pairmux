package cli

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/detect"
)

// dispatchedCommands reads the command names dispatch routes, from its source,
// so a command added there without a help entry fails the tests below.
func dispatchedCommands(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "cli.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	ast.Inspect(file, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "dispatch" {
			return true
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			cc, ok := n.(*ast.CaseClause)
			if !ok {
				return true
			}
			for _, e := range cc.List {
				if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					s, _ := strconv.Unquote(lit.Value)
					if !strings.HasPrefix(s, "-") {
						names = append(names, s)
					}
				}
			}
			return true
		})
		return false
	})
	if len(names) < 20 {
		t.Fatalf("found only %d dispatched commands: %v", len(names), names)
	}
	return names
}

// parserFlags runs cmd far enough to parse an unknown flag and returns every
// flag its parser accepts, mapped to whether it takes a value.
func parserFlags(t *testing.T, cmd string) map[string]bool {
	t.Helper()
	got := map[string]bool{}
	parsedSpec = func(s flagSpec) {
		for n := range s.bools {
			got[n] = false
		}
		for n := range s.vals {
			got[n] = true
		}
		for n := range s.lists {
			got[n] = true
		}
	}
	defer func() { parsedSpec = nil }()
	args := []string{cmd}
	if cmd == "skill" {
		args = append(args, "install")
	}
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	c.dispatch(append(args, "--zz-not-a-flag"))
	return got
}

// TestEveryCommandAnswersHelp: every dispatched command answers --help and -h
// with its usage line and exit 0, in plain text even under --json, within the
// line cap, and documents exactly the flags its parser accepts.
func TestEveryCommandAnswersHelp(t *testing.T) {
	for _, cmd := range dispatchedCommands(t) {
		t.Run(cmd, func(t *testing.T) {
			h := commandHelp[cmd]
			if h == nil {
				t.Fatalf("no help entry for dispatched command %q", cmd)
			}
			for _, flag := range []string{"--help", "-h"} {
				for _, jsonMode := range []bool{false, true} {
					var buf bytes.Buffer
					c := newTestCtx(&buf, jsonMode)
					if rc := c.dispatch([]string{cmd, flag}); rc != 0 {
						t.Fatalf("%s %s (json=%v): rc=%d %s", cmd, flag, jsonMode, rc, buf.String())
					}
					out := buf.String()
					if !strings.HasPrefix(out, "usage: "+h.usage+"\n") {
						t.Fatalf("%s %s: does not start with its usage line:\n%s", cmd, flag, out)
					}
					if n := strings.Count(out, "\n"); n > maxCommandHelpLines {
						t.Errorf("%s help has %d lines, cap %d", cmd, n, maxCommandHelpLines)
					}
				}
			}
			help := h.render()
			documented := map[string]bool{}
			for _, fl := range h.flags {
				for _, n := range fl.names {
					documented[n] = fl.arg != ""
				}
			}
			parsed := parserFlags(t, cmd)
			for n, takesValue := range parsed {
				v, ok := documented[n]
				if !ok {
					t.Errorf("%s accepts --%s, which its help does not document", cmd, n)
					continue
				}
				if v != takesValue {
					t.Errorf("%s --%s: help says takes value=%v, parser says %v", cmd, n, v, takesValue)
				}
				spelled := "--" + n
				if len(n) == 1 {
					spelled = "-" + n
				}
				if !strings.Contains(help, spelled) {
					t.Errorf("%s help never mentions %s", cmd, spelled)
				}
			}
			for n := range documented {
				if _, ok := parsed[n]; !ok {
					t.Errorf("%s help documents --%s, which its parser rejects", cmd, n)
				}
			}
		})
	}
	// No entry without a command (aliases included).
	dispatched := map[string]bool{}
	for _, n := range dispatchedCommands(t) {
		dispatched[n] = true
	}
	var stray []string
	for n := range commandHelp {
		if !dispatched[n] {
			stray = append(stray, n)
		}
	}
	sort.Strings(stray)
	if len(stray) > 0 {
		t.Errorf("help entries for commands dispatch does not route: %v", stray)
	}
}

func TestHelpRequestParsing(t *testing.T) {
	cases := []struct {
		cmd  string
		args []string
		want bool
	}{
		{"wait", []string{"t1", "--human", "--help"}, true},
		{"wait", []string{"--pattern", "--help", "t1"}, false}, // a pattern, not a flag
		{"wait", []string{"t1", "--", "--help"}, false},
		{"send", []string{"t", "--text", "--help"}, false}, // sends the text "--help"
		{"send", []string{"t", "--text=-h", "--enter"}, false},
		{"note", []string{"help", "the token is fixed"}, false}, // a note for terminal "help"
		{"note", []string{"-h"}, true},
		{"kill", []string{"help"}, false}, // terminal "help"
		{"approve", []string{"help"}, false},
		{"run", []string{"--help"}, true},
		{"run", []string{"build", "--help"}, true},
		{"run", []string{"build", "-h", "--timeout", "5s"}, true},
		{"run", []string{"build", "ls", "--help"}, false}, // a command token
		{"run", []string{"help", "ls"}, false},
		{"policy", []string{"help"}, true},
		{"notify", []string{"help"}, true},
		{"skill", []string{"help"}, true},
		{"skill", []string{"install", "-h"}, true},
		{"mcp", []string{"help"}, true},
		{"setup", []string{"--agent", "codex", "help"}, true}, // the first positional
		{"setup", []string{"help"}, true},
		{"export", []string{"t1", "-o", "-h", "--cast"}, false}, // a file named -h
	}
	for _, tc := range cases {
		if got := commandHelp[tc.cmd].helpRequested(tc.args); got != tc.want {
			t.Errorf("%s %q: help=%v, want %v", tc.cmd, tc.args, got, tc.want)
		}
	}
	for _, rest := range [][]string{{"wait", "--help"}, {"--", "peek", "-h"}, {"help", "wait"}, {"-h"}} {
		if !isHelpRequest(rest) {
			t.Errorf("isHelpRequest(%q) = false", rest)
		}
	}
	for _, rest := range [][]string{{"wait", "t1"}, {"nope", "--help"}, {}} {
		if isHelpRequest(rest) {
			t.Errorf("isHelpRequest(%q) = true", rest)
		}
	}
}

func TestHelpCommandNamesACommand(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	if rc := c.dispatch([]string{"help", "wait"}); rc != 0 || !strings.HasPrefix(buf.String(), "usage: "+waitUsage) {
		t.Fatalf("help wait: rc=%d %s", rc, buf.String())
	}
	buf.Reset()
	if rc := c.dispatch([]string{"help", "nope"}); rc != 2 {
		t.Fatalf("help nope: rc=%d %s", rc, buf.String())
	}
	buf.Reset()
	if rc := c.dispatch([]string{"help"}); rc != 0 || !strings.Contains(buf.String(), "agent commands:") {
		t.Fatalf("help: rc=%d", rc)
	}
}

// hintTokens splits a hint into shell words (single and double quotes), up to
// a "#" comment.
func hintTokens(s string) []string {
	var toks []string
	var cur strings.Builder
	in, quote := false, byte(0)
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case quote != 0:
			if ch == quote {
				quote = 0
			} else if ch == '\\' && quote == '"' && i+1 < len(s) {
				i++
				cur.WriteByte(s[i])
			} else {
				cur.WriteByte(ch)
			}
		case ch == '\'' || ch == '"':
			quote, in = ch, true
		case ch == ' ' || ch == '\t' || ch == '\n':
			if in {
				toks = append(toks, cur.String())
				cur.Reset()
				in = false
			}
		case ch == '#' && !in:
			return toks
		default:
			cur.WriteByte(ch)
			in = true
		}
	}
	if in {
		toks = append(toks, cur.String())
	}
	return toks
}

// hintParses reports why a `pairmux ...` hint would not parse: an unknown
// command, or a flag its command does not accept.
func hintParses(hint string) string {
	toks := hintTokens(hint)
	if len(toks) < 2 || toks[0] != "pairmux" {
		return ""
	}
	rest, _, _ := stripGlobals(toks[1:], false, "")
	if len(rest) == 0 {
		return ""
	}
	cmd := rest[0]
	h := commandHelp[cmd]
	if h == nil {
		return "" // prose that starts with the word pairmux
	}
	known := map[string]bool{}
	for _, fl := range h.flags {
		for _, n := range fl.names {
			known[n] = fl.arg != ""
		}
	}
	args := rest[1:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" || (h.command && i >= 1 && !strings.HasPrefix(a, "--")) {
			break // the rest is a command (run) or positional
		}
		if len(a) < 2 || a[0] != '-' || a == "--help" || a == "-h" {
			continue
		}
		name, _, hasVal := splitFlag(strings.TrimRight(a, ",.;:)"))
		takesValue, ok := known[name]
		if !ok {
			return "unknown flag " + a + " for " + cmd
		}
		if takesValue && !hasVal {
			i++
		}
	}
	return ""
}

// TestHintsParse: every `pairmux ...` string literal in the packages that
// build replies, and the output of the hint builders, must at least parse
// with the CLI that prints it — a hint naming a flag its command rejects is
// a dead end for the agent that follows it.
func TestHintsParse(t *testing.T) {
	verbs := strings.NewReplacer("%s", "t1", "%d", "1", "%q", `"x"`, "%v", "x")
	var hints []string
	for _, dir := range []string{".", "../detect", "../output", "../push", "../policy"} {
		fset := token.NewFileSet()
		pkgs, err := parser.ParseDir(fset, dir, func(fi fs.FileInfo) bool {
			return !strings.HasSuffix(fi.Name(), "_test.go")
		}, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, pkg := range pkgs {
			for _, file := range pkg.Files {
				ast.Inspect(file, func(n ast.Node) bool {
					lit, ok := n.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						return true
					}
					s, err := strconv.Unquote(lit.Value)
					if err != nil {
						return true
					}
					for _, line := range strings.Split(s, "\n") {
						// Usage lines ("[--flag]", "(--a | --b)") are checked by
						// TestEveryCommandAnswersHelp.
						if strings.HasPrefix(line, "pairmux ") && !strings.Contains(line, " [") && !strings.Contains(line, " (") {
							hints = append(hints, verbs.Replace(line))
						}
					}
					return true
				})
			}
		}
	}
	if len(hints) < 50 {
		t.Fatalf("found only %d hint literals", len(hints))
	}
	// The builders, over their flag combinations.
	seen := map[string]bool{"idle": true, "pattern": true, "stable": true, "ignore-rows": true, "ignore": true}
	for _, human := range []bool{false, true} {
		for _, notify := range []bool{false, true} {
			hints = append(hints, waitRetryHint([]string{"a", "b"},
				append(retryFlags(seen, "900", "a b", human, true, true, notify), stableRetryFlags(seen, "1500", "-1", "[0-9]+")...),
				retryTimeout(time.Minute, human))+retryNote(human, notify))
		}
	}
	hints = append(hints, decisionWait("t1"), layersNext([]string{"a"}))
	hints = append(hints, peekDiffNext("t1", "me")...)
	for _, st := range []core.Status{core.StatusIdle, core.StatusRunning, core.StatusAwaitingInput, core.StatusDead, core.StatusUnknown} {
		hints = append(hints, peekNext("t1", st)...)
	}
	for _, p := range []detect.Prompt{{Kind: detect.KindSecret}, {Kind: detect.KindInferred}, {Kind: detect.KindInferred, Raw: true}, {}} {
		hints = append(hints, awaitingNext("t1", p)...)
	}
	for _, bad := range []string{"pairmux wait t1 --human --bogus", "pairmux --json peek t1 --diff --stable 1500"} {
		if hintParses(bad) == "" {
			t.Errorf("hintParses accepted %q", bad)
		}
	}
	for _, h := range hints {
		if why := hintParses(h); why != "" {
			t.Errorf("hint %q: %s", h, why)
		}
	}
}
