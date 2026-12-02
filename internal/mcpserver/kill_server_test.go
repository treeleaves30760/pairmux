package mcpserver

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestBuildKillServer: server=true maps to kill --all --server and is refused
// without all=true, before any child runs.
func TestBuildKillServer(t *testing.T) {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	argv, err := buildKill(arguments{"all": raw("true"), "server": raw("true")})
	if err != nil || !reflect.DeepEqual(argv, []string{"kill", "--all", "--server"}) {
		t.Fatalf("all+server = %q, %v", argv, err)
	}
	for _, a := range []arguments{
		{"terminal": raw(`"build"`), "server": raw("true")},
		{"all": raw("false"), "terminal": raw(`"build"`), "server": raw("true")},
	} {
		if argv, err := buildKill(a); err == nil || !strings.Contains(err.Error(), "all=true") {
			t.Errorf("buildKill(%v) = %q, %v; want an all=true error", a, argv, err)
		}
	}
}
