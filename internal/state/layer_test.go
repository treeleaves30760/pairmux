package state

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
)

// mkTerm writes the meta.json that makes name a terminal of socket's layer.
func mkTerm(t *testing.T, root, socket, name string) {
	t.Helper()
	dir := filepath.Join(SocketDirFor(root, mux.BackendTmux, socket), name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := (&journal.Journal{Dir: dir}).WriteMeta(core.Meta{Name: name, Socket: socket}); err != nil {
		t.Fatal(err)
	}
}

func TestIsDescendantLayer(t *testing.T) {
	root := t.TempDir()
	// top: boss, other; boss's layer: worker; worker's layer: sub
	mkTerm(t, root, "top", "boss")
	mkTerm(t, root, "top", "other")
	boss := ChildSocket("top", "boss")
	mkTerm(t, root, boss, "worker")
	worker := ChildSocket(boss, "worker")
	mkTerm(t, root, worker, "sub")
	sub := ChildSocket(worker, "sub")

	cases := []struct {
		anc, target string
		want        bool
	}{
		{"top", "top", true},
		{"top", boss, true},
		{"top", worker, true},
		{"top", sub, true}, // a layer with no terminals yet, one level down
		{boss, worker, true},
		{boss, sub, true},
		{worker, boss, false},                      // upward
		{worker, "top", false},                     // to the top
		{boss, ChildSocket("top", "other"), false}, // sideways
		{worker, ChildSocket(boss, "nobody"), false},
		{boss, "top-boss-worker-zzz", false},
	}
	for _, c := range cases {
		if got := IsDescendantLayer(root, mux.BackendTmux, c.anc, c.target); got != c.want {
			t.Errorf("IsDescendantLayer(%q, %q) = %v, want %v", c.anc, c.target, got, c.want)
		}
	}
}

func TestIsDescendantLayerFollowsHashedNames(t *testing.T) {
	root := t.TempDir()
	long := "a234567890123456789012345678901"
	parent := "p" + long // a socket long enough that children are digest-named
	mkTerm(t, root, parent, long)
	child := ChildSocket(parent, long)
	mkTerm(t, root, child, long)
	grand := ChildSocket(child, long)
	if !IsDescendantLayer(root, mux.BackendTmux, parent, grand) {
		t.Fatalf("hashed grandchild %q not recognised under %q", grand, parent)
	}
	if IsDescendantLayer(root, mux.BackendTmux, grand, parent) {
		t.Fatal("ancestor recognised as descendant")
	}
}

// A layer opened without a terminal is below the endpoint it was named on, and
// is not a terminal of it.
func TestNamedLayers(t *testing.T) {
	root := t.TempDir()
	if got := NamedLayers(root, "tmux", "top"); got != nil {
		t.Fatalf("NamedLayers before any = %v", got)
	}
	for _, name := range []string{"trainer", "data", "trainer"} {
		if err := NameLayer(root, "tmux", "top", name); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"", "a/b", "..", ".x"} {
		if err := NameLayer(root, "tmux", "top", bad); err == nil {
			t.Errorf("NameLayer(%q) was accepted", bad)
		}
	}
	if got := NamedLayers(root, "tmux", "top"); !slices.Equal(got, []string{"data", "trainer"}) {
		t.Fatalf("NamedLayers = %v", got)
	}
	if got := stateDirsAt(SocketDirFor(root, "tmux", "top"), "top"); len(got) != 0 {
		t.Fatalf("named layers were read as terminals: %v", got)
	}
	trainer := LayerSocket(root, "tmux", "top", "trainer")
	if want := "top.trainer.layer"; trainer != want {
		t.Errorf("the layer's endpoint is %q, want %q", trainer, want)
	}
	// What a terminal drives never shares an endpoint with a named layer.
	if err := NameLayer(root, "tmux", "top", "team-data"); err != nil {
		t.Fatal(err)
	}
	for _, at := range []string{ChildSocket("top", "team"), LayerSocket(root, "tmux", "top", "data")} {
		if got := LayerSocket(root, "tmux", at, "data"); got == LayerSocket(root, "tmux", "top", "team-data") {
			t.Errorf("data below %s is the layer team-data", at)
		}
	}
	if err := ForgetLayer(root, "tmux", "top", "team-data"); err != nil || IsNamedLayer(root, "tmux", "top", "team-data") {
		t.Errorf("the name is still a layer's: %v", err)
	}
	if !IsDescendantLayer(root, "tmux", "top", trainer) {
		t.Error("a named layer is not below its endpoint")
	}
	if IsDescendantLayer(root, "tmux", trainer, "top") || IsDescendantLayer(root, "tmux", trainer, LayerSocket(root, "tmux", "top", "data")) {
		t.Error("a named layer reaches its parent or its sibling")
	}
}
