// Package policy reads pairmux's approval policy: rules that decide whether a
// command or input an agent hands to pairmux goes to the terminal, waits for
// a human's approval, or is refused.
//
// It is a guardrail for cooperating agents, not a sandbox. The agent runs as
// the same user as the person who wrote the rules: it can run the command
// through its own shell tool, edit or delete this file, or spell the command so
// no rule matches. What the policy reliably does is stop the realistic failure
// — an agent that would have typed `git push --force` into a pairmux terminal
// without asking — and turn it into a question for a person.
//
// # File format
//
// One rule per line; blank lines and lines starting with # are ignored.
//
//	<action> <regexp>[ #reason]
//
// action is ask, deny or allow. regexp is Go RE2 syntax and runs from the first
// non-space character after the action to the first whitespace followed by #,
// or to the end of the line; trailing whitespace is dropped. The text after
// that # is the reason shown to the agent and the human. A regexp that needs a
// literal " #" writes it as " \#" or " [#]".
//
// Rules are tried top to bottom and the first match decides. ask and deny match
// anywhere in the text; allow must match the whole text (it is anchored as if
// written ^(?:regexp)$), so an exception for `rm -rf node_modules` cannot also
// wave through `rm -rf node_modules; rm -rf ~`.
//
// The format is a line format rather than JSON because regexps are the bulk of
// the file, and JSON would make every backslash a double backslash. pairmux is
// stdlib-only, so TOML and YAML are not available.
//
// A policy that cannot be read or parsed is an error, never an empty policy:
// callers must refuse to run anything rather than run unprotected.
package policy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/confdir"
)

// Env names an explicit policy file. When it is set the file must exist.
const Env = "PAIRMUX_POLICY"

// Action is what a matching rule does.
type Action string

const (
	// Ask parks the command until a human approves or denies it.
	Ask Action = "ask"
	// Deny refuses the command outright, with the rule's reason.
	Deny Action = "deny"
	// Allow lets an exactly matching command through, ahead of later rules.
	Allow Action = "allow"
)

// Rule is one parsed line of the policy.
type Rule struct {
	Action  Action
	Pattern string // the regexp as written
	Reason  string
	Line    int // 1-based line in the file
	re      *regexp.Regexp
}

// Policy is a parsed policy file.
type Policy struct {
	Path  string
	Rules []Rule
}

// Source renders where a rule came from, as file:line.
func (p *Policy) Source(r Rule) string {
	return fmt.Sprintf("%s:%d", p.Path, r.Line)
}

// Match returns the first rule that matches text. A nil policy matches
// nothing.
func (p *Policy) Match(text string) (Rule, bool) {
	if p == nil {
		return Rule{}, false
	}
	for _, r := range p.Rules {
		if r.re.MatchString(text) {
			return r, true
		}
	}
	return Rule{}, false
}

// ParseError reports a malformed line.
type ParseError struct {
	Path string
	Line int
	Msg  string
}

func (e *ParseError) Error() string {
	return fmt.Sprintf("%s:%d: %s", e.Path, e.Line, e.Msg)
}

// Parse reads a policy from src. path is used only in messages and Source.
func Parse(path, src string) (*Policy, error) {
	p := &Policy{Path: path}
	for i, raw := range strings.Split(src, "\n") {
		n := i + 1
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		word, rest := line, ""
		if sp := strings.IndexAny(line, " \t"); sp >= 0 {
			word, rest = line[:sp], line[sp+1:]
		}
		act := Action(word)
		switch act {
		case Ask, Deny, Allow:
		default:
			return nil, &ParseError{path, n, fmt.Sprintf("unknown action %q: want ask, deny or allow", word)}
		}
		pattern, reason := splitReason(rest)
		if pattern == "" {
			return nil, &ParseError{path, n, fmt.Sprintf("%s rule has no regexp", act)}
		}
		expr := pattern
		if act == Allow {
			expr = `^(?:` + pattern + `)$`
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			return nil, &ParseError{path, n, "bad regexp: " + err.Error()}
		}
		p.Rules = append(p.Rules, Rule{Action: act, Pattern: pattern, Reason: reason, Line: n, re: re})
	}
	return p, nil
}

// splitReason separates "regexp #reason" at the first whitespace followed by #.
// Pure: unit-tested directly.
func splitReason(s string) (pattern, reason string) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "#") {
		return "", strings.TrimSpace(s[1:])
	}
	for i := 1; i < len(s); i++ {
		if s[i] == '#' && (s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
		}
	}
	return s, ""
}

// DefaultPath is where the policy lives when PAIRMUX_POLICY is unset: the file
// "policy" in the pairmux user config directory (confdir.Dir). It fails only
// when there is no such directory to name (no home directory).
func DefaultPath() (string, error) {
	d, err := confdir.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "policy"), nil
}

// Path returns the policy file in effect and whether it was named explicitly
// through PAIRMUX_POLICY. err is DefaultPath's: with nothing explicit and no
// config directory there is no policy file to name.
func Path() (path string, explicit bool, err error) {
	if p := os.Getenv(Env); p != "" {
		return p, true, nil
	}
	path, err = DefaultPath()
	return path, false, err
}

// Load reads the policy in effect. It returns (nil, nil) when no policy is
// configured: the default file does not exist, or there is no config
// directory for it to exist in. Every other failure — an explicit
// PAIRMUX_POLICY that does not exist, an unreadable file, a malformed line —
// is an error the caller must treat as "refuse".
func Load() (*Policy, error) {
	path, explicit, err := Path()
	if err != nil {
		return nil, nil // never explicit: PAIRMUX_POLICY set always names a path
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && !explicit {
			return nil, nil
		}
		return nil, fmt.Errorf("read approval policy: %w", err)
	}
	return Parse(path, string(data))
}

