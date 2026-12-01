package export

import (
	"bytes"
	"fmt"
	"io"
	"testing"
)

// benchRaw is ~8 MiB of coloured log lines, each with a token to mask.
func benchRaw() []byte {
	var b bytes.Buffer
	for i := 0; b.Len() < 8<<20; i++ {
		fmt.Fprintf(&b, "\x1b[32mINFO\x1b[0m request id=%d path=/api/v1/items status=200 token=ghp_abcdefghijklmnopqrstuvwxyz0123456789\r\n", i)
	}
	return b.Bytes()
}

// plainRaw is ~8 MiB of ordinary build output with no secrets.
func plainRaw() []byte {
	var b bytes.Buffer
	for i := 0; b.Len() < 8<<20; i++ {
		fmt.Fprintf(&b, "=== RUN   TestScreen/case_%d\r\n--- PASS: TestScreen/case_%d (0.00s)\r\n\x1b[1mok\x1b[0m  \tgithub.com/example/pkg/internal/vt\t0.%03ds\r\n", i, i, i%1000)
	}
	return b.Bytes()
}

func BenchmarkRedactPlain(b *testing.B) { benchStream(b, plainRaw()) }

func BenchmarkRedactStream(b *testing.B) { benchStream(b, benchRaw()) }

func benchStream(b *testing.B, raw []byte) {
	b.SetBytes(int64(len(raw)))
	for i := 0; i < b.N; i++ {
		r := NewRedactor(RedactOptions{Identity: testIdentity})
		st := newStream(r, func(token, []byte) {})
		for s := raw; len(s) > 0; {
			k := 64 << 10
			if k > len(s) {
				k = len(s)
			}
			st.write(s[:k])
			s = s[k:]
		}
		st.close()
	}
}

func BenchmarkCast(b *testing.B) { benchRun(b, FormatCast) }

func BenchmarkHTML(b *testing.B) { benchRun(b, FormatHTML) }

func benchRun(b *testing.B, format string) {
	raw := plainRaw()
	dir := b.TempDir()
	in := fixture{raw: raw}.inputAt(b, dir)
	b.SetBytes(int64(len(raw)))
	for i := 0; i < b.N; i++ {
		if _, err := Run(io.Discard, in, Options{Format: format, To: -1, MaxBytes: 1 << 40,
			Redactor: NewRedactor(RedactOptions{Identity: testIdentity})}); err != nil {
			b.Fatal(err)
		}
	}
}
