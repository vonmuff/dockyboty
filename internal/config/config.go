package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime settings loaded from environment variables.
type Config struct {
	ListenAddr string

	BotToken  string
	AdminID   int64
	WebAppURL string

	DevAuthBypass bool
	AuthMaxAge    time.Duration

	HostProc     string
	HostRoot     string
	DockerSocket string
	MockDocker   bool

	AlertRAMThreshold  float64
	AlertDiskThreshold float64
	AlertCooldown      time.Duration
	SSLDomains         []string
	SSLWarnDays        int

	AIAPIKey  string
	AIModel   string
	AIAPIURL  string
	AITimeout time.Duration
}

// Load reads optional .env (without overriding existing process env) and parses Config.
func Load() (Config, error) {
	_ = loadDotEnv(".env")
	return LoadFromLookup(os.LookupEnv)
}

// LoadFromLookup parses Config using the provided env lookup function (useful for tests).
func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		ListenAddr:         getString(lookup, "LISTEN_ADDR", ":8080"),
		BotToken:           getString(lookup, "TELEGRAM_BOT_TOKEN", ""),
		WebAppURL:          getString(lookup, "WEBAPP_URL", ""),
		HostProc:           getString(lookup, "HOST_PROC", "/proc"),
		HostRoot:           getString(lookup, "HOST_ROOT", "/"),
		DockerSocket:       getString(lookup, "DOCKER_SOCKET", "/var/run/docker.sock"),
		AuthMaxAge:         24 * time.Hour,
		AlertRAMThreshold:  90,
		AlertDiskThreshold: 85,
		AlertCooldown:      15 * time.Minute,
		SSLWarnDays:        14,
		AIAPIKey:           getString(lookup, "AI_API_KEY", ""),
		AIModel:            getString(lookup, "AI_MODEL", "gemini-3.5-flash-lite"),
		AIAPIURL:           getString(lookup, "AI_API_URL", "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions"),
		AITimeout:          20 * time.Second,
	}

	var err error
	if cfg.AdminID, err = getInt64(lookup, "ADMIN_ID", 0); err != nil {
		return Config{}, fmt.Errorf("invalid ADMIN_ID: %w", err)
	}
	if cfg.DevAuthBypass, err = getBool(lookup, "DEV_AUTH_BYPASS", false); err != nil {
		return Config{}, fmt.Errorf("invalid DEV_AUTH_BYPASS: %w", err)
	}
	if cfg.MockDocker, err = getBool(lookup, "MOCK_DOCKER", false); err != nil {
		return Config{}, fmt.Errorf("invalid MOCK_DOCKER: %w", err)
	}
	if cfg.AuthMaxAge, err = getDuration(lookup, "AUTH_MAX_AGE", 24*time.Hour); err != nil {
		return Config{}, fmt.Errorf("invalid AUTH_MAX_AGE: %w", err)
	}
	if cfg.AlertRAMThreshold, err = getFloat64(lookup, "ALERT_RAM_THRESHOLD", 90); err != nil {
		return Config{}, fmt.Errorf("invalid ALERT_RAM_THRESHOLD: %w", err)
	}
	if cfg.AlertDiskThreshold, err = getFloat64(lookup, "ALERT_DISK_THRESHOLD", 85); err != nil {
		return Config{}, fmt.Errorf("invalid ALERT_DISK_THRESHOLD: %w", err)
	}
	if cfg.AlertCooldown, err = getDuration(lookup, "ALERT_COOLDOWN", 15*time.Minute); err != nil {
		return Config{}, fmt.Errorf("invalid ALERT_COOLDOWN: %w", err)
	}
	if cfg.SSLWarnDays, err = getInt(lookup, "SSL_WARN_DAYS", 14); err != nil {
		return Config{}, fmt.Errorf("invalid SSL_WARN_DAYS: %w", err)
	}
	if cfg.AITimeout, err = getDuration(lookup, "AI_TIMEOUT", 20*time.Second); err != nil {
		return Config{}, fmt.Errorf("invalid AI_TIMEOUT: %w", err)
	}

	rawDomains := getString(lookup, "SSL_DOMAINS", "")
	if rawDomains != "" {
		for _, part := range strings.Split(rawDomains, ",") {
			d := strings.TrimSpace(part)
			if d != "" {
				cfg.SSLDomains = append(cfg.SSLDomains, d)
			}
		}
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks required settings and sane numeric ranges.
func (c Config) Validate() error {
	if !c.DevAuthBypass {
		if c.BotToken == "" {
			return errors.New("TELEGRAM_BOT_TOKEN is required when DEV_AUTH_BYPASS is false")
		}
		if c.AdminID == 0 {
			return errors.New("ADMIN_ID is required when DEV_AUTH_BYPASS is false")
		}
	}
	if c.AuthMaxAge <= 0 {
		return errors.New("AUTH_MAX_AGE must be positive")
	}
	if c.AlertRAMThreshold <= 0 || c.AlertRAMThreshold > 100 {
		return errors.New("ALERT_RAM_THRESHOLD must be in (0, 100]")
	}
	if c.AlertDiskThreshold <= 0 || c.AlertDiskThreshold > 100 {
		return errors.New("ALERT_DISK_THRESHOLD must be in (0, 100]")
	}
	if c.AlertCooldown < 0 {
		return errors.New("ALERT_COOLDOWN must be non-negative")
	}
	if c.SSLWarnDays < 0 {
		return errors.New("SSL_WARN_DAYS must be non-negative")
	}
	if c.AITimeout <= 0 {
		return errors.New("AI_TIMEOUT must be positive")
	}
	return nil
}

func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	return scanner.Err()
}

func getString(lookup func(string) (string, bool), key, def string) string {
	if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func getInt(lookup func(string) (string, bool), key string, def int) (int, error) {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def, nil
	}
	return strconv.Atoi(strings.TrimSpace(v))
}

func getInt64(lookup func(string) (string, bool), key string, def int64) (int64, error) {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def, nil
	}
	return strconv.ParseInt(strings.TrimSpace(v), 10, 64)
}

func getFloat64(lookup func(string) (string, bool), key string, def float64) (float64, error) {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def, nil
	}
	return strconv.ParseFloat(strings.TrimSpace(v), 64)
}

func getBool(lookup func(string) (string, bool), key string, def bool) (bool, error) {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def, nil
	}
	return strconv.ParseBool(strings.TrimSpace(v))
}

func getDuration(lookup func(string) (string, bool), key string, def time.Duration) (time.Duration, error) {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def, nil
	}
	return time.ParseDuration(strings.TrimSpace(v))
}
