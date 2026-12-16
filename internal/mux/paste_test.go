package mux

import "testing"

func TestPasteText(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"plain text", "plain text"},
		{"two\nlines\tand a tab", "two\nlines\tand a tab"},
		{"crlf\r\nand\rcr", "crlf\nand\ncr"},
		{"ends \x1b[201~ early", "ends [201~ early"},
		{"ctrl\x03c and \x7f del", "ctrlc and  del"},
		{"中文 ok", "中文 ok"},
	} {
		if got := PasteText(tc.in); got != tc.want {
			t.Errorf("PasteText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
