package confdir

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestDir(t *testing.T) {
	home := func() (string, error) { return "/home/u", nil }
	appdata := func() (string, error) { return `C:\Users\u\AppData\Roaming`, nil }
	xdg := t.TempDir() // absolute on every OS
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	tests := []struct {
		env  map[string]string
		goos string
		want string
	}{
		{map[string]string{"XDG_CONFIG_HOME": xdg}, "linux", filepath.Join(xdg, "pairmux")},
		{map[string]string{"XDG_CONFIG_HOME": xdg}, "windows", filepath.Join(xdg, "pairmux")},
		{map[string]string{"XDG_CONFIG_HOME": "relative"}, "linux", filepath.Join("/home/u", ".config", "pairmux")},
		{nil, "darwin", filepath.Join("/home/u", ".config", "pairmux")},
		{nil, "windows", filepath.Join(`C:\Users\u\AppData\Roaming`, "pairmux")},
	}
	for _, tt := range tests {
		got, err := dir(env(tt.env), tt.goos, appdata, home)
		if err != nil || got != tt.want {
			t.Fatalf("dir(%v, %s) = %q, %v; want %q", tt.env, tt.goos, got, err, tt.want)
		}
	}
	if _, err := dir(env(nil), "linux", appdata, func() (string, error) { return "", errors.New("no home") }); err == nil {
		t.Fatal("no home accepted")
	}
}
