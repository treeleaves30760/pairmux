package export

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

var testIdentity = Identity{Home: "/home/alice", User: "alice", Host: "devbox.example.com"}

func redactChunks(t *testing.T, opts RedactOptions, chunks ...[]byte) (string, *Redactor) {
	t.Helper()
	r := NewRedactor(opts)
	var out []byte
	st := newStream(r, func(_ token, d []byte) { out = append(out, d...) })
	for _, c := range chunks {
		st.write(c)
	}
	st.close()
	return string(out), r
}

func redactAll(t *testing.T, s string) (string, *Redactor) {
	t.Helper()
	return redactChunks(t, RedactOptions{Identity: testIdentity}, []byte(s))
}

// lineWidths is the display width of each line of a stream, as the
// tokenizer counts it (escape sequences are zero width).
func lineWidths(s string) []int {
	ws := []int{0}
	for _, tk := range tokenize([]byte(s)) {
		switch tk.kind {
		case tkText:
			ws[len(ws)-1] += int(tk.w)
		case tkTab:
			ws[len(ws)-1]++
		case tkNewline:
			ws = append(ws, 0)
		}
	}
	return ws
}

// dropOnly is s with only the sequences export always drops removed, which
// is what redaction's output must match in layout.
func dropOnly(t *testing.T, s string) string {
	out, _ := redactChunks(t, RedactOptions{Disabled: true}, []byte(s))
	return out
}

func TestSecretPromptCaptureGroupsMaskAnswer(t *testing.T) {
	for _, pattern := range []string{`(Vault) unlock:`, `(?P<name>Vault) (un(lock)):`, `(Other:)|Vault unlock:`} {
		t.Setenv("PAIRMUX_SECRET_PROMPT_RE", pattern)
		got, r := redactChunks(t, RedactOptions{Identity: testIdentity}, []byte("Vault unlock: abc"), []byte("def\nnext"))
		if got != "Vault unlock: ******\nnext" || r.Counts["secret-prompt-env"] != 1 {
			t.Errorf("%s: got %q, counts %v", pattern, got, r.Counts)
		}
	}
}

func TestRulesMaskAndKeepWidth(t *testing.T) {
	cases := []struct {
		name, in, secret, rule string
	}{
		{"aws", "key AKIAIOSFODNN7EXAMPLE here", "AKIAIOSFODNN7EXAMPLE", "aws-access-key"},
		{"ghp", "GH=ghp_aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW3xY5 ok", "ghp_aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW3xY5", "github-token"},
		{"ghp-partial", "$ echo ghp_aB3d", "ghp_aB3d", "github-token"},
		{"fine-grained", "github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrstuvwxyz", "github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrstuvwxyz", "github-token"},
		{"sk", "OPENAI sk-proj-abcdefghijklmnop1234 x", "sk-proj-abcdefghijklmnop1234", "sk-key"},
		{"sk-ant", "k=sk-ant-api03-abcdefghijklmnopqrstuv", "sk-ant-api03-abcdefghijklmnopqrstuv", "sk-key"},
		{"slack", "xoxb-123456789012-abcdefABCDEF", "xoxb-123456789012-abcdefABCDEF", "slack-token"},
		{"jwt", "tok eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U end",
			"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U", "jwt"},
		{"authz", "Authorization: Bearer abc.def-123456789", "abc.def-123456789", "authorization"},
		{"bearer", "curl -H 'x: Bearer QWERTYUIOP12345'", "QWERTYUIOP12345", "bearer"},
		{"url", "git clone https://bob:hunter2@git.example.com/r.git", "bob:hunter2", "url-credentials"},
		{"assign", "DB_PASSWORD=s3cr3t-value; next", "s3cr3t-value", "assignment"},
		{"yaml", "  client_secret: \"zz9-plural-z-alpha\"", "zz9-plural-z-alpha", "assignment"},
		{"flag", "mysql --password hunter22 -h db", "hunter22", "flag-secret"},
		{"prompt", "Enter API key: my-typed-answer\r\nnext line", "my-typed-answer", "secret-prompt"},
		{"prompt-cjk", "密碼：hunter2\n", "hunter2", "secret-prompt"},
		{"stripe", "sk_live_abcdefghijklmnop", "sk_live_abcdefghijklmnop", "stripe-key"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, r := redactAll(t, c.in)
			if strings.Contains(out, c.secret) {
				t.Fatalf("secret survived: %q", out)
			}
			if r.Counts[c.rule] == 0 {
				t.Errorf("rule %s did not count: %v", c.rule, r.Counts)
			}
			if got, want := lineWidths(out), lineWidths(dropOnly(t, c.in)); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("width changed: %v -> %v (%q)", want, got, out)
			}
		})
	}
}

