package config

import (
	"testing"
	"time"
)

func mapLookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestLoadFromLookup_RequiresCredentialsByDefault(t *testing.T) {
	if _, err := LoadFromLookup(mapLookup(map[string]string{})); err == nil {
		t.Fatal("expected error when TELEGRAM_BOT_TOKEN and ADMIN_ID are missing")
	}
}

func TestLoadFromLookup_DevBypassAllowsEmptyCredentials(t *testing.T) {
	cfg, err := LoadFromLookup(mapLookup(map[string]string{
		"DEV_AUTH_BYPASS": "true",
		"SSL_DOMAINS":     "example.com, api.example.com ",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.DevAuthBypass {
		t.Fatal("expected DevAuthBypass=true")
	}
	if cfg.ListenAddr != ":8080" {
		t.Fatalf("expected default ListenAddr :8080, got %q", cfg.ListenAddr)
	}
	if len(cfg.SSLDomains) != 2 || cfg.SSLDomains[0] != "example.com" || cfg.SSLDomains[1] != "api.example.com" {
		t.Fatalf("unexpected SSLDomains: %#v", cfg.SSLDomains)
	}
}

func TestLoadFromLookup_ValidProductionConfig(t *testing.T) {
	cfg, err := LoadFromLookup(mapLookup(map[string]string{
		"TELEGRAM_BOT_TOKEN":   "123456:ABCDEF",
		"ADMIN_ID":             "42",
		"LISTEN_ADDR":          "127.0.0.1:9090",
		"AUTH_MAX_AGE":         "2h",
		"ALERT_RAM_THRESHOLD":  "85",
		"ALERT_DISK_THRESHOLD": "80",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.AdminID != 42 || cfg.ListenAddr != "127.0.0.1:9090" || cfg.AuthMaxAge != 2*time.Hour {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.AIModel != "gemini-3.5-flash-lite" || cfg.AITimeout != 20*time.Second || cfg.AIAPIKey != "" {
		t.Fatalf("unexpected AI defaults: model=%q timeout=%v key=%q", cfg.AIModel, cfg.AITimeout, cfg.AIAPIKey)
	}
}

func TestLoadFromLookup_CustomAIConfig(t *testing.T) {
	cfg, err := LoadFromLookup(mapLookup(map[string]string{
		"DEV_AUTH_BYPASS": "true",
		"AI_API_KEY":      "test-key",
		"AI_MODEL":        "gemini-2.5-pro",
		"AI_API_URL":      "https://api.example.com/v1/chat/completions",
		"AI_TIMEOUT":      "30s",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.AIAPIKey != "test-key" || cfg.AIModel != "gemini-2.5-pro" || cfg.AIAPIURL != "https://api.example.com/v1/chat/completions" || cfg.AITimeout != 30*time.Second {
		t.Fatalf("unexpected AI config: %+v", cfg)
	}
}
