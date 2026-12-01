package export

import (
	"bytes"
	"math/rand"
	"reflect"
	"testing"
	"unicode/utf8"
)

func tokenize(chunks ...[]byte) []token {
	var out []token
	z := newTokenizer(0, func(t token) { out = append(out, t) })
	for _, c := range chunks {
		z.feed(c)
	}
	z.flush()
	return out
}

// splitEverywhere feeds s in every two-piece split and in random small
// pieces; all must tokenize identically to the whole.
func TestTokenizerIsSplitInvariant(t *testing.T) {
	s := []byte("a\x1b[1;31mré日本\x1b]0;title\x07\xff\xe6\x97x\x1b]8;;http://x\x1b\\link\x1b(B\r\n\tz\x1b[?2004h\x1bPq#0\x1b\\\x18\x1b[12")
	whole := tokenize(s)
	for i := 0; i <= len(s); i++ {
		if got := tokenize(s[:i], s[i:]); !reflect.DeepEqual(got, whole) {
			t.Fatalf("split at %d:\n got %+v\nwant %+v", i, got, whole)
		}
	}
	rng := rand.New(rand.NewSource(1))
	for n := 0; n < 200; n++ {
		var chunks [][]byte
		for rest := s; len(rest) > 0; {
			k := 1 + rng.Intn(4)
			if k > len(rest) {
				k = len(rest)
			}
			chunks = append(chunks, rest[:k])
			rest = rest[k:]
		}
		if got := tokenize(chunks...); !reflect.DeepEqual(got, whole) {
			t.Fatalf("random split %d differs", n)
		}
	}
}

func TestTokenizerKinds(t *testing.T) {
	cases := []struct {
		in    string
		kinds []tokKind
	}{
		{"ab", []tokKind{tkText, tkText}},
		{"日", []tokKind{tkText}},
		{"\x1b[31m", []tokKind{tkSeq}},
		{"\x1b]52;c;c2VjcmV0\x07", []tokKind{tkDrop}},           // OSC 52 clipboard: dropped
		{"\x1b]0;title\x1b\\", []tokKind{tkDrop}},               // title: dropped
		{"\x1bP+q544e\x1b\\", []tokKind{tkDrop}},                // DCS: dropped
		{"\x1b[6n", []tokKind{tkDrop}},                          // DSR query
		{"\x1b[>c", []tokKind{tkDrop}},                          // DA2
		{"\x1b[14t", []tokKind{tkDrop}},                         // XTWINOPS
		{"\x1b[>1u", []tokKind{tkDrop}},                         // kitty keyboard
		{"\x1b[?1049h", []tokKind{tkSeq}},                       // alt screen: kept
		{"\x1b[12\x18x", []tokKind{tkDrop, tkCtl, tkText}},      // CAN aborts the CSI
		{"\x1b\x1b[0m", []tokKind{tkDrop, tkSeq}},               // ESC ESC
		{"\x1b]0;t\x1b[0m", []tokKind{tkDrop, tkSeq}},           // OSC cut by a new ESC
		{"\r\n\t\b", []tokKind{tkCtl, tkNewline, tkTab, tkCtl}}, // controls
		{"\x1b(B", []tokKind{tkSeq}},
		{"\x9b", []tokKind{tkText}}, // 8-bit C1: shown as U+FFFD, never interpreted
	}
	for _, c := range cases {
		var got []tokKind
		for _, tk := range tokenize([]byte(c.in)) {
			got = append(got, tk.kind)
		}
		if !reflect.DeepEqual(got, c.kinds) {
			t.Errorf("%q: kinds %v, want %v", c.in, got, c.kinds)
		}
	}
}

func TestTokenizerInvalidUTF8(t *testing.T) {
	toks := tokenize([]byte("\xe6\x97x\xff\xed\xa0\x80"))
	// "\xe6\x97" (truncated) -> one bad, "x", "\xff" -> bad, surrogate -> bad.
	var bad int
	for _, tk := range toks {
		if tk.bad {
			bad++
			if tk.r != utf8.RuneError || tk.w != 1 {
				t.Errorf("bad token %+v", tk)
			}
		}
	}
	if bad != 3 {
		t.Fatalf("bad tokens = %d, want 3 (%+v)", bad, toks)
	}
}

func TestTokenizerLongStringIsDroppedInPieces(t *testing.T) {
	s := append([]byte("\x1b]52;c;"), bytes.Repeat([]byte("A"), 3*maxStr)...)
	s = append(s, "\x07ok"...)
	toks := tokenize(s)
	var drop, text int
	for _, tk := range toks {
		switch tk.kind {
		case tkDrop:
			drop++
		case tkText:
			text++
		}
	}
	if drop < 3 || text != 2 {
		t.Fatalf("drop=%d text=%d, want >=3 dropped pieces and the 2 trailing characters", drop, text)
	}
}

func TestTokensCoverStreamContiguously(t *testing.T) {
	s := []byte("x\x1b[1mé\x1b]0;t\x07\xff\x1b[1")
	var at int64
	for _, tk := range tokenize(s) {
		if tk.off != at {
			t.Fatalf("gap at %d: %+v", at, tk)
		}
		at = tk.end()
	}
	if at != int64(len(s)) {
		t.Fatalf("covered %d of %d bytes", at, len(s))
	}
}