func TestPEMBlockMaskedAcrossLinesAndWindows(t *testing.T) {
	body := strings.Repeat("MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7\r\n", 40)
	pem := "-----BEGIN RSA PRIVATE KEY-----\r\n" + body + "-----END RSA PRIVATE KEY-----\r\n"
	filler := strings.Repeat("ordinary output line\r\n", 7000) // ~150 KiB: forces several windows
	in := filler + pem + "after\r\n"
	// Feed in 1000-byte writes so the block spans process() rounds.
	var chunks [][]byte
	for s := []byte(in); len(s) > 0; {
		k := 1000
		if k > len(s) {
			k = len(s)
		}
		chunks = append(chunks, s[:k])
		s = s[k:]
	}
	out, r := redactChunks(t, RedactOptions{}, chunks...)
	if strings.Contains(out, "MIIEvQ") || strings.Contains(out, "BEGIN RSA") {
		t.Fatal("PEM body survived")
	}
	if !strings.Contains(out, "after") || r.Counts["pem-private-key"] != 1 {
		t.Fatalf("counts %v", r.Counts)
	}
	if strings.Count(out, "\n") != strings.Count(in, "\n") {
		t.Fatal("line structure changed")
	}
}

// A secret split across two writes, at every possible split point, and with
// colour codes inside it, is still masked.
func TestSecretSplitAndInterleaved(t *testing.T) {
	secret := "ghp_aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW3xY5"
	inter := "ghp_aB3d\x1b[1m" + "E5fG7hI9jK1lM3\x1b[0;32mnO5pQ7rS9tU1vW3xY5"
	for _, in := range []string{"x " + secret + " y\r\n", "x " + inter + " y\r\n", "export T=\x1b[4m" + "hunter2-is-long\x1b[24m\r\n"} {
		for i := 0; i <= len(in); i++ {
			out, _ := redactChunks(t, RedactOptions{Extra: mustUser(t, `hunter2-is-long`)}, []byte(in[:i]), []byte(in[i:]))
			plain := stripSeq(out)
			if strings.Contains(plain, "aB3d") || strings.Contains(plain, "xY5") || strings.Contains(plain, "hunter") {
				t.Fatalf("split at %d leaked: %q", i, out)
			}
		}
	}
}

// A secret straddling the redactor's internal commit point (deep in a long
// stream) is masked whatever its position.
func TestSecretAtWindowBoundaries(t *testing.T) {
	secret := "ghp_ZYXWVUTSRQPONMLKJIHGFEDCBAzyxwvutsrq"
	for _, pre := range []int{processAt - 30, processAt - 5, processAt, processAt + 7, processAt - overlapText, 2*processAt - overlapText + 3} {
		in := strings.Repeat("a", pre) + " " + secret + " tail"
		var chunks [][]byte
		for s := []byte(in); len(s) > 0; {
			k := 4093
			if k > len(s) {
				k = len(s)
			}
			chunks = append(chunks, s[:k])
			s = s[k:]
		}
		out, r := redactChunks(t, RedactOptions{}, chunks...)
		if strings.Contains(out, "ZYXW") || strings.Contains(out, "tsrq") {
			t.Fatalf("prefix %d leaked", pre)
		}
		if len(out) != len(in) || r.Counts["github-token"] != 1 {
			t.Fatalf("prefix %d: len %d/%d counts %v", pre, len(out), len(in), r.Counts)
		}
	}
}

