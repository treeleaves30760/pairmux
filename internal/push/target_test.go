package push

import (
	"strings"
	"testing"
)

func TestParseTargetDetectsKind(t *testing.T) {
	tests := []struct {
		spec string
		want Kind
	}{
		{"https://ntfy.sh/my-topic", KindNtfy},
		{"https://hooks.slack.com/services/T0/B0/XYZ", KindSlack},
		{"https://discord.com/api/webhooks/1/abc", KindDiscord},
		{"https://discordapp.com/api/webhooks/1/abc", KindDiscord},
		{"https://ptb.discord.com/api/webhooks/1/abc", KindDiscord},
		{"https://discord.com/channels/1", KindWebhook}, // not a webhook path
		{"https://api.telegram.org/bot123:ABC/sendMessage?chat_id=42", KindTelegram},
		{"https://api.day.app/devicekey", KindBark},
		{"https://example.com/hook", KindWebhook},
		{"http://localhost:8080/hook", KindWebhook},
		{"ntfy+https://ntfy.example.com/topic", KindNtfy},
		{"NTFY+https://ntfy.example.com/topic", KindNtfy},
		{"bark+https://bark.example.com/key", KindBark},
		{"slack+https://chat.example.com/hook", KindSlack},
		{"webhook+https://ntfy.sh/topic", KindWebhook}, // explicit kind wins over detection
		{"cmd /usr/local/bin/page-me --loud", KindCmd},
		{"  cmd\tpage-me  ", KindCmd},
	}
	for _, tt := range tests {
		got, err := ParseTarget(tt.spec)
		if err != nil {
			t.Fatalf("ParseTarget(%q): %v", tt.spec, err)
		}
		if got.Kind != tt.want {
			t.Fatalf("ParseTarget(%q).Kind = %q, want %q", tt.spec, got.Kind, tt.want)
		}
	}
}

func TestParseTargetCmdKeepsCommandLine(t *testing.T) {
	got, err := ParseTarget("cmd ~/bin/page-me --to 'me' ")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cmd != "~/bin/page-me --to 'me'" {
		t.Fatalf("Cmd = %q", got.Cmd)
	}
}

// TestParseTargetErrorsNeverQuoteTheSpec: a mistyped target is still a
// credential, and its error lands in envelopes and doctor.
func TestParseTargetErrorsNeverQuoteTheSpec(t *testing.T) {
	bad := []string{
		"",
		"cmd",
		"cmd   ",
		"ftp://secret-host/secret-path",
		"secret-token-without-scheme",
		"https:///secret-path-no-host",
		"pager+https://example.com/secret-path",
		"https://api.telegram.org/notabot/secret?chat_id=1",
		"https://api.telegram.org/botSECRET/sendMessage",
		"https://ntfy.sh/",
		"https://api.day.app/",
	}
	for _, spec := range bad {
		_, err := ParseTarget(spec)
		if err == nil {
			t.Fatalf("ParseTarget(%q) accepted", spec)
		}
		for _, secret := range []string{"secret", "SECRET"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("ParseTarget(%q) error quotes the spec: %v", spec, err)
			}
		}
	}
}

func TestRedacted(t *testing.T) {
	tests := []struct{ spec, want string }{
		{"https://ntfy.sh/secret-topic?auth=tok", "ntfy https://ntfy.sh"},
		{"https://user:pass@ntfy.sh/secret", "ntfy https://ntfy.sh"},
		{"https://hooks.slack.com/services/T0/B0/SECRET", "slack https://hooks.slack.com"},
		{"https://api.telegram.org/bot123:SECRET/sendMessage?chat_id=42", "telegram https://api.telegram.org"},
		{"webhook+http://127.0.0.1:9000/secret", "webhook http://127.0.0.1:9000"},
		{"cmd curl -u me:SECRET https://x", "cmd"},
	}
	for _, tt := range tests {
		tg, err := ParseTarget(tt.spec)
		if err != nil {
			t.Fatalf("ParseTarget(%q): %v", tt.spec, err)
		}
		if got := tg.Redacted(); got != tt.want {
			t.Fatalf("Redacted(%q) = %q, want %q", tt.spec, got, tt.want)
		}
	}
}
