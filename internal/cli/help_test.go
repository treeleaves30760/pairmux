package cli

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strconv"
	"strings"
	"testing"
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
