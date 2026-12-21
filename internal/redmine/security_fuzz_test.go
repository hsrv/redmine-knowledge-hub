package redmine

import (
	"net/url"
	"strings"
	"testing"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
)

// FuzzValidateRedmineURL verifies the SSRF invariant: validateRedmineURL must NEVER accept
// any URL whose parsed scheme or host differs from redmine.base_url.
func FuzzValidateRedmineURL(f *testing.F) {
	seeds := []string{
		"https://redmine.example.local/issues/1.json",
		"http://redmine.example.local/issues/1.json",
		"https://evil.example.com/issues/1.json",
		"https://redmine.example.local@evil.com/issues/1.json",
		"https://redmine.example.local.evil.com/issues/1.json",
		"https://127.0.0.1:8080/api/board",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"//evil.com/issues/1.json",
		"https://redmine.example.local\\@evil.com",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	cfg := config.DefaultConfig()
	cfg.Redmine.BaseURL = "https://redmine.example.local"
	client := NewLiveClient(cfg)

	f.Fuzz(func(t *testing.T, raw string) {
		err := client.validateRedmineURL(raw)
		if err != nil {
			return
		}
		u, parseErr := url.Parse(raw)
		if parseErr != nil {
			t.Fatalf("validateRedmineURL accepted unparseable URL %q", raw)
		}
		if !strings.EqualFold(u.Scheme, "https") || !strings.EqualFold(u.Host, "redmine.example.local") || u.User != nil {
			t.Fatalf("SSRF invariant violated for %q: scheme=%q host=%q user=%v", raw, u.Scheme, u.Host, u.User)
		}
	})
}

func TestValidateRedmineURLRejectsUserinfoAndSiblingSubpath(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Redmine.BaseURL = "https://intranet.example.local/redmine"
	client := NewLiveClient(cfg)

	if err := client.validateRedmineURL("https://intranet.example.local/redmine/issues/1.json"); err != nil {
		t.Fatalf("expected valid subpath URL to pass, got %v", err)
	}
	if err := client.validateRedmineURL("https://attacker:pass@intranet.example.local/redmine/issues/1.json"); err == nil {
		t.Fatal("expected userinfo URL to be rejected")
	}
	if err := client.validateRedmineURL("https://intranet.example.local/other-app/secret"); err == nil {
		t.Fatal("expected sibling path outside redmine base path to be rejected")
	}
	if err := client.validateRedmineURL("https://intranet.example.local/redmine-evil/secret"); err == nil {
		t.Fatal("expected prefix-collision path (/redmine-evil) to be rejected")
	}
}

// FuzzAutoEmojiForArticle verifies AutoEmojiForArticle never panics and always returns a non-empty emoji.
func FuzzAutoEmojiForArticle(f *testing.F) {
	f.Add("リリース手順書", "手順書", true, false)
	f.Add("LNK1104 エラー対処", "業務メモ", false, true)
	f.Add("", "", false, false)
	f.Add("Coverity 静的解析", "手順書", false, false)
	f.Fuzz(func(t *testing.T, subject, kbType string, isRoutine, hasPDF bool) {
		got := AutoEmojiForArticle(subject, kbType, isRoutine, hasPDF)
		if strings.TrimSpace(got) == "" {
			t.Fatalf("AutoEmojiForArticle returned empty string for (%q, %q, %v, %v)", subject, kbType, isRoutine, hasPDF)
		}
	})
}
