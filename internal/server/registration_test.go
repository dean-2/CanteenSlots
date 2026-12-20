package server

import (
	"strings"
	"testing"
)

func sampleRegistration() registration {
	return registration{"Test Student", "student@example.invalid", "TEST-01", " sample password "}
}

func TestRegistrationValidation(t *testing.T) {
	for _, tc := range []struct{ field, invalid, want string }{
		{"name", "  ", "INVALID_NAME"}, {"name", "<test>", "INVALID_NAME"}, {"name", strings.Repeat("a", 101), "INVALID_NAME"},
		{"email", "invalid", "INVALID_EMAIL"}, {"email", "a..b@example.invalid", "INVALID_EMAIL"}, {"email", "a@-example.invalid", "INVALID_EMAIL"},
		{"roll", "a b", "INVALID_STUDENT_ID"}, {"roll", "../x", "INVALID_STUDENT_ID"}, {"roll", "", "INVALID_STUDENT_ID"},
		{"password", strings.Repeat("a", 7), "INVALID_PASSWORD"}, {"password", strings.Repeat(" ", 20), "INVALID_PASSWORD"},
		{"password", strings.Repeat("ñ", 7), "INVALID_PASSWORD"}, {"password", strings.Repeat("ñ", 37), "INVALID_PASSWORD"},
	} {
		in := sampleRegistration()
		switch tc.field {
		case "name":
			in.FullName = tc.invalid
		case "email":
			in.Email = tc.invalid
		case "roll":
			in.StudentID = tc.invalid
		case "password":
			in.Password = tc.invalid
		}
		if got := in.validate(); got != tc.want {
			t.Errorf("%s got %s want %s", tc.field, got, tc.want)
		}
	}
	in := registration{" परीक्षण ", " TEST@EXAMPLE.INVALID ", " cS/123 ", strings.Repeat("ñ", 36)}
	if in.validate() != "" || in.Email != "test@example.invalid" || in.StudentID != "CS/123" || len(in.Password) != 72 {
		t.Fatal("normalization or valid Unicode")
	}
}
