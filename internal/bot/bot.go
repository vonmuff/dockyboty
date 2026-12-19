package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// StatusProvider returns a formatted HTML summary for the /status bot command.
type StatusProvider func(ctx context.Context) string

// AnalyzeProvider runs AI log diagnosis for a container name or ID and returns HTML text.
type AnalyzeProvider func(ctx context.Context, target string) string

// AskProvider runs the read-only Ops agent for a free-form question and returns HTML text.
type AskProvider func(ctx context.Context, question string) string

// Bot is a lightweight Telegram Bot API client using stdlib net/http.
type Bot struct {
	token           string
	adminID         int64
	webAppURL       string
	baseURL         string
	httpClient      *http.Client
	pollClient      *http.Client
	statusProvider  StatusProvider
	analyzeProvider AnalyzeProvider
	askProvider     AskProvider
	sem             chan struct{}
	logger          *slog.Logger
}

// New creates a Telegram Bot bound strictly to adminID.
func New(token string, adminID int64, webAppURL string, statusProvider StatusProvider, logger *slog.Logger) *Bot {
	if logger == nil {
		logger = slog.Default()
	}
	return &Bot{
		token:          token,
		adminID:        adminID,
		webAppURL:      strings.TrimSpace(webAppURL),
		baseURL:        "https://api.telegram.org",
		httpClient:     &http.Client{Timeout: 10 * time.Second},
		pollClient:     &http.Client{Timeout: 35 * time.Second},
		statusProvider: statusProvider,
		sem:            make(chan struct{}, 4),
		logger:         logger,
	}
}

// SetAnalyzeProvider attaches an optional handler for the /analyze <container> command.
func (b *Bot) SetAnalyzeProvider(p AnalyzeProvider) {
	b.analyzeProvider = p
}

// SetAskProvider attaches an optional handler for the /ask <question> command.
func (b *Bot) SetAskProvider(p AskProvider) {
	b.askProvider = p
}

// Run starts long polling for incoming Telegram messages until ctx is canceled.
func (b *Bot) Run(ctx context.Context) {
	if b.token == "" || b.adminID == 0 {
		b.logger.Info("telegram bot disabled (missing token or ADMIN_ID)")
		return
	}

	b.logger.Info("telegram bot polling started", "admin_id", b.adminID)
	var (
		offset  int64
		backoff = 2 * time.Second
		wg      sync.WaitGroup
	)
	defer wg.Wait()

	for {
		if ctx.Err() != nil {
			return
		}

		updates, err := b.getUpdates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			b.logger.Warn("telegram getUpdates failed", "err", err, "retry_in", backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}

		backoff = 2 * time.Second
		for _, upd := range updates {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			b.dispatchUpdate(ctx, &wg, upd)
		}
	}
}

func (b *Bot) dispatchUpdate(ctx context.Context, wg *sync.WaitGroup, upd update) {
	if upd.Message == nil || upd.Message.From == nil || upd.Message.From.ID != b.adminID {
		return
	}
	if b.sem == nil {
		b.handleUpdate(ctx, upd)
		return
	}
	select {
	case b.sem <- struct{}{}:
	case <-ctx.Done():
		return
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() { <-b.sem }()
		b.handleUpdate(ctx, upd)
	}()
}

// SendAlert sends a proactive HTML-formatted notification to ADMIN_ID.
func (b *Bot) SendAlert(ctx context.Context, text string) error {
	if b.token == "" || b.adminID == 0 {
		b.logger.Info("alert (telegram disabled)", "text", text)
		return nil
	}
	return b.sendMessage(ctx, b.adminID, text, nil)
}

type update struct {
	UpdateID int64    `json:"update_id"`
	Message  *message `json:"message,omitempty"`
}

type message struct {
	MessageID int64  `json:"message_id"`
	From      *user  `json:"from,omitempty"`
	Chat      chat   `json:"chat"`
	Text      string `json:"text"`
}

type user struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

type chat struct {
	ID int64 `json:"id"`
}

