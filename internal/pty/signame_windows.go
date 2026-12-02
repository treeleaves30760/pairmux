//go:build windows

package pty

// signalNames is empty on Windows: a program there ends with an exit code,
// never a signal (see Status).
var signalNames = map[int]string{}
