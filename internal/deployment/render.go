package deployment

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

func RenderMode() bool { return os.Getenv("CANTEEN_STORE") == "render" }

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

func RenderPort() (string, error) {
	port, err := strconv.ParseUint(os.Getenv("PORT"), 10, 16)
	if err != nil || port < 1024 || port == 25438 {
		return "", errors.New("invalid Render PORT")
	}
	return "0.0.0.0:" + strconv.Itoa(int(port)), nil
}

func WaitForAdapter(ctx context.Context, client aws.HTTPClient) error {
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
