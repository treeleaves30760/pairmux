//go:build windows

package muxd

import "net"

// Windows uses AF_UNIX too. Access is controlled by the runtime directory's
// ACL, not Unix permission bits.
func listenSocket(path string) (net.Listener, error) {
	return net.Listen("unix", path)
}
