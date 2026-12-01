// Package confdir locates the pairmux user configuration directory, so every
// feature that keeps a file there agrees on one place.
//
// Files in it are separate by purpose: notify.conf holds credentials (owner
// only) and must never share a file with configuration meant to be shared.
package confdir

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// Dir returns the pairmux user config directory: $XDG_CONFIG_HOME/pairmux when
// XDG_CONFIG_HOME is an absolute path, else %AppData%\pairmux on Windows, else
// ~/.config/pairmux — the same home-relative convention as the state directory
// (~/.local/state/pairmux), on macOS too. It does not create the directory.
func Dir() (string, error) {
	return dir(os.Getenv, runtime.GOOS, os.UserConfigDir, os.UserHomeDir)
}

// dir is Dir with its inputs injected.
func dir(getenv func(string) string, goos string, userConfig, home func() (string, error)) (string, error) {
	if d := getenv("XDG_CONFIG_HOME"); d != "" && filepath.IsAbs(d) {
		return filepath.Join(d, "pairmux"), nil
	}
	if goos == "windows" {
		if d, err := userConfig(); err == nil && d != "" {
			return filepath.Join(d, "pairmux"), nil
		}
	}
	h, err := home()
	if err != nil || h == "" {
		return "", errors.New("no home directory to keep pairmux configuration in")
	}
	return filepath.Join(h, ".config", "pairmux"), nil
}
