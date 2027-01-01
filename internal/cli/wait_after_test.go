package cli

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

// patternAll finds every match as a chain of waits does, each going on where
// the one before stopped, while the output arrives in pieces.
func patternAll(t *testing.T, raw []byte, echo string, re *regexp.Regexp, cuts []int) []string {
	t.Helper()
	dir := t.TempDir()
	j := &journal.Journal{Dir: dir}
	var got []string
	w := commandWatch(j, 0, echo, core.ModeSentinel, 0)
	for _, cut := range append(cuts, len(raw)) {
		if err := os.WriteFile(filepath.Join(dir, "raw.log"), raw[:cut], 0o600); err != nil {
			t.Fatal(err)
		}
		for {
			hit, ok := w.poll(j, re, math.MaxInt64)
			if !ok {
				break
			}
			for _, line := range strings.Split(hit, "\n") {
				if re.MatchString(line) {
					got = append(got, line)
				}
			}
			w = commandWatch(j, 0, echo, core.ModeSentinel, w.off)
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
		got := patternAll(t, []byte(raw.String()), "", re, cuts)
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("round %d:\n got %v\nwant %v", round, got, want)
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
		if _, ok := w.poll(j, re, math.MaxInt64); ok {
			continue
		}
		from := w.searched()
		if from > int64(cut) {
			t.Fatalf("cut %d: searched %d", cut, from)
		}
		write(raw)
		w = commandWatch(j, 0, "", core.ModeSentinel, from)
		if hit, ok := w.poll(j, re, math.MaxInt64); !ok || !strings.HasSuffix(hit, "ERR 7 end") {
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
		{"only the end, redrawn", "$ aaa \r  ERR; sleep 3\r\nERR 5\r\n", "python aaa  ERR; sleep 3", "ERR 5"},
		{"wrapped early", "user@host$ ec\r\nho ERR; \r\ntrue\r\nERR 6\r\n", "echo ERR; true", "ERR 6"},
		{"blank lines after it", "$ make\r\n" + strings.Repeat("\r\n", 50000) + "ERR 7\r\n", "make", "ERR 7"},
		{"output that quotes the command", "$ python3 train.py || true\r\nERR usage: python3 train.py\r\n", "python3 train.py || true", "ERR usage: python3 train.py"},
		{"no echo, then the same", "ERR usage: python3 train.py\r\nend\r\n", "python3 train.py || true", "ERR usage: python3 train.py"},
		{"no echo, the end of the command", "a sentence ERR\r\n", "echo a sentence ERR", "a sentence ERR"},
		{"output at once", "$ make\r\nERR 4", "make", "ERR 4"},
	} {
		got := strings.Join(patternAll(t, []byte(tt.raw), tt.echo, re, nil), "|")
		if got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Lines that one newline completes together, and lines read while they were
// written: each is reported once.
func TestPatternWatchReportsEachLineOnce(t *testing.T) {
	for _, tt := range []struct {
		name, re string
		pieces   []string
		want     string
	}{
		{"an escape without an end", `^ERR`, []string{"\x1b]junk\nERR 1\nERR 2\nERR 3\n" + strings.Repeat("fill\n", 1200), "ERR 4\n"}, "ERR 1|ERR 2|ERR 3|ERR 4"},
		{"an escape without an end, after a match", `ERR`, []string{"ERR 1 \x1b]junk\nERR 2\nERR 3\n", strings.Repeat("fill\n", 1200), "ERR 4\n"}, "ERR 1 |ERR 2|ERR 3|ERR 4"},
		{"a title of two lines", `ERR`, []string{"\x1b]0;a\nERR title\aERR 1", " more\nfine\n"}, "ERR 1"},
		{"a padded progress bar", `epoch|ERR`, []string{"epoch 3 45%          \rERR loss\nfine\n"}, "epoch 3 45|ERR loss"},
		{"written in two", `error|failed`, []string{"error: build", " failed\n", "error 2\n"}, "error: build|error 2"},
		{"no new start of line", `^ok|^ERR`, []string{"ok ", "ERR x\n"}, "ok "},
		{"cut in an escape", `\d`, []string{"loss 5\x1b[", "0m end\n", "6\n"}, "loss 5[|6"},
		{"a redraw is new", `nan|Trace`, []string{"loss nan", "\rloss 1", "\rTraceback\n"}, "loss nan|Traceback"},
	} {
		raw, cuts := "", []int{}
		for _, p := range tt.pieces {
			raw += p
			cuts = append(cuts, len(raw))
		}
		got := strings.Join(patternAll(t, []byte(raw), "", regexp.MustCompile(tt.re), cuts), "|")
		if got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}
