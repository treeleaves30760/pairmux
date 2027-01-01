package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// This file holds the config-file primitives behind `pairmux setup`: reading
// an agent's MCP registration without writing, inserting one into a JSON file
// without disturbing any other byte, appending one table to a TOML file, and
// the backup + atomic write every edit goes through. Anything these helpers
// cannot do with certainty is refused, and setup prints a snippet for the
// human instead.

// mcpServerName is the key pairmux registers itself under in every client.
const mcpServerName = "pairmux"

// mcpServeArgs are the arguments every registration passes to the binary.
var mcpServeArgs = []string{"mcp", "serve"}

// mcpPresence is what an agent's config says about our server entry.
type mcpPresence int

const (
	mcpAbsent     mcpPresence = iota // no entry: setup may add one
	mcpPresent                       // an entry that runs some pairmux with mcp serve
	mcpDiffers                       // an entry under our name that runs something else
	mcpUnreadable                    // the file exists but cannot be understood
	mcpStale                         // a pairmux entry whose absolute command no longer exists
)

// pairmuxPresence classifies an entry that runs some pairmux with mcp serve:
// stale when its command is an absolute path (either OS's form) that is gone.
func pairmuxPresence(command string) mcpPresence {
	abs := filepath.IsAbs(command) || strings.HasPrefix(command, "/") ||
		(len(command) > 2 && command[1] == ':' && (command[2] == '\\' || command[2] == '/'))
	if !abs {
		return mcpPresent
	}
	if _, err := os.Stat(command); errors.Is(err, os.ErrNotExist) {
		return mcpStale
	}
	return mcpPresent
}

// errRefuse marks a file setup will not edit; the message says why.
var errRefuse = errors.New("refused")

