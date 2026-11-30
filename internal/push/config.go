package push

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/confdir"
)

// Environment variables. Either one being set makes the environment the whole
// configuration: the file is then not read at all, so what an agent's process
// was given is exactly what it uses.
const (
	// EnvTargets holds whitespace-separated HTTP target specs, or "off" to
	// disable off-desk delivery entirely (the file included).
	EnvTargets = "PAIRMUX_NOTIFY"
	// EnvCmd holds one command line for the command hook.
	EnvCmd = "PAIRMUX_NOTIFY_CMD"
)

// Config sources, as Config.Source reports them.
const (
	SourceEnv  = "env"
	SourceFile = "file"
	SourceOff  = "off"
	SourceNone = "none"
)

// Config is the off-desk delivery configuration in effect.
type Config struct {
	// Source is where Targets came from: env, file, off (PAIRMUX_NOTIFY=off),
	// or none (nothing configured).
	Source string
	// Path is the config file's location, whether or not it exists or was
	// used.
	Path string
	// Targets are the valid targets, in configuration order.
	Targets []Target
	// Problems describe entries that were skipped. They never quote an entry.
	Problems []string
}

// ConfigPath is the config file: notify.conf in the pairmux user config
// directory (see confdir.Dir). It is a credentials file of its own, never
// merged with configuration meant to be shared.
func ConfigPath() (string, error) {
	d, err := confdir.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "notify.conf"), nil
}

// Load resolves the configuration in effect for this process.
func Load() Config {
	path, _ := ConfigPath()
	return load(os.Getenv, path)
}

// load is Load with its inputs injected. Precedence: the environment, when
// either variable is set, replaces the file; PAIRMUX_NOTIFY=off disables both.
func load(getenv func(string) string, path string) Config {
	cfg := Config{Source: SourceNone, Path: path}
	envTargets := strings.TrimSpace(getenv(EnvTargets))
	envCmd := strings.TrimSpace(getenv(EnvCmd))
	if strings.EqualFold(envTargets, "off") {
		cfg.Source = SourceOff
		return cfg
	}
	if envTargets != "" || envCmd != "" {
		cfg.Source = SourceEnv
		for i, spec := range strings.Fields(envTargets) {
			t, err := ParseTarget(spec)
			if err != nil {
				cfg.Problems = append(cfg.Problems, fmt.Sprintf("%s entry %d: %v", EnvTargets, i+1, err))
				continue
			}
			cfg.Targets = append(cfg.Targets, t)
		}
		if envCmd != "" {
			cfg.Targets = append(cfg.Targets, Target{Kind: KindCmd, Cmd: envCmd})
		}
		return cfg
	}
	if path == "" {
		return cfg
	}
	f, err := os.Open(path)
	if err != nil {
		if !os.IsNotExist(err) {
			cfg.Problems = append(cfg.Problems, "cannot read "+path+": "+err.Error())
		}
		return cfg
	}
	defer f.Close()
	targets, problems := ParseFile(f)
	cfg.Targets, cfg.Problems = targets, problems
	if len(targets) > 0 || len(problems) > 0 {
		cfg.Source = SourceFile
	}
	return cfg
}

// ParseFile reads the config file format: one target spec per line (see
// ParseTarget), blank lines and lines starting with # ignored. A bad line is
// skipped and reported by number only.
func ParseFile(r io.Reader) (targets []Target, problems []string) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		t, err := ParseTarget(line)
		if err != nil {
			problems = append(problems, fmt.Sprintf("line %d: %v", n, err))
			continue
		}
		targets = append(targets, t)
	}
	if err := sc.Err(); err != nil {
		problems = append(problems, fmt.Sprintf("after line %d: %v", n, err))
	}
	return targets, problems
}

// fileHeader starts a config file AppendTarget creates.
const fileHeader = `# pairmux off-desk notifications for "pairmux wait --notify".
# One target per line; lines starting with # are ignored. This file holds
# credentials: keep it private (on macOS and Linux pairmux keeps it mode 0600).
#
#   https://ntfy.sh/<topic>                      kind detected from the host
#   ntfy+https://ntfy.example.com/<topic>        explicit kind (self-hosted)
#   https://hooks.slack.com/services/...         slack
#   https://discord.com/api/webhooks/...         discord
#   https://api.telegram.org/bot<token>/sendMessage?chat_id=<id>
#   https://api.day.app/<device key>             bark
#   webhook+https://example.com/hook             generic JSON
#   cmd /path/to/script                          run a command
#
# PAIRMUX_NOTIFY / PAIRMUX_NOTIFY_CMD, when set, replace this file.
`

// AppendTarget validates spec and appends it to the config file at path,
// creating the file and its directory when missing. On Unix the file is made
// owner-only (0600), an existing one included: it holds credentials. On
// Windows mode bits do not describe access, so nothing is changed there and
// the file inherits its directory's access list (%AppData% is per-user).
func AppendTarget(path, spec string) (Target, error) {
	t, err := ParseTarget(spec)
	if err != nil {
		return Target{}, err
	}
	if strings.ContainsAny(spec, "\r\n") {
		return Target{}, fmt.Errorf("%w: one line only", errBadTarget)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Target{}, err
	}
	_, statErr := os.Stat(path)
	fresh := os.IsNotExist(statErr)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return Target{}, err
	}
	defer f.Close()
	if runtime.GOOS != "windows" {
		if err := f.Chmod(0o600); err != nil {
			return Target{}, err
		}
	}
	var b strings.Builder
	if fresh {
		b.WriteString(fileHeader)
	}
	b.WriteString(strings.TrimSpace(spec))
	b.WriteByte('\n')
	if _, err := f.WriteString(b.String()); err != nil {
		return Target{}, err
	}
	return t, nil
}

// LoosePermissions reports a config file other users can read. Always false on
// Windows, whose ACLs the mode bits do not describe.
func LoosePermissions(path string) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	st, err := os.Stat(path)
	if err != nil {
		return false
	}
	return st.Mode().Perm()&0o077 != 0
}
