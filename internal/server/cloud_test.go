package server

import (
	"strings"
	"testing"
)

func TestCloudOptIn(t *testing.T) {
	t.Setenv("CANTEEN_STORE", "aws")
	t.Setenv("EXTENDDB_ENDPOINT", localEndpoint)
	if _, err := configuredStore(t.Context()); err == nil {
		t.Fatal("accepted mixed configuration")
	}
	for _, k := range []string{"EXTENDDB_ENDPOINT", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_DYNAMODB", "CANTEEN_REHEARSAL"} {
		t.Setenv(k, "")
	}
	t.Setenv("AWS_REGION", "ap-south-1")
	t.Setenv("CANTEEN_ASHA_PASSWORD", "")
	if _, err := configuredStore(t.Context()); err == nil {
		t.Fatal("accepted demo passwords")
	}
	for user := range roles {
		t.Setenv("CANTEEN_"+strings.ToUpper(user)+"_PASSWORD", "local-test-only-"+user)
	}
	for _, bad := range []string{"", "too-short", strings.Repeat("x", 73), "local-test-only-asha"} {
		t.Setenv("CANTEEN_CANTEEN_PASSWORD", bad)
		if _, err := configuredStore(t.Context()); err == nil {
			t.Fatal("accepted invalid operator password")
		}
	}
	t.Setenv("CANTEEN_CANTEEN_PASSWORD", "local-test-only-canteen")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", t.TempDir()+"/config")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", t.TempDir()+"/credentials")
	t.Setenv("AWS_PROFILE", "")
	db, err := configuredStore(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if db.Options().Region != "ap-south-1" || db.Options().BaseEndpoint != nil {
		t.Fatal("unexpected endpoint")
	}
}
