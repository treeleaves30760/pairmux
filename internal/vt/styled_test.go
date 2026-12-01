package vt

import "testing"

func TestStyledRows(t *testing.T) {
	s := New(10, 3, 0)
	s.Feed([]byte("a\x1b[1;31mbc\x1b[0m日\r\n\x1b[44m  \x1b[0m"))
	rows := s.StyledRows()
	if len(rows) != 3 {
		t.Fatalf("rows %d", len(rows))
	}
	r0 := rows[0]
	if len(r0) != 3 || r0[0].Text != "a" || r0[1].Text != "bc" || r0[2].Text != "日" {
		t.Fatalf("row 0 %+v", r0)
	}
	if st := r0[1].Style; !st.Bold || st.FG != (Color{Kind: ColorIndexed, Value: 1}) {
		t.Errorf("style %+v", st)
	}
	// Trailing blanks with a background colour are kept; plain ones are not.
	if r1 := rows[1]; len(r1) != 1 || r1[0].Text != "  " || r1[0].Style.BG.Kind != ColorIndexed {
		t.Errorf("row 1 %+v", r1)
	}
	if len(rows[2]) != 0 {
		t.Errorf("row 2 %+v", rows[2])
	}
}