// isPairmuxServe reports whether command + args launch some pairmux's MCP
// server: the bare name the docs use, or any absolute path to a pairmux
// executable. Another path is still "present": setup never rewrites an entry a
// user or an earlier run made.
func isPairmuxServe(command string, args []string) bool {
	// Either separator: a config may hold a Windows path read on any OS.
	base := strings.ToLower(command[strings.LastIndexAny(command, `/\`)+1:])
	base = strings.TrimSuffix(base, ".exe")
	if base != "pairmux" || len(args) < len(mcpServeArgs) {
		return false
	}
	// A person may have added --layer NAME.
	rest := args[len(mcpServeArgs):]
	layered := len(rest) == 1 && strings.HasPrefix(rest[0], "--layer=") || len(rest) == 2 && rest[0] == "--layer"
	return slices.Equal(args[:len(mcpServeArgs)], mcpServeArgs) && (len(rest) == 0 || layered)
}

// stripJSONC turns JSON-with-comments into JSON for READING only: it drops //
// and /* */ comments outside strings and commas that precede a closing bracket.
// Setup never writes the result back; a file that needs this is refused for
// editing.
func stripJSONC(data []byte) []byte {
	out := make([]byte, 0, len(data))
	inStr, esc := false, false
	for i := 0; i < len(data); i++ {
		ch := data[i]
		if inStr {
			out = append(out, ch)
			switch {
			case esc:
				esc = false
			case ch == '\\':
				esc = true
			case ch == '"':
				inStr = false
			}
			continue
		}
		switch {
		case ch == '"':
			inStr = true
			out = append(out, ch)
		case ch == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				out = append(out, '\n')
			}
		case ch == '/' && i+1 < len(data) && data[i+1] == '*':
			end := bytes.Index(data[i+2:], []byte("*/"))
			if end < 0 {
				return out // unterminated comment: let the parser fail
			}
			i += end + 3
			out = append(out, ' ')
		case ch == ']' || ch == '}':
			// Drop a trailing comma: the last non-space byte already emitted.
			j := len(out) - 1
			for j >= 0 && isJSONSpace(out[j]) {
				j--
			}
			if j >= 0 && out[j] == ',' {
				out = append(out[:j], out[j+1:]...)
			}
			out = append(out, ch)
		default:
			out = append(out, ch)
		}
	}
	return out
}

func isJSONSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

// jsonServerPresence reads path (JSON or JSONC) and reports whether the object
// at containers (tried in order, each a key path) holds our server. entryCmd
// extracts command and args from one entry's value. A missing file is absent.
func jsonServerPresence(path string, containers [][]string, entryCmd func(any) (string, []string, bool)) (mcpPresence, string) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return mcpAbsent, ""
	}
	if err != nil {
		return mcpUnreadable, err.Error()
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return mcpAbsent, ""
	}
	var root any
	if err := json.Unmarshal(stripJSONC(data), &root); err != nil {
		return mcpUnreadable, "not valid JSON: " + err.Error()
	}
	for _, keys := range containers {
		v := root
		for _, k := range keys {
			m, ok := v.(map[string]any)
			if !ok {
				v = nil
				break
			}
			v = m[k]
		}
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		entry, ok := m[mcpServerName]
		if !ok {
			continue
		}
		cmd, args, ok := entryCmd(entry)
		if ok && isPairmuxServe(cmd, args) {
			return pairmuxPresence(cmd), strings.Join(append([]string{cmd}, args...), " ")
		}
		return mcpDiffers, compactJSON(entry)
	}
	return mcpAbsent, ""
}

// commandArgsEntry reads the {"command": "...", "args": [...]} shape used by
// Claude Code and Cursor.
func commandArgsEntry(v any) (string, []string, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return "", nil, false
	}
	cmd, _ := m["command"].(string)
	args, ok := stringList(m["args"])
	return cmd, args, cmd != "" && ok
}

// commandListEntry reads OpenCode's {"command": ["cmd", "arg", ...]} shape.
func commandListEntry(v any) (string, []string, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return "", nil, false
	}
	list, ok := stringList(m["command"])
	if !ok || len(list) == 0 {
		return "", nil, false
	}
	return list[0], list[1:], true
}

func stringList(v any) ([]string, bool) {
	if v == nil {
		return nil, true
	}
	raw, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(raw))
	for _, x := range raw {
		s, ok := x.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func compactJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// insertJSONMember returns data with "name": value added to the top-level
// object's member container (created when absent). Every other byte of the
// file is kept as it was — key order, unknown fields, formatting — because the
// edit is an insertion at an offset found by walking the document with the
// standard decoder, not a re-encoding. It refuses (errRefuse) a file that is
// not plain JSON (comments, trailing commas), whose root or container is not
// an object, that repeats a key on the path, or that already has the member.
func insertJSONMember(data []byte, container, name string, value any) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}\n")
	}
	if !json.Valid(data) {
		if json.Valid(stripJSONC(data)) {
			return nil, fmt.Errorf("%w: the file has comments or trailing commas (JSONC), which setup does not rewrite", errRefuse)
		}
		return nil, fmt.Errorf("%w: the file is not valid JSON", errRefuse)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	open := func() (int, error) {
		tok, err := dec.Token()
		if err != nil {
			return 0, err
		}
		if d, ok := tok.(json.Delim); !ok || d != '{' {
			return 0, fmt.Errorf("%w: expected a JSON object, found %v", errRefuse, tok)
		}
		off := int(dec.InputOffset()) - 1
		if off < 0 || data[off] != '{' {
			return 0, fmt.Errorf("%w: could not locate the object in the file", errRefuse)
		}
		return off, nil
	}
	closeObj := func() (int, error) {
		if _, err := dec.Token(); err != nil {
			return 0, err
		}
		off := int(dec.InputOffset()) - 1
		if off < 0 || data[off] != '}' {
			return 0, fmt.Errorf("%w: could not locate the end of an object in the file", errRefuse)
		}
		return off, nil
	}
	key := func(seen map[string]bool) (string, error) {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		k, _ := tok.(string)
		if seen[k] {
			return "", fmt.Errorf("%w: key %q appears twice", errRefuse, k)
		}
		seen[k] = true
		return k, nil
	}
	skip := func() error {
		var raw json.RawMessage
		return dec.Decode(&raw)
	}

	rootOpen, err := open()
	if err != nil {
		return nil, err
	}
	contOpen, contClose := -1, -1
	rootSeen := map[string]bool{}
	for dec.More() {
		k, err := key(rootSeen)
		if err != nil {
			return nil, err
		}
		if k != container {
			if err := skip(); err != nil {
				return nil, err
			}
			continue
		}
		if contOpen, err = open(); err != nil {
			return nil, fmt.Errorf("%w (in %q)", err, container)
		}
		innerSeen := map[string]bool{}
		for dec.More() {
			k2, err := key(innerSeen)
			if err != nil {
				return nil, err
			}
			if k2 == name {
				return nil, fmt.Errorf("%w: %s.%s already exists", errRefuse, container, name)
			}
			if err := skip(); err != nil {
				return nil, err
			}
		}
		if contClose, err = closeObj(); err != nil {
			return nil, err
		}
	}
	rootClose, err := closeObj()
	if err != nil {
		return nil, err
	}

	unit := detectIndent(data)
	var out []byte
	if contOpen >= 0 {
		member, err := jsonMember(name, value, unit, 2)
		if err != nil {
			return nil, err
		}
		out = insertMember(data, contOpen, contClose, member, unit, 1)
	} else {
		member, err := jsonMember(container, map[string]any{name: value}, unit, 1)
		if err != nil {
			return nil, err
		}
		out = insertMember(data, rootOpen, rootClose, member, unit, 0)
	}
	if !json.Valid(out) {
		return nil, fmt.Errorf("%w: internal error: the merged file would not be valid JSON", errRefuse)
	}
	return out, nil
}

// insertMember splices member into the object spanning open..close, whose own
// line is indented depth units.
func insertMember(data []byte, open, close int, member, unit string, depth int) []byte {
	p := close - 1
	for p > open && isJSONSpace(data[p]) {
		p--
	}
	inner := strings.Repeat(unit, depth+1)
	var b bytes.Buffer
	if p == open { // empty object: replace its whitespace
		b.Write(data[:open+1])
		b.WriteString("\n" + inner + member + "\n" + strings.Repeat(unit, depth))
		b.Write(data[close:])
		return b.Bytes()
	}
	b.Write(data[:p+1])
	b.WriteString(",\n" + inner + member)
	b.Write(data[p+1:])
	return b.Bytes()
}

// jsonMember renders `"name": value` indented for depth (the member's own
// depth), without HTML escaping so paths stay readable.
func jsonMember(name string, value any, unit string, depth int) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent(strings.Repeat(unit, depth), unit)
	if err := enc.Encode(value); err != nil {
		return "", err
	}
	k, _ := json.Marshal(name)
	return string(k) + ": " + strings.TrimRight(buf.String(), "\n"), nil
}

// detectIndent returns the leading whitespace of the first indented line, the
// file's indent unit when its first nested member sits one level deep; two
// spaces when the file has no indented line.
func detectIndent(data []byte) string {
	for _, line := range strings.Split(string(data), "\n")[1:] {
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" || len(trimmed) == len(line) {
			continue
		}
		return line[:len(line)-len(trimmed)]
	}
	return "  "
}

// --- TOML (Codex) ---

var (
	tomlHeaderRe          = regexp.MustCompile(`^\s*\[`)
	tomlMCPServersTableRe = regexp.MustCompile(`^\s*\[\s*mcp_servers\s*\]`)
	tomlPairmuxKeyRe      = regexp.MustCompile(`^("pairmux"|'pairmux'|pairmux)\s*[=.]`)
	tomlOurHeaderRe       = regexp.MustCompile(`^\s*\[\s*mcp_servers\s*\.\s*("pairmux"|'pairmux'|pairmux)\s*[\].]`)
)

// tomlServerPresence scans a Codex config.toml for [mcp_servers.pairmux]
// without a TOML parser: the table header, then its command and args lines.
// When the table exists but its values cannot be read with certainty it is
// reported present with an unverified note — never rewritten.
func tomlServerPresence(path string) (mcpPresence, string) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return mcpAbsent, ""
	}
	if err != nil {
		return mcpUnreadable, err.Error()
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if l, ok := tomlInlineServer(lines); ok {
		return mcpPresent, "(unverified: " + l + " under [mcp_servers])"
	}
	for i, line := range lines {
		if !tomlOurHeaderRe.MatchString(line) {
			continue
		}
		var cmd string
		var args []string
		cmdOK, argsOK := false, false
		for _, l := range lines[i+1:] {
			if tomlHeaderRe.MatchString(l) {
				break
			}
			k, v, ok := strings.Cut(l, "=")
			if !ok {
				continue
			}
			switch strings.TrimSpace(k) {
			case "command":
				cmd, cmdOK = tomlBasicString(strings.TrimSpace(v))
			case "args":
				argsOK = json.Unmarshal([]byte(strings.TrimSpace(v)), &args) == nil
			}
		}
		if cmdOK && argsOK && isPairmuxServe(cmd, args) {
			return pairmuxPresence(cmd), strings.Join(append([]string{cmd}, args...), " ")
		}
		if cmdOK && argsOK {
			return mcpDiffers, strings.Join(append([]string{cmd}, args...), " ")
		}
		return mcpPresent, "(unverified: " + strings.TrimSpace(line) + " exists)"
	}
	return mcpAbsent, ""
}

// tomlInlineServer finds pairmux defined as a key inside a plain
// [mcp_servers] table (pairmux = { ... } or pairmux.command = ...), a shape
// the [mcp_servers.pairmux] header scan does not see and that would make an
// appended [mcp_servers.pairmux] table invalid TOML.
func tomlInlineServer(lines []string) (string, bool) {
	in := false
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if tomlHeaderRe.MatchString(line) {
			in = tomlMCPServersTableRe.MatchString(line)
			continue
		}
		if in && tomlPairmuxKeyRe.MatchString(t) {
			return t, true
		}
	}
	return "", false
}

// tomlBasicString reads a single-line TOML basic or literal string.
func tomlBasicString(v string) (string, bool) {
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' && !strings.Contains(v[1:len(v)-1], "'") {
		return v[1 : len(v)-1], true
	}
	if len(v) < 2 || v[0] != '"' {
		return "", false
	}
	var s string
	if json.Unmarshal([]byte(v), &s) != nil { // TOML basic strings are JSON strings for paths
		return "", false
	}
	return s, true
}

// tomlQuote renders s as a TOML basic string (Windows backslashes escaped).
func tomlQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// codexTOMLTable is the table setup appends for Codex.
func codexTOMLTable(command string) string {
	args := make([]string, len(mcpServeArgs))
	for i, a := range mcpServeArgs {
		args[i] = tomlQuote(a)
	}
	return "[mcp_servers." + mcpServerName + "]\ncommand = " + tomlQuote(command) +
		"\nargs = [" + strings.Join(args, ", ") + "]\n"
}

// appendTOMLTable appends table to data when that is certain to keep the file
// valid and not redefine anything: appending a new [mcp_servers.pairmux]
// header is valid TOML unless mcp_servers is defined some other way (a root
// dotted key or inline table, an array of tables) or a multi-line string makes
// a line scan unreliable. Those cases are refused.
func appendTOMLTable(data []byte, table string) ([]byte, error) {
	s := string(data)
	if strings.Contains(s, `"""`) || strings.Contains(s, `'''`) {
		return nil, fmt.Errorf("%w: the file has multi-line strings, which setup does not scan", errRefuse)
	}
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "mcp_servers"):
			return nil, fmt.Errorf("%w: mcp_servers is defined as a key (%s), not as tables", errRefuse, t)
		case strings.HasPrefix(t, "[[") && strings.Contains(t, "mcp_servers"):
			return nil, fmt.Errorf("%w: mcp_servers is an array of tables", errRefuse)
		case tomlOurHeaderRe.MatchString(line):
			return nil, fmt.Errorf("%w: [mcp_servers.%s] already exists", errRefuse, mcpServerName)
		}
	}
	if l, ok := tomlInlineServer(strings.Split(s, "\n")); ok {
		return nil, fmt.Errorf("%w: %s is already defined under [mcp_servers]", errRefuse, l)
	}
	var b bytes.Buffer
	b.Write(data)
	if len(data) > 0 {
		if data[len(data)-1] != '\n' {
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	b.WriteString(table)
	return b.Bytes(), nil
}

// --- writing ---

// setupNow is the clock behind backup names (a test hook).
var setupNow = time.Now

// backupName is the timestamped sibling an edited file is copied to first.
func backupName(path string) string {
	return path + ".pairmux-backup-" + setupNow().UTC().Format("20060102T150405Z")
}

// writeConfigFile writes data to path the safe way: an existing file is
// copied to a timestamped backup first, and the new content lands with a
// temp-file + rename in the file's real directory (a symlinked config, as
// dotfile managers make, is followed so the link survives), keeping the
// original permissions. It returns the backup path ("" for a new file).
func writeConfigFile(path string, data []byte) (backup string, err error) {
	mode := os.FileMode(0o644)
	real := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		real = resolved
	}
	old, err := os.ReadFile(real)
	switch {
	case err == nil:
		if info, err := os.Stat(real); err == nil {
			mode = info.Mode().Perm()
		}
		backup = backupName(path)
		if err := os.WriteFile(backup, old, 0o600); err != nil {
			return "", fmt.Errorf("back up %s: %w", path, err)
		}
	case errors.Is(err, os.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
			return "", err
		}
	default:
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(real), ".pairmux-setup-*")
	if err != nil {
		return backup, err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		if err != nil {
			_ = os.Remove(tmpPath)
		}
	}()
	if err = tmp.Chmod(mode); err != nil {
		return backup, err
	}
	if _, err = tmp.Write(data); err != nil {
		return backup, err
	}
	if err = tmp.Sync(); err != nil {
		return backup, err
	}
	if err = tmp.Close(); err != nil {
		return backup, err
	}
	return backup, os.Rename(tmpPath, real)
}
