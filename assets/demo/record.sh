#!/bin/sh
# Records the README's handoff animation (handoff.cast) and renders it to
# handoff.gif. Needs go, tmux 3.2+ and agg (https://github.com/asciinema/agg).
#
#   assets/demo/record.sh
#
# The recording is pairmux recording itself. An outer pairmux terminal on the
# built-in backend (which keeps real output timing) runs a two-pane tmux
# screen: "agent" on the left, "you" on the right. This script types into the
# panes at a human pace; everything on screen is the real output of the
# commands typed, against a second, separate pairmux server. Then
# `pairmux export --cast` writes the outer terminal's journal and agg renders
# it.
#
# Only the deploy script is a stand-in (there is no real staging host): it
# turns echo off and reads a password, as ssh does. Everything runs in a
# throwaway HOME with a neutral prompt, on its own pairmux sockets and tmux
# servers, which are removed at the end; nothing from this machine (user,
# host, paths) is on screen. --notify is pointed at a no-op osascript /
# notify-send so no notification fires while recording.
set -eu
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
OUT=$ROOT/assets/demo
COLS=106
ROWS=28
for t in go tmux agg; do
	command -v "$t" >/dev/null || { echo "record.sh: $t not found" >&2; exit 1; }
done

# The physical path (/tmp is a symlink on macOS), so that bash sees $PWD under
# $HOME and prompts "~" rather than a directory name.
WORK=$(cd "$(mktemp -d /tmp/pmxdemo.XXXXXX)" && pwd -P)
OUTER="pmxdemo-rec-$$"     # pairmux server that records the screen
INNER="pmxdemo-demo-$$"    # pairmux server the demo's commands talk to
STAGE="$(command -v tmux) -L pmxdemo-stage-$$"
HOST="$(command -v tmux) -L pmxdemo-host-$$"
P="$WORK/bin/pairmux"
cleanup() {
	$HOST kill-server 2>/dev/null || true
	$STAGE kill-server 2>/dev/null || true
	PAIRMUX_STATE_DIR="$WORK/inner" "$P" --socket "$INNER" kill --all >/dev/null 2>&1 || true
	PAIRMUX_STATE_DIR="$WORK/outer" "$P" --socket "$OUTER" kill --all >/dev/null 2>&1 || true
	# A built-in server with no terminals exits by itself after 30 s; do not wait.
	pkill -f "pairmux __muxd --socket $INNER\$" 2>/dev/null || true
	pkill -f "pairmux __muxd --socket $OUTER\$" 2>/dev/null || true
	rm -rf "$WORK"
}
trap cleanup EXIT INT TERM

mkdir -p "$WORK/bin" "$WORK/home/shop" "$WORK/inner" "$WORK/outer"
(cd "$ROOT" && go build -o "$P" ./cmd/pairmux)
for n in osascript notify-send; do
	printf '#!/bin/sh\nexit 0\n' >"$WORK/bin/$n"
	chmod +x "$WORK/bin/$n"
done
cat >"$WORK/home/shop/deploy.sh" <<'EOF'
#!/bin/sh
# Stand-in for a deploy over ssh: the password prompt really turns echo off.
if [ "${1:-}" = --status ]; then
	echo "staging: v2.4.1 live, 3/3 healthy"
	exit 0
fi
printf "deploy@%s's password: " "$1"
stty -echo
IFS= read -r _
stty echo
printf '\n'
sleep 0.4
echo "uploading v2.4.1 ... done"
echo "v2.4.1 is live on $1"
EOF
chmod +x "$WORK/home/shop/deploy.sh"
# The deploy terminal's shell, and the two panes' shells.
printf '%s\n' "PS1='\\W \\$ '" >"$WORK/home/.bashrc"
printf '%s\n' "PS1='\\n\\[\\e[1;32m\\]\\$\\[\\e[0m\\] '" >"$WORK/agent.rc"
printf '%s\n' "PS1='\\n\\[\\e[1;36m\\]\\$\\[\\e[0m\\] '" >"$WORK/you.rc"

# A clean environment: nothing from this shell (or an enclosing pairmux
# terminal) leaks into the recording.
ENV="env -i HOME=$WORK/home PATH=$WORK/bin:/usr/bin:/bin USER=dev LOGNAME=dev \
LANG=en_US.UTF-8 BASH_SILENCE_DEPRECATION_WARNING=1 PAIRMUX_BACKEND=builtin \
PAIRMUX_SHELL=/bin/bash PAIRMUX_NOTIFY=off"
PANE="$ENV TERM=screen-256color PAIRMUX_SOCKET=$INNER PAIRMUX_STATE_DIR=$WORK/inner"