func TestLookBehindContext(t *testing.T) {
	// "Authorization: Bearer" is emitted (forced out by the pending-size bound
	// while a program writes nothing but escape sequences), and the token only
	// arrives afterwards: the kept context must still mask it.
	head := "Authorization: Bearer " + strings.Repeat("\x1b[0m", (maxPending+processAt)/4)
	out, r := redactChunks(t, RedactOptions{}, []byte(head), []byte("zzSECRETtokenVALUE99 end"))
	if strings.Contains(out, "SECRET") || !strings.HasSuffix(out, " end") || r.Counts["authorization"] == 0 {
		t.Fatalf("token after a long escape run leaked (counts %v)", r.Counts)
	}
}

func TestZshKeystrokeEchoIsMasked(t *testing.T) {
	// zsh echoes a typed line as first char, backspace, whole line.
	in := "% s\bsk-secretvalue1234567890abcd\r\n"
	out, _ := redactAll(t, in)
	if strings.Contains(out, "secretvalue") {
		t.Fatalf("leaked: %q", out)
	}
}

func TestIdentityMasking(t *testing.T) {
	in := "alice@devbox:~$ ls /home/alice/src\r\nowner: alice  host devbox.example.com\r\nmalice and alicex stay\r\n"
	out, r := redactAll(t, in)
	for _, leak := range []string{"/home/alice", "alice@", "devbox", " alice "} {
		if strings.Contains(out, leak) {
			t.Errorf("leaked %q: %q", leak, out)
		}
	}
	if !strings.Contains(out, "malice and alicex stay") {
		t.Errorf("masked inside words: %q", out)
	}
	if r.Counts["identity-home"] == 0 || r.Counts["identity-user"] == 0 || r.Counts["identity-host"] == 0 {
		t.Errorf("counts %v", r.Counts)
	}
	if !strings.Contains(out, "#####") {
		t.Error("identity fill is #")
	}
	kept, _ := redactChunks(t, RedactOptions{Identity: testIdentity, KeepIdentity: true}, []byte(in))
	if kept != in {
		t.Errorf("--keep-identity changed output: %q", kept)
	}
}

func TestNoRedactStillDropsSequences(t *testing.T) {
	in := "ghp_aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW3xY5\x1b]52;c;aGk=\x07"
	out, r := redactChunks(t, RedactOptions{Disabled: true}, []byte(in))
	if out != "ghp_aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW3xY5" || r.Dropped != 1 || r.Enabled() {
		t.Fatalf("%q dropped=%d", out, r.Dropped)
	}
}

func TestWidePreserved(t *testing.T) {
	in := "密碼：日本語の秘密\n"
	out, _ := redactAll(t, in)
	if strings.Contains(out, "日本") {
		t.Fatalf("leaked %q", out)
	}
	if fmt.Sprint(lineWidths(out)) != fmt.Sprint(lineWidths(in)) {
		t.Fatalf("width %v -> %v", lineWidths(in), lineWidths(out))
	}
}

func TestRedactText(t *testing.T) {
	r := NewRedactor(RedactOptions{Identity: testIdentity})
	got := r.RedactText("export GITHUB_TOKEN=ghp_abcdef123456 \x1b[31m/home/alice\n")
	if strings.Contains(got, "ghp_") || strings.Contains(got, "alice") || strings.ContainsAny(got, "\x1b\n") {
		t.Fatalf("%q", got)
	}
}

func TestUserRules(t *testing.T) {
	rules, err := UserRules([]string{`acme_[0-9]{6}`, `id=(\d+)`})
	if err != nil {
		t.Fatal(err)
	}
	out, r := redactChunks(t, RedactOptions{Extra: rules, KeepIdentity: true}, []byte("acme_123456 id=42 x"))
	if out != "*********** id=** x" {
		t.Fatalf("%q", out)
	}
	if r.Counts["redact#1"] != 1 || r.Counts["redact#2"] != 1 {
		t.Fatalf("%v", r.Counts)
	}
	if _, err := UserRules([]string{"("}); err == nil {
		t.Fatal("bad pattern accepted")
	}
}

func mustUser(t *testing.T, p ...string) []Rule {
	t.Helper()
	r, err := UserRules(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// stripSeq removes escape sequences, for leak checks on the visible text.
func stripSeq(s string) string {
	var b bytes.Buffer
	data := []byte(s)
	for _, tk := range tokenize(data) {
		if tk.kind == tkText || tk.kind == tkNewline || tk.kind == tkTab {
			b.Write(data[tk.off:tk.end()])
		}
	}
	return b.String()
}
