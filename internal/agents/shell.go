package agents

import "strings"

// A --cmd program is a shell command line, run by /bin/sh. pairmux adds an
// agent's hooks to one only when it can read the line as exactly what sh will
// run: a single simple command whose words are all literal. Anything a shell
// would expand, substitute, redirect or chain (a variable, a glob, a pipe, a
// second command) is left to run as written, with no hooks.

// shellWord is one word of a command line: its text once sh has removed the
// quoting, and where it begins in the line.
type shellWord struct {
	text  string
	start int
}

// splitSimple returns the words of line if it is one simple command made of
// literal words only.
func splitSimple(line string) ([]shellWord, bool) {
	var words []shellWord
	var cur strings.Builder
	in, start := false, 0
	flush := func() {
		if in {
			words = append(words, shellWord{cur.String(), start})
			cur.Reset()
			in = false
		}
	}
	begin := func(i int) {
		if !in {
			in, start = true, i
		}
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch c {
		case ' ', '\t':
			flush()
		case '\'':
			begin(i)
			end := strings.IndexByte(line[i+1:], '\'')
			if end < 0 {
				return nil, false
			}
			cur.WriteString(line[i+1 : i+1+end])
			i += end + 1
		case '"':
			begin(i)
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
// only shape the environment (-u NAME, NAME=value). ok is false when the
// prefix holds anything else, which would run something this cannot follow.
func commandStart(words []shellWord) (int, bool) {
	i := 0
	for i < len(words) && isAssignment(words[i].text) {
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
				continue
			}
			if strings.HasPrefix(w, "-") {
				return 0, false
			}
			if !isAssignment(w) {
				break
			}
		}
	}
	return i, i < len(words)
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
	at, ok := commandStart(words)
	if !ok {
		return "", nil, false
	}
	for _, w := range words[at:] {
		argv = append(argv, w.text)
	}
	return line[:words[at].start], argv, true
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