cat >"$WORK/stage.conf" <<EOF
set -g status off
set -g prefix None
unbind C-b
set -g escape-time 0
set -g allow-rename off
set -g set-titles off
set -g default-terminal screen-256color
set -g pane-border-status top
set -g pane-border-lines single
set -g pane-border-style fg=colour244
set -g pane-active-border-style fg=colour244
# The label of the pane being typed in lights up.
set -g pane-border-format '#{?#{==:#{pane_index},0},#{?pane_active,#[fg=green#,bold],#[fg=colour244]} agent ,#{?pane_active,#[fg=cyan#,bold],#[fg=colour244]} you }'
EOF
# The outer terminal's program: wait until the recording client below has
# sized the pane, then draw the stage.
cat >"$WORK/stage.sh" <<EOF
#!/bin/sh
until [ "\$(stty size)" = "$ROWS $COLS" ]; do sleep 0.1; done
cd "$WORK/home"
exec $STAGE -f "$WORK/stage.conf" new-session -s demo \
	"$PANE bash --rcfile $WORK/agent.rc -i" \; \
	split-window -h -l 38 "$PANE bash --rcfile $WORK/you.rc -i" \; \
	select-pane -t 0
EOF

# The outer, recorded terminal, and a client that sizes it to COLSxROWS.
OENV="$ENV TERM=xterm-256color PAIRMUX_SOCKET=$OUTER PAIRMUX_STATE_DIR=$WORK/outer"
$OENV "$P" new --name stage --cmd "sh $WORK/stage.sh" >/dev/null
$HOST -f /dev/null new-session -d -x "$COLS" -y "$ROWS" "$OENV $P attach stage"
$HOST set -g status off

# --- driving the stage ------------------------------------------------------
wait_for() { # wait_for <pane> <grep -E pattern>
	i=0
	until $STAGE capture-pane -p -t "demo:0.$1" 2>/dev/null | grep -Eq -- "$2"; do
		i=$((i + 1))
		[ $i -lt 300 ] || { echo "record.sh: timed out waiting for /$2/ in pane $1" >&2; $OENV "$P" peek stage >&2; $HOST capture-pane -p >&2; exit 1; }
		sleep 0.1
	done
}
type_in() { # type_in <pane> <text>: one key per tmux call (~30 ms), a typing pace
	s=$2
	while [ -n "$s" ]; do
		rest=${s#?}
		$STAGE send-keys -t "demo:0.$1" -l "${s%"$rest"}"
		s=$rest
	done
}
say() { # say <pane> <command>: type a command and press Enter
	$STAGE select-pane -t "demo:0.$1"
	type_in "$1" "$2"
	sleep 0.3
	$STAGE send-keys -t "demo:0.$1" Enter
}

wait_for 0 '\$'
wait_for 1 '\$'
sleep 0.8
say 0 'pairmux new --name deploy'
wait_for 0 'created'
sleep 0.3
say 0 'pairmux run deploy "cd shop && ./deploy.sh staging"'
wait_for 0 'hand off to the human'
sleep 2.2 # the reply: awaiting-input, a secret prompt; do not type it
say 0 'pairmux wait deploy --human --notify'
sleep 0.5
say 1 'pairmux attach deploy'
wait_for 1 'password:'
sleep 0.7
type_in 1 'hunter22'
sleep 0.3
$STAGE send-keys -t demo:0.1 Enter
wait_for 1 'is live'
wait_for 0 'done'
sleep 1.5 # the agent's wait has returned
$STAGE send-keys -t demo:0.1 C-b d
wait_for 1 'detached'
sleep 0.3
say 0 'pairmux run deploy "./deploy.sh --status"'
wait_for 0 'healthy'
sleep 1.0

# --- export and render -------------------------------------------------------
# The export is redacted (the default, identity masking included) and must find
# nothing to mask: nothing on the stage is secret or from this machine.
$OENV "$P" export stage --cast --idle-limit 2.5s -o "$WORK/handoff.cast" >"$WORK/export.txt"
masked=$(sed -n 's/^ *masked *//p' "$WORK/export.txt")
case "$masked" in
'' | 0) ;;
*"(assignment "[0-9]*", secret-prompt "[0-9]*")" | *"(secret-prompt "[0-9]*")")
	# A known false positive: when tmux draws the text that follows the
	# password prompt with cursor moves and no newline (it does, some runs),
	# the secret-prompt rules mask all of it, up to the next newline: the
	# deploy output, the agent's "done", the pane borders. The password is
	# never echoed, so there is nothing for them to hide; export again without
	# redaction, and let the identity check below stand in for it.
	echo "record.sh: redaction masked $masked (known false positive); exporting with --no-redact" >&2
	$OENV "$P" export stage --cast --idle-limit 2.5s --no-redact --force -o "$WORK/handoff.cast" >/dev/null
	;;
*)
	echo "record.sh: the export masked something: $masked" >&2
	cat "$WORK/export.txt" >&2
	exit 1
	;;
esac
for word in "$(id -un)" "$(hostname)" "$(hostname -s)" "$ROOT" "$WORK" "$(cd ~ && pwd -P)"; do
	if grep -Fq -- "$word" "$WORK/handoff.cast"; then
		echo "record.sh: the cast contains this machine's identity ($word)" >&2
		exit 1
	fi
done
cp "$WORK/handoff.cast" "$OUT/handoff.cast"
chmod 644 "$OUT/handoff.cast"
# Rendered at twice the README's width (830 px), so it stays sharp on HiDPI
# screens.
agg --theme github-dark --font-size 28 --line-height 1.3 --idle-time-limit 2.5 \
	--last-frame-duration 4 -q "$OUT/handoff.cast" "$OUT/handoff.gif"
echo "export masked: $masked"
ls -l "$OUT/handoff.cast" "$OUT/handoff.gif"
