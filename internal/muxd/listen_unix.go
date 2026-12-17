//go:build unix

package muxd

import (
	"fmt"
	"net"
	"os"
	"sync"
	"syscall"
)

// Test seams for observing the mode at bind and simulating a chmod failure.
var listenUnix = net.Listen
var chmodSocket = os.Chmod

// In-process servers can bind different endpoints concurrently.
var umaskMu sync.Mutex

func listenSocket(path string) (net.Listener, error) {
	// Umask is process-wide. Bind before starting any server goroutines or
	// children, and restore the caller's mask even when the bind fails.
	umaskMu.Lock()
	old := syscall.Umask(0o177)
	ln, err := listenUnix("unix", path)
	syscall.Umask(old)
	umaskMu.Unlock()
	if err != nil {
		return nil, err
	}
	if err := chmodSocket(path, 0o600); err != nil {
		ln.Close()
		return nil, fmt.Errorf("set socket mode to 0600: %w", err)
	}
	return ln, nil
}
