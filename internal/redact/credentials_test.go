package redact

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCredentialShapesAndOrdinaryData(t *testing.T) {
	dummy := strings.Repeat("z", 32)
	for i, s := range []string{
		"Authorization: Bearer " + dummy, "Basic " + dummy,
		"https://example:" + dummy + "@example.invalid/ok",
		"ghp_" + dummy, "github_pat_" + dummy, "glpat-" + dummy, "sk-" + dummy, "AIza" + dummy,
		"xoxb-" + dummy, "sk_test_" + dummy, "AWS_SECRET_ACCESS_KEY=" + dummy,
		"refreshToken = " + dummy, "client_secret: '" + dummy + " value'", "DB_PASSWORD=" + dummy,
		"-----BEGIN OPENSSH PRIVATE KEY-----\n" + dummy + "\n-----END OPENSSH PRIVATE KEY-----",
		"-----BEGIN PRIVATE KEY-----\n" + dummy,
		`{"apiKey":"` + dummy + ` two words!","safe":true}`,
	} {
		got := Text(s)
		if strings.Contains(got, dummy) || !strings.Contains(got, mask) || Text(got) != got {
			t.Fatalf("shape %d", i)
		}
		if json.Valid([]byte(s)) && !json.Valid([]byte(got)) {
			t.Fatal("broke JSON")
		}
	}
	if got := Text(`{"password":123456789}`); !json.Valid([]byte(got)) || strings.Contains(got, "123456789") {
		t.Fatal("numeric credential")
	}
	for _, s := range []string{"token_count=1234567890", "password_policy: required", "secretary=documents", "basic workflow", "apiKey = <placeholder>", "file: my-token.txt", `{"tokens":99999999,"id":"LOT-123456789","tokenBudget":500}`} {
		if Text(s) != s {
			t.Fatalf("unexpected redaction of %q", s)
		}
	}
}
