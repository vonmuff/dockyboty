package ai

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeLine_MasksSecrets(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "bearer token",
			in:   "Authorization: Bearer abcdef1234567890_secret",
			want: "Authorization: Bearer [REDACTED]",
		},
		{
			name: "jwt",
			in:   "token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abc123def456ghi",
			want: "token [REDACTED_JWT]",
		},
		{
			name: "postgres url",
			in:   "connecting to postgres://admin:s3cr3tP@ss@db:5432/app",
			want: "connecting to postgres://[REDACTED]@db:5432/app",
		},
		{
			name: "kv secrets",
			in:   `level=info api_key="sk-123456789" password=my_pass token='tok_xyz'`,
			want: `level=info api_key=[REDACTED] password=[REDACTED] token=[REDACTED]`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeLine(tc.in)
			if got != tc.want {
				t.Fatalf("SanitizeLine(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSanitizeLines_LimitsTailAndBytes(t *testing.T) {
	lines := []string{
		"line-1 old",
		"line-2 old",
		"line-3 recent",
		"line-4 newest",
	}

	got := SanitizeLines(lines, 2, 1024)
	if len(got) != 2 || got[0] != "line-3 recent" || got[1] != "line-4 newest" {
		t.Fatalf("unexpected tail: %#v", got)
	}

	// Budget only fits the newest line.
	gotSmall := SanitizeLines(lines, 10, 16)
	if len(gotSmall) != 1 || gotSmall[0] != "line-4 newest" {
		t.Fatalf("expected only newest line under tight byte budget, got: %#v", gotSmall)
	}

	// Ensure secrets are stripped during batch sanitize.
	secretLines := []string{"err: redis://user:topsecret@cache:6379/0 failed"}
	gotMasked := SanitizeLines(secretLines, 10, 1024)
	if len(gotMasked) != 1 || strings.Contains(gotMasked[0], "topsecret") {
		t.Fatalf("secret leaked: %#v", gotMasked)
	}
}

func TestSanitizeLines_PreservesValidUTF8OnTruncate(t *testing.T) {
	// Each Cyrillic rune is 2 bytes; cutting at odd byte budget must not split a rune.
	line := "Ошибка подключения к базе данных"
	got := SanitizeLines([]string{line}, 10, 9)
	if len(got) != 1 {
		t.Fatalf("expected 1 line, got %d", len(got))
	}
	if !utf8.ValidString(got[0]) {
		t.Fatalf("truncated line is invalid UTF-8: %q", got[0])
	}
	if len(got[0]) > 9 {
		t.Fatalf("truncated line exceeds budget: %d bytes", len(got[0]))
	}
}