// Starter is the policy `pairmux policy init` writes. Each rule is kept narrow
// enough that routine work does not stop for approval; the false positives and
// negatives it accepts are spelled out beside it.
const Starter = `# pairmux approval policy — see https://pairmux-docs.treeleaves30760.com/guides/approval-policy
# Lives at $XDG_CONFIG_HOME/pairmux/policy or ~/.config/pairmux/policy
# (%AppData%\pairmux\policy on Windows), unless $PAIRMUX_POLICY names a file.
#
# <action> <regexp>  #reason
#   ask    park the command until a human runs pairmux approve / deny
#   deny   refuse it outright
#   allow  let it through when the regexp matches the WHOLE command
# First matching rule wins. Regexps are Go RE2; (?i) makes one case-insensitive.
# Checks run, send --text, printable lines in send --hex, tell, ask and the
# program command in new. A guardrail for cooperating agents, not a sandbox.
# Named keys are not matched. Pending requests block submit keys too.
# An agent can still split a command across calls.

# git: rewriting a shared branch's history.
ask   \bgit\b.*\bpush\b.*(\s--force(-with-lease)?\b|\s-[a-zA-Z]*f[a-zA-Z]*(\s|$)|\s\+[^\s+])  #force push rewrites remote history

# Recursive rm of /, ~, $HOME, $TMPDIR, *, . or .., or of any absolute path. A
# relative target (rm -rf node_modules, rm -rf build/) is routine and not gated.
#
# Exception, the allow line first: a lone rm (no ;, &, |, $( or backticks; an
# allow must match the whole command) whose EVERY target lies inside /tmp/,
# /private/tmp/, /var/tmp/, $TMPDIR/ or ${TMPDIR}/, optionally quoted. Each
# target needs a name below the temp directory, no component may be . or ..,
# and * may only follow a name: rm -rf /tmp/build-cache /tmp/pmx-* passes, but
# /tmp, /tmp/, /tmp/*, /tmp/../etc, "$TMPDIR" and /tmp/x /etc stay held.
# Caveat: with TMPDIR unset, $TMPDIR/x is /x.
allow \s*rm\s+((-[a-zA-Z]+|--[a-z][a-z-]*|--)\s+)*("(/tmp/|/private/tmp/|/var/tmp/|\$TMPDIR/|\$\{TMPDIR\}/)\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*(/\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*)*/?"|'(/tmp/|/private/tmp/|/var/tmp/|\$TMPDIR/|\$\{TMPDIR\}/)\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*(/\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*)*/?'|(/tmp/|/private/tmp/|/var/tmp/|\$TMPDIR/|\$\{TMPDIR\}/)\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*(/\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*)*/?)(\s+("(/tmp/|/private/tmp/|/var/tmp/|\$TMPDIR/|\$\{TMPDIR\}/)\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*(/\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*)*/?"|'(/tmp/|/private/tmp/|/var/tmp/|\$TMPDIR/|\$\{TMPDIR\}/)\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*(/\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*)*/?'|(/tmp/|/private/tmp/|/var/tmp/|\$TMPDIR/|\$\{TMPDIR\}/)\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*(/\.?[A-Za-z0-9_@%+=:,-][A-Za-z0-9._@%+=:,*-]*)*/?))*\s*
ask   \brm\s+(-\S+\s+)*(-[a-zA-Z]*[rR][a-zA-Z]*|--recursive)\s+(-\S+\s+)*["']?(/|~|\$HOME\b|\$\{HOME\}|\$TMPDIR\b|\$\{TMPDIR\}|\*|\.\.?/?["']?(\s|$|[;&|)]))  #recursive delete of a root, home, temp dir, glob or absolute path

# Kubernetes changes (kubectl get/describe/logs are not gated).
ask   \bkubectl\s+(-\S+\s+([^-\s]\S*\s+)?)*(apply|delete|replace|patch|drain)\b  #changes a Kubernetes cluster

# Terraform / OpenTofu applying or destroying infrastructure (plan is not gated).
ask   \b(terraform|tofu)\s+(-\S+\s+)*(apply|destroy)\b  #changes real infrastructure

# SQL that drops or empties data, in any client.
ask   (?i)\b(drop\s+(table|database|schema)|truncate\s+(table\s+)?[a-z_"` + "`" + `])  #drops or empties database objects

# Piping a download straight into a shell.
ask   \b(curl|wget)\b[^|]*\|\s*(sudo\s+)?(ba|z|da|k)?sh\b  #runs unreviewed code from the network

# Raw writes to block devices, and new filesystems.
ask   \bdd\b.*\bof=/dev/(sd|hd|vd|xvd|nvme|disk|rdisk|mmcblk|mapper|md|loop)  #overwrites a disk device
ask   \bmkfs(\.\w+)?\b  #formats a filesystem

# World-writable trees.
ask   \bchmod\b.*\s(-[a-zA-Z]*R[a-zA-Z]*|--recursive)\s(.*\s)?0?777(\s|$)  #makes a whole tree world-writable
ask   \bchmod\b.*\s0?777\s(.*\s)?(-[a-zA-Z]*R[a-zA-Z]*|--recursive)(\s|$)  #makes a whole tree world-writable

# More you may want (uncomment to use):
# ask   \bgit\s+reset\s+--hard\b  #discards uncommitted work
# ask   \bgit\s+clean\s+-[a-zA-Z]*f  #deletes untracked files
# deny  \bsudo\b  #no sudo from agents on this machine
`
