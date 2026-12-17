package cli

// attachOpts are attach's switches.
//
//	--ignore-size  the human's terminal never decides the terminal's size; it
//	               is shown the screen clipped (or padded) to its own size.
//	               tmux: attach-session -f ignore-size.
//	--quiet        no manager shortcut. Hide the initial hint by default.
//	               Nothing of pairmux's own is printed once the attach ends
//	               (no "[detached from …]" line), for a program that wraps
//	               attach and reports the outcome itself. tmux: its
//	               "[detached …]" line is discarded too.
//	--stream       a stream client (muxd.AttachOptions.Stream): the program's
//	               output, never a rendering of the screen in its place; no
//	               prefix key; implies --quiet. Built-in backend only: on
//	               tmux, mux.ErrStreamAttachUnsupported.
type attachOpts struct {
	ignoreSize bool
	quiet      bool
	stream     bool
}