func (b *Bot) handleUpdate(ctx context.Context, upd update) {
	if upd.Message == nil || upd.Message.From == nil {
		return
	}
	// Strict whitelist: silently ignore everyone except ADMIN_ID.
	if upd.Message.From.ID != b.adminID {
		return
	}

	text := strings.TrimSpace(upd.Message.Text)
	if text == "" {
		return
	}

	cmd, arg, _ := strings.Cut(text, " ")
	cmd, _, _ = strings.Cut(cmd, "@")

	switch cmd {
	case "/start":
		b.handleStart(ctx, upd.Message.Chat.ID)
	case "/status":
		b.handleStatus(ctx, upd.Message.Chat.ID)
	case "/analyze":
		b.handleAnalyze(ctx, upd.Message.Chat.ID, strings.TrimSpace(arg))
	case "/ask":
		b.handleAsk(ctx, upd.Message.Chat.ID, strings.TrimSpace(arg))
	case "/help":
		help := "<b>DockyBoty</b>\n/start — открыть Mini App\n/status — краткая сводка сервера и Docker"
		if b.analyzeProvider != nil {
			help += "\n/analyze &lt;container&gt; — разбор логов контейнера"
		}
		if b.askProvider != nil {
			help += "\n/ask &lt;вопрос&gt; — спросить read-only Ops-агента"
		}
		_ = b.sendMessage(ctx, upd.Message.Chat.ID, help, nil)
	}
}

func (b *Bot) handleStart(ctx context.Context, chatID int64) {
	var markup any
	msg := "<b>DockyBoty</b> — карманный Ops-пульт.\nИспользуй кнопку ниже или команду /status."
	if b.webAppURL != "" {
		markup = map[string]any{
			"inline_keyboard": [][]map[string]any{
				{
					{
						"text":    "Открыть Ops-пульт",
						"web_app": map[string]string{"url": b.webAppURL},
					},
				},
			},
		}
	}
	if err := b.sendMessage(ctx, chatID, msg, markup); err != nil {
		b.logger.Warn("failed to reply /start", "err", err)
	}
}

func (b *Bot) handleStatus(ctx context.Context, chatID int64) {
	text := "Статус недоступен."
	if b.statusProvider != nil {
		text = b.statusProvider(ctx)
	}
	if err := b.sendMessage(ctx, chatID, text, nil); err != nil {
		b.logger.Warn("failed to reply /status", "err", err)
	}
}

func (b *Bot) handleAnalyze(ctx context.Context, chatID int64, target string) {
	if b.analyzeProvider == nil {
		_ = b.sendMessage(ctx, chatID, "AI-разбор логов не настроен (укажите <code>AI_API_KEY</code>).", nil)
		return
	}
	if target == "" {
		_ = b.sendMessage(ctx, chatID, "Использование: <code>/analyze &lt;имя_контейнера&gt;</code>", nil)
		return
	}
	text := b.analyzeProvider(ctx, target)
	if err := b.sendMessage(ctx, chatID, text, nil); err != nil {
		b.logger.Warn("failed to reply /analyze", "err", err)
	}
}

func (b *Bot) handleAsk(ctx context.Context, chatID int64, question string) {
	if b.askProvider == nil {
		_ = b.sendMessage(ctx, chatID, "Ops-агент не настроен (укажите <code>AI_API_KEY</code>).", nil)
		return
	}
	if question == "" {
		_ = b.sendMessage(ctx, chatID, "Использование: <code>/ask Почему тормозит сервер?</code>", nil)
		return
	}
	text := b.askProvider(ctx, question)
	if err := b.sendMessage(ctx, chatID, text, nil); err != nil {
		b.logger.Warn("failed to reply /ask", "err", err)
	}
}

func (b *Bot) getUpdates(ctx context.Context, offset int64) ([]update, error) {
	payload := map[string]any{
		"offset":          offset,
		"timeout":         25,
		"allowed_updates": []string{"message"},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/bot%s/getUpdates", b.baseURL, b.token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := b.pollClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result struct {
		OK          bool     `json:"ok"`
		Description string   `json:"description"`
		Result      []update `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode getUpdates: %w", err)
	}
	if !result.OK {
		return nil, fmt.Errorf("telegram api error: %s", result.Description)
	}
	return result.Result, nil
}

func (b *Bot) sendMessage(ctx context.Context, chatID int64, text string, replyMarkup any) error {
	payload := map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if replyMarkup != nil {
		payload["reply_markup"] = replyMarkup
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", b.baseURL, b.token)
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
		return fmt.Errorf("telegram sendMessage (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

// EscapeHTML safely escapes dynamic values inserted into HTML Telegram messages.
func EscapeHTML(s string) string {
	return html.EscapeString(s)
}
