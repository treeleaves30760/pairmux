//go:build integration

package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestWaitNotifyPushesOffDesk: a handoff with --notify reaches the configured
// off-desk target with the terminal and attach command only, and the envelope
// that ends the wait reports the delivery, redacted.
func TestWaitNotifyPushesOffDesk(t *testing.T) {
	e := newEnv(t, bashShell)
	bodies := make(chan []byte, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies <- b
	}))
	defer srv.Close()
	conf := filepath.Join(e.home, ".config", "pairmux", "notify.conf")
	if err := os.MkdirAll(filepath.Dir(conf), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conf, []byte("webhook+"+srv.URL+"/SECRET-PATH\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	project := filepath.Join(t.TempDir(), "shop-api")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	pmx(t, e, "new", "--name", "t1", "--cwd", project)
	pmx(t, e, "run", "t1", "printf 'Password: '; read -s pw", "--timeout", "1s")
	pollPeekStatus(t, e, "t1", "awaiting-input", 10*time.Second)

	env, code := pmx(t, e, "wait", "t1", "--human", "--notify", "--timeout", "3s")
	if code != 0 || env.Status != "timeout" {
		t.Fatalf("wait --human --notify: code=%d env=%+v, want timeout", code, env)
	}
	var pushed bool
	for _, d := range env.Notified {
		if strings.Contains(d.Target+d.Detail, "SECRET") {
			t.Fatalf("notified leaks the target: %+v", env.Notified)
		}
		if d.Target == "webhook "+srv.URL && d.Status == "sent" {
			pushed = true
		}
	}
	if !pushed {
		t.Fatalf("notified = %+v, want the webhook sent", env.Notified)
	}
	var payload struct {
		Title     string   `json:"title"`
		Message   string   `json:"message"`
		Terminals []string `json:"terminals"`
		Projects  []string `json:"projects"`
		Attach    []string `json:"attach"`
	}
	select {
	case b := <-bodies:
		if err := json.Unmarshal(b, &payload); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "Password") {
			t.Fatalf("the push quotes the prompt: %s", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no push received")
	}
	if len(payload.Projects) != 1 || payload.Projects[0] != "shop-api" ||
		payload.Title != "pairmux: t1 (shop-api) needs you" || strings.Contains(payload.Message, project) {
		t.Fatalf("project: %+v", payload)
	}
	if len(payload.Terminals) != 1 || payload.Terminals[0] != "t1" ||
		len(payload.Attach) != 1 || !strings.HasSuffix(payload.Attach[0], " attach t1") {
		t.Fatalf("payload = %+v", payload)
	}

	// The retry the timeout suggests re-sends --notify; within the rate window
	// the push is skipped rather than repeated.
	env, _ = pmx(t, e, "wait", "t1", "--human", "--notify", "--timeout", "1s")
	var skipped bool
	for _, d := range env.Notified {
		skipped = skipped || (d.Target == "webhook "+srv.URL && d.Status == "skipped")
	}
	if !skipped {
		t.Fatalf("second summons notified = %+v, want skipped", env.Notified)
	}
	pmx(t, e, "send", "t1", "--enter")
}
