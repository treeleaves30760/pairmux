package agents

import "strings"

// A --cmd program is a shell command line, run by /bin/sh. pairmux adds an
// agent's hooks to one only when it can read the line as exactly what sh will
// run: a single simple command whose words are all literal. Anything a shell
// would expand, substitute, redirect or chain (a variable, a glob, a pipe, a
// second command) is left to run as written, with no hooks.

// shellWord is one word of a command line: its text once sh has removed the
// quoting, where it begins in the line, and where in the text the first
// quoted character is (-1 when the word is written bare).
type shellWord struct {
	text     string
	start    int
	quotedAt int
}

// EnvEdit is one change a command line makes to its program's environment
// ahead of the program's own words: NAME=value, or env -u NAME.
type EnvEdit struct {
	Name, Value string
	Unset       bool
}

// splitSimple returns the words of line if it is one simple command made of
// literal words only.
func splitSimple(line string) ([]shellWord, bool) {
	var words []shellWord
	var cur strings.Builder
	in, start, quotedAt := false, 0, -1
	flush := func() {
		if in {
			words = append(words, shellWord{cur.String(), start, quotedAt})
			cur.Reset()
			in = false
		}
	}
	begin := func(i int) {
		if !in {
			in, start, quotedAt = true, i, -1
		}
	}
	quote := func() {
		if quotedAt < 0 {
			quotedAt = cur.Len()
		}
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch c {
		case ' ', '\t':
			flush()
		case '\'':
			begin(i)
			quote()
			end := strings.IndexByte(line[i+1:], '\'')
			if end < 0 {
				return nil, false
			}
			cur.WriteString(line[i+1 : i+1+end])
			i += end + 1
		case '"':
			begin(i)
			quote()
			closed := false
			for i++; i < len(line); i++ {
				d := line[i]
				if d == '"' {
					closed = true
					break
				}
				if d == '$' || d == '`' {
					return nil, false
				}
				if d == '\\' && i+1 < len(line) && strings.IndexByte("$`\"\\\n", line[i+1]) >= 0 {
					if line[i+1] == '\n' {
						return nil, false
					}
					i++
					d = line[i]
				}
				cur.WriteByte(d)
			}
			if !closed {
				return nil, false
			}
		case '\\':
			if i+1 >= len(line) || line[i+1] == '\n' {
				return nil, false
			}
			begin(i)
			quote()
			i++
			cur.WriteByte(line[i])
		case '#':
			if !in {
				return nil, false // a comment
			}
			cur.WriteByte(c)
		case '\n', '\r', '|', '&', ';', '<', '>', '(', ')', '$', '`', '*', '?', '[', ']', '{', '}', '~', '!':
			return nil, false
		default:
			begin(i)
			cur.WriteByte(c)
		}
	}
	flush()
	return words, len(words) > 0
}

// commandStart returns the index of the word that names the program: past any
// leading NAME=value assignments, an exec, and an env with the options that
// only shape the environment (-u NAME, NAME=value). edits is what those do to
// the program's environment, in order. ok is false when the prefix holds
// anything else, which would run something this cannot follow.
func commandStart(words []shellWord) (at int, edits []EnvEdit, ok bool) {
	set := func(w string) {
		name, value, _ := strings.Cut(w, "=")
		edits = append(edits, EnvEdit{Name: name, Value: value})
	}
	i := 0
	// To sh a word is an assignment only when its name and "=" are written
	// bare: 'A=b' names a program.
	for i < len(words) && isAssignment(words[i].text) && bareBefore(words[i], strings.IndexByte(words[i].text, '=')) {
		set(words[i].text)
		i++
	}
	if i < len(words) && words[i].text == "exec" {
		i++
	}
	if i < len(words) && programName(words[i].text) == "env" {
		for i++; i < len(words); i++ {
			w := words[i].text
			if w == "-u" && i+1 < len(words) {
				i++
				edits = append(edits, EnvEdit{Name: words[i].text, Unset: true})
				continue
			}
			if strings.HasPrefix(w, "-") {
				return 0, nil, false
			}
			if !isAssignment(w) {
				break
			}
			set(w)
		}
	}
	return i, edits, i < len(words)
}

// bareBefore reports that the first n+1 bytes of a word were written without
// quoting.
func bareBefore(w shellWord, n int) bool {
	return w.quotedAt < 0 || n < w.quotedAt
}

func isAssignment(w string) bool {
	name, _, ok := strings.Cut(w, "=")
	if !ok || name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c != '_' && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// CommandArgv reads a --cmd command line. When it is one simple, literal
// command it returns the program's argv (past assignments, exec and env) and
// the part of the line before it, which Rejoin puts back unchanged.
func CommandArgv(line string) (prefix string, argv []string, ok bool) {
	words, ok := splitSimple(line)
	if !ok {
		return "", nil, false
	}
	at, _, ok := commandStart(words)
	if !ok {
		return "", nil, false
	}
	for _, w := range words[at:] {
		argv = append(argv, w.text)
	}
	return line[:words[at].start], argv, true
}

// CommandEnv returns what the prefix CommandArgv leaves in place does to the
// program's environment: the program reads its configuration by HOME and the
// like as they are after it.
func CommandEnv(line string) []EnvEdit {
	words, ok := splitSimple(line)
	if !ok {
		return nil
	}
	_, edits, _ := commandStart(words)
	return edits
}

// ApplyEnv returns getenv as it reads once edits are made.
func ApplyEnv(getenv func(string) string, edits []EnvEdit) func(string) string {
	if len(edits) == 0 {
		return getenv
	}
	return func(k string) string {
		for i := len(edits) - 1; i >= 0; i-- {
			if edits[i].Name == k {
				if edits[i].Unset {
					return ""
				}
				return edits[i].Value
			}
		}
		return getenv(k)
	}
}

// Rejoin writes a command line that runs argv after prefix, each word quoted
// so sh reads it back exactly.
func Rejoin(prefix string, argv []string) string {
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = shQuote(a)
	}
	return prefix + strings.Join(quoted, " ")
}
