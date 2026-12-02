package cli

// attachOpts are attach's switches.
//
//	--ignore-size  the human's terminal never decides the terminal's size; it
//	               is shown the screen clipped (or padded) to its own size.
//	               tmux: attach-session -f ignore-size.
//	--quiet        nothing of pairmux's own is printed once the attach ends
//	               (no "[detached from …]" line), for a program that wraps
//	               attach and reports the outcome itself. tmux: its
//	               "[detached …]" line is discarded too.
type attachOpts struct {
	ignoreSize bool
	quiet      bool
}
