package core

import (
	"encoding/json"
	"testing"
)

func TestExitJSONAndString(t *testing.T) {
	for _, tt := range []struct {
		e        Exit
		json, hs string
	}{
		{ExitCode(0), `{"code":0}`, "exit=0"},
		{ExitCode(7), `{"code":7}`, "exit=7"},
		{Exit{Signal: "HUP"}, `{"signal":"HUP"}`, "signal=HUP"},
	} {
		b, err := json.Marshal(tt.e)
		if err != nil || string(b) != tt.json {
			t.Errorf("marshal %+v = %s, %v; want %s", tt.e, b, err, tt.json)
		}
		if !tt.e.Valid() || tt.e.String() != tt.hs {
			t.Errorf("%+v: valid=%v string=%q, want %q", tt.e, tt.e.Valid(), tt.e.String(), tt.hs)
		}
	}
	code := 1
	if (Exit{}).Valid() || (Exit{Code: &code, Signal: "TERM"}).Valid() {
		t.Error("an exit must record exactly one way of ending")
	}
}
