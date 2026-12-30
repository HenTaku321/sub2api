package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const settingKeyTelegramNotifications = "telegram_notifications"

var (
	errTelegramSettings  = infraerrors.InternalServer("TELEGRAM_NOTIFICATION_SETTINGS_ERROR", "Could not access Telegram notification settings")
	errTelegramTokenRead = infraerrors.BadRequest("TELEGRAM_TOKEN_UNREADABLE", "Could not decrypt the saved bot token; enter it again")
)

type TelegramNotificationEvents struct {
	EffectSuccess bool `json:"effect_success"`
	EffectFailure bool `json:"effect_failure"`
	Success       bool `json:"success"`
	Failure       bool `json:"failure"`
	Incomplete    bool `json:"incomplete"`
	ModelChanged  bool `json:"model_changed"`
	FamilyChanged bool `json:"family_changed"`
	BankChanged   bool `json:"bank_changed"`
}

type TelegramNotificationOptions struct {
	Enabled       bool                       `json:"enabled"`
	ChatID        string                     `json:"chat_id"`
	IncludeManual bool                       `json:"include_manual"`
	Events        TelegramNotificationEvents `json:"events"`
}

// Keep the API response separate from both the write request and stored secret.
type TelegramNotificationSettings struct {
	TelegramNotificationOptions
	BotTokenConfigured      bool `json:"bot_token_configured"`
	EncryptionKeyConfigured bool `json:"encryption_key_configured"`
}

type TelegramNotificationUpdate struct {
	TelegramNotificationOptions
	BotToken      string `json:"bot_token"`
	ClearBotToken bool   `json:"clear_bot_token"`
}

type storedTelegramNotifications struct {
	TelegramNotificationOptions
	EncryptedToken string `json:"encrypted_bot_token,omitempty"`
	updatedAt      time.Time
}

type TelegramNotifications struct {
	settings      SettingRepository
	encryptor     SecretEncryptor
	keyConfigured bool
	telegram      telegramClient
	queue         chan dubiasNotice
}

func NewTelegramNotifications(settings SettingRepository, encryptor SecretEncryptor, cfg *config.Config) *TelegramNotifications {
	return &TelegramNotifications{
		settings:      settings,
		encryptor:     encryptor,
		keyConfigured: cfg != nil && cfg.Totp.EncryptionKeyConfigured,
		queue:         make(chan dubiasNotice, 128),
	}
}

func (n *TelegramNotifications) load(ctx context.Context) (storedTelegramNotifications, error) {
	var cfg storedTelegramNotifications
	row, err := n.settings.Get(ctx, settingKeyTelegramNotifications)
	if errors.Is(err, ErrSettingNotFound) {
		cfg.IncludeManual = true
		cfg.Events = TelegramNotificationEvents{Failure: true, ModelChanged: true, FamilyChanged: true}
		return cfg, nil
	}
	if err != nil || row == nil || json.Unmarshal([]byte(row.Value), &cfg) != nil {
		return storedTelegramNotifications{}, errTelegramSettings
	}
	cfg.updatedAt = row.UpdatedAt
	return cfg, nil
}

func (n *TelegramNotifications) Settings(ctx context.Context) (TelegramNotificationSettings, error) {
	cfg, err := n.load(ctx)
	return TelegramNotificationSettings{
		TelegramNotificationOptions: cfg.TelegramNotificationOptions,
		BotTokenConfigured:          cfg.EncryptedToken != "",
		EncryptionKeyConfigured:     n.keyConfigured,
	}, err
}

func (n *TelegramNotifications) token(cfg storedTelegramNotifications) (string, error) {
	if cfg.EncryptedToken == "" {
		return "", errTelegramToken
	}
	token, err := n.encryptor.Decrypt(cfg.EncryptedToken)
	if err != nil || !telegramTokenPattern.MatchString(token) {
		return "", errTelegramTokenRead
	}
	return token, nil
}

