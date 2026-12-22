package deployment

import (
	"crypto/tls"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"canteenslots/internal/auth"
)

type Config struct {
	Cert, Key string
	Send      auth.SendMail
}

func operatorConfigured() bool {
	p := os.Getenv("CANTEEN_CANTEEN_PASSWORD")
	return auth.ValidPassword(p) && len(strings.TrimSpace(p)) >= 14 && p != "canteen-snow26"
}

func ProductionConfig() (*Config, error) {
	mode := os.Getenv("CANTEEN_PRODUCTION")
	noMail := os.Getenv("CANTEEN_NO_EMAIL")
	cert, key := os.Getenv("CANTEEN_TLS_CERT"), os.Getenv("CANTEEN_TLS_KEY")
	token, from := os.Getenv("RESEND_API_KEY"), auth.NormalizedEmail(os.Getenv("CANTEEN_MAIL_FROM"))
	if !RenderMode() && mode == "" && noMail == "" && !Managed() && cert == "" && key == "" && os.Getenv("CANTEEN_MAIL_FROM") == "" {
		return nil, nil
	}
	if mode != "1" || os.Getenv("CANTEEN_REHEARSAL") != "" || !operatorConfigured() {
		return nil, errors.New("production requires CANTEEN_PRODUCTION=1, no rehearsal, a private operator password")
	}
	if RenderMode() {
		if noMail != "1" || token != "" || os.Getenv("CANTEEN_MAIL_FROM") != "" || cert != "" || key != "" || os.Getenv("CANTEEN_DATE") == "" {
			return nil, errors.New("Render requires a service date, no email and platform TLS")
		}
		if _, err := RenderPort(); err != nil {
			return nil, err
		}
		return &Config{}, nil
	}
	if _, err := tls.LoadX509KeyPair(cert, key); err != nil {
		return nil, errors.New("invalid production TLS certificate or key")
	}
	// Never silently downgrade verified signup on a missing mail secret.
	if noMail == "1" && token == "" && os.Getenv("CANTEEN_MAIL_FROM") == "" {
		return &Config{Cert: cert, Key: key}, nil
	}
	if noMail != "" || token == "" || from == "" {
		return nil, errors.New("configure both Resend settings or set CANTEEN_NO_EMAIL=1 without mail settings")
	}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Config{cert, key, auth.Resend(client, token, from)}, nil
}
