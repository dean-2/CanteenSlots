package deployment

import (
	"testing"
)

func TestRenderRequiresConfiguration(t *testing.T) {
	t.Setenv("CANTEEN_STORE", "render")
	for _, k := range []string{"CANTEEN_REHEARSAL", "RESEND_API_KEY", "CANTEEN_MAIL_FROM", "CANTEEN_TLS_KEY", "CANTEEN_TLS_CERT", "CANTEEN_DB_ID", "CANTEEN_DB_SECRET", "CANTEEN_DB_CERT"} {
		t.Setenv(k, "")
	}
	t.Setenv("CANTEEN_CANTEEN_PASSWORD", "local-operator-test")
	t.Setenv("CANTEEN_DATE", "20991231")
	t.Setenv("CANTEEN_NO_EMAIL", "1")
	t.Setenv("CANTEEN_PRODUCTION", "1")
	for _, port := range []string{"", "80", "25438", "123456", "0.0.0.0:8080"} {
		t.Setenv("PORT", port)
		if _, err := ProductionConfig(); err == nil {
			t.Fatal("invalid port", port)
		}
	}
	t.Setenv("PORT", "10000")
	if p, err := ProductionConfig(); err != nil || p == nil || p.Send != nil {
		t.Fatal("invalid no-email mode")
	}
	if _, err := ConfiguredStore(t.Context()); err == nil {
		t.Fatal("missing adapter credentials accepted")
	}
	t.Setenv("CANTEEN_PRODUCTION", "")
	if _, err := ProductionConfig(); err == nil {
		t.Fatal("fell back to demo")
	}
}
