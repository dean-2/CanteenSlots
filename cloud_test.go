package main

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
