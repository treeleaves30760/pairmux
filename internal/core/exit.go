package core

import "strconv"

// Exit is how a terminal's program ended: an exit code, or on Unix the signal
// that killed it. It is the "exit" object of the pairmux.v1 envelope and of an
// ls row ({"code":1} or {"signal":"HUP"}), and the content of the terminal's
// exit.json. Exactly one of Code and Signal is set.
type Exit struct {
	Code *int `json:"code,omitempty"`
	// Signal is the conventional name without the SIG prefix ("HUP", "TERM",
	// "KILL"), or the number as a string for a signal without one.
	Signal string `json:"signal,omitempty"`
}

// ExitCode returns an Exit for a normal exit with code.
func ExitCode(code int) Exit { return Exit{Code: &code} }

// Valid reports whether e records exactly one way of ending.
func (e Exit) Valid() bool { return (e.Code != nil) != (e.Signal != "") }

// String renders e for a person: "exit=1" or "signal=HUP".
func (e Exit) String() string {
	switch {
	case e.Signal != "":
		return "signal=" + e.Signal
	case e.Code != nil:
		return "exit=" + strconv.Itoa(*e.Code)
	}
	return ""
}
