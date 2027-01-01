// Command fakeagent stands in for a coding agent's terminal UI in pairmux's
// integration tests. Built under the name claude or codex, it takes the hook
// configuration pairmux installs the way that CLI does and behaves like its
// input box: it asks for bracketed paste, shows what is pasted or typed, and
// on Enter "answers", running the hooks a real turn would run.
//
// What it is told to do is in the message itself, so a test needs no side
// channel: SLOW makes the turn take a while, NEEDS-PERMISSION stops it at a
// prompt until y is pressed. INTERIM ends the turn early with an interim
// reply and starts the next one by itself, as a CLI does while a command it
// started is still running; BGJOB does the same around a child process that
// prints nothing, with the screen left unchanged (--interim does INTERIM on
// every message). Started with --dialog it first shows a dialog that takes
// no text and is dismissed by Enter, as a trust prompt is.
//
// A paste of many lines is folded up behind a placeholder, and the turn shows
// what was typed beside it. An Enter right after words that came at once is a
// new line, as in Codex, which takes such words for a paste.
//
// Esc during a turn ends it, and no hook says so, as in Claude Code.
//
// Under any other name it reports no turns. When a message ends with a command
// that hands in the answer, it runs that command as it was given, with its
// reply in place of the dots, unless the message says MUTE.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"

	foldedLines = 20
	burst       = 250 * time.Millisecond
)

type agent struct {
	tool     string
	hooks    map[string][]string // claude: event -> shell commands
	notify   []string            // codex: the notify program's argv
	dialog   bool
	interim  bool
	turns    int
	composer strings.Builder
	working  atomic.Bool
	stop     chan struct{} // Esc was pressed
}

func main() {
	a := &agent{tool: strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"), hooks: map[string][]string{}, stop: make(chan struct{}, 1)}
	args := os.Args[1:]
	if len(args) == 2 && args[0] == "--sleep" {
		if d, err := time.ParseDuration(args[1]); err == nil && d > 0 {
			time.Sleep(d)
		}
		return
	}
	if len(args) == 1 && args[0] == "--version" {
		if a.tool == "claude" {
			fmt.Println("2.1.351 (Claude Code)")
		} else {
			fmt.Println("codex-cli 0.176.0") // this fake speaks only notify
		}
		return
	}
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--dialog":
			a.dialog = true
		case args[i] == "--interim":
			a.interim = true
		case args[i] == "--plugin-dir" && i+1 < len(args):
			a.readPlugin(args[i+1])
			i++
		case args[i] == "-c" && i+1 < len(args):
			if v, ok := strings.CutPrefix(args[i+1], "notify="); ok {
				// The value is a TOML array of basic strings, which pairmux
				// writes in the subset that is also JSON.
				_ = json.Unmarshal([]byte(v), &a.notify)
			}
			i++
		}
	}
	stty := exec.Command("stty", "raw", "-echo")
	stty.Stdin = os.Stdin
	_ = stty.Run()

	fmt.Print("\x1b[?2004h", a.tool, " ready\r\n")
	if a.dialog {
		fmt.Print("Trust this folder?\r\n> 1. Yes   2. No\r\n")
	} else {
		a.prompt()
	}
	a.loop()
}

func (a *agent) readPlugin(dir string) {
	if _, err := os.Stat(filepath.Join(dir, ".claude-plugin", "plugin.json")); err != nil {
		return
	}
	b, err := os.ReadFile(filepath.Join(dir, "hooks", "hooks.json"))
	if err != nil {
		return
	}
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string }
		}
	}
	if json.Unmarshal(b, &doc) != nil {
		return
	}
	for ev, groups := range doc.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				a.hooks[ev] = append(a.hooks[ev], h.Command)
			}
		}
	}
}

func (a *agent) prompt() { fmt.Print("\r\n> ") }

// hook runs the commands registered for a Claude Code hook event, each with
// the payload on stdin, and waits for them as Claude Code does.
func (a *agent) hook(event string, payload map[string]any) {
	payload["hook_event_name"] = event
	body, _ := json.Marshal(payload)
	for _, command := range a.hooks[event] {
		cmd := exec.Command("/bin/sh", "-c", command)
		cmd.Stdin = bytes.NewReader(body)
		_ = cmd.Run()
	}
}

// notifyTurn runs Codex's notify program with the payload as its last
// argument.
func (a *agent) notifyTurn(input, reply string) {
	if len(a.notify) == 0 {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"type": "agent-turn-complete", "thread-id": "thread-1", "turn-id": fmt.Sprintf("turn-%d", a.turns),
		"input-messages": []string{input}, "last-assistant-message": reply,
	})
	_ = exec.Command(a.notify[0], append(a.notify[1:], string(body))...).Run()
}

