package telegram

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestTelegramIsOffUnlessTheTokenAndTheUserIDAreBothSet(t *testing.T) {
	for name, m := range map[string]map[string]string{
		"nothing":          {},
		"only the token":   {"BACKPACK_TELEGRAM_BOT_TOKEN": testToken},
		"only the user":    {"BACKPACK_TELEGRAM_USER_ID": "4242"},
		"a public address": {"BACKPACK_PUBLIC_URL": "https://backpack.example.test"},
		"blank settings":   {"BACKPACK_TELEGRAM_BOT_TOKEN": "  ", "BACKPACK_TELEGRAM_USER_ID": ""},
		"no user, bad url": {"BACKPACK_TELEGRAM_BOT_TOKEN": testToken, "BACKPACK_PUBLIC_URL": "nonsense"},
	} {
		t.Run(name, func(t *testing.T) {
			if c, err := ConfigFromEnv(env(m)); c != nil || err != nil {
				t.Fatalf("config %+v, %v; want off", c, err)
			}
		})
	}
}

func TestTelegramNeedsAValidUserIDAndAnHTTPSPublicAddress(t *testing.T) {
	ok := map[string]string{"BACKPACK_TELEGRAM_BOT_TOKEN": testToken, "BACKPACK_TELEGRAM_USER_ID": "4242", "BACKPACK_PUBLIC_URL": "https://backpack.example.test/"}
	c, err := ConfigFromEnv(env(ok))
	if err != nil || c == nil || c.Token != testToken || c.UserID != 4242 || c.WebhookURL() != "https://backpack.example.test/v1/telegram" {
		t.Fatalf("config %+v, %v", c, err)
	}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range ok {
			m[a] = b
		}
		if v == "" {
			delete(m, k)
		} else {
			m[k] = v
		}
		return m
	}
	for name, c := range map[string]struct {
		m    map[string]string
		want string
	}{
		"no public address":    {with("BACKPACK_PUBLIC_URL", ""), "BACKPACK_PUBLIC_URL"},
		"plain http":           {with("BACKPACK_PUBLIC_URL", "http://backpack.example.test"), "https"},
		"not a url":            {with("BACKPACK_PUBLIC_URL", "backpack.example.test"), "BACKPACK_PUBLIC_URL"},
		"no host":              {with("BACKPACK_PUBLIC_URL", "https://"), "BACKPACK_PUBLIC_URL"},
		"a query":              {with("BACKPACK_PUBLIC_URL", "https://backpack.example.test/?a=b"), "BACKPACK_PUBLIC_URL"},
		"credentials":          {with("BACKPACK_PUBLIC_URL", "https://user:pw@backpack.example.test"), "BACKPACK_PUBLIC_URL"},
		"a user id of letters": {with("BACKPACK_TELEGRAM_USER_ID", "me"), "BACKPACK_TELEGRAM_USER_ID"},
		"a negative user id":   {with("BACKPACK_TELEGRAM_USER_ID", "-5"), "BACKPACK_TELEGRAM_USER_ID"},
		"a zero user id":       {with("BACKPACK_TELEGRAM_USER_ID", "0"), "BACKPACK_TELEGRAM_USER_ID"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ConfigFromEnv(env(c.m))
			if got != nil || err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("config %+v, error %v; want one naming %q", got, err, c.want)
			}
			if strings.Contains(err.Error(), testToken) {
				t.Fatalf("the error shows the token: %v", err)
			}
		})
	}
}

func TestTheWebhookSecretIsDerivedFromTheTokenAndIsTelegramSafe(t *testing.T) {
	a := New(Config{Token: "1:aaa", UserID: 1, PublicURL: testPublic}, nil)
	b := New(Config{Token: "1:bbb", UserID: 1, PublicURL: testPublic}, nil)
	if a.secret == b.secret || a.secret != New(Config{Token: "1:aaa", UserID: 2, PublicURL: testPublic}, nil).secret {
		t.Fatalf("secrets %q %q", a.secret, b.secret)
	}
	if len(a.secret) != 64 || strings.Trim(a.secret, "0123456789abcdef") != "" || strings.Contains(a.secret, "aaa") {
		t.Fatalf("secret %q", a.secret)
	}
}
