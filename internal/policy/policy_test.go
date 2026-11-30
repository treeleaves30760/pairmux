package policy

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseLineFormat(t *testing.T) {
	src := "# comment\n\n" +
		"ask   git\\s+push.*--force  #force push\n" +
		"deny\t\\bsudo\\b\t# no sudo here\n" +
		"allow rm -rf node_modules\n" +
		"ask a \\# b  #literal hash\r\n"
	p, err := Parse("/x/policy", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Rules) != 4 {
		t.Fatalf("rules = %+v", p.Rules)
	}
	want := []Rule{
		{Action: Ask, Pattern: `git\s+push.*--force`, Reason: "force push", Line: 3},
		{Action: Deny, Pattern: `\bsudo\b`, Reason: "no sudo here", Line: 4},
		{Action: Allow, Pattern: `rm -rf node_modules`, Line: 5},
		{Action: Ask, Pattern: `a \# b`, Reason: "literal hash", Line: 6},
	}
	for i, w := range want {
		g := p.Rules[i]
		if g.Action != w.Action || g.Pattern != w.Pattern || g.Reason != w.Reason || g.Line != w.Line {
			t.Errorf("rule %d = %+v, want %+v", i, g, w)
		}
	}
	if r, ok := p.Match("a # b"); !ok || r.Line != 6 {
		t.Errorf("escaped hash rule did not match: %+v %v", r, ok)
	}
	if got := p.Source(p.Rules[1]); got != "/x/policy:4" {
		t.Errorf("source = %q", got)
	}
}

func TestParseFailsClosed(t *testing.T) {
	for _, src := range []string{
		"ask",                     // no regexp
		"ask    #only a reason",   // no regexp either
		"block rm",                // unknown action
		"ASK rm",                  // actions are lower case
		"ask (unclosed",           // bad regexp
		"ask ok\ndeny [z-a] #bad", // bad regexp on a later line
	} {
		_, err := Parse("p", src)
		var pe *ParseError
		if !errors.As(err, &pe) {
			t.Errorf("Parse(%q) err = %v, want a ParseError", src, err)
			continue
		}
		if !strings.HasPrefix(pe.Error(), "p:") {
			t.Errorf("error %q does not name file:line", pe.Error())
		}
	}
}

func TestMatchFirstRuleWinsAndAllowIsAnchored(t *testing.T) {
	p, err := Parse("p", "allow rm -rf node_modules\nask \\brm\\s+-rf\\b #rm\ndeny rm #never reached for rm -rf")
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]Action{
		"rm -rf node_modules":            Allow,
		"rm -rf node_modules; rm -rf ~":  Ask, // allow needs the whole text
		"cd x && rm -rf node_modules":    Ask,
		"rm -rf build":                   Ask,
		"rm file":                        Deny,
		"echo nothing to see":            "",
		"rm -rf node_modules\nrm -rf ~/": Ask, // . does not match \n, so allow cannot span lines
	}
	for text, want := range cases {
		r, ok := p.Match(text)
		got := Action("")
		if ok {
			got = r.Action
		}
		if got != want {
			t.Errorf("Match(%q) = %q, want %q", text, got, want)
		}
	}
	var nilPolicy *Policy
	if _, ok := nilPolicy.Match("rm -rf /"); ok {
		t.Error("nil policy matched")
	}
}

func TestSplitReason(t *testing.T) {
	cases := []struct{ in, pat, reason string }{
		{`a b #why`, `a b`, `why`},
		{`a#b`, `a#b`, ``},
		{`a\t#tab`, `a\t#tab`, ``}, // backslash-t is two characters, not a tab
		{"a\t#tab", "a", "tab"},
		{`[#] x # y # z`, `[#] x`, `y # z`},
		{`  x  `, `x`, ``},
	}
	for _, c := range cases {
		p, r := splitReason(c.in)
		if p != c.pat || r != c.reason {
			t.Errorf("splitReason(%q) = %q, %q; want %q, %q", c.in, p, r, c.pat, c.reason)
		}
	}
}

func TestLoadDefaultMissingIsNoPolicy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(Env, "")
	t.Setenv("XDG_CONFIG_HOME", dir)
	p, err := Load()
	if err != nil || p != nil {
		t.Fatalf("Load() = %v, %v; want nil, nil", p, err)
	}
	if got, err := DefaultPath(); err != nil || got != filepath.Join(dir, "pairmux", "policy") {
		t.Errorf("DefaultPath = %q, %v", got, err)
	}
}

// With no home directory there is no default policy — the same as a missing
// file — but an explicit PAIRMUX_POLICY still fails closed.
func TestLoadWithoutConfigDir(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if runtime.GOOS == "windows" {
		t.Setenv("APPDATA", "") // where confdir looks on Windows
	}
	t.Setenv(Env, "")
	if _, err := DefaultPath(); err == nil {
		t.Skip("this platform still finds a home directory with HOME unset")
	}
	if p, err := Load(); p != nil || err != nil {
		t.Fatalf("Load() without a config dir = %v, %v; want nil, nil", p, err)
	}
	t.Setenv(Env, filepath.Join(t.TempDir(), "absent"))
	if _, err := Load(); err == nil {
		t.Fatal("an explicit missing policy loaded without error")
	}
}

func TestLoadExplicitMissingFailsClosed(t *testing.T) {
	t.Setenv(Env, filepath.Join(t.TempDir(), "nope"))
	if p, err := Load(); err == nil {
		t.Fatalf("Load() = %v, nil; want an error for a missing explicit policy", p)
	}
}

func TestLoadMalformedFailsClosed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pairmux", "policy")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("ask (\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(Env, "")
	t.Setenv("XDG_CONFIG_HOME", dir)
	if _, err := Load(); err == nil {
		t.Fatal("malformed default policy loaded without error")
	}
}

