//go:build integration

package conformance

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/treeleaves30760/pairmux/internal/muxd"
)

// Fixture programs. A pane runs `pmxconf __pmxconf-fixture MODE ARGS...`:
// the same binary, so fixtures behave identically on every platform and write
// exactly the bytes a test expects (no shell, no rc files, no locale).
//
// Every fixture first records its pid in $PMXCONF_PIDDIR (when set), so the
// endpoint's cleanup can prove nothing it started outlived the server.
//
//	print HEX [EXIT]      write the decoded bytes; then exit EXIT, or stay
//	printfile FILE [EXIT] the same, with the bytes read from FILE
//	keylog FILE [app]     raw-mode stdin; append every byte received to FILE
//	                      (app: first ask for application cursor keys, DECCKM)
//	steps HEX...          raw mode; print step 1, then the next step each time
//	                      input arrives (the test paces a screen sequence)
//	env FILE VAR...       write cwd, the size and VARs (JSON) to FILE
//	size                  print "SIZE CxR" now and after every resize
//	sleep                 cooked mode; print SLEEP-READY and wait (Ctrl-C kills it)
//	oldtmux DIR           not a pane program: see TestErrorsUnsupported
//	spawn [nohup]         start a child (same process group, stdio not on the
//	                      terminal: os/exec's default) and wait; the child is
//	                      `sleep`, or with nohup `sleep-nohup`
//	sleep-nohup           sleep, ignoring SIGHUP

const pidDirVar = "PMXCONF_PIDDIR"

func fixtureMain(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "fixture: no mode")
		return 2
	}
	recordPID(args[0])
	switch mode, rest := args[0], args[1:]; mode {
	case "print":
		b, err := hex.DecodeString(rest[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, "fixture:", err)
			return 2
		}
		os.Stdout.Write(b)
		if len(rest) > 1 {
			code, _ := strconv.Atoi(rest[1])
			return code
		}
	case "printfile":
		b, err := os.ReadFile(rest[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, "fixture:", err)
			return 2
		}
		os.Stdout.Write(b)
		if len(rest) > 1 {
			code, _ := strconv.Atoi(rest[1])
			return code
		}
	case "keylog":
		restore, err := muxd.RawPoll()
		if err != nil {
			fmt.Fprintln(os.Stderr, "fixture: raw mode:", err)
			return 2
		}
		defer restore()
		f, err := os.OpenFile(rest[0], os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			fmt.Fprintln(os.Stderr, "fixture:", err)
			return 2
		}
		if len(rest) > 1 && rest[1] == "app" {
			os.Stdout.WriteString("\x1b[?1h")
		}
		os.Stdout.WriteString("KEYLOG-READY\r\n")
		buf := make([]byte, 4096)
		for {
			n, _ := muxd.PollRead(buf)
			if n > 0 {
				f.Write(buf[:n])
			}
		}
	case "steps":
		restore, err := muxd.RawPoll()
		if err != nil {
			fmt.Fprintln(os.Stderr, "fixture: raw mode:", err)
			return 2
		}
		defer restore()
		buf := make([]byte, 256)
		for i, step := range rest {
			if i > 0 {
				for {
					if n, _ := muxd.PollRead(buf); n > 0 {
						break
					}
				}
			}
			b, err := hex.DecodeString(step)
			if err != nil {
				fmt.Fprintln(os.Stderr, "fixture:", err)
				return 2
			}
			os.Stdout.Write(b)
		}
	case "env":
		wd, _ := os.Getwd()
		cols, rows := muxd.TermSize()
		out := map[string]any{"cwd": wd, "cols": cols, "rows": rows}
		vars := map[string]*string{}
		for _, k := range rest[1:] {
			if v, ok := os.LookupEnv(k); ok {
				vars[k] = &v
			} else {
				vars[k] = nil
			}
		}
		out["env"] = vars
		data, _ := json.Marshal(out)
		tmp := rest[0] + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err == nil {
			os.Rename(tmp, rest[0])
		}
		os.Stdout.WriteString("ENV-READY\r\n")
	case "size":
		report := func() {
			c, r := muxd.TermSize()
			fmt.Fprintf(os.Stdout, "SIZE %dx%d\r\n", c, r)
		}
		stop := muxd.WatchResize(report)
		defer stop()
		report()
	case "oldtmux":
		return oldTmuxMain(rest[0])
	case "sleep":
		os.Stdout.WriteString("SLEEP-READY\r\n")
	case "sleep-nohup":
		signal.Ignore(syscall.SIGHUP)
		os.Stdout.WriteString("SLEEP-READY\r\n")
	case "spawn":
		childMode := "sleep"
		if len(rest) > 0 && rest[0] == "nohup" {
			childMode = "sleep-nohup"
		}
		child := exec.Command(os.Args[0], fixtureCmd, childMode)
		child.Env = os.Environ()
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "fixture: spawn:", err)
			return 2
		}
		os.Stdout.WriteString("SPAWN-READY\r\n")
		_ = child.Wait()
	default:
		fmt.Fprintln(os.Stderr, "fixture: unknown mode", mode)
		return 2
	}
	for {
		time.Sleep(time.Hour)
	}
}

func recordPID(role string) {
	dir := os.Getenv(pidDirVar)
	if dir == "" {
		return
	}
	recordProc(dir, role)
}

// recordProc writes this process's pid file into dir: named
// "<pid>-<nanoseconds>", holding role. The time keeps the name unique: on
// Windows a later process can be handed the same pid within seconds, and a
// file named by pid alone would be overwritten, hiding the earlier process.
func recordProc(dir, role string) {
	name := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	_ = os.WriteFile(filepath.Join(dir, name), []byte(role), 0o600)
}

// fixturePIDs returns the fixture processes recorded in dir, by role.
func fixturePIDs(dir string) map[proc]string { return recordedProcs(dir) }

// recordedProcs reads a directory of pid files (see recordProc): each
// process wrote its own, after it started, so the file's modification time is
// a moment the process already existed.
func recordedProcs(dir string) map[proc]string {
	out := map[proc]string{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		pidText, _, _ := strings.Cut(e.Name(), "-")
		pid, err := strconv.Atoi(pidText)
		if err != nil {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		role, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		out[proc{pid, fi.ModTime()}] = strings.TrimSpace(string(role))
	}
	return out
}

// hexArg encodes a print payload for the fixture's argv.
func hexArg(s string) string { return hex.EncodeToString([]byte(s)) }
