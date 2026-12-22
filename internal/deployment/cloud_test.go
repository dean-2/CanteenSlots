package deployment

import (
	"strings"
	"testing"

	"canteenslots/internal/auth"
	"canteenslots/internal/storage"
)

func TestCloudOptIn(t *testing.T) {
	t.Setenv("CANTEEN_STORE", "aws")
	t.Setenv("EXTENDDB_ENDPOINT", storage.LocalEndpoint)
	if _, err := ConfiguredStore(t.Context()); err == nil {
		t.Fatal("accepted mixed configuration")
	}
	for _, k := range []string{"EXTENDDB_ENDPOINT", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_DYNAMODB", "CANTEEN_REHEARSAL"} {
		t.Setenv(k, "")
	}
	t.Setenv("AWS_REGION", "ap-south-1")
	t.Setenv("CANTEEN_CANTEEN_PASSWORD", "")
	if _, err := ConfiguredStore(t.Context()); err == nil {
		t.Fatal("accepted demo passwords")
	}
	for user := range auth.BuiltinUsers() {
		t.Setenv("CANTEEN_"+strings.ToUpper(user)+"_PASSWORD", "local-test-only-"+user)
	}
	for _, bad := range []string{"", "short", strings.Repeat("x", 73), "canteen-snow26"} {
		t.Setenv("CANTEEN_CANTEEN_PASSWORD", bad)
		if _, err := ConfiguredStore(t.Context()); err == nil {
			t.Fatal("accepted invalid operator password")
		}
	}
	t.Setenv("CANTEEN_CANTEEN_PASSWORD", "local-test-only-canteen")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", t.TempDir()+"/config")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", t.TempDir()+"/credentials")
	t.Setenv("AWS_PROFILE", "")
	db, err := ConfiguredStore(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if db.Options().Region != "ap-south-1" || db.Options().BaseEndpoint != nil {
		t.Fatal("unexpected endpoint")
	}
}
