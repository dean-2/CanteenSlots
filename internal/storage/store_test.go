package storage

import (
	"testing"
)

func TestEndpoint(t *testing.T) {
	for _, endpoint := range []string{"", "https://dynamodb.us-east-1.amazonaws.com", "http://localhost:18080", "https://127.0.0.1:18080", "http://127.0.0.1:80", LocalEndpoint + "/path", LocalEndpoint + "?x", LocalEndpoint + "#x", LocalEndpoint + "@example.com"} {
		t.Setenv("EXTENDDB_ENDPOINT", endpoint)
		if client, err := NewLocalClient(); err == nil || client != nil {
			t.Errorf("accepted %q", endpoint)
		}
	}
	t.Setenv("EXTENDDB_ENDPOINT", LocalEndpoint)
	t.Setenv("AWS_ACCESS_KEY_ID", "ignored")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "ignored")
	t.Setenv("AWS_ENDPOINT_URL_DYNAMODB", "https://example.invalid")
	client, err := NewLocalClient()
	if err != nil {
		t.Fatal(err)
	}
	opts := client.Options()
	creds, err := opts.Credentials.Retrieve(t.Context())
	if err != nil || creds.AccessKeyID != devKey || creds.SecretAccessKey != devSecret || opts.BaseEndpoint == nil || *opts.BaseEndpoint != LocalEndpoint {
		t.Fatal("unexpected credentials or endpoint")
	}
}
