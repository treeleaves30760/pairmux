//go:build integration

package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/journal"
)

// TestExportRedactsRealSession exports a real session, live and after kill,
// in both formats, and greps the raw bytes of every file for the secrets it
// contained: a token printed by a command, the echoed answer to a prompt that
// echoes, the answer to a getpass-style prompt (never echoed, so never in the
// journal), a token in a note, and the home directory.
func TestExportRedactsRealSession(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")

	const (
		token    = "ghp_Q1w2E3r4T5y6U7i8O9p0A1s2D3f4G5h6J7k8"
		echoed   = "tok-typed-answer-0451"
		hidden   = "hunter2-never-echoed"
		noteTok  = "sk-noteSECRETabcdefghij123456"
		bareWord = "plain-visible-marker"
	)
	if env, _ := pmx(t, e, "run", "t1", "echo "+bareWord+"; echo token="+token+"; echo home=$HOME", "--timeout", "10s"); env.Status != "done" {
		t.Fatalf("run: %+v", env)
	}
	// A prompt that echoes: the answer lands in raw.log.
	env, _ := pmx(t, e, "run", "t1", "read -r -p 'Enter API token: ' x; echo got-${#x}", "--timeout", "8s")
	if env.Status != "awaiting-input" {
		t.Fatalf("echo prompt: %+v", env)
	}
	pmx(t, e, "send", "t1", "--text", echoed, "--enter")
	waitStatus(t, e, "t1", "idle", 10*time.Second)
	// A getpass-style prompt: echo off.
	env, _ = pmx(t, e, "run", "t1", "read -r -s -p 'Password: ' p; echo; echo len-${#p}", "--timeout", "8s")
	if env.Status != "awaiting-input" {
		t.Fatalf("password prompt: %+v", env)
	}
	pmx(t, e, "send", "t1", "--text", hidden, "--enter")
	waitStatus(t, e, "t1", "idle", 10*time.Second)
	pmx(t, e, "note", "t1", "use "+noteTok)

	dir := t.TempDir()
	check := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{token, "Q1w2E3", echoed, hidden, noteTok, "noteSECRET", e.home} {
			if bytes.Contains(b, []byte(s)) {
				t.Errorf("%s contains secret %q", filepath.Base(path), s)
			}
		}
		if !bytes.Contains(b, []byte(bareWord)) {
			t.Errorf("%s lost ordinary output", filepath.Base(path))
		}
		if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v", filepath.Base(path), fi.Mode().Perm())
		}
		return b
	}

	castPath := filepath.Join(dir, "live.cast")
	env, code := pmx(t, e, "export", "t1", "--cast", "-o", castPath)
	if code != 0 || env.Export == nil {
		t.Fatalf("export cast: %d %+v", code, env)
	}
	cast := check(castPath)
	// The note was left after the last output: it must be in the replay,
	// masked (check above), not dropped.
	if !bytes.Contains(cast, []byte(`"m", "note: use `)) {
		t.Errorf("closing note missing from the cast")
	}
	if !strings.HasPrefix(string(cast), `{"version":2,`) {
		t.Errorf("cast header: %.80q", cast)
	}
	wantTiming := "reconstructed"
	if builtinIT() {
		wantTiming = "recorded"
	}
	if env.Export.Timing != wantTiming {
		t.Errorf("timing %q, want %q", env.Export.Timing, wantTiming)
	}
	if env.Export.Masked["github-token"] == 0 || env.Export.Masked["secret-prompt"] == 0 || env.Export.Masked["identity-home"] == 0 {
		t.Errorf("masked %v", env.Export.Masked)
	}
	if !strings.Contains(strings.Join(env.Next, " "), "best-effort") {
		t.Errorf("next %v", env.Next)
	}

	pmx(t, e, "kill", "t1")
	htmlPath := filepath.Join(dir, "dead.html")
	if env, code = pmx(t, e, "export", "t1", "--html", "-o", htmlPath); code != 0 {
		t.Fatalf("export html after kill: %d %+v", code, env)
	}
	page := check(htmlPath)
	if !bytes.Contains(page, []byte(`"label":"use `)) {
		t.Errorf("closing note missing from the HTML")
	}
	if !bytes.Contains(page, []byte(`id="replay-data"`)) {
		t.Error("no replay data in page")
	}
	t.Logf("cast %d bytes, html %d bytes, journal %d bytes, timing %s",
		len(cast), len(page), env.Export.ToOffset, env.Export.Timing)
}

// TestTimingSidecarFollowsItsJournal: raw.timing lives and dies with its
// raw.log. kill keeps both; reusing the name archives both into .prev and the
// new terminal starts a sidecar of its own that matches its own raw.log;
// prune removes both. tmux terminals never have one.
func TestTimingSidecarFollowsItsJournal(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")
	pmx(t, e, "run", "t1", "echo first-life", "--timeout", "10s")
	pmx1(t, e, "kill", "t1")
	dir := terminalStatePath(e, "t1")
	sidecar := filepath.Join(dir, "raw.timing")
	_, err := os.Stat(sidecar)
	if !builtinIT() {
		if err == nil {
			t.Fatal("tmux terminal has a raw.timing")
		}
		return
	}
	if err != nil {
		t.Fatalf("killed terminal lost raw.timing: %v", err)
	}
	old, _ := os.ReadFile(sidecar)

	pmx1(t, e, "new", "--name", "t1")
	pmx(t, e, "run", "t1", "echo second-life", "--timeout", "10s")
	if b, err := os.ReadFile(filepath.Join(dir+".prev", "raw.timing")); err != nil || !bytes.Equal(b, old) {
		t.Fatalf("sidecar not archived with its raw.log: %v", err)
	}
	recs, err := journal.ReadTiming(dir)
	if err != nil || len(recs) == 0 {
		t.Fatalf("new terminal has no sidecar of its own: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "raw.log"))
	if recs[0].Offset != 0 {
		t.Errorf("new sidecar starts at %d, want 0", recs[0].Offset)
	}
	for _, r := range recs {
		if r.Offset > int64(len(raw)) {
			t.Fatalf("new sidecar record %+v beyond its raw.log (%d bytes)", r, len(raw))
		}
	}
	env, _ := pmx(t, e, "export", "t1", "--cast", "-o", filepath.Join(t.TempDir(), "x.cast"))
	if env.Export == nil || env.Export.Timing != "recorded" {
		t.Fatalf("export of the reused name: %+v", env)
	}

	pmx1(t, e, "kill", "t1")
	pmx1(t, e, "prune", "t1")
	for _, p := range []string{dir, dir + ".prev"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("prune left %s", p)
		}
	}
}
