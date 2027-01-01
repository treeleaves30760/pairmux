package cli

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/journal"
)

// patternAll finds every match as a chain of waits does, each going on where
// the one before stopped, while the output arrives in pieces.
func patternAll(t *testing.T, raw []byte, echo string, re *regexp.Regexp, cuts []int, restart bool) []string {
	t.Helper()
	dir := t.TempDir()
	j := &journal.Journal{Dir: dir}
	var got []string
	w := patternWatch{echo: echo, exact: true}
	for _, cut := range append(cuts, len(raw)) {
		if err := os.WriteFile(filepath.Join(dir, "raw.log"), raw[:cut], 0o600); err != nil {
			t.Fatal(err)
		}
		for {
			hit, ok := w.poll(j, re)
			if !ok {
				break
			}
			lines := strings.Split(hit, "\n")
			got = append(got, lines[len(lines)-1])
			if restart {
				w = patternWatch{off: w.off, exact: true}
			}
		}
	}
	return got
}

func TestPatternWatchGoesOnAfterAMatch(t *testing.T) {
	re := regexp.MustCompile(`ERR \d+;`)
	rng := rand.New(rand.NewSource(7))
	for round := range 60 {
		var raw strings.Builder
		var want []string
		cuts := []int{}
		for i := range 400 {
			switch rng.Intn(5) {
			case 0:
				want = append(want, fmt.Sprintf("ERR %d;", i))
				fmt.Fprintf(&raw, "\x1b[31mERR %d;\x1b[0m\r\n", i)
			case 1:
				fmt.Fprintf(&raw, "\rstep %d\rstep %d\r\n", i, i+1)
			default:
				fmt.Fprintf(&raw, "line %d %s\n", i, strings.Repeat("x", rng.Intn(90)))
			}
			if rng.Intn(60) == 0 {
				cuts = append(cuts, raw.Len())
			}
		}
		for _, restart := range []bool{true, false} {
			got := patternAll(t, []byte(raw.String()), "", re, cuts, restart)
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("round %d restart %v:\n got %v\nwant %v", round, restart, got, want)
			}
		}
	}
}

// A wait that found nothing says where the next can begin: no line is lost,
// and one that was being written is read whole.
func TestPatternWatchGoesOnWhereItSearched(t *testing.T) {
	re := regexp.MustCompile(`^ERR \d+ end$`)
	raw := []byte("one\r\n\x1b[2mtwo\x1b[0m\r\nstep 1\rstep 2\rERR 7 end\r\nlast\r\n")
	for cut := range len(raw) {
		dir := t.TempDir()
		j := &journal.Journal{Dir: dir}
		write := func(b []byte) {
			if err := os.WriteFile(filepath.Join(dir, "raw.log"), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		write(raw[:cut])
		w := patternWatch{exact: true}
		if _, ok := w.poll(j, re); ok {
			continue
		}
		from := w.searched()
		if from > int64(cut) {
			t.Fatalf("cut %d: searched %d", cut, from)
		}
		write(raw)
		w = patternWatch{off: from, exact: true}
		if hit, ok := w.poll(j, re); !ok || !strings.HasSuffix(hit, "ERR 7 end") {
			t.Fatalf("cut %d, on from %d: %q %v", cut, from, hit, ok)
		}
	}
}

func TestPatternWatchLeavesTheCommandLineOut(t *testing.T) {
	re := regexp.MustCompile(`ERR`)
	long := "python train.py --on-failure 'print ERR' --name " + strings.Repeat("abcdefghij", 12)
	for _, tt := range []struct{ name, raw, echo, want string }{
		{"one line", "\r\n$ echo ERR\r\nfine\r\nERR 1\r\n", "echo ERR", "ERR 1"},
		{"nothing after it", "$ echo ERR\r\n", "echo ERR", ""},
		{"half written", "$ echo ER", "echo ERR; true", ""},
		{"wrapped", "$ " + long[:60] + "\r\n" + long[60:] + "\r\nERR 2\r\n", long, "ERR 2"},
		{"no echo at all", "ERR 3\r\n", "make", "ERR 3"},
		{"output at once", "$ make\r\nERR 4", "make", "ERR 4"},
	} {
		got := strings.Join(patternAll(t, []byte(tt.raw), tt.echo, re, nil, true), "|")
		if got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}
