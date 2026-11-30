//go:build integration

package conformance

// deviations is every known, documented difference between the tmux and the
// built-in backends at the mux.Mux layer. Tests assert each backend's own
// value through differ(); everything else is asserted as parity through
// same(). Entries marked Bug are defects reproduced here and left for their
// own fix branch. Line numbers are as of this suite's introduction.
var deviations = []deviation{
	// Capabilities declared by the interface itself.
	{ID: "atomic-journal", Summary: "only the built-in backend journals from NewWindowReq.Journal",
		Tmux:    "AtomicJournal false; req.Journal ignored, PipePaneAppend behind a start gate needed",
		Builtin: "AtomicJournal true; the server opens req.Journal before starting the program",
		Cause:   "internal/tmux/tmux.go:64 internal/muxd/client.go:58"},
	{ID: "fit-sweeper", Summary: "only tmux fits outlive their owner and need sweeping",
		Tmux: "implements mux.FitSweeper (ReleaseFits)", Builtin: "no FitSweeper: fits are leases",
		Cause: "internal/tmux/fit.go:139"},
	{ID: "fit-lease", Summary: "a built-in fit lapses unless renewed; a tmux fit lasts until UnfitPane/ReleaseFits",
		Tmux: "still fitted after the lease would have run out", Builtin: "size restored when the lease lapses",
		Cause: "internal/muxd/fit.go:69 internal/tmux/fit.go:79"},
	{ID: "attach-ends-fit", Summary: "an attach ends a fit inside the built-in server; on tmux the CLI's attach does it (ReleaseFits)",
		Tmux: "Fitted stays true while a client is attached", Builtin: "Fitted false once a client attaches",
		Cause: "internal/muxd/attach_server.go:154 internal/tmux/fit.go:139"},

	// Session and window creation.
	{ID: "new-window-autostart", Summary: "built-in NewWindow starts the server itself; tmux needs EnsureSession first",
		Tmux: "NewWindow without a server fails (no server running)", Builtin: "NewWindow without a server starts one and succeeds",
		Cause: "internal/muxd/client.go:252-257 internal/tmux/tmux.go:139"},
	{ID: "argv-size-limit", Summary: "a NewWindow command line over ~16 KiB",
		Tmux: "error \"command too long\" (tmux's client message limit)", Builtin: "started",
		Cause: "internal/tmux/tmux.go:163 internal/muxd/client.go:251"},
	{ID: "envfile-required", Summary: "tmux refuses a NewWindowReq without EnvFile; the built-in server ignores the field",
		Tmux: "error \"no environment file path\"", Builtin: "succeeds",
		Cause: "internal/tmux/tmux.go:156"},
	{ID: "missing-command", Summary: "a program that cannot be found",
		Tmux:    "NewWindow succeeds; the pane prints \"command not found\" into the journal and exits 127",
		Builtin: "NewWindow fails with the exec error; no pane is created",
		Cause:   "internal/paneexec/paneexec.go:329 internal/muxd/server.go:505-510"},
	{ID: "missing-dir", Summary: "a Dir that does not exist",
		Tmux: "NewWindow succeeds and the program starts (tmux falls back to another directory)", Builtin: "NewWindow fails (chdir)",
		Cause: "internal/tmux/tmux.go:138 internal/muxd/server.go:505"},
	{ID: "shell-login", Summary: "an empty Argv starts the default shell as a login shell only on tmux",
		Tmux: "$0 is -sh (login shell, as tmux itself would)", Builtin: "$0 is /bin/sh (not a login shell)",
		Cause: "internal/tmux/tmux.go:149 internal/muxd/client.go:239-241"},
	{ID: "term", Summary: "TERM in the pane",
		Tmux: "tmux's default-terminal (tmux-256color/screen-256color)", Builtin: "xterm-256color",
		Cause: "internal/muxd/client.go:227 internal/paneexec/paneexec.go:53"},
	{ID: "tmux-env", Summary: "TMUX in the pane",
		Tmux: "set by tmux to its server", Builtin: "dropped",
		Cause: "internal/muxd/client.go:204 internal/paneexec/paneexec.go:53"},
	{ID: "builtin-pane-marker", Summary: "PAIRMUX_BUILTIN_PANE in the pane",
		Tmux: "unset", Builtin: "\"<socket>/<pane id>\"",
		Cause: "internal/muxd/server.go:504"},

	// Listing, options, windows.
	{ID: "current-command", Summary: "PaneInfo.CurrentCmd",
		Tmux:    "the OS name of the pane's foreground process (follows jobs a shell runs; macOS /bin/sh is bash)",
		Builtin: "the base name of the argv the pane was started with, fixed for its life",
		Cause:   "internal/tmux/tmux.go:261 internal/muxd/server.go:517"},
	{ID: "plain-option", Summary: "SetPaneOption with a name that is not a tmux option or @user option",
		Tmux: "error (invalid option)", Builtin: "accepted and stored",
		Cause: "internal/tmux/tmux.go:249 internal/muxd/server.go:439-443"},
	{ID: "select-ambiguous", Summary: "SelectWindow with a name two windows share",
		Tmux: "error (the target is ambiguous)", Builtin: "succeeds (it only checks a window exists)",
		Cause: "internal/tmux/extra.go:16 internal/muxd/server.go:387-393"},

	// Input.
	{ID: "home-end", Summary: "SendKeys Home/End in normal cursor mode",
		Tmux: "ESC[1~ / ESC[4~", Builtin: "ESC[H / ESC[F",
		Cause: "internal/muxd/keys.go:36-39"},
	{ID: "unknown-key", Summary: "SendKeys with a name outside the key table (the CLI's allowlist never sends one)",
		Tmux: "typed literally, no error", Builtin: "error \"unknown key\"",
		Cause: "internal/tmux/tmux.go:232 internal/muxd/keys.go:103"},
	{ID: "literal-size-limit", Bug: true,
		Summary: "BUG: tmux SendLiteral fails for text over ~16 KiB (tmux's command size limit); `pairmux send --text` with a large paste fails on tmux only",
		Tmux:    "error \"command too long\", nothing delivered", Builtin: "delivered (input queue bound 8 MiB)",
		Cause: "internal/tmux/tmux.go:225-227 internal/muxd/server.go:62"},

	// Lifecycle.
	{ID: "kill-process-group", Bug: true,
		Summary: "BUG (macOS observed; Linux not asserted): tmux KillWindowOf/KillServer leave a process the pane's program started in its own process group running",
		Tmux:    "the pane's program gets SIGHUP; a child in its process group survives (reparented to launchd)",
		Builtin: "the whole process group gets SIGHUP, then SIGKILL after a grace period",
		Cause:   "internal/tmux/tmux.go:298-300 internal/pty/pty_unix.go:180-189"},

	{ID: "late-server-revival", Bug: true,
		Summary: "BUG (intermittent): after concurrent EnsureSession calls, a server spawned by a losing call can take the endpoint over once KillServer has stopped the winner, so a server answers again after KillServer (it idles out after 30s)",
		Tmux:    "tmux arbitrates its own server start; nothing revives",
		Builtin: "every EnsureSession that sees no server spawns `__muxd`; a late starter acquires the endpoint lock after the kill",
		Cause:   "internal/muxd/client.go:171-179 internal/muxd/server.go:210-236"},

	{ID: "windows-log-left", Bug: true,
		Summary: "BUG (Windows only, deterministic): the built-in server's log file survives a clean exit. The spawner passes the log as both stdout and stderr; Windows duplicates each into its own handle, releaseLog closes only stderr, and a file with an open handle (opened without FILE_SHARE_DELETE) cannot be removed",
		Tmux:    "n/a (no tmux on Windows)",
		Builtin: "Unix: socket, lock and log removed; Windows: <socket>.log left in the runtime directory after every server",
		Cause:   "internal/muxd/lockfile_windows.go:19 internal/muxd/spawn_windows.go:55-56 internal/muxd/server.go:196-197"},

	// Journal.
	{ID: "pipe-toggle", Summary: "PipePaneAppend on a pane that is already journalled",
		Tmux:    "pipe-pane -o toggles: the existing pipe is CLOSED and journalling stops",
		Builtin: "no-op: journalling continues",
		Cause:   "internal/tmux/tmux.go:220 internal/muxd/server.go:404-406"},
	{ID: "journal-mode", Summary: "permissions of a journal file PipePaneAppend creates (the CLI always pre-creates it 0600)",
		Tmux: "created by `cat >>` under the umask (typically 0644)", Builtin: "created 0600",
		Cause: "internal/tmux/tmux.go:220 internal/muxd/server.go:471"},

	// Screen.
	{ID: "resize-reflow", Summary: "existing long lines when the width changes",
		Tmux: "rewrapped to the new width and joined again when it grows", Builtin: "truncated at the new width; the cut text is lost",
		Cause: "internal/vt/screen.go:998"},
	{ID: "audience-active", Summary: "PaneAudience's active flag",
		Tmux: "whether the pane's window is the session's current window", Builtin: "true whenever anyone is attached to the pane",
		Cause: "internal/tmux/extra.go:59 internal/muxd/server.go:449-453"},

	// Errors.
	{ID: "missing-pane-message", Summary: "the text of a missing-pane error (class is the same: a plain error)",
		Tmux: "\"no such pane\" (set-option) or \"tmux: unexpected pane screen\" (PaneScreen/FitPane)", Builtin: "\"can't find pane\"",
		Cause: "internal/tmux/tmux.go:249 internal/tmux/fit.go:56"},
	{ID: "display-missing-pane", Bug: true,
		Summary: "BUG: tmux `display -t <missing pane>` succeeds with empty output, so PaneTTY returns \"\", PaneAudience (0,false) and UnfitPane nil for a pane that does not exist",
		Tmux:    "no error", Builtin: "error \"can't find pane\"",
		Cause: "internal/tmux/extra.go:43 internal/tmux/extra.go:59 internal/tmux/fit.go:113-117"},
	{ID: "screen-unsupported", Summary: "PaneScreen on a multiplexer too old for fitting",
		Tmux: "succeeds (display needs no new feature)", Builtin: "ErrFitUnsupported from an older server",
		Cause: "internal/muxd/client.go:376-381"},
	{ID: "unfit-unsupported", Summary: "UnfitPane on a multiplexer too old for fitting",
		Tmux: "the raw tmux error (not mapped to ErrFitUnsupported)", Builtin: "ErrFitUnsupported",
		Cause: "internal/tmux/fit.go:131"},

	// Teardown.
	{ID: "tmux-socket-left", Bug: true,
		Summary: "BUG: KillServer leaves the tmux socket file behind, so throwaway endpoints (doctor probes, nested layers) accumulate stale sockets",
		Tmux:    "socket file remains after the server exits", Builtin: "socket, lock and log removed",
		Cause: "internal/tmux/extra.go:32"},
}
