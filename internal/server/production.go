package server

import (
	"crypto/tls"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
)

type deployment struct {
	cert, key string
	send      sendMail
}

func operatorConfigured() bool {
	p := os.Getenv("CANTEEN_CANTEEN_PASSWORD")
	return validPassword(p) && len(strings.TrimSpace(p)) >= 14 && p != "canteen-snow26"
}

func productionConfig() (*deployment, error) {
	mode := os.Getenv("CANTEEN_PRODUCTION")
	noMail := os.Getenv("CANTEEN_NO_EMAIL")
	cert, key := os.Getenv("CANTEEN_TLS_CERT"), os.Getenv("CANTEEN_TLS_KEY")
	token, from := os.Getenv("RESEND_API_KEY"), normalizedEmail(os.Getenv("CANTEEN_MAIL_FROM"))
	if !renderMode() && mode == "" && noMail == "" && !managed() && cert == "" && key == "" && os.Getenv("CANTEEN_MAIL_FROM") == "" {
		return nil, nil
	}
	if mode != "1" || os.Getenv("CANTEEN_REHEARSAL") != "" || !operatorConfigured() {
		return nil, errors.New("production requires CANTEEN_PRODUCTION=1, no rehearsal, a private operator password")
	}
	if renderMode() {
		if noMail != "1" || token != "" || os.Getenv("CANTEEN_MAIL_FROM") != "" || cert != "" || key != "" || os.Getenv("CANTEEN_DATE") == "" {
			return nil, errors.New("Render requires a service date, no email and platform TLS")
		}
		if _, err := renderPort(); err != nil {
			return nil, err
		}
		return &deployment{}, nil
	}
	if _, err := tls.LoadX509KeyPair(cert, key); err != nil {
		return nil, errors.New("invalid production TLS certificate or key")
	}
	// Never silently downgrade verified signup on a missing mail secret.
	if noMail == "1" && token == "" && os.Getenv("CANTEEN_MAIL_FROM") == "" {
		return &deployment{cert: cert, key: key}, nil
	}
	if noMail != "" || token == "" || from == "" {
		return nil, errors.New("configure both Resend settings or set CANTEEN_NO_EMAIL=1 without mail settings")
	}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &deployment{cert, key, resend(client, token, from)}, nil
}