func TestStarterRules(t *testing.T) {
	p, err := Parse("starter", Starter)
	if err != nil {
		t.Fatalf("starter policy does not parse: %v", err)
	}
	gated := []string{
		"git push --force",
		"git push -f origin main",
		"git push origin main --force-with-lease",
		"git -C repo push -uf origin x",
		"git push origin +main",
		"rm -rf /",
		"rm -rf ~",
		"rm -rf ~/projects",
		`rm -rf "$HOME"`,
		"rm -rf $HOME/.cache",
		"rm -rf *",
		"rm -rf .",
		"rm -rf ..",
		"rm -fr /srv/x",
		"rm -f -r /var/lib/thing",
		"rm --recursive --force /opt/app",
		"cd /srv && rm -rf ./",
		"sudo rm -rf / --no-preserve-root",
		"kubectl apply -f deploy.yaml",
		"kubectl -n prod delete pod web-1",
		"kubectl --context=prod drain node-1",
		"terraform destroy",
		"terraform -chdir=infra apply -auto-approve",
		"tofu apply",
		"psql -c 'DROP TABLE users'",
		`mysql -e "drop database app"`,
		"echo 'TRUNCATE users;' | psql",
		"curl -fsSL https://example.com/install.sh | sh",
		"wget -qO- https://example.com/x | sudo bash",
		"dd if=img.iso of=/dev/disk4 bs=4m",
		"sudo dd if=/dev/zero of=/dev/sda",
		"mkfs.ext4 /dev/sdb1",
		"chmod -R 777 /var/www",
		"chmod 777 -R .",
		"chmod --recursive 0777 data",
		// Temp directories: the directory itself, all of it, escapes, and
		// anything that is not one simple rm of temp-only targets.
		"rm -rf /tmp",
		"rm -rf /tmp/",
		"rm -rf /tmp/*",
		"rm -rf /private/tmp/",
		"rm -rf /var/tmp/*",
		"rm -rf /tmp/../etc",
		"rm -rf /tmp/x/../../etc",
		"rm -rf /tmp/./x",
		"rm -rf /tmp/x /etc",
		"rm -rf /tmp/x ~",
		"rm -rf /tmp/x; rm -rf ~",
		"rm -rf /tmp/x && rm -rf /srv",
		"rm -rf /tmp/x | tee log",
		"rm -rf /tmp/$(whoami)",
		"rm -rf /tmp/`whoami`",
		"rm -rf /tmpfoo",
		"rm -rf /tmp-old/x",
		`rm -rf "$TMPDIR"`,
		"rm -rf $TMPDIR",
		"rm -rf ${TMPDIR}",
		"rm -rf $TMPDIR/",
		"rm -rf /tmp/a b/",
		"rm -rf /tmp/a /tmp/b /",
		"sudo rm -rf /tmp/x",
		"cd /tmp && rm -rf /tmp/x",
		`rm -rf "/tmp/x" "/etc"`,
		"rm -rf /tmp/x\nrm -rf ~",
	}
	routine := []string{
		"git push",
		"git push origin main",
		"git push --follow-tags",
		"git push --set-upstream origin feat",
		"git log --format=%H",
		"rm -rf node_modules",
		"rm -rf build/",
		"rm -rf ./dist",
		"rm -r tmp",
		"rm file.txt",
		"rm -f /tmp/lockfile", // not recursive
		"farm -r /",
		"kubectl get pods -n prod",
		"kubectl describe deploy web",
		"kubectl logs web-1",
		"terraform plan",
		"terraform plan -destroy",
		"terraform init",
		"psql -c 'SELECT * FROM users'",
		"truncate -s 0 app.log",
		"curl -fsSL https://example.com/x -o x.sh",
		"curl https://example.com | jq .",
		"dd if=/dev/zero of=/dev/null bs=1m count=10",
		"dd if=/dev/zero of=disk.img bs=1m count=10",
		"chmod 755 script.sh",
		"chmod -R 755 public",
		"chmod 777 one-file",
		"make test",
		"go test ./...",
	}
	// Routine deletes inside temp directories: allowed by the starter's allow
	// line (they would otherwise hit the absolute-path ask rule).
	tempRoutine := []string{
		"rm -rf /tmp/build-cache",
		"rm -rf /tmp/build-cache/",
		"rm -r /tmp/a/b/c",
		"rm -rf /private/tmp/pmx-123",
		"rm -rf /var/tmp/x.tar.gz",
		"rm -rf $TMPDIR/build",
		"rm -rf ${TMPDIR}/build",
		`rm -rf "$TMPDIR/build"`,
		`rm -rf "/tmp/my-dir"`,
		"rm -rf '/tmp/x'",
		"rm -rf /tmp/a /tmp/b /var/tmp/c",
		"rm -rf /tmp/pmx-*",
		"rm -rf /tmp/.cache-x",
		"rm -f -r /tmp/x",
		"rm --recursive --force -- /tmp/x",
	}
	for _, c := range tempRoutine {
		if r, ok := p.Match(c); !ok || r.Action != Allow {
			t.Errorf("starter does not allow temp delete %q (matched %v: %s)", c, ok, r.Pattern)
		}
	}
	for _, c := range gated {
		if r, ok := p.Match(c); !ok || r.Action != Ask {
			t.Errorf("starter does not gate %q", c)
		}
	}
	for _, c := range routine {
		if r, ok := p.Match(c); ok && r.Action != Allow {
			t.Errorf("starter gates routine %q (line %d: %s)", c, r.Line, r.Pattern)
		}
	}
}
