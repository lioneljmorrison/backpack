package telegram

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// Config is what turns Telegram on.
type Config struct {
	// Token is the bot's token, from BotFather. It is a secret: it is never
	// logged, shown or put in an error.
	Token string
	// UserID is the one person who is asked and may answer. A private chat
	// with a user has the same number as the user.
	UserID int64
	// PublicURL is the https address Telegram reaches Backpack at.
	PublicURL string
}

// WebhookURL is where Telegram is told to send updates.
func (c Config) WebhookURL() string { return strings.TrimRight(c.PublicURL, "/") + "/v1/telegram" }

// ConfigFromEnv reads BACKPACK_TELEGRAM_BOT_TOKEN, BACKPACK_TELEGRAM_USER_ID
// and BACKPACK_PUBLIC_URL. Telegram is off (nil, nil) unless the token and
// the user id are both set; once they are, a user id that is not a number or
// a public address that is not a plain https one is an error naming the
// setting, so a half-set-up Backpack fails at start-up instead of never
// reaching anyone. The error never holds the token.
func ConfigFromEnv(get func(string) string) (*Config, error) {
	token := strings.TrimSpace(get("BACKPACK_TELEGRAM_BOT_TOKEN"))
	user := strings.TrimSpace(get("BACKPACK_TELEGRAM_USER_ID"))
	if token == "" || user == "" {
		return nil, nil
	}
	id, err := strconv.ParseInt(user, 10, 64)
	if err != nil || id <= 0 {
		return nil, errors.New("BACKPACK_TELEGRAM_USER_ID must be your numeric Telegram user id")
	}
	public := strings.TrimSpace(get("BACKPACK_PUBLIC_URL"))
	if public == "" {
		return nil, errors.New("BACKPACK_PUBLIC_URL is required when Telegram is set up: the https address Telegram reaches Backpack at")
	}
	u, err := url.Parse(public)
	switch {
	case err != nil || u.Scheme == "" || u.Host == "" || u.Opaque != "":
		return nil, errors.New("BACKPACK_PUBLIC_URL must be an address such as https://backpack.example.com")
	case u.Scheme != "https":
		return nil, errors.New("BACKPACK_PUBLIC_URL must be an https address: Telegram only calls https")
	case u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return nil, errors.New("BACKPACK_PUBLIC_URL must be only the address, with no credentials, query or fragment")
	}
	return &Config{Token: token, UserID: id, PublicURL: public}, nil
}
