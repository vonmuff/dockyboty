package ai

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	DefaultMaxLines = 100
	DefaultMaxBytes = 8 * 1024
)

var (
	reAuthHeader = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	reJWT        = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)
	reURLCreds   = regexp.MustCompile(`(?i)\b((?:https?|postgres(?:ql)?|mysql|redis|rediss|amqp|amqps|mongodb(?:\+srv)?)://)([^:\s/@]+):([^\s/]+)@`)
	reKVSecret   = regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|client[_-]?secret)(\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;]+)`)
)

// SanitizeLine masks common credentials and tokens in a single log line.
func SanitizeLine(line string) string {
	s := reURLCreds.ReplaceAllString(line, `${1}[REDACTED]@`)
	s = reAuthHeader.ReplaceAllString(s, `${1} [REDACTED]`)
	s = reJWT.ReplaceAllString(s, `[REDACTED_JWT]`)
	s = reKVSecret.ReplaceAllString(s, `${1}${2}[REDACTED]`)
	return s
}

// SanitizeLines keeps the most recent lines within maxLines and maxBytes and masks secrets.
func SanitizeLines(lines []string, maxLines, maxBytes int) []string {
	if maxLines <= 0 {
		maxLines = DefaultMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if len(lines) == 0 {
		return nil
	}

	start := 0
	if len(lines) > maxLines {
		start = len(lines) - maxLines
	}
	tail := lines[start:]

	// Walk from newest to oldest so we always preserve the latest context.
	rev := make([]string, 0, len(tail))
	totalBytes := 0
	for i := len(tail) - 1; i >= 0; i-- {
		cleaned := strings.TrimSpace(SanitizeLine(tail[i]))
		if cleaned == "" {
			continue
		}
		if len(cleaned) > maxBytes {
			cleaned = truncateUTF8Bytes(cleaned, maxBytes)
		}
		added := len(cleaned) + 1 // newline budget
		if totalBytes+added > maxBytes && len(rev) > 0 {
			break
		}
		rev = append(rev, cleaned)
		totalBytes += added
	}

	// Reverse back into chronological order.
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	i := maxBytes
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}
