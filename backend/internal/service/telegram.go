package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	telegramTokenPattern = regexp.MustCompile(`^[1-9][0-9]{0,19}:[a-zA-Z0-9_-]{1,128}$`)
	telegramChatPattern  = regexp.MustCompile(`^(-?[1-9][0-9]{0,18}|@[a-zA-Z][a-zA-Z0-9_]{3,31})$`)
	errTelegramToken     = infraerrors.BadRequest("TELEGRAM_TOKEN_INVALID", "Check the Telegram bot token")
	errTelegramChat      = infraerrors.BadRequest("TELEGRAM_CHAT_INVALID", "Check the Telegram chat ID and bot permissions")
	errTelegramSend      = infraerrors.New(http.StatusBadGateway, "TELEGRAM_SEND_FAILED", "Could not send the Telegram message")
)

// The bot token is part of the URL. Never follow redirects or return transport
// errors, response descriptions or request details to callers (including logs).
type telegramClient struct {
	transport http.RoundTripper
}

func (c telegramClient) send(ctx context.Context, token, chatID, text string) error {
	if !telegramTokenPattern.MatchString(token) {
		return errTelegramToken
	}
	if !telegramChatPattern.MatchString(chatID) {
		return errTelegramChat
	}
	body, err := json.Marshal(map[string]any{
		"chat_id": chatID, "text": text,
		"link_preview_options": map[string]bool{"is_disabled": true},
	})
	if err != nil {
		return errTelegramSend
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+token+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return errTelegramSend
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{
		Transport:     c.transport,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return errTelegramSend
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusNotFound:
		return errTelegramToken
	case http.StatusBadRequest, http.StatusForbidden:
		return errTelegramChat
	case http.StatusTooManyRequests:
		return infraerrors.TooManyRequests("TELEGRAM_RATE_LIMITED", "Telegram rate limit reached; try again later")
	case http.StatusOK:
		var result struct {
			OK bool `json:"ok"`
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if err == nil && json.Unmarshal(data, &result) == nil && result.OK {
			return nil
		}
	}
	return errTelegramSend
}
