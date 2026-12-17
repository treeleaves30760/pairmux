package export

import (
	"bytes"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/treeleaves30760/pairmux/internal/detect"
	"github.com/treeleaves30760/pairmux/internal/vt"
)

// Redaction is best effort. It works on the text a viewer would read, not on
// raw bytes: escape sequences are taken out of the text before the rules run,
// so a secret interleaved with colour codes or split across two writes of the
// program still matches, and every masked character is replaced by as many
// fill characters as it was cells wide, so the replay keeps its layout.

// Rule is one redaction pattern. When the pattern has a capture group, only
// group 1 is masked (the prompt or key name before it stays readable).
type Rule struct {
	Name string
	re   *regexp.Regexp
	fill byte
	// need lists lowercase literals one of which a line must contain before
	// the pattern is run on it (nil: always run). It is only a speed-up: the
	// pattern decides.
	need []string
	// needAlso, when set, must be matched too (one of its literals).
	needAlso []string
	// multiline patterns run over the whole text view instead of per line.
	multiline bool
	// field rules (the secret prompts) also open an answer field at the end
	// of the prompt: see stream.scanFields.
	field bool
	// lower, when set, is re without case folding, for the lowercased line:
	// the same matches, much faster than (?i).
	lower *regexp.Regexp
	// group is the 1-based capture group to mask (0: group 1 when present,
	// else the whole match). Used when a user-supplied prefix may contain its
	// own capture groups before the trailing answer group.
	group int
}

// withLower derives the fast form of a case-insensitive rule whose pattern
// is written in lowercase with a leading (?i) or (?im).
func withLower(r Rule) Rule {
	src := r.re.String()
	switch {
	case strings.HasPrefix(src, "(?i)"):
		r.lower = regexp.MustCompile(src[len("(?i)"):])
	case strings.HasPrefix(src, "(?im)"):
		r.lower = regexp.MustCompile("(?m)" + src[len("(?im)"):])
	}
	return r
}

const (
	fillSecret   = '*'
	fillIdentity = '#'
)

func mustRule(name, pattern string, need ...string) Rule {
	return withLower(Rule{Name: name, re: regexp.MustCompile(pattern), fill: fillSecret, need: need})
}

