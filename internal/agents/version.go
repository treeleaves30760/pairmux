package agents

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// A launcher can choose a different copy of the CLI, so its version is
// unknown even if a program of the same name is on PATH.
func (l Launch) version(argv []string, o Options) string {
	if l.ViaAlc || l.first == 0 {
		return ""
	}
	program := argv[l.first-1]
	if o.Version != nil {
		return o.Version(program)
	}
	return ProbeVersion(program, o.Cwd, nil)
}

// ProbeVersion runs the program with just --version. A slow or failed
// probe leaves the version unknown.
func ProbeVersion(program, cwd string, env []string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	cmd.Dir, cmd.Env = cwd, env
	cmd.WaitDelay = 250 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// Only a complete X.Y.Z identifies a release. A malformed component or a
// prerelease suffix leaves the CLI's version unknown.
func parseRelease(s string) (major, minor, patch uint64, ok bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return 0, 0, 0, false
	}
	var n [3]uint64
	for i, part := range parts {
		value, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return 0, 0, 0, false
		}
		n[i] = value
	}
	return n[0], n[1], n[2], true
}
