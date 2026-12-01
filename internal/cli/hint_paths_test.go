package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A terminal reached through a path (lead/reviewer) is resolved to its leaf on
// the leaf's layer, and every reply is built from that leaf. rewriteAliases
// turns the commands in it back into the path the caller used; a command it
// misses names a terminal that does not exist where the caller stands.

// TestRewriteCommandFindsEveryCommand: a command is rewritten wherever it sits
// in a hint — first, inside prose, or one of several — and every name of a
// comma list is.
func TestRewriteCommandFindsEveryCommand(t *testing.T) {
	c := &Ctx{aliases: map[string]string{"reviewer": "lead/reviewer", "x2": "lead/x2"}}
	for _, tc := range []struct{ in, want string }{
		{"pairmux peek reviewer", "pairmux peek lead/reviewer"},
		{"pairmux --json peek reviewer --screen", "pairmux --json peek lead/reviewer --screen"},
		{"--done needs shell completion marks; use pairmux wait reviewer --pattern RE or --idle 800",
			"--done needs shell completion marks; use pairmux wait lead/reviewer --pattern RE or --idle 800"},
		{"pairmux wait reviewer,x2 --pattern zzz --timeout 600ms", "pairmux wait lead/reviewer,lead/x2 --pattern zzz --timeout 600ms"},
		{"journal is large (3MB); rotate with pairmux kill reviewer + pairmux new, then pairmux prune reviewer to reclaim disk",
			"journal is large (3MB); rotate with pairmux kill lead/reviewer + pairmux new, then pairmux prune lead/reviewer to reclaim disk"},
		{"retry, or pairmux peek reviewer to see what landed", "retry, or pairmux peek lead/reviewer to see what landed"},
		{"pairmux ls", "pairmux ls"},
		{"plain prose about reviewer", "plain prose about reviewer"},
		{"pairmux wait other --done", "pairmux wait other --done"},
	} {
		if got := c.rewriteCommand(tc.in); got != tc.want {
			t.Errorf("rewriteCommand(%q)\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
}

// TestWaitHintsUseTheCallersPath drives wait itself on terminals the caller
// reached through a path (the aliases resolveTarget leaves behind): the
// E_BAD_ARGS for --done on a program terminal, and the retry of a timed-out
// wait over several of them.
func TestWaitHintsUseTheCallersPath(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"reviewer", "x2"} {
		termAt(t, root, n, "", "serving\r\n", false)
	}

	c, buf := heldCtx(t, root, "reviewer", "x2")
	c.aliases = map[string]string{"reviewer": "lead/reviewer", "x2": "lead/x2"}
	if rc := c.cmdWait([]string{"reviewer", "--done"}); rc != 1 {
		t.Fatalf("rc = %d: %s", rc, buf.String())
	}
	env := decode(t, buf)
	if env.Error == nil || env.Error.Code != "E_BAD_ARGS" {
		t.Fatalf("envelope = %+v, want E_BAD_ARGS", env)
	}
	want := "pairmux wait lead/reviewer --pattern RE"
	if !strings.Contains(env.Error.Hint, want) || len(env.Next) != 1 || !strings.Contains(env.Next[0], want) {
		t.Fatalf("hint %q / next %q, want them to say %q", env.Error.Hint, env.Next, want)
	}

	c, buf = heldCtx(t, root, "reviewer", "x2")
	c.aliases = map[string]string{"reviewer": "lead/reviewer", "x2": "lead/x2"}
	if rc := c.cmdWait([]string{"reviewer", "x2", "--pattern", "zzz", "--timeout", "1ms"}); rc != 0 {
		t.Fatalf("rc = %d: %s", rc, buf.String())
	}
	env = decode(t, buf)
	if env.Status != "timeout" || !strings.Contains(strings.Join(env.Next, "|"), "pairmux wait lead/reviewer,lead/x2 --pattern zzz") {
		t.Fatalf("envelope = %+v, want a retry naming both paths", env)
	}
}

// commandWithName finds a pairmux command whose terminal argument is t1.
var commandWithName = regexp.MustCompile(`pairmux (?:-\S+ )*[a-z]+ (?:\S*,)?t1(?:[,\s.;:)]|$)`)

// TestEveryNamedHintFollowsThePath extends TestHintsParse to the address: every
// string literal in the packages that build replies that names a terminal in a
// pairmux command — opening the hint or inside prose, by %s or by
// concatenation — and the hint builders, must come out of rewriteCommand
// naming the path. A shape rewriteCommand cannot see (a command after a
// backtick or a parenthesis, say) fails here rather than in front of an agent
// a layer up.
func TestEveryNamedHintFollowsThePath(t *testing.T) {
	verbs := strings.NewReplacer("%s", "t1", "%d", "1", "%q", `"x"`, "%v", "x")
	trailing := regexp.MustCompile(`pairmux (?:-\S+ )*[a-z]+ $`)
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
						line = verbs.Replace(line)
						if trailing.MatchString(line) {
							line += "t1" // "pairmux log "+name
						}
						if commandWithName.MatchString(line) {
							hints = append(hints, line)
						}
					}
					return true
				})
			}
		}
	}
	if len(hints) < 30 {
		t.Fatalf("found only %d hint literals naming a terminal", len(hints))
	}
	hints = append(hints, waitRetryHint([]string{"t1", "t1"}, []string{"--done"}, time.Minute))

	c := &Ctx{aliases: map[string]string{"t1": "lead/t1"}}
	for _, h := range hints {
		got := c.rewriteCommand(h)
		if m := commandWithName.FindString(got); m != "" {
			t.Errorf("hint %q keeps the leaf name after rewriting: %q", h, m)
		}
		// The embedded commands parse, as TestHintsParse checks for leading ones.
		for i := strings.Index(got, "pairmux "); i >= 0; {
			if why := hintParses(got[i:]); why != "" && i > 0 {
				t.Errorf("embedded hint in %q: %s", got, why)
			}
			next := strings.Index(got[i+1:], "pairmux ")
			if next < 0 {
				break
			}
			i += 1 + next
		}
	}
}