// builtinRules are the secret shapes every export masks unless --no-redact.
// Token prefixes are matched at any length after the prefix where the prefix
// is distinctive (ghp_, github_pat_), so a token a shell redraws keystroke by
// keystroke is masked while it is still short.
func builtinRules() []Rule {
	rules := []Rule{
		// What follows a secret prompt on the same line: the echo of an
		// answer typed into a prompt that echoes. Same wording as the
		// awaiting-input detector.
		withLower(Rule{Name: "secret-prompt", fill: fillSecret, field: true,
			re: regexp.MustCompile(`(?im)` + detect.SecretPromptWords + `[^\n:：]*[:：][ \t]*([^\n]*)`),
			need: []string{"pass", "pin", "otp", "mfa", "2fa", "secret", "token", "credential", "code", "key",
				"senha", "contrase", "mot de passe", "密碼", "密码", "パスワード", "暗証番号", "비밀번호", "암호", "пароль"},
			needAlso: []string{":", "："}}),
		{Name: "pem-private-key", fill: fillSecret, multiline: true, need: []string{"private key-----"},
			re: regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|\z)`)},
		mustRule("aws-access-key", `\b((?:AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{12,})`, "akia", "asia", "abia", "acca"),
		mustRule("github-token", `\b((?:gh[pousr]_|github_pat_)[A-Za-z0-9_]*)`, "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"),
		mustRule("gitlab-token", `\b(glpat-[A-Za-z0-9_-]{8,})`, "glpat-"),
		mustRule("sk-key", `\b(sk-[A-Za-z0-9_-]{16,})`, "sk-"),
		mustRule("slack-token", `\b(xox[abposr]-[A-Za-z0-9-]{8,})`, "xox"),
		mustRule("google-api-key", `\b(AIza[0-9A-Za-z_-]{20,})`, "aiza"),
		mustRule("stripe-key", `\b([rsp]k_(?:live|test)_[0-9A-Za-z]{8,})`, "k_live_", "k_test_"),
		mustRule("npm-token", `\b(npm_[A-Za-z0-9]{20,})`, "npm_"),
		mustRule("jwt", `\b(eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{4,})`, "eyj"),
		mustRule("authorization", `(?i)\b(?:proxy-)?authorization[ \t]*[:=][ \t]*(?:(?:bearer|basic|token|digest|negotiate)[ \t]+)?([^\s"',;]+)`, "authorization"),
		mustRule("bearer", `(?i)\bbearer[ \t]+([A-Za-z0-9._~+/-]{8,}=*)`, "bearer"),
		mustRule("url-credentials", `(?i)\b[a-z][a-z0-9+.-]*://([^/\s@'"<>]+)@`, "://"),
		mustRule("assignment", `(?i)(?:passw(?:or)?d|passwd|passphrase|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credentials?)[A-Za-z0-9_.-]*["']?[ \t]*(?:=|:=|:)[ \t]*["']?([^\s"'&;,]+)`, "pass", "secret", "token", "key", "credential"),
		mustRule("flag-secret", `(?i)--[a-z0-9-]*(?:password|passwd|passphrase|secret|token|api-key)[ \t]+([^\s-][^\s]*)`, "--"),
	}
	if extra := detect.SecretPromptExtra(); extra != nil {
		if re, err := regexp.Compile(`(?m)(?:` + extra.String() + `)[ \t]*([^\n]*)`); err == nil {
			rules = append(rules, Rule{Name: "secret-prompt-env", re: re, fill: fillSecret, field: true, group: re.NumSubexp()})
		}
	}
	return rules
}

// UserRules compiles --redact patterns. Each is named redact#N.
func UserRules(patterns []string) ([]Rule, error) {
	var out []Rule
	for i, p := range patterns {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("bad --redact %q: %v", p, err)
		}
		out = append(out, Rule{Name: fmt.Sprintf("redact#%d", i+1), re: re, fill: fillSecret})
	}
	return out, nil
}

// Identity describes who and where the session ran: the strings masked by the
// identity rules.
type Identity struct {
	Home, User, Host string
}

// CurrentIdentity is this machine's home directory, user name and host name
// (best effort; missing parts are empty).
func CurrentIdentity() Identity {
	var id Identity
	if h, err := os.UserHomeDir(); err == nil {
		id.Home = filepath.Clean(h)
	}
	if u, err := user.Current(); err == nil {
		id.User = bareUser(u.Username)
	}
	if h, err := os.Hostname(); err == nil {
		id.Host = h
	}
	return id
}

// bareUser drops a Windows DOMAIN\ prefix from a user name.
func bareUser(u string) string {
	if i := strings.LastIndexByte(u, '\\'); i >= 0 {
		return u[i+1:]
	}
	return u
}

// identityRules masks the home directory, user name and host name. A name
// shorter than 3 characters, or a host called localhost, is not masked: as a
// whole word it would match too much ordinary output.
func identityRules(id Identity) []Rule {
	var rules []Rule
	// pattern has %s where the quoted literal goes.
	add := func(name, literal, pattern string) {
		low := strings.ToLower(literal)
		r := Rule{Name: name, fill: fillIdentity, need: []string{low},
			re: regexp.MustCompile(fmt.Sprintf(pattern, regexp.QuoteMeta(literal)))}
		if strings.HasPrefix(pattern, "(?i)") {
			r.lower = regexp.MustCompile(fmt.Sprintf(pattern[len("(?i)"):], regexp.QuoteMeta(low)))
		}
		rules = append(rules, r)
	}
	if id.Home != "" && id.Home != "/" && len(id.Home) >= 3 {
		rules = append(rules, homeRule(id.Home))
	}
	if len(id.User) >= 3 {
		add("identity-user", id.User, `(?i)(?:^|[^A-Za-z0-9_])(%s)(?:$|[^A-Za-z0-9_])`)
	}
	hosts := map[string]bool{}
	if id.Host != "" {
		hosts[id.Host] = true
		if i := strings.IndexByte(id.Host, '.'); i > 0 {
			hosts[id.Host[:i]] = true
		}
	}
	var hs []string
	for h := range hosts {
		if len(h) >= 3 && !strings.EqualFold(h, "localhost") {
			hs = append(hs, h)
		}
	}
	sort.Slice(hs, func(i, j int) bool { return len(hs[i]) > len(hs[j]) })
	for _, h := range hs {
		add("identity-host", h, `(?i)(?:^|[^A-Za-z0-9_-])(%s)(?:$|[^A-Za-z0-9_-])`)
	}
	return rules
}

// homeRule masks the home directory with either path separator and in any
// case: a Windows home (C:\Users\Alice) is printed as c:\users\alice by some
// tools and C:/Users/Alice by others, and a Unix one is the same either way.
// The user-name rule is the backstop for other spellings (/c/Users/alice,
// ~alice).
func homeRule(home string) Rule {
	parts := strings.FieldsFunc(home, func(r rune) bool { return r == '/' || r == '\\' })
	quoted := make([]string, len(parts))
	for i, p := range parts {
		quoted[i] = regexp.QuoteMeta(strings.ToLower(p))
	}
	body := strings.Join(quoted, `[\\/]`)
	if strings.HasPrefix(home, "/") || strings.HasPrefix(home, "\\") {
		body = `[\\/]` + body
	}
	need := ""
	if len(parts) > 0 {
		need = strings.ToLower(parts[len(parts)-1])
	}
	return Rule{Name: "identity-home", fill: fillIdentity, need: []string{need},
		re:    regexp.MustCompile(`(?i)(` + body + `)`),
		lower: regexp.MustCompile(`(` + body + `)`)}
}

// RedactOptions selects the rules of a Redactor.
type RedactOptions struct {
	Disabled     bool     // --no-redact: nothing is masked (sequences are still dropped)
	KeepIdentity bool     // --keep-identity
	Identity     Identity // what the identity rules mask
	Extra        []Rule   // --redact
}

// Redactor holds the rules of one export and counts what they masked.
type Redactor struct {
	rules   []Rule
	enabled bool
	Counts  map[string]int
	Dropped int // escape sequences and strings removed from the stream
}

// NewRedactor builds the rule set for opts.
func NewRedactor(opts RedactOptions) *Redactor {
	r := &Redactor{Counts: map[string]int{}, enabled: !opts.Disabled}
	if opts.Disabled {
		return r
	}
	r.rules = builtinRules()
	r.rules = append(r.rules, opts.Extra...)
	if !opts.KeepIdentity {
		r.rules = append(r.rules, identityRules(opts.Identity)...)
	}
	return r
}

// Enabled reports whether this redactor masks anything (false for --no-redact).
func (r *Redactor) Enabled() bool { return r.enabled }

// interval is a masked run of tokens [a, b] (indices, inclusive) found by one
// rule.
type interval struct {
	a, b int
	rule int
	// anchor, for a rule that opens an answer field (the secret prompts),
	// is the token that ends the prompt wording, or -1. a > b when the
	// prompt's row has nothing after it in the text view.
	anchor int
}

// match runs every rule over a text view and returns the token intervals to
// mask. viewTok maps each view byte to the token it came from.
//
// Rules run line by line: Go's regexp uses its fast backtracking matcher on
// short inputs, and a line that lacks every literal a rule needs is skipped
// without running the rule at all. Multi-line rules run on the whole view.
func (r *Redactor) match(view []byte, viewTok []int32, skipLine func(start, end int) bool) []interval {
	var out []interval
	add := func(ri int, base int, locs [][]int) {
		g := r.rules[ri].group
		if g == 0 {
			g = 1
		}
		for _, m := range locs {
			s, e := m[0], m[1]
			if len(m) >= 2*(g+1) {
				s, e = m[2*g], m[2*g+1]
			}
			if r.rules[ri].field && len(m) >= 2*(g+1) && m[2*g] > m[0] {
				anc := int(viewTok[base+m[2*g]-1])
				iv := interval{a: anc + 1, b: anc, rule: ri, anchor: anc}
				if s >= 0 && e > s {
					iv.a, iv.b = int(viewTok[base+s]), int(viewTok[base+e-1])
				}
				out = append(out, iv)
				continue
			}
			if s < 0 || e <= s {
				continue
			}
			out = append(out, interval{a: int(viewTok[base+s]), b: int(viewTok[base+e-1]), rule: ri, anchor: -1})
		}
	}
	lowerView := bytes.ToLower(view)
	if len(lowerView) != len(view) {
		lowerView = nil // case mapping changed lengths: no prefilter
	}
	anyOf := func(lits []string, lower []byte) bool {
		if lits == nil || lower == nil {
			return true
		}
		for _, n := range lits {
			if bytes.Contains(lower, []byte(n)) {
				return true
			}
		}
		return false
	}
	needed := func(rule Rule, lower []byte) bool {
		return anyOf(rule.need, lower) && anyOf(rule.needAlso, lower)
	}
	for ri, rule := range r.rules {
		if rule.multiline && needed(rule, lowerView) {
			add(ri, 0, rule.re.FindAllSubmatchIndex(view, -1))
		}
	}
	for start := 0; start < len(view); {
		end := bytes.IndexByte(view[start:], '\n')
		if end < 0 {
			end = len(view)
		} else {
			end += start
		}
		if skipLine != nil && skipLine(start, end) {
			start = end + 1
			continue
		}
		line := view[start:end]
		var lower []byte
		if lowerView != nil {
			lower = lowerView[start:end]
		}
		for ri, rule := range r.rules {
			if !rule.multiline && needed(rule, lower) {
				if rule.lower != nil && lower != nil {
					add(ri, start, rule.lower.FindAllSubmatchIndex(lower, -1))
				} else {
					add(ri, start, rule.re.FindAllSubmatchIndex(line, -1))
				}
			}
		}
		start = end + 1
	}
	return out
}

// dedupe drops intervals found identically in both views.
func dedupe(ivs []interval) []interval {
	seen := make(map[interval]bool, len(ivs))
	out := ivs[:0]
	for _, iv := range ivs {
		if !seen[iv] {
			seen[iv] = true
			out = append(out, iv)
		}
	}
	return out
}

// RedactText applies the rules to a string that is not part of the stream
// (a command line, a note), with the same width-preserving masks, and returns
// it as one printable line.
func (r *Redactor) RedactText(s string) string {
	var out strings.Builder
	st := newStream(r, func(t token, data []byte) {
		switch t.kind {
		case tkText:
			out.Write(data)
		case tkTab, tkNewline:
			out.WriteByte(' ')
		}
	})
	st.write([]byte(s))
	st.close()
	return out.String()
}

// stream is the streaming redaction engine. Tokens arrive from a tokenizer;
// they are held until enough text follows them that a secret starting there
// would be complete, then masked and passed to out in order. A look-behind
// context of already-emitted text is kept so that a rule whose match began
// before the commit point (a PEM block, "Authorization: Bearer" with the
// token in the next write) still masks the part not yet emitted.
type stream struct {
	r   *Redactor
	z   *tokenizer
	out func(token, []byte)

	base int64  // absolute offset of buf[0]
	buf  []byte // raw bytes from base up to the tokenizer's position

	toks []token
	mask []byte // per token: fill byte, or 0
	ci   int    // toks[:ci] are emitted context; toks[ci:] are pending

	view    []byte
	viewTok []int32

	// The cursor is tracked by a terminal emulator fed every kept token, so
	// each token knows the row and column it lands at (see place).
	scr     *vt.Screen
	gen     uint32
	alt     bool
	seqBase int64 // sequence number of toks[0]
	fields  []field
	done    map[int64]bool // anchors of fields already closed
}

// field is the answer area after a secret prompt: the prompt's row, from the
// column after the prompt. Text later drawn there (a program that echoes the
// answer after moving the cursor, a TUI that redraws its password field) is
// masked wherever its bytes are in the stream; text drawn on other rows, or
// far to the right on the same row (another tmux pane), is not.
type field struct {
	rule    int
	row     int32
	col     int32 // first column of the answer
	maxCol  int32 // rightmost column masked so far
	gen     uint32
	anchor  int64 // sequence number of the prompt's last token
	next    int64 // sequence number of the next token to scan
	counted bool
}

const (
	// fieldGap is how far right of what a field already covers new text may
	// start and still belong to it (a skipped cell or two, ConPTY's cursor
	// moves in place of spaces).
	fieldGap = 3
	// rowJump is the forward move along a row that ends a line of the text
	// view: a jump to another pane rather than a skipped space.
	rowJump = 3
	// maxFields bounds the open answer fields; the oldest is dropped.
	maxFields = 64
	// Size of the cursor-tracking screen for text outside a recording
	// (command lines, notes).
	textCols, textRows = 512, 8
)

const (
	processAt   = 512 << 10 // process once this many raw bytes are pending
	overlapText = 16 << 10  // text bytes held back for a secret still being written
	contextText = 16 << 10  // emitted text kept for look-behind
	contextRaw  = 2 << 20   // ... but never more raw bytes than this
	maxPending  = 1 << 20   // never hold back more than this, whatever the rules say
)

func newStream(r *Redactor, out func(token, []byte)) *stream {
	return newStreamAt(r, 0, out)
}

func newStreamAt(r *Redactor, base int64, out func(token, []byte)) *stream {
	return newStreamSized(r, base, textCols, textRows, out)
}

// newStreamSized is a stream whose cursor tracking starts on a cols x rows
// screen (the recording's size).
func newStreamSized(r *Redactor, base int64, cols, rows int, out func(token, []byte)) *stream {
	s := &stream{r: r, out: out, base: base, scr: vt.New(cols, rows, 0)}
	s.scr.SetForwarding(false)
	s.z = newTokenizer(base, func(t token) {
		s.place(&t)
		s.toks = append(s.toks, t)
		s.mask = append(s.mask, 0)
	})
	return s
}

// place records where a token lands and whether it breaks the text view's
// line. Dropped tokens never reach a viewer, so they do not move the cursor.
func (s *stream) place(t *token) {
	x, y := s.scr.Cursor()
	t.col, t.row = int32(x), int32(y)
	if t.kind == tkDrop {
		t.gen = s.gen
		return
	}
	b := s.bytesOf(*t)
	s.scr.Feed(b)
	x2, y2 := s.scr.Cursor()
	reset := false
	if t.kind == tkSeq && len(b) >= 2 {
		final := b[len(b)-1]
		switch {
		case b[1] == 'c' && len(b) == 2: // RIS
			reset = true
		case b[1] == '[' && final == 'J':
			t.brk = true // erase in display ends the line it was drawn on
			if p := string(b[2 : len(b)-1]); p == "2" || p == "3" {
				reset = true
			}
		}
	}
	if alt := s.scr.Modes().AltScreen; alt != s.alt {
		s.alt, reset = alt, true
	}
	if reset {
		s.gen++
		t.brk = true
	}
	t.gen = s.gen
	if t.kind == tkSeq || t.kind == tkCtl {
		if y2 != y || x2 > x+rowJump {
			t.brk = true
		}
	}
}

func (s *stream) write(p []byte) {
	s.buf = append(s.buf, p...)
	s.z.feed(p)
	if len(s.toks) > s.ci && s.toks[len(s.toks)-1].end()-s.toks[s.ci].off >= processAt {
		s.process(false)
	}
}

func (s *stream) close() {
	s.z.flush()
	s.process(true)
}

func (s *stream) bytesOf(t token) []byte {
	return s.buf[t.off-s.base : t.end()-s.base]
}

var replacement = []byte(string(utf8.RuneError))

// viewBytes is what a token contributes to the text view. There are two
// views. In the joined view controls contribute nothing, so text a program
// rewrites in place ("s\bsk-..." as zsh echoes a keystroke, or a secret
// typed with a correction) reads as one run. In the split view a carriage
// return is a line break and every other control a space, so a word that
// starts right after one is still a word ("\bsk-" matches). The rules run
// over both and their masks are combined: neither view alone catches both
// cases, and masking too much is the safe direction.
func (s *stream) viewBytes(t token, split bool) []byte {
	if t.brk {
		return []byte{'\n'}
	}
	if split && t.kind == tkCtl {
		if s.buf[t.off-s.base] == '\r' {
			return []byte{'\n'}
		}
		return []byte{' '}
	}
	switch t.kind {
	case tkText:
		if t.bad {
			return replacement
		}
		return s.bytesOf(t)
	case tkTab:
		return []byte{'\t'}
	case tkNewline:
		return []byte{'\n'}
	case tkSeq:
		if t.view != 0 {
			return []byte{t.view}
		}
	}
	return nil
}

// sameAsJoined reports a line [start, end) of the split view that reads the
// same in the joined view: no control inside it or at either boundary (a CR
// right before a line feed does not count).
func (s *stream) sameAsJoined(start, end int) bool {
	isCtl := func(i int) bool {
		k := int(s.viewTok[i])
		if s.toks[k].kind != tkCtl {
			return false
		}
		// CR LF reads the same both ways.
		return !(k+1 < len(s.toks) && s.toks[k+1].kind == tkNewline && s.buf[s.toks[k].off-s.base] == '\r')
	}
	if start > 0 && isCtl(start-1) || end < len(s.view) && isCtl(end) {
		return false
	}
	for i := start; i < end; i++ {
		if isCtl(i) {
			return false
		}
	}
	return true
}

// buildView fills s.view and s.viewTok from all held tokens and returns the
// view offset where the pending (not yet emitted) tokens start.
func (s *stream) buildView(split bool) int {
	s.view, s.viewTok = s.view[:0], s.viewTok[:0]
	pendingView := -1
	for i := range s.toks {
		if i == s.ci {
			pendingView = len(s.view)
		}
		vb := s.viewBytes(s.toks[i], split)
		s.view = append(s.view, vb...)
		for range vb {
			s.viewTok = append(s.viewTok, int32(i))
		}
	}
	if pendingView < 0 {
		pendingView = len(s.view)
	}
	return pendingView
}

func (s *stream) process(eof bool) {
	n := len(s.toks)
	if n == s.ci {
		s.trim()
		return
	}
	// Text view of context + pending.
	pendingView := s.buildView(false)

	// Commit point C (token index).
	c := n
	if !eof {
		c = s.ci
		if cut := len(s.view) - overlapText; cut > pendingView {
			c = int(s.viewTok[cut])
		}
		if raw := s.toks[n-1].end() - s.toks[s.ci].off; raw > maxPending {
			lim := s.toks[n-1].end() - processAt
			for c < n && s.toks[c].off < lim {
				c++
			}
		}
	}

	var ivs []interval
	if len(s.r.rules) > 0 && len(s.view) > 0 {
		ivs = s.r.match(s.view, s.viewTok, nil)
		s.buildView(true)
		// In the split view only lines that differ from the joined view need
		// matching: those holding or bounded by a control.
		ivs = append(ivs, s.r.match(s.view, s.viewTok, s.sameAsJoined)...)
		ivs = dedupe(ivs)
	}
	// A match that began in emitted context: mask through its end.
	for _, iv := range ivs {
		if iv.a < s.ci && iv.b >= c {
			c = iv.b + 1
		}
	}
	if c > n {
		c = n
	}
	// A match that begins in the pending part and is cut by C waits whole
	// for the next round, unless that would hold back too much.
	if !eof {
		for changed := true; changed; {
			changed = false
			for _, iv := range ivs {
				if iv.a >= s.ci && iv.a < c && iv.b >= c {
					if s.toks[n-1].end()-s.toks[iv.a].off < maxPending {
						c = iv.a
						changed = true
					}
				}
			}
		}
	}
	// Masks: every match marks its pending tokens (marks on tokens not yet
	// emitted persist into the next round); a match is counted once, in the
	// round its first token is emitted.
	for _, iv := range ivs {
		a := iv.a
		if a < s.ci {
			a = s.ci
		}
		rule := s.r.rules[iv.rule]
		for i := a; i <= iv.b && i < n; i++ {
			if s.toks[i].kind == tkText {
				s.mask[i] = rule.fill
			}
		}
		if iv.a >= s.ci && iv.a < c && iv.a <= iv.b {
			s.r.Counts[rule.Name]++
		}
	}
	s.openFields(ivs)
	s.scanFields()

	var fillBuf []byte
	for i := s.ci; i < c; i++ {
		t := s.toks[i]
		switch {
		case t.kind == tkDrop:
			s.r.Dropped++
			s.out(t, nil)
		case t.kind == tkText && s.mask[i] != 0:
			fillBuf = fillBuf[:0]
			for k := 0; k < int(t.w); k++ {
				fillBuf = append(fillBuf, s.mask[i])
			}
			s.out(t, fillBuf)
		case t.kind == tkText && t.bad:
			s.out(t, replacement)
		default:
			s.out(t, s.bytesOf(t))
		}
	}
	s.ci = c
	s.trim()
}

// openFields starts an answer field for every secret-prompt match not seen
// before.
func (s *stream) openFields(ivs []interval) {
	for _, iv := range ivs {
		if iv.anchor < 0 || iv.anchor >= len(s.toks) {
			continue
		}
		seq := s.seqBase + int64(iv.anchor)
		if s.done[seq] {
			continue
		}
		known := false
		for _, f := range s.fields {
			if f.anchor == seq {
				known = true
				break
			}
		}
		if known {
			continue
		}
		t := s.toks[iv.anchor]
		w := int32(1)
		if t.kind == tkText {
			w = int32(t.w)
		}
		col := t.col + w
		if len(s.fields) >= maxFields {
			s.closeField(0)
		}
		s.fields = append(s.fields, field{rule: iv.rule, row: t.row, col: col, maxCol: col - 1,
			gen: t.gen, anchor: seq, next: seq + 1})
	}
}

func (s *stream) closeField(i int) {
	if s.done == nil {
		s.done = map[int64]bool{}
	}
	s.done[s.fields[i].anchor] = true
	s.fields = append(s.fields[:i], s.fields[i+1:]...)
}

// scanFields masks what each open field covers among the held tokens. A
// field ends when its row is left by a line feed, when its row is redrawn
// from before the answer's column (a new prompt there opens a new field),
// or when the screen is cleared, reset or switched.
func (s *stream) scanFields() {
	for fi := 0; fi < len(s.fields); fi++ {
		f := &s.fields[fi]
		closed := false
		i := int(f.next - s.seqBase)
		if i < 0 {
			i = 0
		}
		for ; i < len(s.toks) && !closed; i++ {
			t := s.toks[i]
			switch {
			case t.kind == tkDrop:
			case t.gen != f.gen:
				closed = true
			case t.kind == tkNewline && t.row == f.row:
				closed = true
			case t.kind == tkText && t.row == f.row:
				if t.col < f.col {
					closed = true
					break
				}
				if t.col <= f.maxCol+1+fieldGap {
					if s.mask[i] == 0 && i >= s.ci {
						s.mask[i] = s.r.rules[f.rule].fill
						if !f.counted {
							f.counted = true
							s.r.Counts[s.r.rules[f.rule].Name]++
						}
					}
					if end := t.col + int32(t.w) - 1; end > f.maxCol {
						f.maxCol = end
					}
				}
			}
		}
		f.next = s.seqBase + int64(i)
		if closed {
			s.closeField(fi)
			fi--
		}
	}
}

// trim drops context beyond the look-behind window and the raw bytes nothing
// refers to any more.
func (s *stream) trim() {
	keep := s.ci
	text := 0
	for keep > 0 && text < contextText && s.toks[s.ci-1].end()-s.toks[keep-1].off <= contextRaw {
		keep--
		if s.toks[keep].kind == tkText {
			text += int(s.toks[keep].n)
		}
	}
	if keep > 0 {
		s.seqBase += int64(keep)
		for seq := range s.done {
			if seq < s.seqBase {
				delete(s.done, seq)
			}
		}
		s.toks = append(s.toks[:0], s.toks[keep:]...)
		s.mask = append(s.mask[:0], s.mask[keep:]...)
		s.ci -= keep
	}
	newBase := s.z.start
	if len(s.toks) > 0 && s.toks[0].off < newBase {
		newBase = s.toks[0].off
	}
	if d := newBase - s.base; d > 0 {
		s.buf = append(s.buf[:0], s.buf[d:]...)
		s.base = newBase
	}
}
