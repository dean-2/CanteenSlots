package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

func renderMode() bool { return os.Getenv("CANTEEN_STORE") == "render" }

// Render terminates public TLS. Only the in-container adapter gets these credentials.
func renderStore() (*dynamodb.Client, error) {
	id, secret := os.Getenv("CANTEEN_DB_ID"), os.Getenv("CANTEEN_DB_SECRET")
	cert, err := os.ReadFile(os.Getenv("CANTEEN_DB_CERT"))
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(cert) || id == "" || secret == "" {
		return nil, errors.New("missing adapter credentials or invalid certificate")
	}
	cfg := aws.Config{
		Region:       "us-east-1",
		Credentials:  credentials.NewStaticCredentialsProvider(id, secret, ""),
		BaseEndpoint: aws.String("https://127.0.0.1:25438"),
		HTTPClient: &http.Client{Timeout: 10 * time.Second,
			Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		RetryMaxAttempts: 1,
	}
	return dynamodb.NewFromConfig(cfg), nil
}

func renderPort() (string, error) {
	port, err := strconv.ParseUint(os.Getenv("PORT"), 10, 16)
	if err != nil || port < 1024 || port == 25438 {
		return "", errors.New("invalid Render PORT")
	}
	return "0.0.0.0:" + strconv.Itoa(int(port)), nil
}

// Publish the fully initialized portals in one step. Until then, serve
// only embedded assets. Never queue or replay writes during a cold start.
type startupHandler struct{ ready atomic.Pointer[http.Handler] }

func (s *startupHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h := s.ready.Load(); h != nil {
		(*h).ServeHTTP(w, r)
		return
	}
	if r.URL.Path == "/staff" && r.Method == "GET" {
		http.Redirect(w, r, "/staff/", http.StatusTemporaryRedirect)
		return
	}
	if r.URL.Path == "/staff/" && r.Method == "GET" {
		http.StripPrefix("/staff", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serveAsset(w, r) })).ServeHTTP(w, r)
		return
	}
	if serveAsset(w, r) {
		return
	}
	w.Header().Set("Retry-After", "2")
	fail(w, http.StatusServiceUnavailable, "STARTING")
}

func waitForAdapter(ctx context.Context, client aws.HTTPClient) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://127.0.0.1:25438/health", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (f *fair) portals() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("/staff/", http.StripPrefix("/staff", f.routes(true)))
	mux.Handle("/", f.routes(false))
	return mux
}
