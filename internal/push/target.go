// Package push delivers the summons behind `pairmux wait --notify` off the
// desk: to a phone or chat service over HTTP (ntfy, Slack, Discord, Telegram,
// Bark, or a generic JSON webhook), or to a command the human chose.
//
// Targets are credentials — a webhook URL or a bot token is enough to post as
// the human — so nothing in this package ever renders one: Redacted shows the
// scheme and host only, delivery errors are scrubbed of the URL, and a target
// never reaches a child process's argv. What is sent is deliberately small
// (see Message): which terminal, its project (the basename of the directory it
// was created in), which host, and the command that attaches to it. Never
// terminal output, the prompt, or a full path: the screen around a prompt
// could quote a secret, and the message leaves the machine.
//
// Delivery is best-effort and bounded. Every target is sent concurrently under
// one short deadline, a failure is reported rather than retried, and nothing
// here can fail the wait that asked for it.
package push

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Kind names a delivery shape.
type Kind string

// The supported kinds. Every kind but KindCmd is an HTTP POST.
const (
	KindNtfy     Kind = "ntfy"
	KindSlack    Kind = "slack"
	KindDiscord  Kind = "discord"
	KindTelegram Kind = "telegram"
	KindBark     Kind = "bark"
	KindWebhook  Kind = "webhook"
	KindCmd      Kind = "cmd"
)

// httpKinds are the kinds a "kind+" prefix may name, in documentation order.
var httpKinds = []Kind{KindNtfy, KindSlack, KindDiscord, KindTelegram, KindBark, KindWebhook}

// Target is one place a notification is delivered to.
type Target struct {
	Kind Kind
	// URL is the endpoint of an HTTP kind. It is a credential.
	URL *url.URL
	// Cmd is the command line of KindCmd, run by the platform shell. It is the
	// human's own text; the notification never becomes part of it.
	Cmd string
}

// Redacted renders the target safely: its kind and, for an HTTP kind, the
// scheme and host. Path, query and userinfo — where services put the secret —
// are dropped. A command is shown as "cmd" alone: its text may carry a token.
func (t Target) Redacted() string {
	if t.Kind == KindCmd || t.URL == nil {
		return string(t.Kind)
	}
	return string(t.Kind) + " " + t.URL.Scheme + "://" + t.URL.Host
}

// errBadTarget is wrapped by every ParseTarget error. The messages never quote
// the spec, which may be a secret.
var errBadTarget = errors.New("bad notify target")

// ParseTarget reads one target spec:
//
//	cmd <command line>      run a command (the notification arrives in its env and stdin)
//	<kind>+https://...      an HTTP target of an explicit kind
//	https://...             an HTTP target whose kind is detected from its host
//
// A URL on a host no rule recognises is a generic JSON webhook, so a
// self-hosted ntfy or Bark server needs its kind spelled out.
func ParseTarget(spec string) (Target, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return Target{}, fmt.Errorf("%w: empty", errBadTarget)
	}
	if head, rest, ok := cutField(spec); ok && head == string(KindCmd) {
		if rest == "" {
			return Target{}, fmt.Errorf("%w: cmd needs a command line", errBadTarget)
		}
		return Target{Kind: KindCmd, Cmd: rest}, nil
	}
	if spec == string(KindCmd) {
		return Target{}, fmt.Errorf("%w: cmd needs a command line", errBadTarget)
	}

	var kind Kind
	raw := spec
	if plus := strings.Index(spec, "+"); plus > 0 && plus < strings.Index(spec, "://") {
		k := Kind(strings.ToLower(spec[:plus]))
		if !isHTTPKind(k) {
			return Target{}, fmt.Errorf("%w: unknown kind %q (use one of %s)", errBadTarget, k, kindList())
		}
		kind, raw = k, spec[plus+1:]
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Target{}, fmt.Errorf("%w: not an http(s) URL, a <kind>+URL, or cmd <command>", errBadTarget)
	}
	if kind == "" {
		kind = detectKind(u)
	}
	if kind == KindTelegram {
		if _, err := telegramToken(u); err != nil {
			return Target{}, err
		}
		if u.Query().Get("chat_id") == "" {
			return Target{}, fmt.Errorf("%w: telegram needs ?chat_id=<id> on the URL", errBadTarget)
		}
	}
	if kind == KindNtfy && strings.Trim(u.Path, "/") == "" {
		return Target{}, fmt.Errorf("%w: ntfy needs a topic in the URL path", errBadTarget)
	}
	if kind == KindBark && strings.Trim(u.Path, "/") == "" {
		return Target{}, fmt.Errorf("%w: bark needs the device key in the URL path", errBadTarget)
	}
	return Target{Kind: kind, URL: u}, nil
}

// detectKind maps the well-known public hosts to their kind.
func detectKind(u *url.URL) Kind {
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "ntfy.sh":
		return KindNtfy
	case host == "hooks.slack.com":
		return KindSlack
	case (host == "discord.com" || host == "discordapp.com" || strings.HasSuffix(host, ".discord.com")) &&
		strings.HasPrefix(u.Path, "/api/webhooks/"):
		return KindDiscord
	case host == "api.telegram.org":
		return KindTelegram
	case host == "api.day.app":
		return KindBark
	}
	return KindWebhook
}

// telegramToken extracts the bot path segment ("bot<token>") from a Telegram
// URL: https://api.telegram.org/bot<token>[/sendMessage]?chat_id=<id>.
func telegramToken(u *url.URL) (string, error) {
	seg, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	if !strings.HasPrefix(seg, "bot") || len(seg) <= len("bot") {
		return "", fmt.Errorf("%w: telegram URL must be https://api.telegram.org/bot<token>/sendMessage?chat_id=<id>", errBadTarget)
	}
	return seg, nil
}

func isHTTPKind(k Kind) bool {
	for _, h := range httpKinds {
		if h == k {
			return true
		}
	}
	return false
}

func kindList() string {
	s := make([]string, 0, len(httpKinds))
	for _, k := range httpKinds {
		s = append(s, string(k))
	}
	return strings.Join(s, ", ")
}

// cutField splits off the first whitespace-delimited word.
func cutField(s string) (head, rest string, ok bool) {
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, "", false
	}
	return s[:i], strings.TrimSpace(s[i+1:]), true
}