func (a *agent) loop() {
	in := make([]byte, 0, 4096)
	buf := make([]byte, 4096)
	awaitingPermission := make(chan struct{}, 1)
	var blocked bool
	var typed time.Time
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return
		}
		in = append(in, buf[:n]...)
		for len(in) > 0 {
			switch {
			case bytes.HasPrefix(in, []byte(pasteStart)):
				end := bytes.Index(in, []byte(pasteEnd))
				if end < 0 {
					goto more // the rest of the paste is still coming
				}
				text := string(in[len(pasteStart):end])
				in = in[end+len(pasteEnd):]
				if a.dialog || blocked {
					continue // a dialog takes no text
				}
				a.composer.WriteString(text)
				if n := strings.Count(text, "\n"); n >= foldedLines {
					fmt.Printf("[Pasted text #1 +%d lines]", n)
					continue
				}
				fmt.Print(strings.ReplaceAll(text, "\n", "\r\n  "))
			case len(in) == 1 && in[0] == 0x1b && a.working.Load():
				in = in[1:]
				a.stop <- struct{}{}
			case in[0] == 0x1b && len(in) < len(pasteStart) && bytes.HasPrefix([]byte(pasteStart), in):
				goto more // a marker split across reads
			case in[0] == 0x03:
				return
			case in[0] == '\r':
				in = in[1:]
				switch {
				case a.dialog:
					a.dialog = false
					fmt.Print("DIALOG-ACCEPTED\r\n")
					a.prompt()
				case blocked:
				case time.Since(typed) < burst:
					a.composer.WriteByte('\n')
					fmt.Print("\r\n  ")
				case a.composer.Len() > 0:
					text := a.composer.String()
					a.composer.Reset()
					blocked = strings.Contains(text, "NEEDS-PERMISSION")
					go a.turn(text, awaitingPermission, &blocked)
				}
			default:
				c := in[0]
				in = in[1:]
				if blocked {
					if c == 'y' {
						awaitingPermission <- struct{}{}
					}
					continue
				}
				if a.dialog {
					continue
				}
				typed = time.Now()
				a.composer.WriteByte(c)
				_, _ = os.Stdout.Write([]byte{c})
			}
		}
	more:
	}
}

func (a *agent) interrupted() {
	fmt.Print("interrupted\r\n")
	a.prompt()
}

// turn is one turn of the agent: the hooks a real CLI would run around it,
// and a reply made of the message's last line.
func (a *agent) turn(text string, permission <-chan struct{}, blocked *bool) {
	a.working.Store(true)
	defer a.working.Store(false)
	a.turns++
	fmt.Print("\r\n")
	a.hook("UserPromptSubmit", map[string]any{"prompt": text})
	if a.tool == "codex" && a.turns == 1 {
		// Codex names the thread in a turn of its own, reported like any other.
		a.notifyTurn("Generate a concise title", `{"title":"A test thread"}`)
	}
	if strings.Contains(text, "SLOW") {
		for i := 0; i < 15; i++ {
			fmt.Print(".")
			select {
			case <-a.stop:
				a.interrupted()
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	if strings.Contains(text, "NEEDS-PERMISSION") {
		fmt.Print("Allow the tool? [y/n] ")
		// As Claude Code does: once as the prompt is drawn, and again in a
		// notification (seconds later, there).
		a.hook("PermissionRequest", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "make deploy"}})
		a.hook("Notification", map[string]any{"notification_type": "permission_prompt", "message": "Claude needs your permission to use Bash"})
		select {
		case <-a.stop:
			*blocked = false
			a.interrupted()
			return
		case <-permission:
			*blocked = false
		}
		fmt.Print("allowed\r\n")
		a.hook("PostToolUse", map[string]any{"tool_name": "Bash"})
	}
	if strings.Contains(text, "BGJOB") {
		// Simulate an agent (such as agy) that spawns a silent background
		// command, ends an interim turn, leaves its screen static while the
		// child runs, and starts a follow-up turn when the child exits.
		child := exec.Command(os.Args[0], "--sleep", "6s")
		_ = child.Start()
		const interim = "Waiting for the command to finish."
		fmt.Print(interim, "\r\n")
		a.hook("Stop", map[string]any{"last_assistant_message": interim, "stop_hook_active": false})
		a.notifyTurn(text, interim)
		if child.Process != nil {
			_ = child.Wait()
		}
		a.turns++
		a.hook("UserPromptSubmit", map[string]any{"prompt": ""})
	} else if a.interim || strings.Contains(text, "INTERIM") {
		const interim = "Running tests..."
		fmt.Print(interim, "\r\n")
		a.hook("Stop", map[string]any{"last_assistant_message": interim, "stop_hook_active": false})
		a.notifyTurn(text, interim)
		for i := 0; i < 4; i++ {
			fmt.Print(".")
			time.Sleep(100 * time.Millisecond)
		}
		fmt.Print("\r\n")
		a.turns++
		a.hook("UserPromptSubmit", map[string]any{"prompt": ""})
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	last := lines[len(lines)-1]
	for _, line := range lines {
		if strings.Contains(line, "FINAL") {
			last = line
		}
	}
	reply := "DONE: " + strings.TrimSpace(last)
	fmt.Print(strings.ReplaceAll(reply, "\n", "\r\n"), "\r\n")
	if !strings.Contains(text, "SILENT-END") {
		a.hook("Stop", map[string]any{"last_assistant_message": reply, "stop_hook_active": false})
		a.notifyTurn(text, reply)
	}
	if a.tool != "claude" && a.tool != "codex" && !strings.Contains(text, "MUTE") {
		handIn(lines, reply)
	}
	a.prompt()
}

// handIn runs the here-document in the message, from the command to its end.
func handIn(lines []string, reply string) {
	from := -1
	for i, line := range lines {
		switch {
		case strings.Contains(line, "<<'END_OF_ANSWER'"):
			from = i
		case from >= 0 && line == "END_OF_ANSWER":
			script := strings.Replace(strings.Join(lines[from:i+1], "\n"), "\n...\n", "\n"+reply+"\n", 1)
			if out, err := exec.Command("/bin/sh", "-c", script).CombinedOutput(); err != nil {
				fmt.Printf("%v: %s\r\n", err, out)
			}
			return
		}
	}
}
