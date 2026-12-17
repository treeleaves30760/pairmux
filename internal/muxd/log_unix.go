//go:build unix

package muxd

import (
	"fmt"
	"os"
	"syscall"
)

// Redirect the descriptors themselves. Go's runtime writes directly to fd 2
// on a panic, bypassing os.Stderr and the log package.
func reconnectLog(path string, stdout, stderr *os.File) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	if err := dupLogFD(int(f.Fd()), int(stderr.Fd())); err != nil {
		return err
	}
	return dupLogFD(int(f.Fd()), int(stdout.Fd()))
}