func (n *TelegramNotifications) Save(ctx context.Context, req TelegramNotificationUpdate) error {
	req.ChatID = strings.TrimSpace(req.ChatID)
	req.BotToken = strings.TrimSpace(req.BotToken)
	if (req.Enabled || req.ChatID != "") && !telegramChatPattern.MatchString(req.ChatID) {
		return errTelegramChat
	}
	if req.Enabled && req.Events == (TelegramNotificationEvents{}) {
		return infraerrors.BadRequest("TELEGRAM_EVENTS_REQUIRED", "Select at least one notification event")
	}
	cfg := storedTelegramNotifications{TelegramNotificationOptions: req.TelegramNotificationOptions}
	switch {
	case req.ClearBotToken:
		if req.Enabled || req.BotToken != "" {
			return errTelegramToken
		}
	case req.BotToken != "":
		if !telegramTokenPattern.MatchString(req.BotToken) {
			return errTelegramToken
		}
		if !n.keyConfigured {
			return infraerrors.BadRequest("SECRET_ENCRYPTION_KEY_NOT_CONFIGURED", "Set a fixed TOTP_ENCRYPTION_KEY before saving a Telegram bot token")
		}
		encrypted, err := n.encryptor.Encrypt(req.BotToken)
		if err != nil {
			return errTelegramSettings
		}
		cfg.EncryptedToken = encrypted
	default:
		prev, err := n.load(ctx)
		if err != nil {
			return err
		}
		if req.Enabled {
			if _, err := n.token(prev); err != nil {
				return err
			}
		}
		cfg.EncryptedToken = prev.EncryptedToken
	}
	data, err := json.Marshal(cfg)
	if err != nil || n.settings.Set(ctx, settingKeyTelegramNotifications, string(data)) != nil {
		return errTelegramSettings
	}
	return nil
}

// Testing uses the form's destination without changing the saved settings.
func (n *TelegramNotifications) Test(ctx context.Context, req TelegramNotificationUpdate) error {
	if req.ClearBotToken {
		return errTelegramToken
	}
	token := strings.TrimSpace(req.BotToken)
	if token == "" {
		cfg, err := n.load(ctx)
		if err != nil {
			return err
		}
		token, err = n.token(cfg)
		if err != nil {
			return err
		}
	}
	return n.telegram.send(ctx, token, strings.TrimSpace(req.ChatID), "Dubias · Telegram 测试通知\n消息发送成功，通知通道可用。")
}

// A single bounded worker owns delivery. Neither the admin SSE stream nor the
// scheduled workers wait for the settings store or the Telegram API.
func (n *TelegramNotifications) EnqueueDubias(p *DubiasPlan, r DubiasRun) {
	if n == nil {
		return
	}
	select {
	case n.queue <- newDubiasNotice(p, r):
	default:
		slog.Warn("dubias notification queue full", "plan", p.ID)
	}
}

func (n *TelegramNotifications) Run(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case notice := <-n.queue:
			delivery, cancel := context.WithTimeout(ctx, 12*time.Second)
			delay, err := n.deliver(delivery, notice)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Warn("dubias notification failed", "plan", notice.planID, "reason", infraerrors.Reason(err))
			}
			if delay > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
			}
		}
	}
}

func (n *TelegramNotifications) deliver(ctx context.Context, notice dubiasNotice) (time.Duration, error) {
	cfg, err := n.load(ctx)
	if err != nil {
		return 0, err
	}
	// Never reroute a backlog to a newly configured destination.
	if cfg.updatedAt.After(notice.at) || !notice.matches(cfg.TelegramNotificationOptions) {
		return 0, nil
	}
	token, err := n.token(cfg)
	if err != nil {
		return 0, err
	}
	// Pace plan batches to a single destination, especially group chats.
	delay := time.Second
	if strings.HasPrefix(cfg.ChatID, "-") || strings.HasPrefix(cfg.ChatID, "@") {
		delay = 3 * time.Second
	}
	return delay, n.telegram.send(ctx, token, cfg.ChatID, notice.text)
}
