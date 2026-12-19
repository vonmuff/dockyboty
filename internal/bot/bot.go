package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

type Bot struct {
	token      string
	adminID    int64
	webAppURL  string
	baseURL    string
	httpClient *http.Client
	logger     *slog.Logger
}

func New(token string, adminID int64, webAppURL string, logger *slog.Logger) *Bot {
	if logger == nil {
		logger = slog.Default()
	}
	return &Bot{
		token:      strings.TrimSpace(token),
		adminID:    adminID,
		webAppURL:  strings.TrimSpace(webAppURL),
		baseURL:    "https://api.telegram.org",
		httpClient: &http.Client{Timeout: 10 * time.Second},
		logger:     logger,
	}
}

// SetupMenuButton configures the chat menu button for ADMIN_ID to launch the Mini App.
func (b *Bot) SetupMenuButton(ctx context.Context) error {
	if b.token == "" || b.adminID == 0 || b.webAppURL == "" {
		return nil
	}
	payload := map[string]any{
		"chat_id": b.adminID,
		"menu_button": map[string]any{
			"type":    "web_app",
			"text":    "Ops",
			"web_app": map[string]string{"url": b.webAppURL},
		},
	}
	return b.postJSON(ctx, "setChatMenuButton", payload)
}

func (b *Bot) SendAlert(ctx context.Context, text string) error {
	if b.token == "" || b.adminID == 0 {
		b.logger.Info("alert (telegram disabled)", "text", text)
		return nil
	}
	payload := map[string]any{
		"chat_id":                  b.adminID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	return b.postJSON(ctx, "sendMessage", payload)
}

func (b *Bot) postJSON(ctx context.Context, method string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/bot%s/%s", b.baseURL, b.token, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("telegram %s (%d): %s", method, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}
