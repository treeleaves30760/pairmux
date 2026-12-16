package agents

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The one thing pairmux reads from a TOML file is a top-level array of
// strings (Codex's notify), so this is not a TOML parser: it walks the
// top-level key/value pairs, skipping the values it does not want by their
// outer shape, and stops at the first table header, after which no key is
// top-level any more.

var errTOML = errors.New("unexpected TOML")

// topLevelStringArray returns the array of strings assigned to key at the
// top level of a TOML document. found is false when the key is not there;
// err is set when it is there with any other kind of value, or when the
// document cannot be walked that far.
func topLevelStringArray(src []byte, key string) (vals []string, found bool, err error) {
	s := strings.TrimPrefix(string(src), "\xef\xbb\xbf")
	i := 0
	for {
		i = skipBlank(s, i)
		if i >= len(s) || s[i] == '[' {
			return nil, false, nil
		}
		k, j, err := readKey(s, i)
		if err != nil {
			return nil, false, err
		}
		k = plainKey(k)
		j = skipSpaces(s, j)
		if j >= len(s) || s[j] != '=' {
			return nil, false, errTOML
		}
		j = skipSpaces(s, j+1)
		if k == key {
			vals, _, err = readStringArray(s, j)
			return vals, true, err
		}
		if i, err = skipValue(s, j); err != nil {
			return nil, false, err
		}
	}
}

func skipSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

// skipBlank skips white space, line breaks and comments.
func skipBlank(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
			i++
		case '#':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		default:
			return i
		}
	}
	return i
}

// plainKey takes the quotes off a key that is one quoted word with nothing
// in it to unescape: "notify" names what notify does.
func plainKey(k string) string {
	if len(k) >= 2 && (k[0] == '"' || k[0] == '\'') && k[len(k)-1] == k[0] {
		if in := k[1 : len(k)-1]; !strings.ContainsAny(in, "\"'\\") {
			return in
		}
	}
	return k
}

// readKey reads a key up to (not including) its "=". Quoted parts are kept
// with their quotes, so only a bare key compares equal to a bare name.
func readKey(s string, i int) (string, int, error) {
	start := i
	for i < len(s) {
		switch c := s[i]; c {
		case '=':
			return strings.TrimSpace(s[start:i]), i, nil
		case '"', '\'':
			end, err := skipString(s, i)
			if err != nil {
				return "", 0, err
			}
			i = end
		case '\n':
			return "", 0, errTOML
		default:
			i++
		}
	}
	return "", 0, errTOML
}

// skipString skips the string starting at s[i], of any of TOML's four
// kinds, and returns the index after it.
func skipString(s string, i int) (int, error) {
	q := s[i]
	if strings.HasPrefix(s[i:], strings.Repeat(string(q), 3)) {
		for j := i + 3; j < len(s); j++ {
			if q == '"' && s[j] == '\\' {
				j++
				continue
			}
			if strings.HasPrefix(s[j:], strings.Repeat(string(q), 3)) {
				// Up to two more quotes may belong to the content.
				end := j + 3
				for end < len(s) && s[end] == q && end < j+5 {
					end++
				}
				return end, nil
			}
		}
		return 0, errTOML
	}
	for j := i + 1; j < len(s); j++ {
		switch {
		case q == '"' && s[j] == '\\':
			j++
		case s[j] == q:
			return j + 1, nil
		case s[j] == '\n':
			return 0, errTOML
		}
	}
	return 0, errTOML
}

// skipValue skips one value: a string, an array or inline table (by
// matching brackets, with strings and comments stepped over), or a bare
// scalar up to the end of its line.
func skipValue(s string, i int) (int, error) {
	if i >= len(s) {
		return 0, errTOML
	}
	switch s[i] {
	case '"', '\'':
		return skipString(s, i)
	case '[', '{':
		depth := 0
		for i < len(s) {
			switch s[i] {
			case '"', '\'':
				end, err := skipString(s, i)
				if err != nil {
					return 0, err
				}
				i = end
				continue
			case '#':
				for i < len(s) && s[i] != '\n' {
					i++
				}
				continue
			case '[', '{':
				depth++
			case ']', '}':
				depth--
				if depth == 0 {
					return i + 1, nil
				}
			}
			i++
		}
		return 0, errTOML
	}
	for i < len(s) && s[i] != '\n' && s[i] != '#' {
		i++
	}
	return i, nil
}

// readStringArray reads an array whose every element is a single-line
// string.
func readStringArray(s string, i int) ([]string, int, error) {
	if i >= len(s) || s[i] != '[' {
		return nil, 0, errors.New("not an array")
	}
	i++
	var out []string
	for {
		i = skipBlank(s, i)
		if i >= len(s) {
			return nil, 0, errTOML
		}
		if s[i] == ']' {
			return out, i + 1, nil
		}
		if s[i] != '"' && s[i] != '\'' {
			return nil, 0, errors.New("not an array of strings")
		}
		if strings.HasPrefix(s[i:], `"""`) || strings.HasPrefix(s[i:], `'''`) {
			return nil, 0, errors.New("multi-line strings are not read")
		}
		end, err := skipString(s, i)
		if err != nil {
			return nil, 0, err
		}
		body := s[i+1 : end-1]
		if s[i] == '"' {
			if body, err = unescapeBasic(body); err != nil {
				return nil, 0, err
			}
		}
		out = append(out, body)
		i = skipBlank(s, end)
		if i < len(s) && s[i] == ',' {
			i++
			continue
		}
		if i < len(s) && s[i] == ']' {
			return out, i + 1, nil
		}
		return nil, 0, errTOML
	}
}

// unescapeBasic resolves the escapes of a TOML basic string.
func unescapeBasic(s string) (string, error) {
	if !strings.Contains(s, `\`) {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i >= len(s) {
			return "", errTOML
		}
		switch s[i] {
		case 'b':
			b.WriteByte('\b')
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'f':
			b.WriteByte('\f')
		case 'r':
			b.WriteByte('\r')
		case 'e':
			b.WriteByte(0x1b)
		case '"':
			b.WriteByte('"')
		case '\\':
			b.WriteByte('\\')
		case 'u', 'U':
			n := 4
			if s[i] == 'U' {
				n = 8
			}
			if i+n >= len(s) {
				return "", errTOML
			}
			v, err := strconv.ParseUint(s[i+1:i+1+n], 16, 32)
			if err != nil || !utf8.ValidRune(rune(v)) {
				return "", errTOML
			}
			b.WriteRune(rune(v))
			i += n
		default:
			return "", errTOML
		}
	}
	return b.String(), nil
}
