package push

import (
	"os"
	"path/filepath"
	"time"
)

// RateWindow is how soon after one off-desk summons for a terminal another is
// suppressed. A handoff retried by the timeout hint (300s and up) is never
// held back by it; an agent re-arming short waits in a loop is.
const RateWindow = 60 * time.Second

// stampFile marks, in a terminal's state directory, when its human was last
// pushed. Only its modification time is used.
const stampFile = "push.stamp"

// LastSent returns when a push for the terminal whose state directory is dir
// was last started, if ever.
func LastSent(dir string) (time.Time, bool) {
	st, err := os.Stat(filepath.Join(dir, stampFile))
	if err != nil {
		return time.Time{}, false
	}
	return st.ModTime(), true
}

// MarkSent records that a push for the terminal in dir is being started.
// Best-effort: a stamp that cannot be written only loses the rate limit.
func MarkSent(dir string, now time.Time) {
	p := filepath.Join(dir, stampFile)
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		return
	}
	_ = os.Chtimes(p, now, now)
}
