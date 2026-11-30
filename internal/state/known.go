package state

// Known reports whether name has retained state on socket's layer — a
// terminal that exists there, live or dead — from the filesystem alone. It
// never asks the multiplexer, so it answers the same with tmux absent, with no
// server running, or with an unusable backend. Every terminal has its state
// directory before its pane exists, so a live terminal is always Known.
func Known(root, backend, socket, name string) bool {
	if !ValidName(name) {
		return false
	}
	_, ok := stateDirForName(root, backend, normalizedSocket(socket), name)
	return ok
}
