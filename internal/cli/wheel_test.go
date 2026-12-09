package cli

import (
	"errors"
	"reflect"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

func TestWheelBytes(t *testing.T) {
	for _, tt := range []struct {
		name string
		key  string
		s    mux.ScreenInfo
		want string
	}{
		{"sgr up at the centre", "WheelUp", mux.ScreenInfo{Cols: 140, Rows: 200, Mouse: true, MouseEncoding: mux.MouseSGR}, "\x1b[<64;70;100M"},
		{"sgr down, odd size", "WheelDown", mux.ScreenInfo{Cols: 81, Rows: 25, Mouse: true, MouseEncoding: mux.MouseSGR}, "\x1b[<65;41;13M"},
		{"unknown encoding (older built-in server) assumes sgr", "WheelUp", mux.ScreenInfo{Cols: 80, Rows: 24, Mouse: true}, "\x1b[<64;40;12M"},
		{"x10", "WheelUp", mux.ScreenInfo{Cols: 80, Rows: 24, Mouse: true, MouseEncoding: mux.MouseX10}, "\x1b[M" + string([]byte{96, 72, 44})},
		{"x10 down", "WheelDown", mux.ScreenInfo{Cols: 80, Rows: 24, Mouse: true, MouseEncoding: mux.MouseX10}, "\x1b[M" + string([]byte{97, 72, 44})},
		{"x10 beyond 223 is clamped inside the pane", "WheelUp", mux.ScreenInfo{Cols: 1000, Rows: 600, Mouse: true, MouseEncoding: mux.MouseX10}, "\x1b[M" + string([]byte{96, 255, 255})},
		{"urxvt", "WheelUp", mux.ScreenInfo{Cols: 80, Rows: 24, Mouse: true, MouseEncoding: mux.MouseURXVT}, "\x1b[96;40;12M"},
		{"utf8 small coordinates match x10", "WheelUp", mux.ScreenInfo{Cols: 80, Rows: 24, Mouse: true, MouseEncoding: mux.MouseUTF8}, "\x1b[M" + string([]byte{96, 72, 44})},
		{"utf8 large coordinates are utf-8", "WheelUp", mux.ScreenInfo{Cols: 400, Rows: 24, Mouse: true, MouseEncoding: mux.MouseUTF8}, "\x1b[M" + string([]byte{96}) + string(rune(232)) + string([]byte{44})},
		{"zero size still lands on 1;1", "WheelUp", mux.ScreenInfo{Mouse: true, MouseEncoding: mux.MouseSGR}, "\x1b[<64;1;1M"},
	} {
		got, err := wheelBytes(tt.key, tt.s)
		if err != nil || !reflect.DeepEqual(got, []byte(tt.want)) {
			t.Errorf("%s: got %q, %v; want %q", tt.name, got, err, tt.want)
		}
	}
	if _, err := wheelBytes("WheelUp", mux.ScreenInfo{Cols: 80, Rows: 24, AltScreen: true}); !errors.Is(err, errNoMouse) {
		t.Errorf("no mouse reporting: %v, want errNoMouse", err)
	}
}

func TestWheelKeysValid(t *testing.T) {
	for _, k := range []string{"WheelUp", "WheelDown"} {
		if !validKey(k) {
			t.Errorf("validKey(%q) = false", k)
		}
	}
	for _, k := range []string{"wheelup", "Wheel", "WheelLeft"} {
		if validKey(k) {
			t.Errorf("validKey(%q) = true", k)
		}
	}
}
